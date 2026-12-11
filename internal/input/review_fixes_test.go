package input

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/rivo/uniseg"
)

func TestDeleteRejoiningClustersKeepsCursorOnBoundary(t *testing.T) {
	m := New()
	m.SetWidth(20)
	m.SetValue("\U0001F1EBx\U0001F1F7") // regional indicators F, x, R
	m.Update(keyType(tea.KeyHome))
	m.Update(keyType(tea.KeyRight))
	m.Update(keyType(tea.KeyDelete))
	if want := clusterN(m.Value()); len(m.clusters) != want || want != 1 {
		t.Fatalf("model has %d clusters for %q, want %d (1)", len(m.clusters), m.Value(), want)
	}
	if m.Cursor() != 1 {
		t.Fatalf("cursor %d, want 1 (after the flag)", m.Cursor())
	}
}

func TestBackspaceInScrolledLineKeepsTextVisible(t *testing.T) {
	m := New()
	m.SetWidth(6)
	m.SetValue("0123456789abcdef")
	for i := 0; i < 12; i++ {
		m.Update(keyType(tea.KeyBackspace))
		v := m.View()
		if uniseg.StringWidth(v) > 6 {
			t.Fatalf("after %d backspaces view %q too wide", i+1, v)
		}
		val := m.Value()
		if len(val) >= 2 && !strings.Contains(v, val[len(val)-2:]) {
			t.Fatalf("after %d backspaces view %q lost the text before the caret (%q)", i+1, v, val)
		}
	}
}

func pathModel(names ...string) Model {
	var es []fakeEntry
	for _, n := range names {
		es = append(es, fakeEntry{name: n})
	}
	m := New()
	m.SetReadDir(fakeFS(map[string][]fakeEntry{"/w": es}))
	m.SetValue("/w/be")
	return m
}

func TestCompletePathCycles(t *testing.T) {
	want := []string{"/w/beta.md", "/w/beta.md.bak", "/w/betty.md"}
	m := pathModel("beta.md", "betty.md", "beta.md.bak", "other")
	for i := 0; i < 7; i++ {
		if !m.CompletePath() || m.Value() != want[i%3] {
			t.Fatalf("tab %d: %q, want %q", i+1, m.Value(), want[i%3])
		}
	}
	m = pathModel("beta.md", "betty.md", "beta.md.bak")
	m.CompletePathDirection(true)
	if m.Value() != "/w/betty.md" {
		t.Fatalf("shift+tab first: %q", m.Value())
	}
	m.CompletePathDirection(true)
	if m.Value() != "/w/beta.md.bak" {
		t.Fatalf("shift+tab second: %q", m.Value())
	}
	m.CompletePath()
	if m.Value() != "/w/betty.md" {
		t.Fatalf("tab after shift+tab: %q", m.Value())
	}
}

func TestCompletePathEditEndsCycle(t *testing.T) {
	m := pathModel("beta.md", "betty.md", "bear")
	m.CompletePath()
	if m.Value() != "/w/bear" {
		t.Fatalf("first: %q", m.Value())
	}
	// Retype a prefix: the cycle must restart from fresh matches, not continue.
	m.Update(keyType(tea.KeyBackspace))
	m.Update(keyType(tea.KeyBackspace))
	m.Update(keyRunes("t"))
	if !m.CompletePath() || m.Value() != "/w/beta.md" {
		t.Fatalf("after edit: %q", m.Value())
	}
}

// A second Tab on a lone directory match descends into it instead of
// re-offering the directory.
func TestCompletePathDescendsIntoLoneDirectory(t *testing.T) {
	m := New()
	m.SetReadDir(fakeFS(map[string][]fakeEntry{
		"/w":          {{"chapters", true}, {"notes.md", false}},
		"/w/chapters": {{"001_one.md", false}, {"002_two.md", false}},
	}))
	m.SetValue("/w/ch")
	if !m.CompletePath() || m.Value() != "/w/chapters/" {
		t.Fatalf("first tab: %q, want /w/chapters/", m.Value())
	}
	if !m.CompletePath() || m.Value() != "/w/chapters/001_one.md" {
		t.Fatalf("second tab: %q, want /w/chapters/001_one.md", m.Value())
	}
}
