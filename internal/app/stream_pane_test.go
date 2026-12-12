package app

import (
	"fmt"
	"strings"
	"testing"

	"github.com/ShayCichocki/marginctl/internal/command"
	"github.com/ShayCichocki/marginctl/internal/llm"
	"github.com/ShayCichocki/marginctl/internal/llmcmd"
	tea "github.com/charmbracelet/bubbletea"
)

// streamingModel starts a real report stream (as handleStreamStart does) and
// returns the model, its operation, and the stream channel.
func streamingModel(t *testing.T) (Model, command.Operation) {
	t.Helper()
	isolateAppEnv(t)
	m, _, _ := openTestModel(t)
	m = update(m, tea.WindowSizeMsg{Width: 140, Height: 40})
	m.llmReq.phase, m.llmReq.id = llmWaiting, 1
	op := command.Operation{RequestID: 1, ProjectRoot: m.project.Root, SourceFile: m.project.CurrentFile, BufferRevision: m.bufferGen}
	m = update(m, llmcmd.StreamStartMsg{Operation: op, Ch: make(chan llm.StreamEvent)})
	for i := 0; i < 200; i++ {
		m = update(m, llmcmd.StreamChunkMsg{Operation: op, Text: fmt.Sprintf("line %d\n", i)})
	}
	if !m.results.Streaming() {
		t.Fatal("stream should be live")
	}
	// Focus can leave the pane (for example a layout bounce); the user then
	// runs a command that replaces it.
	m.focus = FocusEditor
	m.editor.Focus()
	return m, op
}

func TestStreamDeltaAfterPaneReplacedDoesNotPanicOrGarble(t *testing.T) {
	m, op := streamingModel(t)
	m = runColon(m, "WordCount")
	if !strings.Contains(m.results.View(), "Manuscript:") {
		t.Fatalf("word count not shown:\n%s", m.results.View())
	}
	before := m.results.View()
	m = update(m, llmcmd.StreamChunkMsg{Operation: op, Text: "late token\n"})
	after := m.results.View()
	if after != before || strings.Contains(after, "late token") {
		t.Fatalf("foreign content was modified:\n%s", after)
	}
	if m.llmReq.busy() || m.llmReq.id == 1 || m.llmReq.cancelFn != nil {
		t.Fatalf("stream not cancelled: loading=%v req=%d", m.llmReq.busy(), m.llmReq.id)
	}
	if !strings.Contains(m.notice, "results pane was replaced") {
		t.Fatalf("notice = %q", m.notice)
	}
	// Further tokens from the cancelled stream are dropped.
	m = update(m, llmcmd.StreamChunkMsg{Operation: op, Text: "more"})
	if m.results.View() != before {
		t.Fatal("cancelled stream still mutates the pane")
	}
}

func TestStreamEndAfterPaneReplacedDoesNotTouchPane(t *testing.T) {
	m, op := streamingModel(t)
	m = runColon(m, "WordCount")
	before := m.results.View()
	m = update(m, llmcmd.StreamEndMsg{Operation: op, Text: "tail", Err: llm.ErrTruncated})
	if m.results.View() != before {
		t.Fatalf("stream end overwrote foreign content:\n%s", m.results.View())
	}
	if m.llmReq.busy() || m.llmReq.id == 1 {
		t.Fatal("stream not cancelled")
	}
	if !strings.Contains(m.notice, "results pane was replaced") {
		t.Fatalf("notice = %q", m.notice)
	}
}

func TestShowActionResetsStreamBookkeeping(t *testing.T) {
	m, _ := streamingModel(t)
	m.results.Show(command.Result{Type: command.ResultText, Content: "short"})
	// Even a direct append (a bug elsewhere) must not panic on stale bookkeeping.
	m.results.AppendStreamText("x\ny")
}

func TestContinuityPrefixThenDeltaKeepsPrefix(t *testing.T) {
	isolateAppEnv(t)
	m, _, _ := openTestModel(t)
	m = update(m, tea.WindowSizeMsg{Width: 140, Height: 40})
	m.llmReq.phase, m.llmReq.id = llmWaiting, 1
	op := command.Operation{RequestID: 1, ProjectRoot: m.project.Root, SourceFile: m.project.CurrentFile, BufferRevision: m.bufferGen}
	prefix := "Budget note: " + strings.Repeat("this prefix is long enough to wrap in a narrow pane ", 4) + "\nsecond prefix line\n\n"
	m = update(m, llmcmd.StreamStartMsg{Operation: op, Prefix: prefix, Ch: make(chan llm.StreamEvent)})
	m = update(m, llmcmd.StreamChunkMsg{Operation: op, Text: "first delta"})
	v := m.results.View()
	for _, want := range []string{"Budget note:", "second prefix line", "first delta"} {
		if !strings.Contains(v, want) {
			t.Fatalf("missing %q:\n%s", want, v)
		}
	}
	if strings.Count(v, "second prefix line") != 1 {
		t.Fatalf("duplicated prefix:\n%s", v)
	}
}

func TestQOnStreamingPaneCancelsLikeEsc(t *testing.T) {
	m, _ := streamingModel(t)
	m.focus = FocusResults
	m.editor.Blur()
	m = key(m, "q")
	if m.llmReq.busy() || m.llmReq.cancelFn != nil {
		t.Fatal("q did not cancel the stream")
	}
	if m.notice != "LLM request cancelled" {
		t.Fatalf("notice = %q", m.notice)
	}
	if !m.results.Visible() || !strings.Contains(m.results.View(), "cancelled") {
		t.Fatalf("expected cancelled pane:\n%s", m.results.View())
	}
}
