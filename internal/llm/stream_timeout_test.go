package llm

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/ShayCichocki/marginctl/internal/auth"
	"github.com/ShayCichocki/marginctl/internal/config"
)

const anthropicEndFrames = "data: {\"type\":\"message_delta\",\"delta\":{\"stop_reason\":\"end_turn\"},\"usage\":{\"output_tokens\":1}}\n\n" +
	"data: {\"type\":\"message_stop\"}\n\n"

func anthropicDeltaFrame(text string) string {
	return fmt.Sprintf("data: {\"type\":\"content_block_delta\",\"index\":0,\"delta\":{\"type\":\"text_delta\",\"text\":%q}}\n\n", text)
}

// streamingServer runs handler with a flush helper; the handler should return when
// the request context ends.
func streamingServer(handler func(w http.ResponseWriter, r *http.Request, write func(string))) *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		w.Header().Set("Content-Type", "text/event-stream")
		flusher, _ := w.(http.Flusher)
		handler(w, r, func(s string) {
			_, _ = w.Write([]byte(s))
			if flusher != nil {
				flusher.Flush()
			}
		})
	}))
}

func newAnthropicTimeoutClient(url string, timeout time.Duration) *Client {
	client := NewClient(config.LLMConfig{Provider: config.ProviderAnthropic, APIKey: "k", Endpoint: url})
	client.timeout = timeout
	return client
}

// collectStream reads a stream to the end and fails the test unless it saw exactly
// one terminal event.
func collectStream(t *testing.T, ch <-chan StreamEvent) (string, StreamEvent) {
	t.Helper()
	var text strings.Builder
	var terminals []StreamEvent
	deadline := time.After(10 * time.Second)
	for {
		select {
		case ev, ok := <-ch:
			if !ok {
				if len(terminals) != 1 {
					t.Fatalf("saw %d terminal events (text %q), want exactly 1", len(terminals), text.String())
				}
				return text.String(), terminals[0]
			}
			if ev.Done || ev.Err != nil {
				terminals = append(terminals, ev)
				continue
			}
			text.WriteString(ev.Delta)
		case <-deadline:
			t.Fatalf("stream did not finish; terminals so far %d, text %q", len(terminals), text.String())
		}
	}
}

func TestCompleteStreamHealthyStreamOutlivesTimeout(t *testing.T) {
	server := streamingServer(func(w http.ResponseWriter, r *http.Request, write func(string)) {
		for i := 0; i < 10; i++ {
			write(anthropicDeltaFrame("x"))
			time.Sleep(40 * time.Millisecond)
		}
		write(anthropicEndFrames)
	})
	defer server.Close()
	client := newAnthropicTimeoutClient(server.URL, 100*time.Millisecond)

	text, term := collectStream(t, client.CompleteStream(context.Background(), "sys", "user"))

	if term.Err != nil || !term.Done {
		t.Fatalf("terminal = %+v, want Done: a stream that keeps producing is not cut by the idle timeout", term)
	}
	if text != strings.Repeat("x", 10) {
		t.Fatalf("text = %q, want ten deltas", text)
	}
}

func TestCompleteStreamIdleTimeoutBetweenEvents(t *testing.T) {
	server := streamingServer(func(w http.ResponseWriter, r *http.Request, write func(string)) {
		write(anthropicDeltaFrame("start"))
		<-r.Context().Done()
	})
	defer server.Close()
	client := newAnthropicTimeoutClient(server.URL, 50*time.Millisecond)

	text, term := collectStream(t, client.CompleteStream(context.Background(), "sys", "user"))

	if text != "start" {
		t.Fatalf("text = %q, want the delta sent before the stall", text)
	}
	assertIdleTimeout(t, term.Err, "50ms")
}

func TestCompleteStreamIdleTimeoutBeforeResponseStarts(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Read the request body first: the server only notices a client that went away
		// once it has consumed it.
		_, _ = io.Copy(io.Discard, r.Body)
		<-r.Context().Done()
	}))
	defer server.Close()
	client := newAnthropicTimeoutClient(server.URL, 50*time.Millisecond)

	_, term := collectStream(t, client.CompleteStream(context.Background(), "sys", "user"))

	assertIdleTimeout(t, term.Err, "50ms")
}

func assertIdleTimeout(t *testing.T, err error, window string) {
	t.Helper()
	if err == nil {
		t.Fatal("terminal error = nil, want an idle timeout")
	}
	if !errors.Is(err, errStreamIdle) {
		t.Fatalf("err = %v, want errStreamIdle", err)
	}
	if errors.Is(err, errStreamDurationCap) || errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, must be distinct from the cap and from a user cancel", err)
	}
	if !errors.Is(err, context.DeadlineExceeded) || ClassifyStreamError(err) != StreamErrorTimeout {
		t.Fatalf("err = %v, want it classified as a timeout", err)
	}
	if !strings.Contains(err.Error(), window) {
		t.Fatalf("err = %q, want it to name the %s window", err.Error(), window)
	}
}

func TestCompleteStreamTotalDurationCap(t *testing.T) {
	server := streamingServer(func(w http.ResponseWriter, r *http.Request, write func(string)) {
		for r.Context().Err() == nil {
			write(anthropicDeltaFrame("."))
			time.Sleep(20 * time.Millisecond)
		}
	})
	defer server.Close()
	client := newAnthropicTimeoutClient(server.URL, 100*time.Millisecond)
	client.streamCap = 200 * time.Millisecond

	start := time.Now()
	_, term := collectStream(t, client.CompleteStream(context.Background(), "sys", "user"))

	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Fatalf("stream ran %s, want it stopped by the 200ms cap", elapsed)
	}
	err := term.Err
	if !errors.Is(err, errStreamDurationCap) {
		t.Fatalf("err = %v, want errStreamDurationCap", err)
	}
	if errors.Is(err, errStreamIdle) || errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, must be distinct from an idle stall and from a user cancel", err)
	}
	if ClassifyStreamError(err) != StreamErrorTimeout {
		t.Fatalf("class = %v, want StreamErrorTimeout", ClassifyStreamError(err))
	}
}

func TestCompleteStreamTerminalReachesSlowConsumer(t *testing.T) {
	server := streamingServer(func(w http.ResponseWriter, r *http.Request, write func(string)) {
		write(strings.Repeat(anthropicDeltaFrame("x"), 40))
		<-r.Context().Done()
	})
	defer server.Close()
	client := newAnthropicTimeoutClient(server.URL, 150*time.Millisecond)

	ch := client.CompleteStream(context.Background(), "sys", "user")
	// The buffer fills at once and the producer blocks on it with the idle watchdog
	// paused, so the idle timeout only starts counting after the consumer drains.
	time.Sleep(500 * time.Millisecond)
	text, term := collectStream(t, ch)

	if text != strings.Repeat("x", 40) {
		t.Fatalf("received %d deltas, want all 40", len(text))
	}
	assertIdleTimeout(t, term.Err, "150ms")
}

// The duration cap ends the stream while the buffer is full and the consumer is
// still behind, with the caller's context live. The terminal event must still
// arrive, even though the stream's own context is already done.
func TestCompleteStreamCapReachesConsumerBehindFullBuffer(t *testing.T) {
	server := streamingServer(func(w http.ResponseWriter, r *http.Request, write func(string)) {
		write(strings.Repeat(anthropicDeltaFrame("x"), 40))
		<-r.Context().Done()
	})
	defer server.Close()
	client := newAnthropicTimeoutClient(server.URL, 5*time.Second)
	client.streamCap = 150 * time.Millisecond
	// Shorter than the consumer's delay below, so only the wait for a live caller's
	// consumer (not the grace that follows a caller cancel) can deliver the event.
	client.terminalGrace = 50 * time.Millisecond

	ch := client.CompleteStream(context.Background(), "sys", "user")
	// The buffer holds 8 events and the producer blocks on the ninth. The cap fires
	// during this sleep, long before the consumer reads anything.
	time.Sleep(600 * time.Millisecond)
	text, term := collectStream(t, ch)

	if text != strings.Repeat("x", cap(ch)) {
		t.Fatalf("received %q, want the %d buffered deltas", text, cap(ch))
	}
	if !errors.Is(term.Err, errStreamDurationCap) {
		t.Fatalf("err = %v, want errStreamDurationCap", term.Err)
	}
	if errors.Is(term.Err, errStreamIdle) || errors.Is(term.Err, context.Canceled) {
		t.Fatalf("err = %v, must be distinct from an idle stall and from a user cancel", term.Err)
	}
	if ClassifyStreamError(term.Err) != StreamErrorTimeout {
		t.Fatalf("class = %v, want StreamErrorTimeout", ClassifyStreamError(term.Err))
	}
}

func TestCompleteStreamSlowConsumerIsNotIdle(t *testing.T) {
	server := streamingServer(func(w http.ResponseWriter, r *http.Request, write func(string)) {
		write(strings.Repeat(anthropicDeltaFrame("x"), 40) + anthropicEndFrames)
	})
	defer server.Close()
	client := newAnthropicTimeoutClient(server.URL, 100*time.Millisecond)

	ch := client.CompleteStream(context.Background(), "sys", "user")
	time.Sleep(300 * time.Millisecond)
	text, term := collectStream(t, ch)

	if term.Err != nil || !term.Done {
		t.Fatalf("terminal = %+v, want Done: waiting on the consumer is not a provider stall", term)
	}
	if text != strings.Repeat("x", 40) {
		t.Fatalf("received %d deltas, want 40", len(text))
	}
}

func TestCompleteStreamCancelReachesDrainingConsumer(t *testing.T) {
	server := streamingServer(func(w http.ResponseWriter, r *http.Request, write func(string)) {
		for r.Context().Err() == nil {
			write(anthropicDeltaFrame("."))
			time.Sleep(2 * time.Millisecond)
		}
	})
	defer server.Close()
	client := newAnthropicTimeoutClient(server.URL, 5*time.Second)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	ch := client.CompleteStream(ctx, "sys", "user")
	time.Sleep(100 * time.Millisecond) // the consumer reads nothing; the buffer fills
	cancel()
	time.Sleep(50 * time.Millisecond)
	_, term := collectStream(t, ch)

	if !errors.Is(term.Err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", term.Err)
	}
	if errors.Is(term.Err, errStreamIdle) || errors.Is(term.Err, errStreamDurationCap) {
		t.Fatalf("err = %v, a user cancel must not read as a timeout", term.Err)
	}
	if ClassifyStreamError(term.Err) != StreamErrorCanceled {
		t.Fatalf("class = %v, want StreamErrorCanceled", ClassifyStreamError(term.Err))
	}
}

const responsesDotFrame = "data: {\"type\":\"response.output_text.delta\",\"delta\":\".\"}\n\n"

func newChatGPTTimeoutClient(t *testing.T, url string, timeout time.Duration) *Client {
	t.Helper()
	storePath := filepath.Join(t.TempDir(), "auth.json")
	if err := auth.SaveTokenStore(storePath, validChatGPTTokenStore()); err != nil {
		t.Fatalf("SaveTokenStore: %v", err)
	}
	client := NewClient(config.LLMConfig{Provider: config.ProviderChatGPT, Endpoint: url})
	client.authStorePath = func() (string, error) { return storePath, nil }
	client.timeout = timeout
	return client
}

// The ChatGPT backend only streams, so its one-shot call reads a stream: the
// timeout bounds gaps, not the whole answer, and a reply that keeps arriving for
// longer than the timeout completes.
func TestCompleteChatGPTOneShotOutlivesTimeoutWhileDataArrives(t *testing.T) {
	server := streamingServer(func(w http.ResponseWriter, r *http.Request, write func(string)) {
		for i := 0; i < 20 && r.Context().Err() == nil; i++ {
			write(responsesDotFrame)
			time.Sleep(20 * time.Millisecond)
		}
		write("data: {\"type\":\"response.completed\",\"response\":{\"status\":\"completed\"}}\n\n")
	})
	defer server.Close()
	client := newChatGPTTimeoutClient(t, server.URL, 100*time.Millisecond)

	text, _, err := client.Complete(context.Background(), "sys", "user")

	if err != nil {
		t.Fatalf("err = %v, want the 400ms reply to finish under a 100ms idle timeout", err)
	}
	if text != strings.Repeat(".", 20) {
		t.Fatalf("text = %q, want twenty deltas", text)
	}
}

func TestCompleteChatGPTOneShotIdleTimeout(t *testing.T) {
	server := streamingServer(func(w http.ResponseWriter, r *http.Request, write func(string)) {
		write(responsesDotFrame)
		<-r.Context().Done()
	})
	defer server.Close()
	client := newChatGPTTimeoutClient(t, server.URL, 50*time.Millisecond)

	_, _, err := client.Complete(context.Background(), "sys", "user")

	assertIdleTimeout(t, err, "50ms")
}

func TestCompleteChatGPTOneShotDurationCap(t *testing.T) {
	server := streamingServer(func(w http.ResponseWriter, r *http.Request, write func(string)) {
		for r.Context().Err() == nil {
			write(responsesDotFrame)
			time.Sleep(20 * time.Millisecond)
		}
	})
	defer server.Close()
	client := newChatGPTTimeoutClient(t, server.URL, 100*time.Millisecond)
	client.streamCap = 200 * time.Millisecond

	start := time.Now()
	_, _, err := client.Complete(context.Background(), "sys", "user")

	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Fatalf("call ran %s, want it stopped by the 200ms cap", elapsed)
	}
	if !errors.Is(err, errStreamDurationCap) || !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("err = %v, want the duration cap, classified as a timeout", err)
	}
}

func TestCompleteChatGPTOneShotCancelIsNotTimeout(t *testing.T) {
	server := streamingServer(func(w http.ResponseWriter, r *http.Request, write func(string)) {
		write(responsesDotFrame)
		<-r.Context().Done()
	})
	defer server.Close()
	client := newChatGPTTimeoutClient(t, server.URL, 5*time.Second)
	ctx, cancel := context.WithCancel(context.Background())
	go func() { time.Sleep(50 * time.Millisecond); cancel() }()

	_, _, err := client.Complete(ctx, "sys", "user")

	if !errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("err = %v, want context.Canceled and not a timeout", err)
	}
}

func fillStream(n int) chan StreamEvent {
	out := make(chan StreamEvent, n)
	for i := 0; i < n; i++ {
		out <- StreamEvent{Delta: "x"}
	}
	return out
}

// A consumer that resumes long after the caller's context ended and the grace
// ran out still finds a terminal event at the end of the buffer. A Done event
// becomes the caller's cancellation, because the dropped deltas leave a gap in
// the text that must not pass as a finished answer.
func TestSendTerminalReachesConsumerResumingAfterCancel(t *testing.T) {
	for _, tc := range []struct {
		name string
		ev   StreamEvent
	}{
		{"error", StreamEvent{Err: errors.New("provider failed")}},
		{"done", StreamEvent{Done: true}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			out := fillStream(8)
			ctx, cancel := context.WithCancel(context.Background())
			cancel()

			done := make(chan struct{})
			go func() {
				sendTerminal(ctx, out, tc.ev, 10*time.Millisecond)
				close(done)
			}()
			select {
			case <-done:
			case <-time.After(5 * time.Second):
				t.Fatal("sendTerminal blocked on a consumer that stopped reading")
			}
			var last StreamEvent
			n := 0
			for len(out) > 0 {
				last = <-out
				n++
			}
			// Only the oldest delta is dropped to make room: 7 deltas plus the terminal.
			if n != 8 {
				t.Fatalf("drained %d events, want 8 (7 surviving deltas plus the terminal event)", n)
			}
			if last.Done {
				t.Fatalf("last event %+v reports success after deltas were dropped", last)
			}
			want := tc.ev.Err
			if tc.ev.Done {
				want = context.Canceled
			}
			if !errors.Is(last.Err, want) {
				t.Fatalf("last event %+v, want error %v", last, want)
			}
		})
	}
}

// With the caller still live, the terminal event stays pending however long the
// consumer is away, and nothing is dropped to make room for it. The clock is
// virtual, so the consumer stays away for ten minutes, well past the one-minute
// hold an earlier implementation gave up after.
func TestSendTerminalWaitsForLiveConsumer(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		out := fillStream(8)
		returned := make(chan struct{})
		go func() {
			sendTerminal(context.Background(), out, StreamEvent{Done: true}, defaultTerminalGrace)
			close(returned)
		}()
		time.Sleep(10 * time.Minute)
		synctest.Wait()
		select {
		case <-returned:
			t.Fatal("sendTerminal gave up on a live caller whose consumer was far behind")
		default:
		}
		var last StreamEvent
		for i := 0; i < 9; i++ {
			select {
			case last = <-out:
			default:
				t.Fatalf("no terminal event after %d reads", i)
			}
			synctest.Wait()
		}
		if !last.Done {
			t.Fatalf("last event %+v, want Done after all 8 deltas", last)
		}
		<-returned
	})
}
