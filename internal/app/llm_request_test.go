package app

import (
	"strings"
	"testing"

	"github.com/ShayCichocki/marginctl/internal/command"
	"github.com/ShayCichocki/marginctl/internal/fsutil"
	"github.com/ShayCichocki/marginctl/internal/llm"
	"github.com/ShayCichocki/marginctl/internal/llmcmd"
)

// A stream start for a request that already finished (after its stream ended,
// or after a one-shot response) is dropped: the request stays idle, no spinner
// runs, and a new request may start.
func TestLateStreamStartDoesNotReopenAFinishedRequest(t *testing.T) {
	for name, finish := range map[string]func(Model, command.Operation) Model{
		"after a stream": func(m Model, op command.Operation) Model {
			m = update(m, llmcmd.StreamStartMsg{Operation: op, Ch: make(chan llm.StreamEvent)})
			m = update(m, llmcmd.StreamChunkMsg{Operation: op, Text: "report"})
			return update(m, llmcmd.StreamEndMsg{Operation: op})
		},
		"after a response": func(m Model, op command.Operation) Model {
			return update(m, llmcmd.ResponseMsg{Operation: op, Result: command.Result{Type: command.ResultText, Content: "report"}})
		},
	} {
		m := sizedModel(t)
		_ = m.startLLM(llmDef(t, "llm.summarize"), noopLLM)
		op := m.llmReq.operation
		m = finish(m, op)
		m = update(m, llmcmd.StreamStartMsg{Operation: op, Ch: make(chan llm.StreamEvent)})
		if m.llmReq.busy() || m.llmReq.streamCh != nil {
			t.Fatalf("%s: a late stream start reopened the request: phase=%v", name, m.llmReq.phase)
		}
		m = update(m, keyRunes("l")) // clear the usage notice
		if v := m.View(); strings.Contains(v, "esc to cancel") {
			t.Fatalf("%s: the spinner runs for a finished request:\n%s", name, v)
		}
	}
}

// Starting a request releases the context of any request still recorded.
func TestStartReleasesThePreviousContext(t *testing.T) {
	var r llmRequest
	first, _ := r.start("one", identifyAs(command.Operation{}))
	second, _ := r.start("two", identifyAs(command.Operation{}))
	if first.Err() == nil || second.Err() != nil || r.id != 2 {
		t.Fatalf("first ctx err=%v second ctx err=%v id=%d", first.Err(), second.Err(), r.id)
	}
}

func identifyAs(op command.Operation) func(int) (command.Operation, fsutil.Fingerprint) {
	return func(id int) (command.Operation, fsutil.Fingerprint) {
		op.RequestID = id
		return op, fsutil.Fingerprint{}
	}
}

// A request moves idle → waiting → (streaming) → idle, and every way back to
// idle releases its context and drops its stream channel.
func TestLLMRequestLifecycle(t *testing.T) {
	for _, end := range []string{"finish", "cancel"} {
		var r llmRequest
		ctx, op := r.start("Checking", identifyAs(command.Operation{SourceFile: "a.md"}))
		if r.phase != llmWaiting || !r.busy() || op.RequestID != 1 || r.operation != op || r.status != "Checking" {
			t.Fatalf("start: %+v", r)
		}
		r.streamOpened(make(chan llm.StreamEvent), "prefix")
		if r.phase != llmStreaming || r.streamCh == nil || r.streamBuf != "prefix" {
			t.Fatalf("streamOpened: %+v", r)
		}
		if end == "finish" {
			r.finish()
		} else {
			r.cancel()
		}
		if r.busy() || r.streamCh != nil || r.cancelFn != nil || r.status != "" || ctx.Err() == nil {
			t.Fatalf("%s left phase=%v ch=%v cancel=%v status=%q ctxErr=%v", end, r.phase, r.streamCh, r.cancelFn != nil, r.status, ctx.Err())
		}
		wantID := 1
		if end == "cancel" {
			wantID = 2
		}
		if r.id != wantID {
			t.Fatalf("%s: id = %d, want %d", end, r.id, wantID)
		}
	}
	var idle llmRequest
	idle.cancel()
	if idle.busy() || idle.id != 1 {
		t.Fatalf("cancel while idle: %+v", idle)
	}
	if next := idle.retired(); next.id != 2 || next.busy() {
		t.Fatalf("retired: %+v", next)
	}
}
