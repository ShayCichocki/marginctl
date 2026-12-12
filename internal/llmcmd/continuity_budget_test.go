package llmcmd

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/ShayCichocki/marginctl/internal/command"
	"github.com/ShayCichocki/marginctl/internal/config"
	"github.com/ShayCichocki/marginctl/internal/llm"
)

// stateProject writes files (path relative to the project root -> content) and
// returns the project root and the logical-name -> path snapshot the app would
// hand the command.
func stateProject(t *testing.T, files map[string]string) (string, map[string]string) {
	t.Helper()
	root := t.TempDir()
	paths := map[string]string{}
	for rel, content := range files {
		p := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
		paths[strings.TrimSuffix(strings.TrimPrefix(rel, "state/"), ".md")] = p
	}
	return root, paths
}

// requestLog records the bodies of the requests a fake provider receives.
type requestLog struct {
	mu     sync.Mutex
	bodies []string
}

func (l *requestLog) add(b string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.bodies = append(l.bodies, b)
}

func (l *requestLog) all() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return append([]string(nil), l.bodies...)
}

// capturingStream serves a minimal Anthropic stream and records each request body.
func capturingStream(t *testing.T) (*llm.Client, *requestLog) {
	t.Helper()
	log := &requestLog{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		log.add(string(b))
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = fmt.Fprint(w, "data: {\"type\":\"content_block_delta\",\"index\":0,\"delta\":{\"type\":\"text_delta\",\"text\":\"ok\"}}\n\ndata: {\"type\":\"message_stop\"}\n\n")
	}))
	t.Cleanup(srv.Close)
	return llm.NewClient(config.LLMConfig{Provider: config.ProviderAnthropic, APIKey: "k", Endpoint: srv.URL}), log
}

// With a small budget the entries the chapter names are kept, the long unrelated
// one is dropped, and both the stream's prefix and the request say exactly that.
func TestContinuityBudgetKeepsRelevantEntriesAndReportsOmissions(t *testing.T) {
	old := maxContinuityInputTokens
	maxContinuityInputTokens = 1500 + 200
	t.Cleanup(func() { maxContinuityInputTokens = old })

	root, paths := stateProject(t, map[string]string{
		"state/characters/ada.md":    "# Ada\nA cartographer.",
		"state/characters/bo.md":     "# Bo\nA ferryman.",
		"state/locations/filler.md":  "# Filler\n" + strings.Repeat("unrelated lore ", 400),
		"state/locations/harbour.md": "# Harbour\nA cold port.",
	})
	client, log := capturingStream(t)

	ctx := &command.Context{EditorContent: "Ada met Bo at the harbour.", StateFilePaths: paths, ProjectRoot: root}
	start, ok := definition(t, "llm.continuity").Run(client, ctx, context.Background())().(StreamStartMsg)
	if !ok {
		t.Fatal("want a StreamStartMsg")
	}
	drain(start.Ch)

	for _, want := range []string{
		"Continuity context: checked 3 of 4 state entries; budget omissions: locations/filler\n",
		"1 of 4 state entries omitted to fit the context budget",
	} {
		if !strings.Contains(start.Prefix, want) {
			t.Errorf("prefix missing %q:\n%s", want, start.Prefix)
		}
	}
	bodies := log.all()
	if len(bodies) != 1 {
		t.Fatalf("%d requests, want 1", len(bodies))
	}
	for _, kept := range []string{"A cartographer.", "A ferryman.", "A cold port."} {
		if !strings.Contains(bodies[0], kept) {
			t.Errorf("request lacks kept entry text %q", kept)
		}
	}
	if strings.Contains(bodies[0], "unrelated lore") {
		t.Error("request carries the dropped entry")
	}
}

// A bible that fits is sent whole and the prefix reports no omissions.
func TestContinuityWithinBudgetReportsNoOmissions(t *testing.T) {
	root, paths := stateProject(t, map[string]string{"state/characters/ada.md": "# Ada\nA cartographer."})
	client, _ := capturingStream(t)

	start := definition(t, "llm.continuity").Run(client, &command.Context{EditorContent: "Ada.", StateFilePaths: paths, ProjectRoot: root}, context.Background())().(StreamStartMsg)
	drain(start.Ch)
	if start.Prefix != "Continuity context: checked 1 of 1 state entries\n\n" {
		t.Fatalf("prefix = %q", start.Prefix)
	}
}

func TestContinuityWithNoStateFilesIsAnError(t *testing.T) {
	c := llm.NewClient(testConfig())
	msg := definition(t, "llm.continuity").Run(c, &command.Context{}, context.Background())().(ResponseMsg)
	if msg.Result.Type != command.ResultError || !strings.Contains(msg.Result.Content, ":InitState") {
		t.Fatalf("result = %#v", msg.Result)
	}
}

// The state files are read through the contained, symlink-rejecting reader: a
// file or the state directory swapped for a symlink after dispatch is refused
// and nothing is sent.
func TestContinuityRefusesSymlinkedStateFiles(t *testing.T) {
	secret := filepath.Join(t.TempDir(), "secret.md")
	if err := os.WriteFile(secret, []byte("TOP SECRET"), 0o644); err != nil {
		t.Fatal(err)
	}
	client, log := capturingStream(t)
	run := func(t *testing.T, root string, paths map[string]string) ResponseMsg {
		t.Helper()
		msg := definition(t, "llm.continuity").Run(client, &command.Context{EditorContent: "Ada.", StateFilePaths: paths, ProjectRoot: root}, context.Background())()
		resp, ok := msg.(ResponseMsg)
		if !ok {
			t.Fatalf("msg = %T, want a ResponseMsg error", msg)
		}
		return resp
	}

	t.Run("file", func(t *testing.T) {
		root, paths := stateProject(t, map[string]string{"state/characters/ada.md": "x"})
		p := paths["characters/ada"]
		if err := os.Remove(p); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(secret, p); err != nil {
			t.Skip("symlinks unavailable:", err)
		}
		if r := run(t, root, paths); r.Result.Type != command.ResultError || !strings.Contains(r.Result.Content, "characters/ada") {
			t.Fatalf("result = %#v", r.Result)
		}
	})
	t.Run("state directory", func(t *testing.T) {
		root, paths := stateProject(t, map[string]string{"state/characters/ada.md": "x"})
		elsewhere := filepath.Join(t.TempDir(), "elsewhere")
		if err := os.Rename(filepath.Join(root, "state"), elsewhere); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(elsewhere, filepath.Join(root, "state")); err != nil {
			t.Skip("symlinks unavailable:", err)
		}
		if r := run(t, root, paths); r.Result.Type != command.ResultError {
			t.Fatalf("result = %#v", r.Result)
		}
	})
	t.Run("not under a state directory", func(t *testing.T) {
		p := filepath.Join(t.TempDir(), "notes.md")
		if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
		if r := run(t, t.TempDir(), map[string]string{"characters/ada": p}); r.Result.Type != command.ResultError {
			t.Fatalf("result = %#v", r.Result)
		}
	})
	// A category named "state" gives paths shaped <root>/state/state/x.md. The
	// root comes from the context, never from the path's shape, so a symlinked
	// <root>/state is still refused.
	t.Run("category named state under a symlinked state directory", func(t *testing.T) {
		root, paths := stateProject(t, map[string]string{"state/state/x.md": "x"})
		elsewhere := filepath.Join(t.TempDir(), "elsewhere")
		if err := os.Rename(filepath.Join(root, "state"), elsewhere); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(elsewhere, filepath.Join(root, "state")); err != nil {
			t.Skip("symlinks unavailable:", err)
		}
		if r := run(t, root, paths); r.Result.Type != command.ResultError {
			t.Fatalf("result = %#v", r.Result)
		}
	})
	if n := len(log.all()); n != 0 {
		t.Fatalf("%d requests were sent despite refused reads", n)
	}
}
