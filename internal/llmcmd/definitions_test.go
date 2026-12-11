package llmcmd

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/ShayCichocki/marginctl/internal/command"
	"github.com/ShayCichocki/marginctl/internal/config"
	"github.com/ShayCichocki/marginctl/internal/llm"
)

// A command that can return a diff must bind its result to the exact buffer
// revision: the app rebinds a BindSource result to the current revision when it is
// shown, which would accept a diff computed against older selection coordinates.
// "Can return a diff" is read from the definition's declared ResultKind, and the
// declaration is itself checked against what each runner really returns.
func TestDiffCommandsBindToTheRevision(t *testing.T) {
	server := respondWith(`{"content":[{"type":"text","text":"[]"}]}`)
	defer server.Close()
	client := llm.NewClient(config.LLMConfig{Provider: config.ProviderAnthropic, APIKey: "k", Endpoint: server.URL})
	_, paths := stateProject(t, map[string]string{"state/characters/ada.md": "# Ada"})
	ctx := &command.Context{
		EditorContent: "Ada walked.", HasSelection: true, SelectedText: "Ada walked.", IsProject: true,
		StateFilePaths: paths,
	}

	defs := Commands()
	if len(defs) == 0 {
		t.Fatal("no commands")
	}
	for _, d := range defs {
		if d.ResultKind == command.ResultNone || d.ResultKind == command.ResultError {
			t.Errorf("%s declares no result kind", d.ID)
		}
		if d.ResultKind == command.ResultDiff && d.Binding != command.BindRevision {
			t.Errorf("%s returns a diff but is bound %v, want BindRevision", d.ID, d.Binding)
		}

		reqCtx, cancel := context.WithCancel(context.Background())
		var got command.ResultType
		switch msg := d.Run(client, ctx, reqCtx)().(type) {
		case ResponseMsg:
			got = msg.Result.Type
		case StreamStartMsg:
			got = command.ResultText
		default:
			t.Errorf("%s returned %T", d.ID, msg)
		}
		cancel()
		if got != d.ResultKind {
			t.Errorf("%s declares %v but returned %v", d.ID, d.ResultKind, got)
		}
	}
}

// Every command checks that the client is configured, in one place, and reports
// the client's own message.
func TestEveryCommandRefusesAnUnconfiguredClient(t *testing.T) {
	client := llm.NewClient(config.LLMConfig{Provider: config.ProviderAnthropic})
	ctx := &command.Context{EditorContent: "text", HasSelection: true, SelectedText: "text", IsProject: true}
	want := client.UnconfiguredMessage(context.Background())
	for _, d := range Commands() {
		msg, ok := d.Run(client, ctx, context.Background())().(ResponseMsg)
		if !ok || msg.Result.Type != command.ResultError || msg.Result.Content != want {
			t.Errorf("%s = %#v, want the unconfigured error %q", d.ID, msg, want)
		}
	}
}

type labelTimeout struct{}

func (labelTimeout) Error() string   { return "slow" }
func (labelTimeout) Is(t error) bool { return t == context.DeadlineExceeded }

func TestErrorLabel(t *testing.T) {
	for _, tc := range []struct {
		err  error
		want string
	}{
		{llm.ErrTruncated, "Truncated"},
		{fmt.Errorf("wrapped: %w", llm.ErrRefused), "Refused"},
		{context.Canceled, "Cancelled"},
		{fmt.Errorf("call: %w", context.DeadlineExceeded), "Timed out"},
		{labelTimeout{}, "Timed out"},
		{llm.ErrStreamProtocol, "Incomplete response"},
		{errors.New("HTTP 500"), "Provider failed"},
	} {
		if got := ErrorLabel(tc.err); got != tc.want {
			t.Errorf("ErrorLabel(%v) = %q, want %q", tc.err, got, tc.want)
		}
	}
}

// A one-shot failure keeps its error: the visible text is unchanged, and the
// kind survives for the app to label.
func TestOneShotErrorsKeepTheirKind(t *testing.T) {
	client := llm.NewClient(config.LLMConfig{Provider: config.ProviderAnthropic, APIKey: "k", Endpoint: "http://127.0.0.1:1"})
	reqCtx, cancel := context.WithCancel(context.Background())
	cancel()
	for _, id := range []string{"llm.tighten", "llm.voice-guide", "llm.extract-state"} {
		msg := definition(t, id).Run(client, &command.Context{
			HasSelection: true, SelectedText: "x", IsProject: true, EditorContent: "x",
		}, reqCtx)().(ResponseMsg)
		if msg.Err == nil || msg.Result.Content != msg.Err.Error() || ErrorLabel(msg.Err) != "Cancelled" {
			t.Errorf("%s: Err = %v, content %q, label %q", id, msg.Err, msg.Result.Content, ErrorLabel(msg.Err))
		}
	}

	server := respondWith(`{"content":[{"type":"text","text":"partial"}],"stop_reason":"refusal"}`)
	defer server.Close()
	client = llm.NewClient(config.LLMConfig{Provider: config.ProviderAnthropic, APIKey: "k", Endpoint: server.URL})
	msg := definition(t, "llm.voice-guide").Run(client, &command.Context{IsProject: true, EditorContent: "x"}, context.Background())().(ResponseMsg)
	if !errors.Is(msg.Err, llm.ErrRefused) || ErrorLabel(msg.Err) != "Refused" {
		t.Fatalf("Err = %v, want ErrRefused", msg.Err)
	}
}

// The extract prompt and the proposal parser share one vocabulary: the prompt
// offers every category and action in the shared lists, the parser keeps exactly
// those with the action the prompt pairs them with, and drops anything else.
func TestExtractPromptAndParserAgree(t *testing.T) {
	system, _ := extractStatePrompt("prose")

	var kept []string
	for _, c := range createCategories {
		kept = append(kept, fmt.Sprintf(`{"category":%q,"name":"N","summary":"s"}`, c))
	}
	for _, c := range appendCategories {
		kept = append(kept, fmt.Sprintf(`{"category":%q,"name":"N","action":"append","proposed":"p"}`, c))
	}
	for _, c := range append(append([]string{}, createCategories...), appendCategories...) {
		if !strings.Contains(system, `"`+c+`"`) {
			t.Errorf("prompt does not offer category %q", c)
		}
	}
	for _, a := range []string{"create", "append"} {
		if !strings.Contains(system, `"`+a+`"`) {
			t.Errorf("prompt does not offer action %q", a)
		}
	}
	// What the prompt does not offer stays out of it.
	if strings.Contains(system, "open_threads") || strings.Contains(system, `"update"`) {
		t.Error("prompt offers a parser-only alias or action")
	}

	props, skipped, err := parseStateProposals("[" + strings.Join(kept, ",") + "]")
	if err != nil || len(props) != len(kept) || skipped != 0 {
		t.Fatalf("parser kept %d of %d (skipped %d, err %v)", len(props), len(kept), skipped, err)
	}

	// Outside the vocabulary, and the extended categories without an action.
	bad := `[{"category":"weapons","name":"N","action":"append"},{"category":"timeline","name":"N"}]`
	if props, skipped, _ := parseStateProposals(bad); len(props) != 0 || skipped != 2 {
		t.Fatalf("kept %v skipped %d, want none and 2", props, skipped)
	}
}
