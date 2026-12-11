package llmcmd

import (
	"github.com/ShayCichocki/marginctl/internal/command"
	"github.com/ShayCichocki/marginctl/internal/llm"
)

// ResponseMsg is sent when an LLM API call completes. Operation is the one request
// identity (request id, project, source file, buffer revision): the app stamps it at
// dispatch, and a result whose identity is no longer current is dropped instead of
// being applied to a different buffer. A runner leaves it zero.
type ResponseMsg struct {
	Operation command.Operation
	Result    command.Result
	// Err is the underlying error when Result is a ResultError caused by one (nil
	// for guard failures such as "No text selected"). Result.Content is its text;
	// ErrorLabel names its kind (truncated, refused, cancelled, timed out).
	Err error
	// Usage carries token accounting for the call (zero when the provider didn't
	// report it) so the app can surface tokens/cost.
	Usage llm.Usage
}

// StreamStartMsg is returned by a streaming command runner to hand the app the
// event channel for an in-flight streaming completion. The app subscribes to Ch,
// rendering deltas incrementally. Prefix seeds the rendered text (e.g. continuity
// budget notes) before the first token. Operation is stamped by app.startLLM.
type StreamStartMsg struct {
	Operation command.Operation
	Ch        <-chan llm.StreamEvent
	Prefix    string
}
