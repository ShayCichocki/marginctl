package app

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/ShayCichocki/marginctl/internal/command"
	"github.com/ShayCichocki/marginctl/internal/llmcmd"
	"github.com/ShayCichocki/marginctl/internal/projectnav"
	"github.com/ShayCichocki/marginctl/internal/results"
)

// focusShown reads which pane the rendered view marks as focused: the editor
// title marker, each navigator's title marker, and the status bar's pane label.
type focusShown struct {
	editor, outline, chapters, state bool
	label                            string
}

func shownFocus(t *testing.T, m Model) focusShown {
	t.Helper()
	v := m.View()
	s := focusShown{
		editor:   strings.Contains(v, "> EDITOR"),
		outline:  strings.Contains(v, "> OUTLINE"),
		chapters: strings.Contains(v, "> CHAPTERS"),
		state:    strings.Contains(v, "> STATE"),
	}
	// The bottom row may hold a notice; the status bar is what it otherwise draws.
	bar := m.statusbar.View()
	for _, l := range []string{"RESULT", "NAV", "EDIT"} {
		if strings.Contains(bar, l+" ") {
			s.label = l
			break
		}
	}
	return s
}

func wantEditorFocus(t *testing.T, m Model, ctx string) {
	t.Helper()
	got := shownFocus(t, m)
	if m.focus != FocusEditor || !got.editor || got.outline || got.chapters || got.state || got.label != "EDIT" {
		t.Fatalf("%s: focus=%v shown=%+v, want the editor alone\n%s", ctx, m.focus, got, m.View())
	}
}

func wantResultsFocus(t *testing.T, m Model, ctx string) {
	t.Helper()
	got := shownFocus(t, m)
	if m.focus != FocusResults || got.editor || got.label != "RESULT" {
		t.Fatalf("%s: focus=%v shown=%+v, want the results pane\n%s", ctx, m.focus, got, m.View())
	}
}

// Every command that shows output in the results pane moves focus there.
func TestResultCommandsFocusTheResultsPane(t *testing.T) {
	for _, verb := range []string{"help", "WordCount", "auth", "notifications"} {
		m := sizedModel(t)
		m.err = errExternalChange
		m = update(m, keyRunes("l")) // promotes the error to a notification
		m = runColon(m, verb)
		if !m.results.Visible() {
			t.Fatalf(":%s: results pane not shown (notice %q)", verb, m.notice)
		}
		wantResultsFocus(t, m, ":"+verb)
	}
}

// Esc from a navigator, a heading jump, and closing the results pane all return
// focus to the editor.
func TestReturnsToTheEditor(t *testing.T) {
	m := sizedModel(t)
	m = runColon(m, "ShowOutline")
	if got := shownFocus(t, m); m.focus != FocusLeftPane || !got.outline || got.editor || got.label != "NAV" {
		t.Fatalf("ShowOutline: focus=%v shown=%+v", m.focus, got)
	}
	m = update(m, tea.KeyMsg{Type: tea.KeyEscape})
	wantEditorFocus(t, m, "esc from outline")

	m = runColon(m, "ShowOutline")
	m, cmd := updateCmd(m, tea.KeyMsg{Type: tea.KeyEnter})
	if cmd == nil {
		t.Fatal("Enter on a heading emitted nothing")
	}
	m = update(m, cmd())
	wantEditorFocus(t, m, "heading jump")

	m = runColon(m, "help")
	m = update(m, tea.KeyMsg{Type: tea.KeyEscape})
	wantEditorFocus(t, m, "esc from results")
}

// Opening a chapter from the chapter navigator shows the outline and focuses
// the editor.
func TestOpeningAChapterFocusesTheEditor(t *testing.T) {
	m := sizedModel(t)
	m = runColon(m, "ShowChapters")
	m = update(m, keyRunes("j"))
	m, cmd := updateCmd(m, tea.KeyMsg{Type: tea.KeyEnter})
	if cmd == nil {
		t.Fatal("Enter on a chapter emitted nothing")
	}
	msg := cmd()
	if _, ok := msg.(projectnav.ChapterSelectedMsg); !ok {
		t.Fatalf("Enter emitted %T", msg)
	}
	m, cmd = updateCmd(m, msg)
	m = update(m, cmd())
	if m.leftPaneMode != PaneModeOutline {
		t.Fatalf("mode = %v, want outline", m.leftPaneMode)
	}
	wantEditorFocus(t, m, "chapter opened")
}

// Accepting or rejecting a diff returns focus to the editor.
func TestDiffDecisionReturnsToTheEditor(t *testing.T) {
	for _, accept := range []bool{true, false} {
		m, _, _ := pendingModel(t)
		m = update(m, tea.WindowSizeMsg{Width: 160, Height: 30})
		op := pendingOp(&m, command.BindRevision)
		m = update(m, llmcmd.ResponseMsg{Operation: op, Result: command.Result{Type: command.ResultDiff,
			OriginalText: "Hello", ProposedText: "Hi", StartLine: 2, EndLine: 2, EndCol: 5}})
		wantResultsFocus(t, m, "diff shown")
		id := m.pendingAction.ID
		if accept {
			m = update(m, results.DiffAcceptedMsg{ActionID: id, Operation: op, ProposedText: "Hi", StartLine: 2, EndLine: 2, EndCol: 5})
		} else {
			m = update(m, results.DiffRejectedMsg{ActionID: id})
		}
		m.results.Hide()
		m.updateLayout()
		wantEditorFocus(t, m, "diff decided")
	}
}

// A pane the terminal is too narrow to draw never takes focus; the two pane
// openers that already explained this keep their notices.
func TestNarrowPaneOpenersExplainTheBounce(t *testing.T) {
	m, _, _ := openTestModel(t)
	m = update(m, tea.WindowSizeMsg{Width: 50, Height: 24})
	m.showResult(command.Result{Type: command.ResultText, Content: "x"})
	if m.focus != FocusEditor || !strings.Contains(m.View(), "Result ready") {
		t.Fatalf("narrow result: focus=%v\n%s", m.focus, m.View())
	}

	m, _, _ = openTestModel(t)
	m = update(m, tea.WindowSizeMsg{Width: 50, Height: 24})
	m.showPane(command.PaneOutline)
	if m.focus != FocusEditor || !m.pendingPaneFocus || !strings.Contains(m.View(), "Navigator needs a wider terminal") {
		t.Fatalf("narrow navigator: focus=%v pending=%v\n%s", m.focus, m.pendingPaneFocus, m.View())
	}
	m = update(m, tea.WindowSizeMsg{Width: 100, Height: 24})
	if got := shownFocus(t, m); m.focus != FocusLeftPane || !got.outline || got.editor {
		t.Fatalf("widened: focus=%v shown=%+v", m.focus, got)
	}
}

// An LLM result that arrives while a navigator has focus takes focus without
// leaving the navigator drawn as focused too.
func TestArrivingResultBlursTheNavigator(t *testing.T) {
	m, _, _ := pendingModel(t)
	m = update(m, tea.WindowSizeMsg{Width: 160, Height: 30})
	m = runColon(m, "ShowOutline")
	m = update(m, llmcmd.ResponseMsg{Operation: pendingOp(&m, command.BindSource),
		Result: command.Result{Type: command.ResultText, Content: "report"}})
	if got := shownFocus(t, m); m.focus != FocusResults || got.outline || got.editor || got.label != "RESULT" {
		t.Fatalf("focus=%v shown=%+v, want the results pane alone", m.focus, got)
	}
	m = update(m, tea.KeyMsg{Type: tea.KeyEscape})
	wantEditorFocus(t, m, "esc from the report")
}

// The status bar names the focused pane as soon as focus moves.
func TestStatusBarNamesThePaneFocusMovedTo(t *testing.T) {
	m := sizedModel(t)
	m = runColon(m, "ShowOutline")
	m = update(m, tea.KeyMsg{Type: tea.KeyEscape})
	if got := shownFocus(t, m); got.label != "EDIT" {
		t.Fatalf("after esc from the outline the status bar says %q", got.label)
	}
	m.err = errExternalChange
	m = update(m, keyRunes("l"))
	m = runColon(m, "notifications")
	if got := shownFocus(t, m); got.label != "RESULT" {
		t.Fatalf(":notifications: the status bar says %q", got.label)
	}
}

// Every results-pane opener follows showResultAction's rules: a narrow terminal
// gets the widen hint, and a navigator still waiting for focus gives way, so
// closing the result does not jump into the navigator.
func TestEveryResultOpenerFollowsTheSameRules(t *testing.T) {
	m := sizedModel(t)
	m = update(m, tea.WindowSizeMsg{Width: 50, Height: 24})
	m = runColon(m, "ShowOutline") // bounced: too narrow for a navigator
	if !m.pendingPaneFocus {
		t.Fatal("precondition: the navigator should be waiting for focus")
	}
	m = runColon(m, "help")
	if !strings.Contains(m.View(), "Result ready — widen the terminal") {
		t.Fatalf("narrow :help gave no hint:\n%s", m.View())
	}
	if m.pendingPaneFocus {
		t.Fatal(":help left the navigator waiting for focus")
	}
	m = update(m, tea.WindowSizeMsg{Width: 160, Height: 30})
	wantResultsFocus(t, m, "widened")
	m = update(m, tea.KeyMsg{Type: tea.KeyEscape})
	wantEditorFocus(t, m, "help closed")
}
