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

// typeNewHeading appends a line "## <title>" to the end of the buffer through real
// keystrokes (G, o, text, Esc) and returns the model.
func typeNewHeading(m Model, title string) Model {
	m = update(m, keyRunes("G"))
	m = update(m, keyRunes("o"))
	m = typeKeys(m, "## "+title)
	return update(m, tea.KeyMsg{Type: tea.KeyEscape})
}

// settleOutline delivers the debounce message for the current generation and the
// parse it produces, as the 75ms tick would.
func settleOutline(t *testing.T, m Model) Model {
	t.Helper()
	m, cmd := updateCmd(m, outlineDebounceMsg{generation: m.outlineGen})
	if cmd == nil {
		t.Fatal("current-generation debounce started no parse")
	}
	return update(m, cmd())
}

func TestEditRefreshesOutlineAndEnterJumpsToHeading(t *testing.T) {
	m := sizedModel(t)
	m.showPane(command.PaneOutline)
	if strings.Contains(m.View(), "Midpoint") {
		t.Fatal("heading present before it was typed")
	}
	m.focus = FocusEditor
	m.editor.Focus()
	m = typeNewHeading(m, "Midpoint")
	m = typeNewHeading(m, "Endpoint")
	m = update(m, keyRunes("g"))
	m = update(m, keyRunes("g")) // cursor to the top, away from every typed heading
	if row, _ := m.editor.CursorPosition(); row != 0 {
		t.Fatalf("cursor row = %d before the jump, want 0", row)
	}
	m = settleOutline(t, m)

	m.showPane(command.PaneOutline)
	if m.focus != FocusLeftPane {
		t.Fatalf("focus = %v, want left pane", m.focus)
	}
	rows := m.outline.View()
	if !strings.Contains(rows, "Midpoint") || !strings.Contains(rows, "Chapter 1") {
		t.Fatalf("outline did not refresh after the debounce:\n%s", rows)
	}
	m = update(m, keyRunes("j")) // Chapter 1 -> Midpoint, which is neither under the cursor nor last
	m, cmd := updateCmd(m, tea.KeyMsg{Type: tea.KeyEnter})
	if cmd == nil {
		t.Fatal("Enter on a heading emitted nothing")
	}
	m = update(m, cmd())
	row, _ := m.editor.CursorPosition()
	if want := strings.Count(strings.SplitAfter(m.editor.Content(), "## Midpoint")[0], "\n"); row != want {
		t.Fatalf("cursor row = %d, want heading line %d", row, want)
	}
	if m.focus != FocusEditor {
		t.Fatalf("focus = %v, want editor", m.focus)
	}
}

func TestStaleOutlineParseIsIgnored(t *testing.T) {
	m := sizedModel(t)
	m = typeNewHeading(m, "First")
	staleGen := m.outlineGen
	_, cmd := updateCmd(m, outlineDebounceMsg{generation: staleGen})
	stale := cmd().(outlineParsedMsg)

	m = typeNewHeading(m, "Second") // bumps the generation; the old parse is now stale
	if m.outlineGen == staleGen {
		t.Fatal("edit did not advance the outline generation")
	}
	if _, c := updateCmd(m, outlineDebounceMsg{generation: staleGen}); c != nil {
		t.Fatal("stale debounce must not start a parse")
	}
	m = update(m, stale)
	if v := m.outline.View(); strings.Contains(v, "First") || strings.Contains(v, "Second") {
		t.Fatalf("stale parse reached the outline:\n%s", v)
	}
	m = settleOutline(t, m)
	if v := m.outline.View(); !strings.Contains(v, "First") || !strings.Contains(v, "Second") {
		t.Fatalf("current parse missing:\n%s", v)
	}
}

func stateProjectModel(t *testing.T) (Model, string) {
	t.Helper()
	root, ch1, _ := newTestProject(t)
	dir := filepath.Join(root, "state", "characters")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	jack := filepath.Join(dir, "jack.md")
	if err := os.WriteFile(jack, []byte("# Jack\n\nA courier."), 0o644); err != nil {
		t.Fatal(err)
	}
	m := New()
	if err := m.OpenPath(root); err != nil {
		t.Fatal(err)
	}
	if m.project.CurrentFile != ch1 {
		t.Fatalf("current file = %q", m.project.CurrentFile)
	}
	return update(m, tea.WindowSizeMsg{Width: 120, Height: 30}), jack
}

// enterOnJack opens the state pane, moves to the Jack entry, and presses Enter.
func enterOnJack(t *testing.T, m Model) (Model, tea.Cmd) {
	t.Helper()
	m.showPane(command.PaneState)
	m = update(m, keyRunes("j")) // the list opens on the Characters header; Jack is next
	m, cmd := updateCmd(m, tea.KeyMsg{Type: tea.KeyEnter})
	return m, cmd
}

func TestEnterOnStateEntryOpensIt(t *testing.T) {
	m, jack := stateProjectModel(t)
	m, cmd := enterOnJack(t, m)
	if cmd == nil {
		t.Fatalf("Enter opened nothing:\n%s", m.statenav.View())
	}
	m, cmd = updateCmd(m, cmd()) // StateSelectedMsg: starts the load
	if cmd == nil {
		t.Fatal("selecting a state entry started no load")
	}
	m = update(m, cmd()) // the load result
	if m.project.CurrentFile != jack || !strings.Contains(m.View(), "A courier.") {
		t.Fatalf("entry not opened (file %q):\n%s", m.project.CurrentFile, m.View())
	}
}

func TestEnterOnStateEntryKeepsDirtyBuffer(t *testing.T) {
	m, _ := stateProjectModel(t)
	m = dirtyEditor(t, m)
	m = update(m, tea.KeyMsg{Type: tea.KeyEscape})
	content := m.editor.Content()
	file := m.project.CurrentFile
	m, cmd := enterOnJack(t, m)
	if cmd != nil {
		m = update(m, cmd())
	}
	if m.editor.Content() != content || m.project.CurrentFile != file || !m.editor.Dirty {
		t.Fatal("a dirty buffer was replaced by a state entry")
	}
	if !strings.Contains(m.View(), "Unsaved changes") {
		t.Fatalf("no feedback for the blocked open:\n%s", m.View())
	}
}

func TestClosingResultsReturnsFocusAndLayout(t *testing.T) {
	for _, key := range []tea.KeyMsg{{Type: tea.KeyEscape}, keyRunes("q")} {
		m := sizedModel(t)
		m = runColon(m, "WordCount")
		if !m.results.Visible() || m.focus != FocusResults {
			t.Fatalf("results not shown: visible=%v focus=%v", m.results.Visible(), m.focus)
		}
		panesOpen := strings.Count(m.View(), "╭")
		m, cmd := updateCmd(m, key)
		if cmd != nil { // q: the pane reports its own closing
			m = update(m, cmd())
		}
		if m.results.Visible() {
			t.Fatalf("%v: results still visible", key)
		}
		if m.focus != FocusEditor {
			t.Fatalf("%v: focus = %v, want editor", key, m.focus)
		}
		if strings.Contains(m.View(), "Manuscript:") {
			t.Fatalf("%v: closed results still drawn:\n%s", key, m.View())
		}
		if got := strings.Count(m.View(), "╭"); got != panesOpen-1 {
			t.Fatalf("%v: pane boxes = %d after closing, want %d: the layout kept the results column", key, got, panesOpen-1)
		}
	}
}

func TestResultsClosedMsgReclaimsTheResultsColumn(t *testing.T) {
	m := sizedModel(t)
	m = runColon(m, "WordCount")
	panesOpen := strings.Count(m.View(), "╭")
	m.results.Hide() // the pane closed itself; the app learns from the message
	m = update(m, results.ResultsClosedMsg{})
	if got := strings.Count(m.View(), "╭"); got != panesOpen-1 {
		t.Fatalf("pane boxes = %d, want %d", got, panesOpen-1)
	}
}

// "q" hides the pane and then emits ResultsClosedMsg. A proposal result that is
// shown in between must not be dismissed by that late message.
func TestLateResultsClosedDoesNotDismissANewerResult(t *testing.T) {
	m, _, _ := pendingModel(t)
	m = update(m, tea.WindowSizeMsg{Width: 200, Height: 40})
	m = runColon(m, "WordCount")
	m, closed := updateCmd(m, keyRunes("q"))
	if closed == nil || m.results.Visible() {
		t.Fatalf("q should hide the pane and emit its close message (visible=%v)", m.results.Visible())
	}
	showTestProposals(t, &m, command.StateProposal{Category: "characters", Name: "Zed", Action: "create", Summary: "new", Proposed: "# Zed\n"})
	id := m.pendingAction.ID

	m = update(m, closed()) // the late message
	if !m.results.Visible() || m.pendingAction == nil || m.pendingAction.ID != id || m.focus != FocusResults {
		t.Fatalf("late close dismissed the proposal: visible=%v pending=%v focus=%v", m.results.Visible(), m.pendingAction, m.focus)
	}
	if v := m.View(); !strings.Contains(v, "state proposal") || !strings.Contains(v, "Zed") {
		t.Fatalf("proposal not shown:\n%s", v)
	}
	m, cmd := updateCmd(m, keyRunes("y"))
	if cmd == nil {
		t.Fatal("the proposal can no longer be accepted")
	}
	m = update(m, cmd())
	if m.pendingAction != nil {
		t.Fatal("accept did not apply the proposal")
	}
}
