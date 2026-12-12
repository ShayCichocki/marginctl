package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/ShayCichocki/marginctl/internal/command"
	"github.com/ShayCichocki/marginctl/internal/results"
)

func TestProposalReviewHelpEscDoesNotResurrectList(t *testing.T) {
	m := proposalPane(t)
	m = runColon(m, "proposal-review 1")
	if !m.reviewingProposal() {
		t.Fatal("review not active")
	}
	m = key(m, "y") // accepts proposal 1; list refreshes with the rest
	if m.reviewingProposal() || len(m.pendingAction.batch().Proposals) != 1 {
		t.Fatalf("y should accept the reviewed proposal: %+v", m.pendingAction)
	}
	m = runColon(m, "proposal-review 1")
	// Another command replaces the pane (the prompt guard is bypassed on purpose).
	m.executeCommand("help")
	if m.reviewingProposal() {
		t.Fatal("review flag must end when the pane is replaced")
	}
	m = pressEsc(m)
	if m.results.Visible() || m.pendingAction != nil || m.focus != FocusEditor {
		t.Fatalf("esc should close help without resurrecting the list: visible=%v pending=%v", m.results.Visible(), m.pendingAction)
	}
	if m.proposalReviewN != 0 {
		t.Fatal("review state leaked")
	}
}

func TestProposalReviewKeys(t *testing.T) {
	// q returns to the list and keeps the batch.
	m := proposalPane(t)
	m = runColon(m, "proposal-review 2")
	view := m.results.View()
	if !strings.Contains(view, "y accept  n skip  q/Esc back to list") || strings.Contains(view, "reject") {
		t.Fatalf("review footer wrong:\n%s", view)
	}
	m = key(m, "q")
	if m.pendingAction == nil || len(m.pendingAction.batch().Proposals) != 2 || !m.results.Visible() ||
		!strings.Contains(m.results.View(), "1. create characters/Zed") || m.reviewingProposal() {
		t.Fatal("q should return to the list with the batch intact")
	}

	// n skips the reviewed proposal and shows the renumbered list.
	m = runColon(m, "proposal-review 2")
	m = key(m, "n")
	if len(m.pendingAction.batch().Proposals) != 1 || m.pendingAction.batch().Proposals[0].Name != "Zed" || !m.results.Visible() {
		t.Fatalf("n should skip proposal 2: %+v", m.pendingAction)
	}
	if v := m.results.View(); !strings.Contains(v, "y apply all") || strings.Contains(v, "back to list") {
		t.Fatalf("list footer/body wrong:\n%s", v)
	}

	// y applies the reviewed proposal; the last one closes the pane.
	m = runColon(m, "proposal-review 1")
	m = key(m, "y")
	if m.pendingAction != nil || m.results.Visible() {
		t.Fatal("last accept should clear and close")
	}
	if _, err := os.Stat(filepath.Join(m.project.Root, "state", "characters", "zed.md")); err != nil {
		t.Fatalf("y did not write the proposal: %v", err)
	}

	// Esc in review also goes back to the list.
	m = proposalPane(t)
	m = runColon(m, "proposal-review 1")
	m = pressEsc(m)
	if m.pendingAction == nil || !strings.Contains(m.results.View(), "1. create characters/Zed") {
		t.Fatal("esc should return to the list")
	}
}

func TestProposalReviewNarrowHeaderLabel(t *testing.T) {
	m := proposalPane(t)
	m = update(m, tea.WindowSizeMsg{Width: 90, Height: 40})
	m = runColon(m, "proposal-review 1")
	v := m.results.View()
	if strings.Contains(v, "selection") {
		t.Fatalf("misleading selection header:\n%s", v)
	}
}

func TestStaleProposalAcceptHidesPane(t *testing.T) {
	m := proposalPane(t)
	m.bufferGen++ // the buffer changed since extraction
	m = runColon(m, "proposal-accept 1")
	if m.pendingAction != nil || m.results.Visible() {
		t.Fatalf("stale list must not stay actionable: pending=%v visible=%v", m.pendingAction, m.results.Visible())
	}
	if !strings.Contains(m.notice, "Stale result") {
		t.Fatalf("notice = %q", m.notice)
	}
	if m.focus != FocusEditor {
		t.Fatal("focus should return to the editor")
	}
}

// "y" on a stale proposal list is refused the way :proposal-accept is: the pane
// closes with the stale notice and nothing is written, instead of the key doing
// nothing while the list keeps advertising "y apply all".
func TestStaleProposalYesHidesPaneLikeTheCommand(t *testing.T) {
	m := proposalPane(t)
	m.bufferGen++ // the buffer changed since extraction
	m, cmd := updateCmd(m, keyRunes("y"))
	if cmd != nil {
		m = update(m, cmd())
	}
	if m.pendingAction != nil || m.results.Visible() {
		t.Fatalf("stale list must not stay actionable: pending=%v visible=%v", m.pendingAction, m.results.Visible())
	}
	v := m.View()
	if !strings.Contains(v, "Stale result") || strings.Contains(v, "y apply all") {
		t.Fatalf("view does not report the stale list:\n%s", v)
	}
	wantEditorFocus(t, m, "stale y")
	if _, err := os.Stat(filepath.Join(m.project.Root, "state", "characters", "zed.md")); !os.IsNotExist(err) {
		t.Fatalf("stale accept wrote an entry: %v", err)
	}
}

// A stale voice-guide accept (its proposal is gone) is reported and leaves an
// unrelated pending action, here a proposal batch, in place.
func TestStaleVoiceGuideAcceptLeavesAnUnrelatedBatch(t *testing.T) {
	m := proposalPane(t)
	id := m.pendingAction.ID
	op := pendingOp(&m, command.BindSource)
	op.Target = filepath.Join(m.project.Root, "state", "style", "voice.md")
	m = update(m, results.VoiceGuideAcceptedMsg{ActionID: id + 100, Operation: op, Content: "# Voice\n"})
	if m.pendingAction == nil || m.pendingAction.ID != id || !m.results.Visible() {
		t.Fatalf("the unrelated batch was discarded: pending=%v visible=%v", m.pendingAction, m.results.Visible())
	}
	v := m.View()
	if !strings.Contains(v, "Stale voice guide discarded") || !strings.Contains(v, "y apply all") {
		t.Fatalf("view:\n%s", v)
	}
	if _, err := os.Stat(op.Target); !os.IsNotExist(err) {
		t.Fatalf("a stale accept wrote the voice guide: %v", err)
	}
}

func TestProposalReviewCarriesOperationAndClosesWithBatch(t *testing.T) {
	m := proposalPane(t)
	m = runColon(m, "proposal-review 1")
	if !m.reviewingProposal() || m.results.Operation() != m.pendingAction.Operation {
		t.Fatalf("review operation = %+v, want %+v", m.results.Operation(), m.pendingAction.Operation)
	}
	m.clearPendingAction()
	if m.results.Visible() || m.focus == FocusResults {
		t.Fatal("review pane must close when the batch is cleared")
	}
	// The too-small Esc path clears the batch the same way.
	m = proposalPane(t)
	m = runColon(m, "proposal-review 1")
	m = update(m, tea.WindowSizeMsg{Width: 10, Height: 5})
	m = pressEsc(m)
	if m.results.ReviewOnly() {
		t.Fatal("review pane survived batch clear")
	}
}
