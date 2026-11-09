package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
)

func lastViewRow(m Model) string {
	rows := strings.Split(stripANSI(m.View()), "\n")
	for i := len(rows) - 1; i >= 0; i-- {
		if strings.TrimSpace(rows[i]) != "" {
			return rows[i]
		}
	}
	return ""
}

func TestOpenPathRestoresInterruptedRenumber(t *testing.T) {
	root, ch1, ch2 := newTestProject(t)
	dir := filepath.Dir(ch1)
	if err := os.Rename(ch1, filepath.Join(dir, ".marginctl-order-0-001_chapter_1.md")); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(ch2, filepath.Join(dir, ".marginctl-order-1-002_chapter_2.md")); err != nil {
		t.Fatal(err)
	}

	m := New()
	if err := m.OpenPath(root); err != nil {
		t.Fatalf("OpenPath: %v", err)
	}
	m = update(m, tea.WindowSizeMsg{Width: 140, Height: 40})

	if got := len(m.project.ListChapters()); got != 2 {
		t.Fatalf("project has %d chapters, want 2", got)
	}
	if nav := stripANSI(m.projectnav.View()); !strings.Contains(nav, "Chapter 2") {
		t.Fatalf("project navigator does not list the restored chapters:\n%s", nav)
	}
	if m.project.CurrentFile != ch1 {
		t.Fatalf("CurrentFile = %q, want %q", m.project.CurrentFile, ch1)
	}
	if b, err := os.ReadFile(ch2); err != nil || string(b) != "# Chapter 2\n\nWorld" {
		t.Fatalf("chapter 2 = %q, %v", b, err)
	}
	if row := lastViewRow(m); !strings.Contains(row, "Restored 2 chapter") {
		t.Fatalf("last row = %q, want the restore notice", row)
	}
}

func TestOpenPathReportsConflictingLeftover(t *testing.T) {
	root, ch1, ch2 := newTestProject(t)
	dir := filepath.Dir(ch1)
	staged := filepath.Join(dir, ".marginctl-order-1-002_chapter_2.md")
	if err := os.WriteFile(staged, []byte("OLD TEXT"), 0644); err != nil {
		t.Fatal(err)
	}

	m := New()
	if err := m.OpenPath(root); err != nil {
		t.Fatalf("OpenPath: %v", err)
	}
	m = update(m, tea.WindowSizeMsg{Width: 140, Height: 40})

	if b, _ := os.ReadFile(staged); string(b) != "OLD TEXT" {
		t.Fatalf("staged leftover changed: %q", b)
	}
	if b, _ := os.ReadFile(ch2); string(b) != "# Chapter 2\n\nWorld" {
		t.Fatalf("chapter 2 changed: %q", b)
	}
	if row := lastViewRow(m); !strings.Contains(row, "kept under temporary names") {
		t.Fatalf("last row = %q, want the leftover notice", row)
	}
	// The summary outlives the transient notice: it stays until acknowledged.
	m.clearNotice()
	if row := lastViewRow(m); !strings.Contains(row, "kept under temporary names") {
		t.Fatalf("after the notice cleared, last row = %q, want the leftover notice", row)
	}
	m.executeCommand("notifications")
	out := stripANSI(m.View())
	if !strings.Contains(out, ".marginctl-order-1-002_chapter_2.md") {
		t.Fatalf(":notifications does not name the leftover:\n%s", out)
	}
	// The message also says what to do about it.
	for _, want := range []string{"rename it to a chapter name", "reopen"} {
		if !strings.Contains(out, want) {
			t.Fatalf(":notifications does not tell the user to %s:\n%s", want, out)
		}
	}
}

func TestRefreshRestoresLeftoverAndNotifiesOnce(t *testing.T) {
	m, _, ch2 := openTestModel(t)
	m = update(m, tea.WindowSizeMsg{Width: 140, Height: 40})
	dir := filepath.Dir(ch2)
	staged := filepath.Join(dir, ".marginctl-order-1-002_chapter_2.md")
	if err := os.Rename(ch2, staged); err != nil {
		t.Fatal(err)
	}

	m.executeCommand("ShowChapters")
	if b, err := os.ReadFile(ch2); err != nil || string(b) != "# Chapter 2\n\nWorld" {
		t.Fatalf("chapter 2 not restored: %q, %v", b, err)
	}
	if got := len(m.project.ListChapters()); got != 2 {
		t.Fatalf("project has %d chapters, want 2", got)
	}
	if row := lastViewRow(m); !strings.Contains(row, "Restored 1 chapter") {
		t.Fatalf("last row = %q, want the restore notice", row)
	}

	// A conflicting leftover is reported once, however often the pane refreshes.
	conflict := filepath.Join(dir, ".marginctl-order-0-001_chapter_1.md")
	if err := os.WriteFile(conflict, []byte("OLD"), 0644); err != nil {
		t.Fatal(err)
	}
	before := m.notifications.Count()
	m.executeCommand("ShowChapters")
	m.executeCommand("ShowChapters")
	if got := m.notifications.Count() - before; got != 1 {
		t.Fatalf("notifications grew by %d across two refreshes, want 1", got)
	}
	if b, _ := os.ReadFile(conflict); string(b) != "OLD" {
		t.Fatalf("conflicting leftover changed: %q", b)
	}
}
