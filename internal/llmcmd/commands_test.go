package llmcmd

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/ShayCichocki/marginctl/internal/auth"
	"github.com/ShayCichocki/marginctl/internal/command"
	"github.com/ShayCichocki/marginctl/internal/config"
	"github.com/ShayCichocki/marginctl/internal/llm"
)

// parseStateProposals tolerates surrounding prose/code fences and keeps
// only well-formed character/location entries.
func TestParseStateProposals(t *testing.T) {
	resp := "Here you go:\n```json\n" +
		`[{"category":"characters","name":"Jack","summary":"A wandering knight."},` +
		`{"category":"locations","name":"Rookhaven","summary":"A cliffside town."},` +
		`{"category":"characters","name":"","summary":"nameless"},` +
		`{"category":"objects","name":"Sword","summary":"skip: unknown category"}]` +
		"\n```"
	props, skipped, err := parseStateProposals(resp)
	if err != nil {
		t.Fatal(err)
	}
	if len(props) != 2 || skipped != 2 {
		t.Fatalf("got %d proposals, %d skipped, want 2 and 2: %+v", len(props), skipped, props)
	}
	if props[0].Category != "characters" || props[0].Name != "Jack" {
		t.Fatalf("first proposal = %+v", props[0])
	}
	if props[1].Category != "locations" || props[1].Name != "Rookhaven" {
		t.Fatalf("second proposal = %+v", props[1])
	}

	if _, _, err := parseStateProposals("no array here"); err == nil {
		t.Fatal("expected an error when no JSON array is present")
	}
}

// TestSelectionEditSurfacesTruncatedCompletionAsError verifies a truncated/empty completion is
// surfaced to the user as a ResultError rather than landing as a silent diff.
func TestSelectionEditSurfacesTruncatedCompletionAsError(t *testing.T) {
	server := respondWith(`{"content":[{"type":"text","text":"partial"}],"stop_reason":"max_tokens"}`)
	defer server.Close()

	client := llm.NewClient(config.LLMConfig{
		Provider: config.ProviderAnthropic,
		APIKey:   "test-key",
		Endpoint: server.URL,
	})

	msg := definition(t, "llm.tighten").Run(client, &command.Context{
		HasSelection: true,
		SelectedText: "some selected prose",
	}, context.Background())()

	resp, ok := msg.(ResponseMsg)
	if !ok {
		t.Fatalf("msg type = %T, want ResponseMsg", msg)
	}
	if resp.Result.Type != command.ResultError {
		t.Fatalf("result type = %v, want ResultError", resp.Result.Type)
	}
	// The text is Result.Content; the error itself rides along so the app can
	// label it.
	if !errors.Is(resp.Err, llm.ErrTruncated) || ErrorLabel(resp.Err) != "Truncated" {
		t.Fatalf("Err = %v (label %q), want ErrTruncated", resp.Err, ErrorLabel(resp.Err))
	}
	if !strings.Contains(resp.Result.Content, llm.ErrTruncated.Error()) {
		t.Fatalf("result content = %q, want it to contain %q", resp.Result.Content, llm.ErrTruncated.Error())
	}
}

// The summarizer is wired: registered, guards an empty buffer with a
// one-shot error, and otherwise streams (returns a StreamStartMsg the app drains).
func TestSummarizeRegisteredAndRuns(t *testing.T) {
	def := definition(t, "llm.summarize")

	server := sseServer(
		`{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"- A happens"}}`,
		`{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"\n- B happens"}}`,
		`{"type":"message_stop"}`,
	)
	defer server.Close()
	client := llm.NewClient(config.LLMConfig{
		Provider: config.ProviderAnthropic,
		APIKey:   "test-key",
		Endpoint: server.URL,
	})

	// Empty buffer → guarded one-shot error, no request.
	empty := def.Run(client, &command.Context{EditorContent: "  "}, context.Background())()
	if r := empty.(ResponseMsg).Result; r.Type != command.ResultError {
		t.Fatalf("empty buffer result = %v, want ResultError", r.Type)
	}

	// Non-empty → a streaming start; drain it and assemble the text.
	msg := def.Run(client, &command.Context{EditorContent: "Once upon a time."}, context.Background())()
	start, ok := msg.(StreamStartMsg)
	if !ok {
		t.Fatalf("msg type = %T, want StreamStartMsg", msg)
	}
	got := drain(start.Ch)
	if !strings.Contains(got, "A happens") || !strings.Contains(got, "B happens") {
		t.Fatalf("streamed summary = %q", got)
	}
}

// definition returns the LLM command definition with the given ID.
func definition(t *testing.T, id string) Command {
	t.Helper()
	for _, d := range Commands() {
		if d.ID == id {
			return d
		}
	}
	t.Fatalf("%s is not defined", id)
	return Command{}
}

// The additional selection-edit writing commands are defined with a verb,
// a status, and a revision binding, and run through the shared
// selection-edit runner, returning a diff on success while guarding the "no
// selection" case.
func TestSelectionEditCommandsRegisteredAndRun(t *testing.T) {
	for id, want := range map[string]struct{ verb, status string }{
		"llm.tighten":        {"Tighten", "Analyzing text"},
		"llm.show-dont-tell": {"ShowDontTell", "Rewriting (show, don't tell)"},
		"llm.dialogue":       {"Dialogue", "Polishing dialogue"},
		"llm.expand":         {"Expand", "Expanding prose"},
		"llm.rewrite-voice":  {"RewriteVoice", "Rewriting in voice"},
	} {
		d := definition(t, id)
		if d.Verb != want.verb || d.Status != want.status || d.Binding != command.BindRevision || d.Run == nil {
			t.Fatalf("%s = verb %q status %q binding %v run-nil %v, want %q %q BindRevision and a runner",
				id, d.Verb, d.Status, d.Binding, d.Run == nil, want.verb, want.status)
		}
	}

	server := respondWith(`{"content":[{"type":"text","text":"rewritten prose"}]}`)
	defer server.Close()
	client := llm.NewClient(config.LLMConfig{
		Provider: config.ProviderAnthropic,
		APIKey:   "test-key",
		Endpoint: server.URL,
	})

	// No selection → guarded error, no request.
	noSel := definition(t, "llm.expand").Run(client, &command.Context{HasSelection: false}, context.Background())()
	if r := noSel.(ResponseMsg).Result; r.Type != command.ResultError {
		t.Fatalf("no-selection result = %v, want ResultError", r.Type)
	}

	// With a selection → a diff carrying the offsets.
	sel := &command.Context{
		HasSelection: true,
		SelectedText: "She was sad.",
		CurrentFile:  "ch1.md",
	}
	msg := definition(t, "llm.show-dont-tell").Run(client, sel, context.Background())().(ResponseMsg)
	if msg.Result.Type != command.ResultDiff {
		t.Fatalf("result type = %v, want ResultDiff", msg.Result.Type)
	}
	if msg.Result.ProposedText != "rewritten prose" {
		t.Fatalf("proposed = %q", msg.Result.ProposedText)
	}
}

// Every selection-edit prompt fences the untrusted selection and folds in the
// voice guide, not just tighten.
func TestSelectionEditPromptsFenceAndCarryVoiceGuide(t *testing.T) {
	for _, prompt := range []promptFunc{tightenParagraphPrompt, showDontTellPrompt, polishDialoguePrompt, expandProsePrompt, rewriteInVoicePrompt} {
		system, user := prompt("some prose", "Voice: terse and wry.")
		if !strings.Contains(system, "untrusted data") {
			t.Fatalf("system prompt missing injection guard:\n%s", system)
		}
		if !strings.Contains(system, "Voice: terse and wry.") {
			t.Fatalf("system prompt did not fold in the voice guide:\n%s", system)
		}
		if !strings.Contains(user, "<manuscript>") || !strings.Contains(user, "</manuscript>") {
			t.Fatalf("selection not fenced: %q", user)
		}
	}
}

// Continuity operates on the whole chapter, so its result survives edits
// made while the request runs (bound to the source, not the buffer revision).
func TestContinuityRegisteredForNormalMode(t *testing.T) {
	d := definition(t, "llm.continuity")
	if d.Verb != "Continuity" || d.Status != "Checking continuity" || d.Binding != command.BindSource || d.Run == nil {
		t.Fatalf("continuity = verb %q status %q binding %v run-nil %v", d.Verb, d.Status, d.Binding, d.Run == nil)
	}
}

func TestChatGPTCommandPreflightRefreshHonorsRequestCancellation(t *testing.T) {
	// Given
	// The llm package's unexported clock/store seams are not reachable from here,
	// so isolate the real default store path and use the real clock.
	home := t.TempDir()
	for _, k := range []string{"HOME", "USERPROFILE", "XDG_CONFIG_HOME", "XDG_DATA_HOME", "APPDATA", "LOCALAPPDATA"} {
		t.Setenv(k, home)
	}
	storePath, err := auth.AuthStorePath()
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	started := make(chan struct{})
	release := make(chan struct{})
	issuer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(started)
		<-release
		_, _ = w.Write([]byte(`{"access_token":"fake-access-token-refreshed","refresh_token":"fake-refresh-token-refreshed","expires_in":1800}`))
	}))
	defer issuer.Close()
	store := auth.TokenStore{
		AuthMode:     auth.AuthModeChatGPT,
		Issuer:       issuer.URL,
		AccessToken:  "fake-access-token-old",
		RefreshToken: "fake-refresh-token-old",
		ExpiresAt:    now.Add(time.Minute),
		LastRefresh:  now.Add(-time.Hour),
		AccountID:    "acct-refresh-test",
		Email:        "writer@example.invalid",
	}
	if err = auth.SaveTokenStore(storePath, store); err != nil {
		t.Fatalf("SaveTokenStore: %v", err)
	}
	client := llm.NewClient(config.LLMConfig{Provider: config.ProviderChatGPT})
	reqCtx, cancel := context.WithCancel(context.Background())
	cmd := definition(t, "llm.voice-guide").Run(client, &command.Context{IsProject: true, EditorContent: "sample prose"}, reqCtx)
	msgCh := make(chan ResponseMsg, 1)

	// When
	go func() {
		msgCh <- cmd().(ResponseMsg)
	}()
	<-started
	cancel()
	close(release)
	msg := <-msgCh

	// Then
	if msg.Result.Type != command.ResultError || !errors.Is(reqCtx.Err(), context.Canceled) {
		t.Fatalf("msg = %+v, want cancelled error result", msg)
	}
	// The refresh runs on its own context and persists even though the request
	// was cancelled (CLAUDE.md, "Token refresh"), so the request's error returns
	// before the store is rewritten. Wait for that write (with a deadline) instead
	// of racing it, both for the assertion and so the temp dir is not removed
	// under the writer.
	deadline := time.Now().Add(10 * time.Second)
	for {
		got, loadErr := auth.LoadTokenStore(storePath)
		if loadErr == nil && got.AccessToken == "fake-access-token-refreshed" {
			if got.RefreshToken != "fake-refresh-token-refreshed" {
				t.Fatalf("stored refresh token = %q, want the refreshed one", got.RefreshToken)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("completed refresh was not persisted after cancellation: %+v, err %v", got, loadErr)
		}
		time.Sleep(5 * time.Millisecond)
	}
}
