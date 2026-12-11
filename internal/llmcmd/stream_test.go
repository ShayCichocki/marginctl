package llmcmd

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/ShayCichocki/marginctl/internal/command"
	"github.com/ShayCichocki/marginctl/internal/config"
	"github.com/ShayCichocki/marginctl/internal/llm"
)

func feed(events ...llm.StreamEvent) StreamChan {
	ch := make(chan llm.StreamEvent, len(events))
	for _, e := range events {
		ch <- e
	}
	return ch
}

func TestWaitForStreamBatchesDeltasWithinAFrame(t *testing.T) {
	op := command.Operation{RequestID: 7}
	ch := make(chan llm.StreamEvent, 4)
	ch <- llm.StreamEvent{Delta: "a"}
	ch <- llm.StreamEvent{Delta: "b"}
	got := WaitForStream(ch, op)()
	chunk, ok := got.(StreamChunkMsg)
	if !ok || chunk.Text != "ab" || chunk.Operation != op {
		t.Fatalf("got %#v, want one chunk %q for the operation", got, "ab")
	}
}

func TestWaitForStreamEndsCarryTextUsageAndLabel(t *testing.T) {
	usage := llm.Usage{InputTokens: 3, OutputTokens: 4}
	end := WaitForStream(feed(llm.StreamEvent{Delta: "x"}, llm.StreamEvent{Done: true, Usage: usage}), command.Operation{})().(StreamEndMsg)
	if end.Text != "x" || end.Err != nil || end.Usage != usage || end.Label() != "" {
		t.Fatalf("clean end = %#v", end)
	}
	end = WaitForStream(feed(llm.StreamEvent{Err: llm.ErrTruncated}), command.Operation{})().(StreamEndMsg)
	if !errors.Is(end.Err, llm.ErrTruncated) || end.Label() != "Truncated" {
		t.Fatalf("failed end = %#v (label %q)", end, end.Label())
	}
	closed := make(chan llm.StreamEvent)
	close(closed)
	end = WaitForStream(closed, command.Operation{})().(StreamEndMsg)
	if end.Label() != "Incomplete response" {
		t.Fatalf("closed channel label = %q", end.Label())
	}
}

func TestFormatUsage(t *testing.T) {
	if got := FormatUsage(llm.Usage{}, "claude-sonnet-5"); got != "" {
		t.Fatalf("zero usage = %q, want empty", got)
	}
	got := FormatUsage(llm.Usage{InputTokens: 1500, OutputTokens: 340}, "claude-sonnet-5")
	if !strings.Contains(got, "1.5k in") || !strings.Contains(got, "340 out") || !strings.Contains(got, "$") {
		t.Fatalf("usage line = %q", got)
	}
	if unknown := FormatUsage(llm.Usage{InputTokens: 100, OutputTokens: 50}, "some-unknown-model"); strings.Contains(unknown, "$") {
		t.Fatalf("unknown model should not show cost: %q", unknown)
	}
}

func goroutinesSettle(t *testing.T, base int) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for {
		runtime.GC()
		if runtime.NumGoroutine() <= base {
			return
		}
		if time.Now().After(deadline) {
			buf := make([]byte, 1<<16)
			t.Fatalf("goroutines %d > baseline %d\n%s", runtime.NumGoroutine(), base, buf[:runtime.Stack(buf, true)])
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// Driven the way the app drives it (one WaitForStream per chunk, then the request
// is cancelled and the consumer stops), a cancelled or superseded stream leaves
// no producer goroutine behind, even with more frames than the channel holds.
func TestCancelledStreamLeaksNoGoroutines(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		for i := 0; i < 200; i++ {
			if _, err := fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"content\":\"x\"}}]}\n\n"); err != nil {
				return
			}
			if f, ok := w.(http.Flusher); ok {
				f.Flush()
			}
		}
		<-r.Context().Done()
	}))
	client := llm.NewClient(config.LLMConfig{Provider: config.ProviderOpenAI, APIKey: "k", Endpoint: srv.URL})
	base := runtime.NumGoroutine()

	for i := 0; i < 5; i++ {
		ctx, cancel := context.WithCancel(context.Background())
		cmd := WaitForStream(client.CompleteStream(ctx, "s", "u"), command.Operation{RequestID: i})
		if _, ok := cmd().(StreamChunkMsg); !ok {
			t.Fatal("expected a first chunk")
		}
		cancel() // cancelled or superseded: the app never re-subscribes
	}
	srv.Close()
	if tr, ok := http.DefaultTransport.(*http.Transport); ok {
		tr.CloseIdleConnections()
	}
	goroutinesSettle(t, base)
}
