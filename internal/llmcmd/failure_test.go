package llmcmd

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/ShayCichocki/marginctl/internal/command"
	"github.com/ShayCichocki/marginctl/internal/config"
	"github.com/ShayCichocki/marginctl/internal/llm"
)

func TestFailureLine(t *testing.T) {
	for _, tc := range []struct {
		err  error
		want string
	}{
		{fmt.Errorf("LLM request timed out after 2m0s: %w", context.DeadlineExceeded), "Timed out after 2m0s"},
		{context.DeadlineExceeded, "Timed out"},
		{context.Canceled, "Cancelled"},
		{llm.ErrRefused, "Refused"},
		{fmt.Errorf("%w: policy", llm.ErrRefused), "Refused: policy"},
		{llm.ErrTruncated, "Truncated: the output limit was reached; try again with less text"},
		{errors.New("API returned status 500: boom"), "Provider failed: API returned status 500: boom"},
		{fmt.Errorf("%w: API error: overloaded", llm.ErrStreamProvider), "Provider failed: API error: overloaded"},
		{errors.New("request failed: dial tcp 127.0.0.1:1: refused"), "Request failed: dial tcp 127.0.0.1:1: refused"},
		{errors.New("invalid LLM endpoint"), "Request failed: invalid LLM endpoint"},
		{fmt.Errorf("%w: unexpected end", llm.ErrStreamProtocol), "Incomplete response: unexpected end"},
	} {
		if got := FailureLine(tc.err, tc.err.Error()); got != tc.want {
			t.Errorf("FailureLine(%q) = %q, want %q", tc.err, got, tc.want)
		}
	}
}

// A real provider status error from internal/llm is labelled "Provider failed".
func TestFailureLabelsOnRealErrors(t *testing.T) {
	server := respondWithStatus(400, `{"error":{"message":"bad"}}`)
	client := llm.NewClient(config.LLMConfig{Provider: config.ProviderAnthropic, APIKey: "k", Endpoint: server.URL})
	msg := definition(t, "llm.tighten").Run(client, &command.Context{HasSelection: true, SelectedText: "x"}, context.Background())().(ResponseMsg)
	server.Close()
	if got := ErrorLabel(msg.Err); got != "Provider failed" {
		t.Fatalf("HTTP 400 labelled %q (err %v)", got, msg.Err)
	}
}
