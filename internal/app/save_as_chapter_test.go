package app

import (
	"path/filepath"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
)

func TestSaveAsInsideChaptersRefreshesChapters(t *testing.T) {
	m, _, _ := pendingModel(t)
	m = update(m, tea.WindowSizeMsg{Width: 140, Height: 40})
	target := filepath.Join(m.project.Root, "chapters", "003_new.md")
	m.editor.SetContent("# Three\n\nalpha beta gamma delta")
	m.editor.Dirty = true
	m.executeCommand("w " + target)
	if m.err != nil {
		t.Fatalf("save-as failed: %v", m.err)
	}
	if !m.project.IsChapter(target) {
		t.Fatal("saved-as file is not a chapter after save-as")
	}
	// Further unsaved edits to it reach compile and word count.
	m.editor.SetContent("# Three\n\nalpha beta gamma delta epsilon zeta")
	m.editor.Dirty = true
	if out := wordCountText(t, m); !strings.Contains(out, "3 chapters") || !strings.Contains(out, "16 words") {
		t.Fatalf("word count missing new chapter:\n%s", out)
	}
	if got := runCompile(t, m, m.project.Root); !strings.Contains(got, "epsilon zeta") {
		t.Fatalf("compile missing new chapter edits:\n%s", got)
	}
}

func TestSaveAsOutsideChaptersIsNotAChapter(t *testing.T) {
	m, _, _ := pendingModel(t)
	target := filepath.Join(m.project.Root, "notes.md")
	m.editor.SetContent("scratch")
	m.editor.Dirty = true
	m.executeCommand("w " + target)
	if m.err != nil || m.project.IsChapter(target) {
		t.Fatalf("err=%v chapter=%v", m.err, m.project.IsChapter(target))
	}
}
