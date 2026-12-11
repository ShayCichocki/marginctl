package app

import (
	"testing"

	"github.com/ShayCichocki/marginctl/internal/command"
	"github.com/ShayCichocki/marginctl/internal/fsutil"
	"github.com/ShayCichocki/marginctl/internal/llm"
)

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
