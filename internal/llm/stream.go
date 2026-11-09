package llm

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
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
	// terminalHold is the longest a finished producer waits for a consumer that is
	// still live (the caller's context not done) to take the terminal event.
	terminalHold = time.Minute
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

		var usage Usage
		var err error
		switch c.provider {
		case config.ProviderAnthropic:
			usage, err = c.streamAnthropic(streamCtx, systemPrompt, userPrompt, out)
		case config.ProviderChatGPT:
			usage, err = c.streamChatGPT(streamCtx, systemPrompt, userPrompt, out)
		case config.ProviderOpenAI, config.ProviderVercel:
			usage, err = c.streamOpenAI(streamCtx, systemPrompt, userPrompt, out)
		default:
			err = fmt.Errorf("unsupported LLM provider %q", c.provider)
		}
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
// still report it. A consumer that keeps reading always gets the event, however
// far behind it is, for up to terminalHold. Once the caller has cancelled, a
// consumer that is still draining gets it within terminalGrace, and one that has
// stopped reading cannot pin the goroutine longer than that.
func sendTerminal(parent context.Context, out chan<- StreamEvent, ev StreamEvent) {
	select {
	case out <- ev:
		return
	default:
	}
	hold := time.NewTimer(terminalHold)
	defer hold.Stop()
	select {
	case out <- ev:
		return
	case <-hold.C:
		return
	case <-parent.Done():
	}
	grace := time.NewTimer(terminalGrace)
	defer grace.Stop()
	select {
	case out <- ev:
	case <-grace.C:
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

func (c *Client) openOpenAICompatibleStream(ctx context.Context, body []byte, creds requestCredentials) (*http.Response, error) {
	if c.provider == config.ProviderChatGPT {
		// Checked before the first attempt and so also before the 401 refresh retry,
		// which reuses c.endpoint.
		if err := CheckChatGPTEndpoint(c.endpoint, ""); err != nil {
			return nil, err
		}
	}
	resp, err := c.openStream(ctx, body, c.openAICompatibleHeaders(creds))
	if err == nil || c.provider != config.ProviderChatGPT {
		return resp, err
	}
	var statusErr apiStatusError
	if !errors.As(err, &statusErr) || statusErr.statusCode != http.StatusUnauthorized {
		return nil, err
	}
	refreshed, refreshErr := c.refreshCredentials(ctx, creds)
	if refreshErr != nil {
		return nil, refreshErr
	}
	return c.openStream(ctx, body, c.openAICompatibleHeaders(refreshed))
}

// sseScanner returns a line scanner sized for SSE (data lines can be large).
func sseScanner(r io.Reader) *bufio.Scanner {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 0, 64*1024), 1<<20)
	return sc
}

type streamLimitReader struct {
	r         io.Reader
	remaining int64
}

func (r *streamLimitReader) Read(p []byte) (int, error) {
	if r.remaining <= 0 {
		return 0, errors.New("provider stream exceeds size limit")
	}
	if int64(len(p)) > r.remaining+1 {
		p = p[:r.remaining+1]
	}
	n, err := r.r.Read(p)
	r.remaining -= int64(n)
	if r.remaining < 0 {
		return n, errors.New("provider stream exceeds size limit")
	}
	return n, err
}

func (c *Client) streamAnthropic(ctx context.Context, systemPrompt, userPrompt string, out chan<- StreamEvent) (Usage, error) {
	creds, err := c.requestCredentials(ctx)
	if err != nil {
		return Usage{}, err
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
		return Usage{}, fmt.Errorf("failed to marshal request: %w", err)
	}
	resp, err := c.openStream(ctx, body, map[string]string{
		"Content-Type":      "application/json",
		"x-api-key":         creds.APIKey,
		"anthropic-version": apiVersion,
	})
	if err != nil {
		return Usage{}, err
	}
	defer func() { _ = resp.Body.Close() }()

	var full strings.Builder
	var stopReason string
	var usage Usage
	var completed bool
	sc := sseScanner(&streamLimitReader{r: resp.Body, remaining: maxStreamBytes})
	for sc.Scan() {
		line := sc.Text()
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		data := strings.TrimSpace(line[len("data:"):])
		if data == "" {
			continue
		}
		var ev struct {
			Type    string `json:"type"`
			Message struct {
				Usage Usage `json:"usage"`
			} `json:"message"`
			Delta struct {
				Type       string `json:"type"`
				Text       string `json:"text"`
				StopReason string `json:"stop_reason"`
			} `json:"delta"`
			Usage Usage     `json:"usage"`
			Error *APIError `json:"error"`
		}
		if err := json.Unmarshal([]byte(data), &ev); err != nil {
			return usage, protocolError("invalid Anthropic SSE frame: %v", err)
		}
		switch ev.Type {
		case "message_start":
			if ev.Message.Usage.InputTokens > 0 {
				usage.InputTokens = ev.Message.Usage.InputTokens
			}
		case "content_block_delta":
			if ev.Delta.Type == "text_delta" && ev.Delta.Text != "" {
				full.WriteString(ev.Delta.Text)
				if err := c.sendDelta(ctx, out, ev.Delta.Text); err != nil {
					return usage, err
				}
			}
		case "message_delta":
			if ev.Delta.StopReason != "" {
				stopReason = ev.Delta.StopReason
			}
			if ev.Usage.OutputTokens > 0 {
				usage.OutputTokens = ev.Usage.OutputTokens
			}
		case "error":
			if ev.Error != nil {
				return usage, providerError("API error: %s", sanitizeErrorText(ev.Error.Message))
			}
			return usage, providerError("streaming error")
		case "message_stop":
			completed = true
		default:
			if ev.Type == "" {
				return usage, protocolError("unrecognized Anthropic SSE frame")
			}
		}
	}
	if err := sc.Err(); err != nil {
		if errors.Is(err, context.Canceled) {
			return usage, context.Canceled
		}
		return usage, fmt.Errorf("stream read failed: %w", err)
	}
	if !completed {
		return usage, protocolError("Anthropic stream ended before message_stop")
	}
	return usage, finishCompletion(full.String(), false, stopError(anthropicStops, stopReason))
}

func (c *Client) streamOpenAI(ctx context.Context, systemPrompt, userPrompt string, out chan<- StreamEvent) (Usage, error) {
	creds, err := c.requestCredentials(ctx)
	if err != nil {
		return Usage{}, err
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
		return Usage{}, fmt.Errorf("failed to marshal request: %w", err)
	}
	resp, err := c.openOpenAICompatibleStream(ctx, body, creds)
	if err != nil {
		return Usage{}, err
	}
	defer func() { _ = resp.Body.Close() }()

	var full strings.Builder
	var finish, refusal string
	var usage Usage
	var completed bool
	sc := sseScanner(&streamLimitReader{r: resp.Body, remaining: maxStreamBytes})
	for sc.Scan() {
		line := sc.Text()
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		data := strings.TrimSpace(line[len("data:"):])
		if data == "" {
			continue
		}
		if data == "[DONE]" {
			completed = true
			break
		}
		var chunk struct {
			Choices []struct {
				Delta struct {
					Content string `json:"content"`
					Refusal string `json:"refusal"`
				} `json:"delta"`
				FinishReason string `json:"finish_reason"`
			} `json:"choices"`
			Usage *openAIUsage `json:"usage"`
			Error *APIError    `json:"error"`
		}
		if err := json.Unmarshal([]byte(data), &chunk); err != nil {
			return usage, protocolError("invalid OpenAI SSE frame: %v", err)
		}
		if chunk.Error != nil {
			return usage, providerError("API error: %s", sanitizeErrorText(chunk.Error.Message))
		}
		// Tolerate empty keep-alive/role-only frames (no choices, no usage) that some
		// OpenAI-compatible gateways emit: they carry no text, so skipping one can't
		// turn a partial result into a "complete" one — the [DONE] guard still gates.
		if len(chunk.Choices) == 0 && chunk.Usage == nil {
			continue
		}
		if chunk.Usage != nil {
			usage = Usage{InputTokens: chunk.Usage.PromptTokens, OutputTokens: chunk.Usage.CompletionTokens}
		}
		if len(chunk.Choices) == 0 {
			continue
		}
		ch := chunk.Choices[0]
		if ch.Delta.Refusal != "" {
			refusal = ch.Delta.Refusal
		}
		if ch.FinishReason != "" {
			finish = ch.FinishReason
		}
		if ch.Delta.Content != "" {
			full.WriteString(ch.Delta.Content)
			if err := c.sendDelta(ctx, out, ch.Delta.Content); err != nil {
				return usage, err
			}
		}
	}
	if err := sc.Err(); err != nil {
		if errors.Is(err, context.Canceled) {
			return usage, context.Canceled
		}
		return usage, fmt.Errorf("stream read failed: %w", err)
	}
	if !completed {
		return usage, protocolError("OpenAI stream ended before [DONE]")
	}
	return usage, finishCompletion(full.String(), refusal != "", stopError(chatCompletionsStops, finish))
}
