package llmcmd

import (
	"fmt"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/ShayCichocki/marginctl/internal/command"
	"github.com/ShayCichocki/marginctl/internal/llm"
)

// StreamChan is the event channel of a streaming completion, as carried by
// StreamStartMsg. The app holds one and hands it back to WaitForStream; it never
// reads events itself.
type StreamChan = <-chan llm.StreamEvent

// StreamChunkMsg carries streamed text that arrived within one frame.
type StreamChunkMsg struct {
	Operation command.Operation
	Text      string
}

// StreamEndMsg is the terminal message of a stream: the last text before the end
// (possibly empty), the failure if there was one, and the token usage on success.
// A channel closed without a terminal event (the producer was cancelled) ends
// with llm.ErrStreamProtocol.
type StreamEndMsg struct {
	Operation command.Operation
	Text      string
	Err       error
	Usage     llm.Usage
}

// Label names the kind of failure ("" when the stream completed).
func (m StreamEndMsg) Label() string { return ErrorLabel(m.Err) }

// streamFrameBudget is how long WaitForStream batches deltas into one chunk, so a
// fast stream does not cost one render per token.
const streamFrameBudget = 16 * time.Millisecond

// WaitForStream reads one event from a streaming completion and turns it into a
// StreamChunkMsg or StreamEndMsg; the app re-subscribes after each chunk. It
// batches the deltas that arrive within one frame.
func WaitForStream(ch StreamChan, operation command.Operation) tea.Cmd {
	return func() tea.Msg {
		ev, ok := <-ch
		if !ok {
			return StreamEndMsg{Operation: operation, Err: llm.ErrStreamProtocol}
		}
		switch {
		case ev.Err != nil:
			return StreamEndMsg{Operation: operation, Err: ev.Err}
		case ev.Done:
			return StreamEndMsg{Operation: operation, Usage: ev.Usage}
		}
		var b strings.Builder
		b.WriteString(ev.Delta)
		timer := time.NewTimer(streamFrameBudget)
		defer timer.Stop()
		for {
			select {
			case next, open := <-ch:
				switch {
				case !open:
					return StreamEndMsg{Operation: operation, Err: llm.ErrStreamProtocol}
				case next.Err != nil:
					return StreamEndMsg{Operation: operation, Text: b.String(), Err: next.Err}
				case next.Done:
					return StreamEndMsg{Operation: operation, Text: b.String(), Usage: next.Usage}
				}
				b.WriteString(next.Delta)
			case <-timer.C:
				return StreamChunkMsg{Operation: operation, Text: b.String()}
			}
		}
	}
}

// FormatUsage renders token counts (and a cost estimate when the model's rate is
// known) for the completion notice. It is "" when the provider reported no usage.
func FormatUsage(u llm.Usage, model string) string {
	if u.InputTokens == 0 && u.OutputTokens == 0 {
		return ""
	}
	s := fmt.Sprintf("%s in / %s out", compactTokens(u.InputTokens), compactTokens(u.OutputTokens))
	if cost, ok := llm.EstimateCost(model, u); ok {
		s += fmt.Sprintf(" · ~$%.4f", cost)
	}
	return s
}

// compactTokens renders a token count compactly (e.g. 1.2k).
func compactTokens(n int) string {
	if n >= 1000 {
		return fmt.Sprintf("%.1fk", float64(n)/1000)
	}
	return fmt.Sprintf("%d", n)
}
