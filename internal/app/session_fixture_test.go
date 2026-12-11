package app

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/ShayCichocki/marginctl/internal/session"
)

// A sessions.json written by the current version restores its left pane: each
// stored label opens its navigator, and an unknown label leaves the outline.
func TestSessionFixtureRestoresTheLeftPane(t *testing.T) {
	for label, title := range map[string]string{"outline": "OUTLINE", "project": "CHAPTERS", "state": "STATE", "bogus": "OUTLINE"} {
		t.Setenv("XDG_CONFIG_HOME", t.TempDir())
		root, ch1, _ := newTestProject(t)
		fixture := `{"` + jsonEscape(t, root) + `": {"file": "` + jsonEscape(t, ch1) + `", "cursor_row": 2, "cursor_col": 3,
			"left_pane": "` + label + `", "left_visible": true, "nav_width": 30, "results_width": 50,
			"modified": "2026-11-01T10:00:00Z"}}`
		if err := os.MkdirAll(filepath.Dir(session.Path()), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(session.Path(), []byte(fixture), 0o600); err != nil {
			t.Fatal(err)
		}
		m := New()
		if err := m.OpenPath(root); err != nil {
			t.Fatal(err)
		}
		m = update(m, tea.WindowSizeMsg{Width: 120, Height: 30})
		if m.navWidth != 30 || m.resultsWidth != 50 || !m.leftPaneVisible {
			t.Fatalf("%s: layout not restored: nav=%d results=%d visible=%v", label, m.navWidth, m.resultsWidth, m.leftPaneVisible)
		}
		if v := m.View(); !strings.Contains(v, title) {
			t.Fatalf("%s: the %s navigator is not shown:\n%s", label, title, v)
		}
		if row, col := m.editor.CursorPosition(); row != 2 || col != 3 {
			t.Fatalf("%s: cursor = %d:%d", label, row, col)
		}

		// Saving writes the label back in the same format.
		m.saveSession()
		e, ok := session.Load(root)
		want := label
		if label == "bogus" {
			want = "outline"
		}
		if !ok || e.LeftPane != want {
			t.Fatalf("%s: saved left_pane = %q, want %q", label, e.LeftPane, want)
		}
	}
}

func jsonEscape(t *testing.T, s string) string {
	t.Helper()
	b, err := json.Marshal(s)
	if err != nil {
		t.Fatal(err)
	}
	return string(b[1 : len(b)-1])
}
