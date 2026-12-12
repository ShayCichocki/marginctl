package state

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestCreateFixedFileMakesStateDirAndRefusesToReplace(t *testing.T) {
	root := t.TempDir()
	m := New(root)
	path, err := m.CreateFixedFile(StateTimeline, "# Timeline\n\nDay 1\n")
	if err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(filepath.Join(root, "state", "timeline.md")); string(b) != "# Timeline\n\nDay 1\n" || filepath.Base(path) != "timeline.md" {
		t.Fatalf("path=%q content=%q", path, b)
	}
	if _, err := m.CreateFixedFile(StateTimeline, "x"); !errors.Is(err, os.ErrExist) {
		t.Fatalf("second create err = %v, want ErrExist", err)
	}
	if _, err := m.CreateFixedFile(StateCharacter, "x"); err == nil {
		t.Fatal("a directory category is not a fixed file")
	}
}

func TestCreateFixedFileReportsAFailedRescanWithThePath(t *testing.T) {
	m := New(t.TempDir())
	m.SetRescanFault(func() error { return errors.New("boom") })
	path, err := m.CreateFixedFile(StateThreads, "# Open Threads\n\n")
	if path == "" || err == nil {
		t.Fatalf("path=%q err=%v, want both", path, err)
	}
}
