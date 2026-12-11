package project

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/ShayCichocki/marginctl/internal/fsutil"
	"github.com/ShayCichocki/marginctl/internal/state"
)

func TestScaffoldCreatesAProjectThatOpens(t *testing.T) {
	for _, existing := range []bool{false, true} {
		target := filepath.Join(t.TempDir(), "parent", "novel")
		if existing {
			if err := os.MkdirAll(target, 0755); err != nil {
				t.Fatal(err)
			}
		}
		root, err := Scaffold(target)
		if err != nil {
			t.Fatalf("existing=%v: %v", existing, err)
		}
		if b, err := os.ReadFile(filepath.Join(root, "chapters", FirstChapterName)); err != nil || string(b) != FirstChapterContent {
			t.Fatalf("first chapter = %q, %v", b, err)
		}
		for _, c := range state.Categories() {
			if _, err := os.Stat(filepath.Join(root, "state", c.Path)); err != nil {
				t.Fatalf("state/%s: %v", c.Path, err)
			}
		}
		voice, err := os.ReadFile(filepath.Join(root, "state", filepath.FromSlash(state.VoiceGuidePath)))
		if err != nil || string(voice) != state.DefaultVoiceGuideContent() {
			t.Fatalf("voice guide = %q, %v", voice, err)
		}
		p := New()
		if err := p.Open(root); err != nil {
			t.Fatal(err)
		}
		if !p.IsProject || len(p.ListChapters()) != 1 || p.ListChapters()[0].Title != "Chapter 1" {
			t.Fatalf("opened project = %+v, chapters %+v", p.IsProject, p.ListChapters())
		}
	}
}

func TestScaffoldNeverTouchesExistingWork(t *testing.T) {
	dir := t.TempDir()
	nonEmpty := filepath.Join(dir, "novel")
	if err := os.MkdirAll(filepath.Join(nonEmpty, "chapters"), 0755); err != nil {
		t.Fatal(err)
	}
	mine := filepath.Join(nonEmpty, "chapters", FirstChapterName)
	covWrite(t, mine, "my chapter", 0644)
	file := filepath.Join(dir, "notes.md")
	covWrite(t, file, "notes", 0644)
	for _, target := range []string{nonEmpty, file} {
		before := covSnapshot(t, dir)
		if _, err := Scaffold(target); err == nil {
			t.Fatalf("Scaffold(%s) succeeded over existing work", target)
		}
		covAssertUnchanged(t, dir, before)
	}
}

func TestScaffoldRefusesASymlinkedTarget(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlinks")
	}
	dir := t.TempDir()
	empty := t.TempDir()
	link := filepath.Join(dir, "novel")
	if err := os.Symlink(empty, link); err != nil {
		t.Fatal(err)
	}
	if _, err := Scaffold(link); !errors.Is(err, fsutil.ErrUnsafePath) {
		t.Fatalf("err = %v, want ErrUnsafePath", err)
	}
	if entries, _ := os.ReadDir(empty); len(entries) != 0 {
		t.Fatalf("wrote through the link: %v", entries)
	}
}
