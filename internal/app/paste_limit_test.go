package app

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
)

// runAll runs cmd, flattening batches, and feeds every message back through
// Update.
func runAll(m Model, cmd tea.Cmd) Model {
	if cmd == nil {
		return m
	}
	msg := cmd()
	if batch, ok := msg.(tea.BatchMsg); ok {
		for _, c := range batch {
			m = runAll(m, c)
		}
		return m
	}
	if msg == nil {
		return m
	}
	m, next := updateCmd(m, msg)
	_ = next // follow-ups (timers) are not run
	return m
}

// A counted paste the editor refuses as too large is reported, with the limit
// in human units, instead of silently doing nothing.
func TestRefusedLargePasteIsReported(t *testing.T) {
	m := sizedModel(t)
	m.editor.SetContent(strings.Repeat("x", 2<<20)) // one 2 MiB line
	m, cmd := updateCmd(m, keyRunes("y"))
	m = runAll(m, cmd)
	m, cmd = updateCmd(m, keyRunes("y"))
	m = runAll(m, cmd)
	before := m.editor.Content()
	for _, k := range []string{"3", "3", "p"} {
		m, cmd = updateCmd(m, keyRunes(k))
		m = runAll(m, cmd)
	}
	if m.editor.Content() != before {
		t.Fatal("the refused paste changed the buffer")
	}
	v := m.View()
	if !strings.Contains(v, "Paste refused") || !strings.Contains(v, "32 MiB limit") {
		t.Fatalf("no paste-refused notice:\n%s", lastRow(v))
	}
}

func TestHumanBytes(t *testing.T) {
	for n, want := range map[int]string{512: "512 B", 32 << 20: "32 MiB", 66<<20 + 1<<19: "66.5 MiB", 3 << 30: "3 GiB"} {
		if got := humanBytes(n); got != want {
			t.Errorf("humanBytes(%d) = %q, want %q", n, got, want)
		}
	}
}
