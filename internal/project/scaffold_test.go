package project

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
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

func setScaffoldFault(t *testing.T, f func(step string) error) {
	t.Helper()
	scaffoldFault = f
	t.Cleanup(func() { scaffoldFault = nil })
}

// A scaffold that fails midway removes what it created, so a retry works,
// and keeps a target directory that existed before it ran.
func TestScaffoldFailureRemovesOnlyWhatItCreated(t *testing.T) {
	for _, step := range []string{"chapter", "state"} {
		for _, existing := range []bool{false, true} {
			base := t.TempDir()
			target := filepath.Join(base, "parent", "novel")
			if existing {
				if err := os.MkdirAll(target, 0755); err != nil {
					t.Fatal(err)
				}
			}
			before := covSnapshot(t, base)
			setScaffoldFault(t, func(s string) error {
				if s == step {
					return errors.New("injected " + s)
				}
				return nil
			})
			if _, err := Scaffold(target); err == nil || !strings.Contains(err.Error(), "injected "+step) {
				t.Fatalf("%s/existing=%v: err = %v", step, existing, err)
			}
			covAssertUnchanged(t, base, before)
			scaffoldFault = nil
			if _, err := Scaffold(target); err != nil {
				t.Fatalf("%s/existing=%v: retry: %v", step, existing, err)
			}
		}
	}
}

// Something written into the new project meanwhile is not ours: it stays,
// the directory holding it stays, and the error says what was left.
func TestScaffoldFailureKeepsForeignFilesAndSaysSo(t *testing.T) {
	target := filepath.Join(t.TempDir(), "novel")
	foreign := filepath.Join(target, "state", "characters", "theirs.md")
	setScaffoldFault(t, func(s string) error {
		if s != "state" {
			return nil
		}
		if err := os.WriteFile(foreign, []byte("theirs"), 0644); err != nil {
			return err
		}
		return errors.New("injected state")
	})
	_, err := Scaffold(target)
	if err == nil || !strings.Contains(err.Error(), "could not remove the partial project") {
		t.Fatalf("err = %v", err)
	}
	if b, rerr := os.ReadFile(foreign); rerr != nil || string(b) != "theirs" {
		t.Fatalf("foreign file = %q, %v", b, rerr)
	}
	if fileExistsP(filepath.Join(target, "chapters", FirstChapterName)) {
		t.Fatal("the scaffold's own chapter was left behind")
	}
}

func fileExistsP(p string) bool {
	_, err := os.Lstat(p)
	return err == nil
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
