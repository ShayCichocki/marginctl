package app

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/ShayCichocki/marginctl/internal/command"
)

// Marking the current file must read a title only for a listed chapter. A
// state file or loose file that was swapped for a FIFO would otherwise block
// the UI goroutine in os.Open.
func TestMarkCurrentChapterDoesNotOpenNonChapterPaths(t *testing.T) {
	m, _, _ := openTestModel(t)
	fifo := filepath.Join(t.TempDir(), "timeline.md")
	if err := syscall.Mkfifo(fifo, 0o600); err != nil {
		t.Skipf("mkfifo unavailable: %v", err)
	}
	done := make(chan struct{})
	go func() {
		m.markCurrentChapter(fifo)
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		// Unblock the stuck open so the goroutine can exit.
		if f, err := openWriteNonblock(fifo); err == nil {
			_ = f.Close()
		}
		t.Fatal("markCurrentChapter blocked opening a non-chapter path")
	}
}

// Navigator motion only moves the selection: with a dirty buffer, j/k/g/G in
// the project pane and in the state pane leave the buffer, current file, and
// dirty flag alone.
func TestNavigatorMotionLeavesDirtyBufferUntouched(t *testing.T) {
	for _, pane := range []command.Pane{command.PaneProject, command.PaneState} {
		m, ch1, _ := openTestModel(t)
		m = update(m, tea.WindowSizeMsg{Width: 120, Height: 30})
		m = dirtyEditor(t, m)
		m = update(m, tea.KeyMsg{Type: tea.KeyEscape})
		content, dirty := m.editor.Content(), m.editor.Dirty
		m.showPane(pane)
		if m.focus != FocusLeftPane {
			t.Fatalf("pane %v did not take focus", pane)
		}
		for _, k := range []string{"j", "j", "k", "G", "g", "down", "up"} {
			if k == "down" || k == "up" {
				m = update(m, tea.KeyMsg{Type: map[string]tea.KeyType{"down": tea.KeyDown, "up": tea.KeyUp}[k]})
			} else {
				m = update(m, keyRunes(k))
			}
			if m.editor.Content() != content || m.project.CurrentFile != ch1 || m.editor.Dirty != dirty {
				t.Fatalf("pane %v key %q changed the buffer, file, or dirty flag", pane, k)
			}
		}
	}
}

func openWriteNonblock(path string) (*os.File, error) {
	return os.OpenFile(path, os.O_WRONLY|syscall.O_NONBLOCK, 0)
}
