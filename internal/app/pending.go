package app

import (
	"fmt"
	"strings"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/ShayCichocki/marginctl/internal/command"
	"github.com/ShayCichocki/marginctl/internal/fsutil"
)

type pendingActionKind uint8

const (
	pendingReplace pendingActionKind = iota + 1
	pendingStateProposals
	pendingLLMResult

	// pendingAny matches an action of every kind (a reject needs no kind).
	pendingAny pendingActionKind = 255
)

// PendingAction is the sole accept/reject capability. Its ID is copied into the
// visible results prompt, so a hidden, superseded, or duplicate decision cannot act.
// It is made only by offerPending, and a decision reaches it only through
// takePending, the one place its identity is compared.
type PendingAction struct {
	ID        uint64
	Operation command.Operation
	payload   pendingPayload
}

// pendingPayload is what a pending action of one kind carries.
type pendingPayload interface{ pendingKind() pendingActionKind }

// replaceRequest is a pending cross-file replace awaiting confirmation.
type replaceRequest struct {
	old, replacement string
}

// proposalBatch is a state-proposal batch awaiting decisions. The per-proposal
// commands edit it in place.
type proposalBatch struct {
	Proposals []command.StateProposal
	Skipped   skipTally // proposals dropped before confirmation, by reason
}

// llmResultOffer is a diff or voice guide awaiting accept or reject; the
// results pane holds the content and hands it back with the decision.
type llmResultOffer struct{}

func (replaceRequest) pendingKind() pendingActionKind { return pendingReplace }
func (*proposalBatch) pendingKind() pendingActionKind { return pendingStateProposals }
func (llmResultOffer) pendingKind() pendingActionKind { return pendingLLMResult }

// kind is the action's kind.
func (a *PendingAction) kind() pendingActionKind { return a.payload.pendingKind() }

// batch is the action's proposal batch, nil for any other kind.
func (a *PendingAction) batch() *proposalBatch {
	b, _ := a.payload.(*proposalBatch)
	return b
}

// offerPending makes payload the pending action, bound to op, and shows the
// pane that offers the decision: shown, carrying the new action ID.
func (m *Model) offerPending(op command.Operation, payload pendingPayload, shown command.Result) {
	m.nextActionID++
	m.pendingAction = &PendingAction{ID: m.nextActionID, Operation: op, payload: payload}
	m.proposalReviewN = 0
	m.results.ShowAction(shown, m.nextActionID, op)
}

// takePending is the only place a decision's identity is compared with the
// pending action's. The decision addresses action id, which must be of kind
// (pendingAny matches every kind); carried is the operation the deciding pane
// handed back, nil when it hands none back, and must equal the action's. When
// the decision addresses the pending action, takePending removes it and returns
// it, with current reporting whether it may still be carried out: every kind
// but a replace is bound to an LLM operation and must pass stillCurrent's
// deciding check. Otherwise it
// returns nil and leaves the pending action alone.
func (m *Model) takePending(id uint64, kind pendingActionKind, carried *command.Operation) (pa *PendingAction, current bool) {
	pa = m.pendingAction
	if pa == nil || id == 0 || id != pa.ID || (kind != pendingAny && kind != pa.kind()) ||
		(carried != nil && *carried != pa.Operation) {
		return nil, false
	}
	m.clearPendingAction()
	// A replace is the one kind bound to no LLM operation.
	current = pa.kind() == pendingReplace || m.stillCurrent(pa.Operation, deciding)
	return pa, current
}

// pendingBatch is the pending proposal batch, nil when none is pending.
func (m *Model) pendingBatch() *proposalBatch {
	if m.pendingAction == nil {
		return nil
	}
	return m.pendingAction.batch()
}

func (m *Model) clearPendingAction() {
	m.pendingAction = nil
	m.proposalReviewN = 0
	// A display-only proposal review is meaningless without its batch (and
	// would otherwise keep swallowing y/n/q): close it.
	if m.results.ReviewOnly() {
		m.results.Hide()
		if m.focus == FocusResults {
			m.focusEditor()
		} else {
			m.updateLayout()
		}
	}
}

// checkStage says what an operation identity is being checked for.
type checkStage uint8

const (
	arriving checkStage = iota // a response, stream start, delta, or end from its request
	deciding                   // an accept or apply of a proposal already on screen
)

// stillCurrent is the only staleness rule for asynchronous LLM work (CLAUDE.md
// "Integrity invariants"). Everything is bound to its request id, project, and source
// file. An arriving BindRevision result needs the exact buffer revision; an arriving
// BindSource result survives edits made while it ran but not a reload. A decision needs
// the exact revision the proposal was shown at (presented rebinds BindSource) and an
// unchanged target fingerprint.
func (m *Model) stillCurrent(op command.Operation, stage checkStage) bool {
	if op.RequestID == 0 || op.RequestID != m.llmReq.id || op.ProjectRoot != m.project.Root ||
		op.SourceFile != m.project.CurrentFile {
		return false
	}
	switch {
	case stage == deciding:
		return op.BufferRevision == m.bufferGen && m.targetUnchanged(op)
	case op.Binding == command.BindSource:
		return op.BufferRevision >= m.bufferLoadGen
	default:
		return op.BufferRevision == m.bufferGen
	}
}

// admitArrival applies stillCurrent to an arriving result. When op is the in-flight
// request but its source changed, it retires the request with the stale notice so the
// spinner stops, single-flight reopens, and the producer is cancelled. An older request
// is dropped silently.
func (m *Model) admitArrival(op command.Operation) bool {
	if m.stillCurrent(op, arriving) {
		return true
	}
	if op.RequestID == m.llmReq.id {
		m.cancelLLM()
		m.setErrorNotice("Stale LLM result — source context changed")
	}
	return false
}

// presented rebinds a revision-tolerant result to the buffer revision at which it goes on
// screen as an actionable proposal, so every accept-time check stays exact: an edit made
// after the proposal is visible still invalidates it.
func (m *Model) presented(op command.Operation) command.Operation {
	if op.Binding == command.BindSource {
		op.BufferRevision = m.bufferGen
	}
	return op
}

// targetUnchanged reports whether op's target still matches the fingerprint taken when
// the request was dispatched. It compares against the current request's fingerprint, so
// it must only run after stillCurrent's request-id check.
func (m *Model) targetUnchanged(op command.Operation) bool {
	if op.Target == "" {
		return true
	}
	fp, err := fsutil.FileFingerprint(op.Target)
	return err == nil && fp.Equal(m.llmReq.targetFingerprint)
}

// replaceCommand previews a project-wide replace (":replace old/new") and asks
// for confirmation before writing anything. The buffer must be clean, since the
// replace rewrites chapter files on disk (possibly the open one).
func (m *Model) replaceCommand(arg string) tea.Cmd {
	if !m.project.IsProject {
		m.setErrorNotice("Not in a project")
		return nil
	}
	i := strings.IndexByte(arg, '/')
	if i < 0 || strings.TrimSpace(arg[:i]) == "" {
		m.setErrorNotice("usage: :replace old/new  (replaces old with new across all chapters)")
		return nil
	}
	old, replacement := arg[:i], arg[i+1:]
	if m.editor.Dirty {
		m.setErrorNotice("Unsaved changes — :w before :replace (it rewrites chapters on disk)")
		return nil
	}
	count, err := m.project.CountReplacements(old)
	if err != nil {
		m.err = err
		return nil
	}
	if count == 0 {
		m.setNotice(fmt.Sprintf("no occurrences of %q", old))
		return nil
	}

	preview := fmt.Sprintf("Replace %d occurrence(s) of %q with %q across the manuscript?",
		count, old, replacement)
	m.offerPending(command.Operation{}, replaceRequest{old: old, replacement: replacement},
		command.Result{Type: command.ResultConfirm, Content: preview})
	m.focusResults()
	return nil
}

// applyPendingReplace performs the confirmed cross-file replace, then reloads the
// open chapter so the buffer reflects the on-disk change.
func (m *Model) applyPendingReplace(id uint64) (tea.Model, tea.Cmd) {
	pa, _ := m.takePending(id, pendingReplace, nil)
	if pa == nil {
		return m, nil
	}
	req := pa.payload.(replaceRequest)
	m.focusEditor()
	// The clean-buffer check in replaceCommand predates the confirmation; the
	// reload below would discard unsaved edits made since.
	if m.editor.Dirty {
		m.setErrorNotice("Replace cancelled: unsaved changes in the buffer; save and retry")
		m.updateStatusBar()
		return m, nil
	}
	res, err := m.project.ReplaceInChapters(req.old, req.replacement)
	if err != nil {
		m.err = err
		m.updateStatusBar()
		return m, nil
	}
	// The open chapter may have been rewritten on disk — reload it so the buffer
	// matches (the pre-replace clean-buffer guard makes this safe).
	if m.project.CurrentFile != "" {
		if loadErr := m.loadIntoEditor(m.project.CurrentFile); loadErr != nil {
			m.err = loadErr
		}
	}
	m.refreshProjectNav()
	m.setNotice(fmt.Sprintf("Replaced %d occurrence(s) across %d chapter(s)", res.Replacements, res.Chapters))
	m.updateStatusBar()
	return m, nil
}
