package app

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/ShayCichocki/marginctl/internal/fsutil"
	"github.com/ShayCichocki/marginctl/internal/session"
)

// failDirSyncs makes every directory sync fail for the rest of the test.
func failDirSyncs(t *testing.T) {
	t.Helper()
	t.Cleanup(fsutil.SetSyncDirForTesting(func(string) error { return errors.New("injected sync failure") }))
}

// A chapter move whose directory sync fails has still moved the files. The
// buffer, session, and navigator must follow it, and the user is warned that
// the move was not confirmed on disk.
func TestChapterMoveWithAFailedSyncStillFollowsTheMove(t *testing.T) {
	t.Run("rename", func(t *testing.T) {
		m, root, ch1, _ := lifecycleModel(t)
		m = update(m, tea.WindowSizeMsg{Width: 160, Height: 40})
		want := m.editor.Content()
		failDirSyncs(t)
		m.executeCommand("ChapterRename Fresh")
		newPath := filepath.Join(root, "chapters", "001_Fresh.md")
		if fileExists(ch1) || !fileExists(newPath) {
			t.Fatalf("disk: old=%v new=%v", fileExists(ch1), fileExists(newPath))
		}
		if m.project.CurrentFile != newPath || m.editor.Content() != want {
			t.Fatalf("buffer on %q", m.project.CurrentFile)
		}
		if e, ok := session.Load(m.sessionKey()); !ok || e.File != newPath {
			t.Fatalf("session file = %q, %v", e.File, ok)
		}
		assertMoveWarning(t, m)
		if chs := m.project.ListChapters(); len(chs) == 0 || chs[0].Path != newPath {
			t.Fatalf("chapter list = %+v", chs)
		}
	})
	for _, verb := range []string{"ChapterArchive", "ChapterTrash"} {
		t.Run(verb, func(t *testing.T) {
			m, _, ch1, _ := lifecycleModel(t)
			m = update(m, tea.WindowSizeMsg{Width: 160, Height: 40})
			failDirSyncs(t)
			m.executeCommand(verb)
			if fileExists(ch1) {
				t.Fatal("chapter not moved")
			}
			if m.project.CurrentFile != "" {
				t.Fatalf("buffer still on %q", m.project.CurrentFile)
			}
			if e, ok := session.Load(m.sessionKey()); ok && e.File != "" {
				t.Fatalf("session still names %q", e.File)
			}
			assertMoveWarning(t, m)
		})
	}
	t.Run("restore", func(t *testing.T) {
		m, root, ch1, _ := lifecycleModel(t)
		m = update(m, tea.WindowSizeMsg{Width: 160, Height: 40})
		m.executeCommand("ChapterArchive")
		if m.err != nil || fileExists(ch1) {
			t.Fatalf("archive: %v", m.err)
		}
		failDirSyncs(t)
		m.executeCommand("ChapterRestore archive/" + filepath.Base(ch1))
		if !fileExists(ch1) || fileExists(filepath.Join(root, "archive", filepath.Base(ch1))) {
			t.Fatal("chapter not restored on disk")
		}
		found := false
		for _, c := range m.project.ListChapters() {
			found = found || c.Path == ch1
		}
		if !found {
			t.Fatal("restored chapter missing from the chapter list")
		}
		assertMoveWarning(t, m)
	})
}

func assertMoveWarning(t *testing.T, m Model) {
	t.Helper()
	if m.err != nil {
		t.Fatalf("move reported as failed: %v", m.err)
	}
	if view := m.View(); !strings.Contains(view, "not confirmed on disk") {
		t.Fatalf("no durability warning in view:\n%s", view)
	}
	n, ok := m.notifications.Current()
	if !ok || !strings.Contains(n.Details, "could not be synced") {
		t.Fatalf("notification = %+v, %v", n, ok)
	}
}
