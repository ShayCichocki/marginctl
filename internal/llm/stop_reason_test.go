package llm

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/ShayCichocki/marginctl/internal/config"
)

// stopWant is the expected verdict for one stop reason.
type stopWant struct {
	ok      bool   // success with the partial text
	is      error  // sentinel the error must match
	message string // substring the error message must contain
}

func stopOK() stopWant                 { return stopWant{ok: true} }
func stopIs(err error) stopWant        { return stopWant{is: err} }
func stopNamed(reason string) stopWant { return stopWant{is: errModelStopped, message: reason} }

func checkStopOutcome(t *testing.T, label string, text string, err error, want stopWant) {
	t.Helper()
	if want.ok {
		if err != nil {
			t.Fatalf("%s: err = %v, want success", label, err)
		}
		if text != "partial" {
			t.Fatalf("%s: text = %q, want partial", label, text)
		}
		return
	}
	if err == nil {
		t.Fatalf("%s: succeeded with %q, want error matching %v", label, text, want.is)
	}
	if !errors.Is(err, want.is) {
		t.Fatalf("%s: err = %v, want %v", label, err, want.is)
	}
	if want.message != "" && !strings.Contains(err.Error(), want.message) {
		t.Fatalf("%s: err = %q, want it to name %q", label, err.Error(), want.message)
	}
	if text != "" {
		t.Fatalf("%s: returned partial text %q alongside an error", label, text)
	}
}

// checkStopStream runs a stream and verifies exactly one terminal event.
func checkStopStream(t *testing.T, label string, client *Client, want stopWant) {
	t.Helper()
	var text strings.Builder
	var terminals []StreamEvent
	for ev := range client.CompleteStream(context.Background(), "sys", "user") {
		if ev.Done || ev.Err != nil {
			terminals = append(terminals, ev)
			continue
		}
		text.WriteString(ev.Delta)
	}
	if len(terminals) != 1 {
		t.Fatalf("%s: %d terminal events, want exactly 1", label, len(terminals))
	}
	term := terminals[0]
	if want.ok {
		if !term.Done || term.Err != nil || text.String() != "partial" {
			t.Fatalf("%s: terminal = %+v text = %q, want Done with partial", label, term, text.String())
		}
		return
	}
	if term.Done || term.Err == nil {
		t.Fatalf("%s: terminal = %+v, want an error (text %q)", label, term, text.String())
	}
	if !errors.Is(term.Err, want.is) {
		t.Fatalf("%s: err = %v, want %v", label, term.Err, want.is)
	}
	if want.message != "" && !strings.Contains(term.Err.Error(), want.message) {
		t.Fatalf("%s: err = %q, want it to name %q", label, term.Err.Error(), want.message)
	}
}

func jsonString(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}

func TestAnthropicStopReasons(t *testing.T) {
	cases := []struct {
		reason string
		want   stopWant
	}{
		{"end_turn", stopOK()},
		{"stop_sequence", stopOK()},
		{"", stopOK()},
		{"max_tokens", stopIs(ErrTruncated)},
		{"refusal", stopIs(ErrRefused)},
		{"pause_turn", stopNamed("pause_turn")},
		{"model_context_window_exceeded", stopNamed("model_context_window_exceeded")},
		{"tool_use", stopNamed("tool_use")},
		{"something_new", stopNamed("something_new")},
	}
	for _, tc := range cases {
		t.Run("reason="+tc.reason, func(t *testing.T) {
			oneShot := respondWith(`{"content":[{"type":"text","text":"partial"}],"stop_reason":` + jsonString(tc.reason) + `}`)
			defer oneShot.Close()
			client := NewClient(config.LLMConfig{Provider: config.ProviderAnthropic, APIKey: "k", Endpoint: oneShot.URL})
			text, _, err := client.Complete(context.Background(), "sys", "user")
			checkStopOutcome(t, "one-shot", text, err, tc.want)

			delta := `{"type":"message_delta","delta":{"stop_reason":` + jsonString(tc.reason) + `},"usage":{"output_tokens":2}}`
			if tc.reason == "" {
				delta = `{"type":"message_delta","delta":{},"usage":{"output_tokens":2}}`
			}
			stream := sseServer(
				`{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"partial"}}`,
				delta,
				`{"type":"message_stop"}`,
			)
			defer stream.Close()
			client = NewClient(config.LLMConfig{Provider: config.ProviderAnthropic, APIKey: "k", Endpoint: stream.URL})
			checkStopStream(t, "stream", client, tc.want)
		})
	}
}

func TestChatCompletionsStopReasons(t *testing.T) {
	cases := []struct {
		reason string
		want   stopWant
	}{
		{"stop", stopOK()},
		{"eos", stopOK()},
		{"eos_token", stopOK()},
		{"end_turn", stopOK()},
		{"stop_sequence", stopOK()},
		{"", stopOK()},
		{"length", stopIs(ErrTruncated)},
		{"content_filter", stopIs(ErrRefused)},
		{"tool_calls", stopNamed("tool_calls")},
		{"function_call", stopNamed("function_call")},
		{"something_new", stopNamed("something_new")},
	}
	for _, provider := range []string{config.ProviderOpenAI, config.ProviderVercel} {
		for _, tc := range cases {
			t.Run(provider+"/reason="+tc.reason, func(t *testing.T) {
				finish := "null"
				oneShotFinish := ""
				if tc.reason != "" {
					finish = jsonString(tc.reason)
					oneShotFinish = `,"finish_reason":` + finish
				}
				oneShot := respondWith(`{"choices":[{"message":{"content":"partial"}` + oneShotFinish + `}]}`)
				defer oneShot.Close()
				client := NewClient(config.LLMConfig{Provider: provider, APIKey: "k", Endpoint: oneShot.URL})
				text, _, err := client.Complete(context.Background(), "sys", "user")
				checkStopOutcome(t, "one-shot", text, err, tc.want)

				stream := sseServer(
					`{"choices":[{"delta":{"content":"partial"},"finish_reason":`+finish+`}]}`,
					`[DONE]`,
				)
				defer stream.Close()
				client = NewClient(config.LLMConfig{Provider: provider, APIKey: "k", Endpoint: stream.URL})
				checkStopStream(t, "stream", client, tc.want)
			})
		}
	}
}

func TestResponsesStopReasons(t *testing.T) {
	delta := `{"type":"response.output_text.delta","delta":"partial"}`
	completed := func(details string) string {
		return `{"type":"response.completed","response":{"status":"completed"` + details + `}}`
	}
	incomplete := func(details string) string {
		return `{"type":"response.incomplete","response":{"status":"incomplete"` + details + `}}`
	}
	reason := func(r string) string { return `,"incomplete_details":{"reason":` + jsonString(r) + `}` }
	cases := []struct {
		name  string
		final string
		want  stopWant
	}{
		{"completed", completed(""), stopOK()},
		{"completed max_output_tokens", completed(reason("max_output_tokens")), stopIs(ErrTruncated)},
		{"completed content_filter", completed(reason("content_filter")), stopIs(ErrRefused)},
		{"completed something_new", completed(reason("something_new")), stopNamed("something_new")},
		{"incomplete without reason", incomplete(""), stopIs(ErrTruncated)},
		{"incomplete max_output_tokens", incomplete(reason("max_output_tokens")), stopIs(ErrTruncated)},
		{"incomplete content_filter", incomplete(reason("content_filter")), stopIs(ErrRefused)},
		{"incomplete something_new", incomplete(reason("something_new")), stopNamed("something_new")},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			client, closeServer := newChatGPTStreamClient(t, delta, tc.final)
			defer closeServer()
			text, _, err := client.Complete(context.Background(), "sys", "user")
			checkStopOutcome(t, "one-shot", text, err, tc.want)
			checkStopStream(t, "stream", client, tc.want)
		})
	}
}

func TestTruncationReportedBeforeEmptiness(t *testing.T) {
	t.Run("anthropic one-shot", func(t *testing.T) {
		server := respondWith(`{"content":[],"stop_reason":"max_tokens"}`)
		defer server.Close()
		client := NewClient(config.LLMConfig{Provider: config.ProviderAnthropic, APIKey: "k", Endpoint: server.URL})
		_, _, err := client.Complete(context.Background(), "sys", "user")
		if !errors.Is(err, ErrTruncated) {
			t.Fatalf("err = %v, want ErrTruncated", err)
		}
	})
	t.Run("anthropic stream", func(t *testing.T) {
		server := sseServer(
			`{"type":"message_delta","delta":{"stop_reason":"max_tokens"},"usage":{"output_tokens":9}}`,
			`{"type":"message_stop"}`,
		)
		defer server.Close()
		client := NewClient(config.LLMConfig{Provider: config.ProviderAnthropic, APIKey: "k", Endpoint: server.URL})
		_, term := drainEvents(client.CompleteStream(context.Background(), "sys", "user"))
		if !errors.Is(term.Err, ErrTruncated) {
			t.Fatalf("err = %v, want ErrTruncated", term.Err)
		}
	})
	t.Run("openai one-shot", func(t *testing.T) {
		server := respondWith(`{"choices":[{"message":{"content":""},"finish_reason":"length"}]}`)
		defer server.Close()
		client := NewClient(config.LLMConfig{Provider: config.ProviderOpenAI, APIKey: "k", Endpoint: server.URL})
		_, _, err := client.Complete(context.Background(), "sys", "user")
		if !errors.Is(err, ErrTruncated) {
			t.Fatalf("err = %v, want ErrTruncated", err)
		}
	})
	t.Run("openai stream", func(t *testing.T) {
		server := sseServer(`{"choices":[{"delta":{},"finish_reason":"length"}]}`, `[DONE]`)
		defer server.Close()
		client := NewClient(config.LLMConfig{Provider: config.ProviderOpenAI, APIKey: "k", Endpoint: server.URL})
		_, term := drainEvents(client.CompleteStream(context.Background(), "sys", "user"))
		if !errors.Is(term.Err, ErrTruncated) {
			t.Fatalf("err = %v, want ErrTruncated", term.Err)
		}
	})
	t.Run("chatgpt", func(t *testing.T) {
		client, closeServer := newChatGPTStreamClient(t,
			`{"type":"response.incomplete","response":{"incomplete_details":{"reason":"max_output_tokens"}}}`)
		defer closeServer()
		_, _, err := client.Complete(context.Background(), "sys", "user")
		if !errors.Is(err, ErrTruncated) {
			t.Fatalf("one-shot err = %v, want ErrTruncated", err)
		}
		_, term := drainEvents(client.CompleteStream(context.Background(), "sys", "user"))
		if !errors.Is(term.Err, ErrTruncated) {
			t.Fatalf("stream err = %v, want ErrTruncated", term.Err)
		}
	})
}

func TestErrTruncatedNamesNoSetting(t *testing.T) {
	msg := ErrTruncated.Error()
	for _, bad := range []string{"max_tokens", "raise"} {
		if strings.Contains(msg, bad) {
			t.Fatalf("ErrTruncated = %q, must not mention %q: there is no such setting", msg, bad)
		}
	}
}

func TestUnknownStopReasonIsSanitized(t *testing.T) {
	err := stopError(anthropicStops, "weird\nreason sk-abcdefghijk")
	if !errors.Is(err, errModelStopped) {
		t.Fatalf("err = %v, want errModelStopped", err)
	}
	if strings.Contains(err.Error(), "\n") || strings.Contains(err.Error(), "sk-abcdefghijk") {
		t.Fatalf("err = %q, want a single line without the secret-shaped text", err.Error())
	}
}
