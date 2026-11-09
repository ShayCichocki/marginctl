package llm

import (
	"errors"
	"fmt"
	"strings"
)

// stopKind says what a provider's stop or finish reason means for the text that
// came with it.
type stopKind uint8

const (
	// stopComplete is a normal end: the model finished.
	stopComplete stopKind = iota
	// stopTruncated means the output budget ran out.
	stopTruncated
	// stopRefused means the provider declined or filtered the answer.
	stopRefused
	// stopUnfinished means the model stopped without a finished answer (a paused
	// turn, an exhausted context window, a tool call).
	stopUnfinished
)

var anthropicStops = map[string]stopKind{
	"end_turn":                      stopComplete,
	"stop_sequence":                 stopComplete,
	"max_tokens":                    stopTruncated,
	"refusal":                       stopRefused,
	"pause_turn":                    stopUnfinished,
	"model_context_window_exceeded": stopUnfinished,
	"tool_use":                      stopUnfinished,
}

// chatCompletionsStops covers OpenAI-compatible servers. Besides the standard
// "stop", some compatible servers send the end-of-sequence spellings below when
// the model finished, so those count as a normal completion too.
var chatCompletionsStops = map[string]stopKind{
	"stop":           stopComplete,
	"eos":            stopComplete,
	"eos_token":      stopComplete,
	"end_turn":       stopComplete,
	"stop_sequence":  stopComplete,
	"length":         stopTruncated,
	"content_filter": stopRefused,
	"tool_calls":     stopUnfinished,
	"function_call":  stopUnfinished,
}

// responsesIncompleteStops maps the incomplete_details.reason of a Responses
// event. A completed response with no reason is a normal end.
var responsesIncompleteStops = map[string]stopKind{
	"max_output_tokens": stopTruncated,
	"content_filter":    stopRefused,
}

// errModelStopped reports a stop that is not a normal completion; the message
// names the provider's reason.
var errModelStopped = errors.New("model stopped before finishing")

// stopError maps a provider stop reason to nil (normal completion or no reason),
// ErrTruncated, ErrRefused, or an errModelStopped error that names the reason
// (a known unfinished stop or an unrecognized one). A missing reason is
// accepted so lenient OpenAI-compatible servers keep working; the caller's
// terminal marker (message_stop, [DONE], response.completed) still gates.
func stopError(table map[string]stopKind, reason string) error {
	reason = strings.TrimSpace(reason)
	if reason == "" {
		return nil
	}
	kind, known := table[reason]
	if !known {
		// Reasons are provider-controlled text, so clean and cap them.
		return fmt.Errorf("%w: unrecognized stop reason %q", errModelStopped, sanitizeErrorText(reason))
	}
	switch kind {
	case stopTruncated:
		return ErrTruncated
	case stopRefused:
		return ErrRefused
	case stopUnfinished:
		return fmt.Errorf("%w: stop reason %q", errModelStopped, reason)
	default:
		return nil
	}
}

// finishCompletion is the single verdict on a finished response, for one-shot
// and stream paths alike: a refusal first, then any abnormal stop (so a response
// whose budget ran out before any text reports truncation, not an empty answer),
// then empty text.
func finishCompletion(text string, refused bool, stop error) error {
	if refused {
		return ErrRefused
	}
	if stop != nil {
		return stop
	}
	if strings.TrimSpace(text) == "" {
		return ErrEmptyResponse
	}
	return nil
}
