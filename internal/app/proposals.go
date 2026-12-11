package app

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/ShayCichocki/marginctl/internal/command"
	"github.com/ShayCichocki/marginctl/internal/fsutil"
	"github.com/ShayCichocki/marginctl/internal/state"
)

// proposalCommand makes each extracted item independently reviewable. Review
// reads the live target and displays the exact bytes that an accept will replace.
func (m *Model) proposalCommand(verb, arg string) tea.Cmd {
	if m.pendingAction == nil || m.pendingAction.Kind != pendingStateProposals {
		m.setErrorNotice("No state proposals pending")
		return nil
	}
	var n int
	if _, err := fmt.Sscanf(arg, "%d", &n); err != nil || n < 1 || n > len(m.pendingAction.Proposals) {
		m.setErrorNotice("usage: :" + verb + " <proposal-number>")
		return nil
	}
	i, p := n-1, m.pendingAction.Proposals[n-1]
	path, pathErr := proposalPath(m.project.Root, m.state, p)
	if pathErr != nil && (p.Action == "update" || p.Action == "append") {
		m.err = pathErr
		return nil
	}
	var loaded loadResult
	var madeFile bool // the fixed file does not exist yet
	loadErr := pathErr
	if pathErr == nil {
		loaded, madeFile, loadErr = m.loadProposalTarget(p, path)
	}
	original := ""
	if loadErr == nil {
		original = loaded.content
	}
	if verb == "proposal-review" {
		// Display only (ReviewOnly, action ID 0): the app maps y/n to accept/skip
		// of this proposal and Esc/q back to the list; the batch stays pending.
		m.showResultAction(command.Result{Type: command.ResultDiff, ReviewOnly: true, DiffLabel: "state file",
			OriginalText: original, ProposedText: finalProposalContent(p, original, false)}, 0, m.pendingAction.Operation)
		m.proposalReviewN = n
		return nil
	}
	if verb == "proposal-skip" {
		m.pendingAction.Proposals = append(m.pendingAction.Proposals[:i], m.pendingAction.Proposals[i+1:]...)
		m.refreshProposalPane()
		m.setNotice("Proposal skipped")
		return nil
	}
	if verb == "proposal-edit" {
		proposed := strings.TrimSpace(strings.TrimPrefix(arg, fmt.Sprintf("%d", n)))
		if proposed == "" {
			m.setErrorNotice("usage: :proposal-edit <number> <content>")
			return nil
		}
		p.Proposed = proposed
		if p.Action != "create" && p.Action != "" {
			if pathErr != nil {
				m.err = pathErr
				return nil
			}
			p.Target = filepath.ToSlash(strings.TrimPrefix(path, filepath.Join(m.project.Root, "state")+string(os.PathSeparator)))
		} else if pathErr == nil {
			// The entry appeared since extraction: edit it in place.
			p.Action = "update"
			p.Target = filepath.ToSlash(strings.TrimPrefix(path, filepath.Join(m.project.Root, "state")+string(os.PathSeparator)))
		}
		m.pendingAction.Proposals[i] = p
		m.refreshProposalPane()
		m.setNotice("Proposal edited")
		return nil
	}
	// Every remaining verb writes state files: the extraction must still match
	// the live buffer/project/request identity.
	if !m.stillCurrent(m.pendingAction.Operation, deciding) {
		// Close the pane too: a stale list must not keep advertising "y apply all".
		m.setResultsVisible(false)
		m.setErrorNotice("Stale result: the proposals no longer match the current buffer; re-run the extraction")
		return nil
	}
	// writeExisting rewrites the target entry in place from its current content.
	var warn error // the entry was written but the rescan afterwards failed
	writeExisting := func(merge bool) error {
		if loadErr != nil {
			return loadErr
		}
		w, err := m.writeProposalFile(p, path, loaded, madeFile, merge)
		warn = w
		return err
	}
	var err error
	switch {
	case verb == "proposal-merge":
		// Merge appends to the entry that already exists, whatever the action.
		err = writeExisting(true)
	case isStyleCategory(p):
		err = fmt.Errorf("%w: the style directory is not a state proposal target", errForeignTarget)
	case p.Action == "" || p.Action == "create":
		var created string
		created, err = m.state.CreateStateFileWithBody(p.Name, proposalStateType(p.Category), stateCategoryFor(p), finalProposalContent(p, "", false))
		if err != nil && created != "" {
			// CreateStateFileWithBody returns the path with the error when the
			// file was written and only the rescan failed: the proposal is applied.
			warn, err = err, nil
		}
	default: // update, append
		err = writeExisting(false)
	}
	if err != nil {
		m.err = err
		return nil
	}
	m.pendingAction.Proposals = append(m.pendingAction.Proposals[:i], m.pendingAction.Proposals[i+1:]...)
	m.refreshProposalPane()
	m.refreshStateNav()
	if warn != nil {
		// The entry exists; the list may be stale. Show the failed rescan once,
		// as a warning rather than a failed proposal.
		m.err = nil
		m.setErrorNotice("Proposal applied; " + warn.Error())
		return nil
	}
	m.setNotice("Proposal applied")
	return nil
}

// finalProposalContent is the single place that decides what a proposal writes,
// shared by accept-all and the per-proposal commands. existing is the target's
// current content (ignored for create/update). Append (and merge) keeps the
// existing text and adds the proposed text after a blank line; create and update
// write the proposed text (falling back to the summary) as the whole file.
func finalProposalContent(p command.StateProposal, existing string, merge bool) string {
	content := p.Proposed
	if content == "" {
		content = p.Summary
	}
	if merge || p.Action == "append" {
		return strings.TrimRight(existing, "\n") + "\n\n" + strings.TrimSpace(content) + "\n"
	}
	return content
}

// proposalsPending reports whether a state-proposal batch awaits a decision.
func (m *Model) proposalsPending() bool {
	return m.pendingAction != nil && m.pendingAction.Kind == pendingStateProposals
}

// reviewingProposal reports whether the pane still shows a single proposal's
// review. It is derived from the pane and the pending batch, so replacing the
// pane (or ending the batch) ends the review without any bookkeeping.
func (m *Model) reviewingProposal() bool {
	return m.proposalReviewN > 0 && m.proposalsPending() && m.results.ReviewOnly()
}

// proposalTarget returns the state-relative file a proposal will touch ("" when
// unknown) and, for update/append proposals naming no existing entry or for
// creates of an existing entry, the skip reason.
func (m *Model) proposalTarget(p command.StateProposal, reserved map[string]bool) (target, skip string) {
	stateDir := filepath.Join(m.project.Root, "state")
	switch p.Action {
	case "", "create":
		if isStyleCategory(p) {
			return "", skipForeign
		}
		typ, cat := proposalStateType(p.Category), stateCategoryFor(p)
		if m.state.EntryExists(typ, cat, p.Name) {
			return "", skipExists
		}
		if path, err := m.state.PlannedEntryPath(p.Name, typ, cat, reserved); err == nil && path != "" {
			target = relToState(stateDir, path)
		}
	default:
		path, err := proposalPath(m.project.Root, m.state, p)
		if err != nil {
			return "", skipReason(err)
		}
		target = relToState(stateDir, path)
		if _, statErr := os.Lstat(path); errors.Is(statErr, os.ErrNotExist) {
			if _, fixed := fixedCategory(p); fixed {
				// The project never ran :InitState: the file is created first.
				target += " (new file, created first)"
			}
		}
	}
	return target, ""
}

// proposalListText renders the numbered confirmation list. The numbers are the
// arguments of the :proposal-* commands.
func proposalListText(props []command.StateProposal, targets []string, skipped skipTally) string {
	var b strings.Builder
	var nc, nu, na int
	for _, p := range props {
		switch p.Action {
		case "update":
			nu++
		case "append":
			na++
		default:
			nc++
		}
	}
	fmt.Fprintf(&b, "Apply %d state proposal(s): %s?\n", len(props), actionCounts(nc, nu, na))
	for i, p := range props {
		verb := p.Action
		if verb == "" {
			verb = "create"
		}
		if i < len(targets) && targets[i] != "" {
			fmt.Fprintf(&b, "  %d. %s %s/%s -> state/%s — %s\n", i+1, verb, p.Category, p.Name, targets[i], p.Summary)
		} else {
			fmt.Fprintf(&b, "  %d. %s %s/%s — %s\n", i+1, verb, p.Category, p.Name, p.Summary)
		}
	}
	b.WriteString("y apply all, n discard all; :proposal-accept|review|edit|merge|skip N\n")
	if skipped.total() > 0 {
		fmt.Fprintf(&b, "(%d skipped: %s)\n", skipped.total(), skipped)
	}
	return strings.TrimRight(b.String(), "\n")
}

// showProposalList (re)renders the pending proposals in the results pane, bound
// to the existing action ID and operation so y/n keep their identity checks.
func (m *Model) showProposalList() {
	if m.pendingAction == nil || m.pendingAction.Kind != pendingStateProposals {
		m.setErrorNotice("No state proposals pending")
		return
	}
	m.proposalReviewN = 0
	targets := make([]string, len(m.pendingAction.Proposals))
	if m.state != nil {
		reserved := map[string]bool{}
		for i, p := range m.pendingAction.Proposals {
			targets[i], _ = m.proposalTarget(p, reserved)
		}
	}
	m.results.ShowAction(command.Result{Type: command.ResultConfirm, Content: proposalListText(m.pendingAction.Proposals, targets, m.pendingAction.Skipped)}, m.pendingAction.ID, m.pendingAction.Operation)
	if m.focus != FocusLeftPane {
		m.focus = FocusResults
		m.editor.Blur()
	}
	m.updateLayout()
	m.updateStatusBar()
}

// refreshProposalPane re-renders the list after a per-proposal change, or, when
// none remain, clears the pending action and closes the pane.
func (m *Model) refreshProposalPane() {
	if len(m.pendingAction.Proposals) == 0 {
		m.setResultsVisible(false) // also clears the pending action
		return
	}
	m.showProposalList()
}

// skipTally counts skipped state proposals by a short human reason.
type skipTally map[string]int

const (
	skipMalformed = "malformed"
	skipExists    = "already exists"
	skipNoMatch   = "no matching entry"
	skipForeign   = "target outside its category"
)

// skipReason maps a proposalPath error that means "nothing to write for this
// proposal" to its skip tally label; "" for a real failure.
func skipReason(err error) string {
	switch {
	case errors.Is(err, errNoMatchingEntry):
		return skipNoMatch
	case errors.Is(err, errForeignTarget):
		return skipForeign
	}
	return ""
}

func (t skipTally) add(reason string) { t[reason]++ }

func (t skipTally) total() int {
	n := 0
	for _, c := range t {
		n += c
	}
	return n
}

// String renders "1 already exists, 2 no matching entry" in a stable order.
func (t skipTally) String() string {
	reasons := make([]string, 0, len(t))
	for r := range t {
		reasons = append(reasons, r)
	}
	sort.Strings(reasons)
	parts := make([]string, 0, len(reasons))
	for _, r := range reasons {
		parts = append(parts, fmt.Sprintf("%d %s", t[r], r))
	}
	return strings.Join(parts, ", ")
}

// showStateProposals presents extracted bible entries as a confirmation. Entries
// that already exist, and update/append proposals naming no existing entry, are
// dropped up front (and counted) so "Apply" never claims to do something that
// cannot happen. parseSkipped is the number of malformed proposals the parser
// already dropped. Nothing is skipped silently.
func (m *Model) showStateProposals(props []command.StateProposal, parseSkipped int, op command.Operation) (tea.Model, tea.Cmd) {
	if !m.stillCurrent(op, arriving) || m.state == nil {
		return m, nil
	}
	shown := m.presented(op)
	skipped := skipTally{}
	if parseSkipped > 0 {
		skipped[skipMalformed] = parseSkipped
	}
	// One rescan per batch; every lookup below is in-memory.
	_ = m.state.Refresh()
	var fresh []command.StateProposal
	var targets []string // state-relative file each fresh proposal will touch
	reserved := map[string]bool{}
	for _, p := range props {
		target, skip := m.proposalTarget(p, reserved)
		if skip != "" {
			skipped.add(skip)
			continue
		}
		fresh = append(fresh, p)
		targets = append(targets, target)
	}

	m.focus = FocusEditor
	if len(fresh) == 0 {
		m.editor.Focus()
		if len(props) == 0 && skipped.total() == 0 {
			m.setNotice("No new state entries found to add")
		} else {
			m.setNotice(fmt.Sprintf("No state entries to apply; %d skipped (%s)", skipped.total(), skipped))
		}
		m.updateStatusBar()
		return m, nil
	}

	m.nextActionID++
	m.pendingAction = &PendingAction{ID: m.nextActionID, Kind: pendingStateProposals, Operation: shown, Proposals: fresh, Skipped: skipped}
	m.proposalReviewN = 0
	m.results.ShowAction(command.Result{Type: command.ResultConfirm, Content: proposalListText(fresh, targets, skipped)}, m.nextActionID, shown)
	m.noteEarlierRevision(op)
	m.focus = FocusResults
	m.editor.Blur()
	m.updateLayout()
	m.updateStatusBar()
	return m, nil
}

// applyStateProposals writes the confirmed bible entries and refreshes the nav.
func (m *Model) applyStateProposals(id uint64) (tea.Model, tea.Cmd) {
	if m.pendingAction == nil || m.pendingAction.ID != id || m.pendingAction.Kind != pendingStateProposals || !m.stillCurrent(m.pendingAction.Operation, deciding) {
		return m, nil
	}
	props := m.pendingAction.Proposals
	skipped := skipTally{}
	for r, n := range m.pendingAction.Skipped {
		skipped[r] = n
	}
	earlier := skipped.total()
	m.clearPendingAction()
	m.focus = FocusEditor
	m.editor.Focus()
	m.updateLayout()

	if m.state == nil {
		return m, nil
	}
	// One rescan for the whole batch; lookups below are in-memory.
	_ = m.state.Refresh()
	var created, updated, appended int
	var errs []error
	var createdFiles []string // fixed files created because they were missing
	for _, p := range props {
		if p.Action == "update" || p.Action == "append" {
			path, err := proposalPath(m.project.Root, m.state, p)
			if err != nil {
				if reason := skipReason(err); reason != "" {
					skipped.add(reason)
				} else {
					errs = append(errs, err)
				}
				continue
			}
			loaded, madeFile, err := m.loadProposalTarget(p, path)
			if err != nil {
				errs = append(errs, err)
				continue
			}
			if _, err = m.writeProposalFile(p, path, loaded, madeFile, false); err != nil {
				errs = append(errs, err)
				continue
			}
			if madeFile {
				createdFiles = append(createdFiles, relToState(filepath.Join(m.project.Root, "state"), path))
			}
			if p.Action == "append" {
				appended++
			} else {
				updated++
			}
			continue
		}
		if isStyleCategory(p) {
			skipped.add(skipForeign)
			continue
		}
		if _, err := m.state.CreateStateFileFromScan(p.Name, proposalStateType(p.Category), stateCategoryFor(p), finalProposalContent(p, "", false)); err != nil {
			if errors.Is(err, os.ErrExist) {
				skipped.add(skipExists)
			} else {
				errs = append(errs, err)
			}
			continue
		}
		created++
	}
	_ = m.state.Refresh()
	m.statenav.SetStateFilesWithCategories(m.state.All(), m.state.Categories())
	total := len(props) + earlier
	applied := created + updated + appended
	skippedNote := ""
	if skipped.total() > 0 {
		skippedNote = fmt.Sprintf("; %d skipped (%s)", skipped.total(), skipped)
	}
	if len(createdFiles) > 0 {
		skippedNote += "; created state/" + strings.Join(createdFiles, ", state/")
	}
	switch {
	case len(errs) > 0:
		m.err = errors.Join(errs...)
		m.setErrorNotice(fmt.Sprintf("Applied %d of %d state proposals (%s); %d failed: %v%s", applied, total, actionCounts(created, updated, appended), len(errs), errs[0], skippedNote))
	case skipped.total() > 0:
		m.setNotice(fmt.Sprintf("Applied %d of %d state proposals (%s)%s", applied, total, actionCounts(created, updated, appended), skippedNote))
	case updated == 0 && appended == 0 && len(createdFiles) == 0:
		m.setNotice(fmt.Sprintf("Created %d state entr(y/ies)", created))
	default:
		m.setNotice(fmt.Sprintf("Applied %d state proposals (%s)", applied, actionCounts(created, updated, appended)) + skippedNote)
	}
	m.updateStatusBar()
	return m, nil
}

// actionCounts renders "1 created, 2 updated" listing only non-zero counts
// ("none" when all are zero).
func actionCounts(created, updated, appended int) string {
	var parts []string
	for _, c := range []struct {
		n    int
		verb string
	}{{created, "created"}, {updated, "updated"}, {appended, "appended"}} {
		if c.n > 0 {
			parts = append(parts, fmt.Sprintf("%d %s", c.n, c.verb))
		}
	}
	if len(parts) == 0 {
		return "none"
	}
	return strings.Join(parts, ", ")
}

// relToState returns path relative to stateDir with forward slashes.
func relToState(stateDir, path string) string {
	if rel, err := filepath.Rel(stateDir, path); err == nil {
		return filepath.ToSlash(rel)
	}
	return path
}

// errNoMatchingEntry reports that an update/append proposal named no existing
// entry. A name is never turned into a path, so there is nothing to write.
var errNoMatchingEntry = errors.New("no matching state entry")

// errForeignTarget reports that a proposal's explicit target names something
// other than the one file its own category lets it write.
var errForeignTarget = errors.New("target outside the proposal's own category")

// isStyleCategory reports whether p names the style directory, which holds the
// voice guide that only the voice-guide command's own proposal may write. No
// state proposal action may target it.
func isStyleCategory(p command.StateProposal) bool {
	return strings.EqualFold(strings.TrimSpace(p.Category), state.StyleDir)
}

// fixedCategory returns the single-file category (timeline, threads) a
// proposal addresses.
func fixedCategory(p command.StateProposal) (state.Category, bool) {
	c, ok := state.CategoryNamed(p.Category)
	return c, ok && !c.Dir
}

// proposalPath resolves the one file an update/append proposal may write and
// guarantees it lies strictly inside <root>/state with no symlinked component.
// Proposal fields come from model output, so nothing here is trusted. The path
// comes only from the proposal's own category: the category's fixed file
// (timeline, threads), or an EXISTING entry of that category found by display
// name (errNoMatchingEntry when none matches). A path is never built from Name
// or Target. Target is not a source of paths: a malformed one is an error, and
// a well-formed one that names anything but the file the category resolves to
// (another category, the voice guide) is errForeignTarget, so a proposal can
// never reach outside its own category.
func proposalPath(root string, mgr *state.Manager, p command.StateProposal) (string, error) {
	stateDir := filepath.Join(root, "state")
	var targetPath string
	if t := strings.TrimSpace(p.Target); t != "" {
		if err := fsutil.SafeRelPath(t); err != nil {
			return "", fmt.Errorf("unsafe proposal target %q", t)
		}
		var err error
		if targetPath, err = state.ResolvePath(root, filepath.Join(stateDir, filepath.FromSlash(t)), true); err != nil {
			return "", err
		}
	}
	own, err := ownProposalPath(root, mgr, p)
	if err != nil {
		if targetPath != "" && errors.Is(err, errNoMatchingEntry) {
			return "", fmt.Errorf("%w: %q", errForeignTarget, p.Target)
		}
		return "", err
	}
	if targetPath != "" && targetPath != own {
		return "", fmt.Errorf("%w: %q", errForeignTarget, p.Target)
	}
	return own, nil
}

// ownProposalPath is the file p's category addresses, resolved and contained.
func ownProposalPath(root string, mgr *state.Manager, p command.StateProposal) (string, error) {
	stateDir := filepath.Join(root, "state")
	if isStyleCategory(p) {
		// The voice guide is written only by the voice-guide command's own
		// proposal, never by a state proposal.
		return "", fmt.Errorf("%w: the voice guide is not a state proposal target", errForeignTarget)
	}
	var path string
	if c, ok := fixedCategory(p); ok {
		path = filepath.Join(stateDir, filepath.FromSlash(c.Path))
	} else {
		if mgr == nil {
			return "", errNoMatchingEntry
		}
		sf := mgr.FindEntry(proposalStateType(p.Category), stateCategoryFor(p), p.Name)
		if sf == nil {
			return "", fmt.Errorf("%w: %q in %s", errNoMatchingEntry, p.Name, p.Category)
		}
		path = sf.Path
	}
	resolved, err := state.ResolvePath(root, path, true)
	if err != nil {
		return "", err
	}
	if abs, aerr := filepath.Abs(stateDir); aerr == nil && relToState(abs, resolved) == state.VoiceGuidePath {
		return "", fmt.Errorf("%w: the voice guide is not a state proposal target", errForeignTarget)
	}
	return resolved, nil
}

// writeProposalFile writes the content a proposal leads to. A missing fixed
// file is created through state.Manager (making state/ if needed); anything
// else is a fingerprint-checked coordinator write. warn is set when the file
// was written and only the rescan afterwards failed.
func (m *Model) writeProposalFile(p command.StateProposal, path string, loaded loadResult, created, merge bool) (warn, err error) {
	content := finalProposalContent(p, loaded.content, merge)
	if !created {
		return nil, m.writeExternalDocument(path, content, loaded.fingerprint)
	}
	c, _ := fixedCategory(p)
	made, err := m.state.CreateFixedFile(c.Type, content)
	if err != nil && made != "" {
		return err, nil
	}
	return nil, err
}

// loadProposalTarget loads the file an update/append proposal rewrites. A
// missing fixed file (timeline, threads), as in a project that never ran
// :InitState, is not an error: it reads as the file's default heading and the
// write creates it, reported as created = true.
func (m *Model) loadProposalTarget(p command.StateProposal, path string) (loaded loadResult, created bool, err error) {
	loaded, err = m.persistence.load(path)
	if err == nil {
		return loaded, false, nil
	}
	if errors.Is(err, os.ErrNotExist) {
		if c, ok := fixedCategory(p); ok {
			return loadResult{path: path, content: c.Seed}, true, nil
		}
		return loadResult{}, false, fmt.Errorf("state entry %s no longer exists; re-run the extraction", filepath.Base(path))
	}
	return loadResult{}, false, err
}

// proposalStateType maps a proposal category to a state.StateType: the type of
// a built-in entry directory, else StateCustom.
func proposalStateType(category string) state.StateType {
	if c, ok := state.CategoryNamed(category); ok && c.Dir {
		return c.Type
	}
	return state.StateCustom
}

// stateCategoryFor returns the custom-category name for a proposal (empty for the
// built-in character/location types).
func stateCategoryFor(p command.StateProposal) string {
	if proposalStateType(p.Category) == state.StateCustom {
		return p.Category
	}
	return ""
}
