package llm

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
)

// sseVerdict is what a stream has said about itself so far: token usage, whether
// the provider refused, and the error its stop reason maps to (nil for a normal
// or missing reason). finishCompletion turns it, with the text, into the verdict.
type sseVerdict struct {
	usage   Usage
	refused bool
	stop    error
}

// sseDecoder turns one provider's SSE data payloads into text deltas and a final
// verdict. A decoder holds the state of one stream and is not reused.
type sseDecoder interface {
	// decode parses one data payload (already trimmed, never empty). It returns
	// the text delta the payload carries, whether the stream is over and reading
	// should stop, or a terminal error.
	decode(data string) (delta string, last bool, err error)
	// verdict reports what the stream has said so far.
	verdict() sseVerdict
	// ended is called once the body is exhausted without a read error. It
	// reports a stream that stopped before its terminal marker.
	ended() error
}

// readSSE is the one SSE read loop for every provider. It reads body through the
// size limit, hands each data payload to dec, and returns the accumulated text
// and dec's verdict (also on error, so callers can report usage). onDelta, which
// may be nil, receives each non-empty delta; a non-nil error aborts the read
// (for example a cancelled channel send).
func readSSE(body io.Reader, dec sseDecoder, onDelta func(string) error) (string, sseVerdict, error) {
	var full strings.Builder
	sc := sseScanner(&streamLimitReader{r: body, remaining: maxStreamBytes})
	for sc.Scan() {
		line := sc.Text()
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		data := strings.TrimSpace(line[len("data:"):])
		if data == "" {
			continue
		}
		delta, last, err := dec.decode(data)
		if err != nil {
			return full.String(), dec.verdict(), err
		}
		if delta != "" {
			full.WriteString(delta)
			if onDelta != nil {
				if err := onDelta(delta); err != nil {
					return full.String(), dec.verdict(), err
				}
			}
		}
		if last {
			break
		}
	}
	if err := sc.Err(); err != nil {
		if errors.Is(err, context.Canceled) {
			return full.String(), dec.verdict(), context.Canceled
		}
		return full.String(), dec.verdict(), fmt.Errorf("stream read failed: %w", err)
	}
	if err := dec.ended(); err != nil {
		return full.String(), dec.verdict(), err
	}
	return full.String(), dec.verdict(), nil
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

// anthropicDecoder decodes the Anthropic Messages streaming events. It never
// reports last: Anthropic streams are read to EOF so a trailing error frame after
// message_stop still surfaces.
type anthropicDecoder struct {
	usage      Usage
	stopReason string
	done       bool
}

func (d *anthropicDecoder) decode(data string) (string, bool, error) {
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
		return "", false, protocolError("invalid Anthropic SSE frame: %v", err)
	}
	switch ev.Type {
	case "message_start":
		if ev.Message.Usage.InputTokens > 0 {
			d.usage.InputTokens = ev.Message.Usage.InputTokens
		}
	case "content_block_delta":
		if ev.Delta.Type == "text_delta" {
			return ev.Delta.Text, false, nil
		}
	case "message_delta":
		if ev.Delta.StopReason != "" {
			d.stopReason = ev.Delta.StopReason
		}
		if ev.Usage.OutputTokens > 0 {
			d.usage.OutputTokens = ev.Usage.OutputTokens
		}
	case "error":
		if ev.Error != nil {
			return "", false, providerError("API error: %s", sanitizeErrorText(ev.Error.Message))
		}
		return "", false, providerError("streaming error")
	case "message_stop":
		d.done = true
	default:
		if ev.Type == "" {
			return "", false, protocolError("unrecognized Anthropic SSE frame")
		}
	}
	return "", false, nil
}

func (d *anthropicDecoder) verdict() sseVerdict {
	return sseVerdict{usage: d.usage, stop: stopError(anthropicStops, d.stopReason)}
}

func (d *anthropicDecoder) ended() error {
	if !d.done {
		return protocolError("Anthropic stream ended before message_stop")
	}
	return nil
}

// chatCompletionsDecoder decodes OpenAI-compatible chat-completion chunks. The
// [DONE] sentinel ends the stream.
type chatCompletionsDecoder struct {
	usage   Usage
	finish  string
	refusal string
	done    bool
}

func (d *chatCompletionsDecoder) decode(data string) (string, bool, error) {
	if data == "[DONE]" {
		d.done = true
		return "", true, nil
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
		return "", false, protocolError("invalid OpenAI SSE frame: %v", err)
	}
	if chunk.Error != nil {
		return "", false, providerError("API error: %s", sanitizeErrorText(chunk.Error.Message))
	}
	// Tolerate empty keep-alive/role-only frames (no choices, no usage) that some
	// OpenAI-compatible gateways emit: they carry no text, so skipping one can't
	// turn a partial result into a "complete" one — the [DONE] guard still gates.
	if len(chunk.Choices) == 0 && chunk.Usage == nil {
		return "", false, nil
	}
	if chunk.Usage != nil {
		d.usage = Usage{InputTokens: chunk.Usage.PromptTokens, OutputTokens: chunk.Usage.CompletionTokens}
	}
	if len(chunk.Choices) == 0 {
		return "", false, nil
	}
	ch := chunk.Choices[0]
	if ch.Delta.Refusal != "" {
		d.refusal = ch.Delta.Refusal
	}
	if ch.FinishReason != "" {
		d.finish = ch.FinishReason
	}
	return ch.Delta.Content, false, nil
}

func (d *chatCompletionsDecoder) verdict() sseVerdict {
	return sseVerdict{usage: d.usage, refused: d.refusal != "", stop: stopError(chatCompletionsStops, d.finish)}
}

func (d *chatCompletionsDecoder) ended() error {
	if !d.done {
		return protocolError("OpenAI stream ended before [DONE]")
	}
	return nil
}
