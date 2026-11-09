package llm

import (
	"errors"
	"strings"
	"testing"
)

func TestReadSSEAnthropicKeepsReadingAfterMessageStop(t *testing.T) {
	body := strings.Join([]string{
		`data: {"type":"content_block_delta","delta":{"type":"text_delta","text":"hi"}}`,
		`data: {"type":"message_delta","delta":{"stop_reason":"end_turn"}}`,
		`data: {"type":"message_stop"}`,
		`data: {"type":"error","error":{"message":"late failure"}}`,
		"",
	}, "\n")
	text, _, err := readSSE(strings.NewReader(body), &anthropicDecoder{}, nil)
	if !errors.Is(err, ErrStreamProvider) {
		t.Fatalf("err = %v, want a provider error from the frame after message_stop (text %q)", err, text)
	}
}

func TestReadSSEChatCompletionsStopsAtDone(t *testing.T) {
	body := strings.Join([]string{
		`data: {"choices":[{"delta":{"content":"ok"},"finish_reason":"stop"}]}`,
		`data: [DONE]`,
		`data: not json`,
		"",
	}, "\n")
	var deltas []string
	text, v, err := readSSE(strings.NewReader(body), &chatCompletionsDecoder{}, func(d string) error {
		deltas = append(deltas, d)
		return nil
	})
	if err != nil || text != "ok" || v.stop != nil || len(deltas) != 1 {
		t.Fatalf("text=%q stop=%v deltas=%v err=%v", text, v.stop, deltas, err)
	}
}

func TestReadSSEOnDeltaErrorAborts(t *testing.T) {
	body := "data: {\"choices\":[{\"delta\":{\"content\":\"a\"}}]}\ndata: [DONE]\n"
	boom := errors.New("boom")
	_, _, err := readSSE(strings.NewReader(body), &chatCompletionsDecoder{}, func(string) error { return boom })
	if !errors.Is(err, boom) {
		t.Fatalf("err = %v, want boom", err)
	}
}
