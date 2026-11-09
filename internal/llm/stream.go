package llm

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"

	"github.com/ShayCichocki/marginctl/internal/config"
)

const maxStreamBytes = 16 << 20

// StreamEvent is one item from a streaming completion. Exactly one terminal event
// (Done or Err) is delivered per stream, after zero or more Delta events.
type StreamEvent struct {
	Delta string // incremental text (non-terminal)
	Usage Usage  // cumulative token usage, populated on the Done event
	Done  bool   // stream completed successfully
	Err   error  // terminal failure
}

// StreamErrorKind classifies terminal stream failures for presentation and policy.
type StreamErrorKind uint8

const (
	StreamErrorUnknown StreamErrorKind = iota
	StreamErrorCanceled
	StreamErrorTimeout
	StreamErrorProtocol
	StreamErrorProvider
)

var (
	// ErrStreamProtocol means the provider stream was malformed or ended without
	// its required terminal event. Partial text must not be treated as complete.
	ErrStreamProtocol = errors.New("LLM stream protocol failure")
	// ErrStreamProvider means the provider explicitly failed or rejected a stream.
	ErrStreamProvider = errors.New("LLM provider failure")
)

// ClassifyStreamError gives callers a stable distinction between cancellation,
// timeout, protocol, and provider failures.
func ClassifyStreamError(err error) StreamErrorKind {
	switch {
	case err == nil:
		return StreamErrorUnknown
	case errors.Is(err, context.Canceled):
		return StreamErrorCanceled
	case errors.Is(err, context.DeadlineExceeded):
		return StreamErrorTimeout
	case errors.Is(err, ErrStreamProtocol):
		return StreamErrorProtocol
	default:
		return StreamErrorProvider
	}
}

func protocolError(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrStreamProtocol, fmt.Sprintf(format, args...))
}

func providerError(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrStreamProvider, fmt.Sprintf(format, args...))
}

// Stream timing. Variables so tests can shrink them.
var (
	// streamDurationCap is the hard cap on one stream from start to finish. The
	// idle timeout bounds silence, not total time, so this and the byte caps bound
	// a stream that keeps trickling data.
	streamDurationCap = 10 * time.Minute
	// terminalGrace is how long, after the caller cancels, the producer still waits
	// for a draining consumer to take the terminal event.
	terminalGrace = 500 * time.Millisecond
)

var (
	errStreamIdle        = errors.New("LLM stream stalled")
	errStreamDurationCap = errors.New("LLM stream exceeded its total time limit")
)

// streamTimeoutError is a stream timeout that classifies as a timeout
// (context.DeadlineExceeded) and also matches its own kind, so a consumer can tell
// an idle stall from the total-duration cap and both from a user cancel.
type streamTimeoutError struct {
	kind error
	msg  string
}

func (e streamTimeoutError) Error() string { return e.msg }

func (e streamTimeoutError) Is(target error) bool {
	return target == context.DeadlineExceeded || target == e.kind
}

// idleWatchdog cancels a stream when the provider sends nothing for d. It measures
// only time spent waiting on the provider: the producer pauses it while it waits
// for the consumer. Its methods are called only from the producer goroutine, and
// the timer callback only cancels the stream, so it needs no lock. All methods are
// nil-safe so one-shot calls can carry a nil watchdog.
type idleWatchdog struct {
	d time.Duration
	t *time.Timer
}

func newIdleWatchdog(d time.Duration, expire func()) *idleWatchdog {
	return &idleWatchdog{d: d, t: time.AfterFunc(d, expire)}
}

// reset restarts the countdown because the provider just sent data.
func (w *idleWatchdog) reset() {
	if w != nil {
		w.t.Reset(w.d)
	}
}

func (w *idleWatchdog) pause() {
	if w != nil {
		w.t.Stop()
	}
}

func (w *idleWatchdog) stop() {
	if w != nil {
		w.t.Stop()
	}
}

// idleResettingBody restarts the idle watchdog whenever the provider delivers
// bytes, so every provider (and SSE keep-alive comments) is covered by one wrapper.
type idleResettingBody struct {
	io.ReadCloser
	w *idleWatchdog
}

func (b idleResettingBody) Read(p []byte) (int, error) {
	n, err := b.ReadCloser.Read(p)
	if n > 0 {
		b.w.reset()
	}
	return n, err
}

// CompleteStream streams a completion. It returns a channel that yields Delta
// events as tokens arrive, then exactly one terminal event (Done on success, Err
// on failure), then closes. The producing goroutine honors ctx: cancelling it
// aborts the request and unblocks any pending send, so a cancelled/superseded
// stream never leaks a goroutine.
//
// The client's timeout is an idle timeout here: it bounds the wait for the
// response to start and each gap between bytes from the provider, so a long
// report that keeps arriving is not cut off, while streamDurationCap bounds the
// whole stream. The terminal error tells a user cancel (context.Canceled) from an
// idle stall (errStreamIdle) and from the cap (errStreamDurationCap); both
// timeouts also match context.DeadlineExceeded.
//
// Streaming suits text results (continuity, summarize); diff/voice-guide flows
// stay on the one-shot Complete since they can't render until the full text is
// in hand.
func (c *Client) CompleteStream(ctx context.Context, systemPrompt, userPrompt string) <-chan StreamEvent {
	c = c.snapshot()
	out := make(chan StreamEvent, 8)
	go func() {
		defer close(out)
		if c.configErr != nil {
			out <- StreamEvent{Err: c.configErr}
			return
		}
		streamCtx, cancel := context.WithCancelCause(ctx)
		defer cancel(nil)
		// Started before the credentials lookup and the connect, so the timeout
		// bounds the whole wait for the response to start.
		c.idle = newIdleWatchdog(c.timeout, func() { cancel(errStreamIdle) })
		capTimer := time.AfterFunc(streamDurationCap, func() { cancel(errStreamDurationCap) })

		usage, err := c.runStream(streamCtx, systemPrompt, userPrompt, out)
		if err != nil {
			err = c.streamStopError(ctx, streamCtx, err)
		}
		// The stream is over: stop both timers before waiting on the consumer.
		c.idle.stop()
		capTimer.Stop()
		if err != nil {
			sendTerminal(ctx, out, StreamEvent{Err: err})
			return
		}
		sendTerminal(ctx, out, StreamEvent{Done: true, Usage: usage})
	}()
	return out
}

// runStream opens the provider's stream and reads it to its verdict.
func (c *Client) runStream(ctx context.Context, systemPrompt, userPrompt string, out chan<- StreamEvent) (Usage, error) {
	var open func(context.Context, string, string) (*http.Response, error)
	var dec sseDecoder
	switch c.provider {
	case config.ProviderAnthropic:
		open, dec = c.openAnthropicStream, &anthropicDecoder{}
	case config.ProviderChatGPT:
		open, dec = c.openResponsesStream, &responsesDecoder{}
	case config.ProviderOpenAI, config.ProviderVercel:
		open, dec = c.openChatCompletionsStream, &chatCompletionsDecoder{}
	default:
		return Usage{}, fmt.Errorf("unsupported LLM provider %q", c.provider)
	}
	resp, err := open(ctx, systemPrompt, userPrompt)
	if err != nil {
		return Usage{}, err
	}
	return c.streamResponse(ctx, resp, dec, out)
}

// streamStopError names why a stream failed. The caller's own cancellation or
// deadline wins; otherwise, if the stream's context ended, its cause says whether
// the idle watchdog or the duration cap did it.
func (c *Client) streamStopError(parent, streamCtx context.Context, err error) error {
	if parentErr := parent.Err(); parentErr != nil {
		return parentErr
	}
	if streamCtx.Err() == nil {
		return err
	}
	switch context.Cause(streamCtx) {
	case errStreamIdle:
		return streamTimeoutError{kind: errStreamIdle,
			msg: fmt.Sprintf("%v: no data from the provider for %s", errStreamIdle, c.timeout)}
	case errStreamDurationCap:
		return streamTimeoutError{kind: errStreamDurationCap,
			msg: fmt.Sprintf("LLM stream exceeded the %s limit", streamDurationCap)}
	default:
		return err
	}
}

// sendDelta hands one delta to the consumer. While it waits on a full buffer the
// idle watchdog is paused, so a slow consumer is never mistaken for a stalled
// provider. It gives up with context.Canceled when ctx ends.
func (c *Client) sendDelta(ctx context.Context, out chan<- StreamEvent, delta string) error {
	ev := StreamEvent{Delta: delta}
	select {
	case out <- ev:
		return nil
	default:
	}
	c.idle.pause()
	defer c.idle.reset()
	select {
	case out <- ev:
		return nil
	case <-ctx.Done():
		return context.Canceled
	}
}

// sendTerminal delivers the single terminal event (Done/Err). parent is the
// caller's context, never the stream's own: a stream that ended by timeout must
// still report it. While the caller is live the event stays pending however far
// behind the consumer is, so a consumer that resumes late still gets its verdict.
// Once the caller has cancelled, a consumer that is still draining gets the event
// within terminalGrace; after that the oldest queued delta is dropped to make
// room, so the event is always delivered and a consumer that has stopped reading
// cannot pin the goroutine. A Done event is then reported as the caller's
// cancellation instead, because the text the consumer holds has a gap and must
// not pass as a finished answer.
func sendTerminal(parent context.Context, out chan StreamEvent, ev StreamEvent) {
	select {
	case out <- ev:
		return
	default:
	}
	select {
	case out <- ev:
		return
	case <-parent.Done():
	}
	grace := time.NewTimer(terminalGrace)
	defer grace.Stop()
	select {
	case out <- ev:
		return
	case <-grace.C:
	}
	if ev.Done {
		ev = StreamEvent{Err: parent.Err()}
	}
	// Only this goroutine sends, so each dropped delta frees a slot for the event.
	for {
		select {
		case out <- ev:
			return
		default:
		}
		select {
		case <-out:
		default:
		}
	}
}

// openStream performs the streaming POST and returns the live response for the
// caller to scan. Non-200s are drained and returned as an error. Unlike send(),
// streaming makes a single attempt — retrying a partially consumed stream is not
// worth the complexity; the one-shot Complete path keeps the retry/backoff.
func (c *Client) openStream(ctx context.Context, body []byte, headers map[string]string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, "POST", c.endpoint, bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("failed to create request: %w", err)
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := c.client.Do(req)
	if err != nil {
		switch {
		case errors.Is(err, context.Canceled):
			return nil, context.Canceled
		case errors.Is(err, context.DeadlineExceeded):
			return nil, fmt.Errorf("LLM request timed out after %s: %w", c.timeout, context.DeadlineExceeded)
		default:
			return nil, fmt.Errorf("request failed: %w", err)
		}
	}
	if resp.StatusCode != http.StatusOK {
		b, readErr := readLimited(resp.Body, maxErrorBodyBytes)
		_ = resp.Body.Close()
		if readErr != nil {
			return nil, readErr
		}
		return nil, apiStatusError{statusCode: resp.StatusCode, body: scrubErrorBody(b)}
	}
	if c.idle != nil {
		// The response has started; from here the watchdog measures gaps in the body.
		c.idle.reset()
		resp.Body = idleResettingBody{ReadCloser: resp.Body, w: c.idle}
	}
	return resp, nil
}

// openAnthropicStream builds and sends the Anthropic streaming request.
func (c *Client) openAnthropicStream(ctx context.Context, systemPrompt, userPrompt string) (*http.Response, error) {
	creds, err := c.requestCredentials(ctx)
	if err != nil {
		return nil, err
	}
	req := anthropicRequest{
		Model:     c.model,
		MaxTokens: maxResponseTokens,
		System:    systemPrompt,
		Messages:  []Message{{Role: "user", Content: userPrompt}},
		Stream:    true,
	}
	body, err := json.Marshal(req)
	if err != nil {
		return nil, fmt.Errorf("failed to marshal request: %w", err)
	}
	return c.openStream(ctx, body, map[string]string{
		"Content-Type":      "application/json",
		"x-api-key":         creds.APIKey,
		"anthropic-version": apiVersion,
	})
}

// openChatCompletionsStream builds and sends the OpenAI-compatible streaming
// request (openai and vercel).
func (c *Client) openChatCompletionsStream(ctx context.Context, systemPrompt, userPrompt string) (*http.Response, error) {
	creds, err := c.requestCredentials(ctx)
	if err != nil {
		return nil, err
	}
	req := openAIRequest{
		Model:    c.model,
		Messages: []Message{{Role: "system", Content: systemPrompt}, {Role: "user", Content: userPrompt}},
		Stream:   true,
		// Ask for a usage block in the final chunk (omitted by default when streaming).
		StreamOptions: &streamOptions{IncludeUsage: true},
	}
	req.setMaxTokens(c.model, maxResponseTokens)
	body, err := json.Marshal(req)
	if err != nil {
		return nil, fmt.Errorf("failed to marshal request: %w", err)
	}
	return withChatGPTRefresh(ctx, c, creds, func(creds requestCredentials) (*http.Response, error) {
		return c.openStream(ctx, body, c.openAICompatibleHeaders(creds))
	})
}

// streamResponse reads an opened stream with dec, forwarding each delta to out,
// and returns the usage and the verdict on the finished response.
func (c *Client) streamResponse(ctx context.Context, resp *http.Response, dec sseDecoder, out chan<- StreamEvent) (Usage, error) {
	defer func() { _ = resp.Body.Close() }()
	text, v, err := readSSE(resp.Body, dec, func(delta string) error {
		return c.sendDelta(ctx, out, delta)
	})
	if err != nil {
		return v.usage, err
	}
	return v.usage, finishCompletion(text, v.refused, v.stop)
}
