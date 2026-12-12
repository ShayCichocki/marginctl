package app

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/ShayCichocki/marginctl/internal/command"
	"github.com/ShayCichocki/marginctl/internal/llm"
	"github.com/ShayCichocki/marginctl/internal/llmcmd"
)

// An LLM result that arrives while the terminal is too small is kept: the
// request finishes (no spinner, new requests allowed), and once the terminal
// fits again the result is drawn and focused.
func TestLLMResultArrivingWhileTooSmallIsKept(t *testing.T) {
	for name, deliver := range map[string]func(Model, command.Operation) Model{
		"response": func(m Model, op command.Operation) Model {
			return update(m, llmcmd.ResponseMsg{Operation: op, Result: command.Result{Type: command.ResultText, Content: "KEPT REPORT"}})
		},
		"stream": func(m Model, op command.Operation) Model {
			m = update(m, llmcmd.StreamStartMsg{Operation: op, Ch: make(chan llm.StreamEvent)})
			m = update(m, llmcmd.StreamChunkMsg{Operation: op, Text: "KEPT REPORT"})
			return update(m, llmcmd.StreamEndMsg{Operation: op})
		},
	} {
		m := sizedModel(t)
		_ = m.startLLM(llmDef(t, "llm.summarize"), noopLLM)
		op := m.llmReq.operation
		m = update(m, tea.WindowSizeMsg{Width: 30, Height: 8})
		m = deliver(m, op)
		if m.llmReq.busy() {
			t.Fatalf("%s: the request is still busy after its result arrived", name)
		}
		m = update(m, tea.WindowSizeMsg{Width: 120, Height: 30})
		v := m.View()
		if !strings.Contains(v, "KEPT REPORT") || strings.Contains(v, "esc to cancel") {
			t.Fatalf("%s: result lost or spinner still running:\n%s", name, v)
		}
		wantResultsFocus(t, m, name)
	}
}

// q on a finished streamed report closes the pane and returns to the editor,
// as it does for a one-shot result (the stream paths now focus the pane).
func TestQClosesAFinishedStreamedReport(t *testing.T) {
	m := sizedModel(t)
	_ = m.startLLM(llmDef(t, "llm.summarize"), noopLLM)
	op := m.llmReq.operation
	m = update(m, llmcmd.StreamStartMsg{Operation: op, Ch: make(chan llm.StreamEvent)})
	m = update(m, llmcmd.StreamChunkMsg{Operation: op, Text: "FINISHED REPORT"})
	m = update(m, llmcmd.StreamEndMsg{Operation: op})
	wantResultsFocus(t, m, "report finished")
	m, cmd := updateCmd(m, keyRunes("q"))
	m = runAll(m, cmd)
	if strings.Contains(m.View(), "FINISHED REPORT") || m.results.Visible() {
		t.Fatalf("q left the report open:\n%s", m.View())
	}
	wantEditorFocus(t, m, "q on the report")
}

// The autosave timer keeps running across a too-small period.
func TestAutosaveTimerSurvivesATooSmallTerminal(t *testing.T) {
	m := sizedModel(t)
	m = update(m, tea.WindowSizeMsg{Width: 30, Height: 8})
	if _, cmd := updateCmd(m, autosaveTickMsg{}); cmd == nil {
		t.Fatal("the autosave tick was not re-armed while the terminal is too small")
	}
}

// Esc-cancelling a one-shot request shows "Cancelled by user" at once.
func TestCancellingAOneShotRequestShowsAtOnce(t *testing.T) {
	m := sizedModel(t)
	_ = m.startLLM(llmDef(t, "llm.tighten"), noopLLM)
	if strings.Contains(m.View(), "Cancelled by user") {
		t.Fatal("precondition: nothing cancelled yet")
	}
	m = update(m, tea.KeyMsg{Type: tea.KeyEscape})
	if v := m.View(); !strings.Contains(v, "Cancelled by user") {
		t.Fatalf("the cancellation is not drawn:\n%s", v)
	}
}
