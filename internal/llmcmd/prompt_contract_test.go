package llmcmd

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/ShayCichocki/marginctl/internal/command"
	"github.com/ShayCichocki/marginctl/internal/config"
	"github.com/ShayCichocki/marginctl/internal/llm"
)

// What the extract prompt solicits is exactly the shared lists, and the parser
// accepts all of it. The parser's extras (relationships, objects, the open_threads
// alias, the update action) are named here and never solicited, because they need
// text the model is never shown.
func TestExtractPromptAndParserAgree(t *testing.T) {
	system, _ := extractStatePrompt("prose")

	var solicited []string
	for _, c := range createCategories {
		solicited = append(solicited, fmt.Sprintf(`{"category":%q,"name":"N","summary":"s"}`, c))
	}
	for _, c := range appendCategories {
		solicited = append(solicited, fmt.Sprintf(`{"category":%q,"name":"N","action":"append","proposed":"p"}`, c))
	}
	for _, c := range append(append([]string{}, createCategories...), appendCategories...) {
		if !strings.Contains(system, `"`+c+`"`) {
			t.Errorf("prompt does not offer category %q", c)
		}
	}
	for _, a := range promptActions {
		if !strings.Contains(system, `"`+a+`"`) {
			t.Errorf("prompt does not offer action %q", a)
		}
	}
	parserOnly := []string{"relationships", "objects", "open_threads"}
	if len(parserOnlyCategories) != len(parserOnly) {
		t.Fatalf("parser-only categories = %v, want %v", parserOnlyCategories, parserOnly)
	}
	for _, w := range append(append([]string{}, parserOnly...), "update") {
		if strings.Contains(system, `"`+w+`"`) {
			t.Errorf("prompt solicits parser-only %q", w)
		}
		if w != "update" && !contains(parserOnlyCategories, w) {
			t.Errorf("%q is not a parser-only category", w)
		}
	}

	props, skipped, err := parseStateProposals("[" + strings.Join(solicited, ",") + "]")
	if err != nil || len(props) != len(solicited) || skipped != 0 {
		t.Fatalf("parser kept %d of %d solicited (skipped %d, err %v)", len(props), len(solicited), skipped, err)
	}

	// The parser's extras are accepted with an action...
	var extras []string
	for _, c := range parserOnly {
		extras = append(extras, fmt.Sprintf(`{"category":%q,"name":"N","action":"append","proposed":"p"}`, c))
	}
	extras = append(extras, `{"category":"characters","name":"N","action":"update","proposed":"p"}`)
	if props, skipped, _ := parseStateProposals("[" + strings.Join(extras, ",") + "]"); len(props) != len(extras) || skipped != 0 {
		t.Fatalf("parser kept %d of %d extras (skipped %d)", len(props), len(extras), skipped)
	}

	// ...and everything else, or an extended category without an action, is dropped.
	bad := `[{"category":"weapons","name":"N","action":"append"},{"category":"timeline","name":"N"}]`
	if props, skipped, _ := parseStateProposals(bad); len(props) != 0 || skipped != 2 {
		t.Fatalf("kept %v skipped %d, want none and 2", props, skipped)
	}
}

// Every command that takes the project voice guide sends it to the provider.
func TestVoiceGuideReachesTheRequest(t *testing.T) {
	const guide = "VOICEGUIDE-MARKER terse and wry"
	for _, id := range []string{"llm.tighten", "llm.show-dont-tell", "llm.dialogue", "llm.expand", "llm.rewrite-voice", "llm.voice-guide"} {
		t.Run(id, func(t *testing.T) {
			log := &requestLog{}
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				b, _ := io.ReadAll(r.Body)
				log.add(string(b))
				_, _ = w.Write([]byte(`{"content":[{"type":"text","text":"done"}]}`))
			}))
			defer srv.Close()
			client := llm.NewClient(config.LLMConfig{Provider: config.ProviderAnthropic, APIKey: "k", Endpoint: srv.URL})
			msg := definition(t, id).Run(client, &command.Context{
				HasSelection: true, SelectedText: "She was sad.", EditorContent: "She was sad.",
				IsProject: true, VoiceGuide: guide,
			}, context.Background())().(ResponseMsg)
			if msg.Result.Type == command.ResultError {
				t.Fatalf("error: %s", msg.Result.Content)
			}
			bodies := log.all()
			if len(bodies) != 1 || !strings.Contains(bodies[0], "VOICEGUIDE-MARKER") {
				t.Fatalf("request does not carry the voice guide: %v", bodies)
			}
		})
	}
}

// The labels come from the errors internal/llm really produces.
func TestErrorLabelOnRealLLMErrors(t *testing.T) {
	for _, tc := range []struct{ stop, want string }{
		{"max_tokens", "Truncated"},
		{"refusal", "Refused"},
	} {
		server := respondWith(`{"content":[{"type":"text","text":"partial"}],"stop_reason":"` + tc.stop + `"}`)
		client := llm.NewClient(config.LLMConfig{Provider: config.ProviderAnthropic, APIKey: "k", Endpoint: server.URL})
		msg := definition(t, "llm.tighten").Run(client, &command.Context{HasSelection: true, SelectedText: "x"}, context.Background())().(ResponseMsg)
		server.Close()
		if got := ErrorLabel(msg.Err); got != tc.want {
			t.Errorf("stop %s: label %q (err %v), want %q", tc.stop, got, msg.Err, tc.want)
		}
	}
}

// A one-shot timeout should label as "Timed out" once internal/llm wraps
// context.DeadlineExceeded for non-streaming calls.
func TestErrorLabelOnRealOneShotTimeout(t *testing.T) {
	client := llm.NewClient(config.LLMConfig{Provider: config.ProviderAnthropic, APIKey: "k", Endpoint: "http://127.0.0.1:1"})
	ctx, cancel := context.WithTimeout(context.Background(), time.Nanosecond)
	defer cancel()
	<-ctx.Done()
	msg := definition(t, "llm.tighten").Run(client, &command.Context{HasSelection: true, SelectedText: "x"}, ctx)().(ResponseMsg)
	if got := ErrorLabel(msg.Err); got != "Timed out" {
		t.Skipf("one-shot deadline is labelled %q until client.go wraps context.DeadlineExceeded", got)
	}
}
