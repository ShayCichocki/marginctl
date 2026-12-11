package fsutil

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestContainedUnderAcceptsPathsInsideTheSubdirectory(t *testing.T) {
	root, err := CanonicalRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	state := filepath.Join(root, "state")
	if err := os.MkdirAll(filepath.Join(state, "characters"), 0755); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{
		filepath.Join(state, "characters", "new.md"),
		filepath.Join(state, "timeline.md"),
		state,
	} {
		got, err := ContainedUnder(root, "state", p, true)
		if err != nil || got != p {
			t.Fatalf("ContainedUnder(%s) = %q, %v", p, got, err)
		}
	}
	if _, err := ContainedUnder(root, "state", filepath.Join(state, "timeline.md"), false); err == nil {
		t.Fatal("a missing file passed with allowMissing=false")
	}
}

func TestContainedUnderRefusesPathsOutsideTheSubdirectory(t *testing.T) {
	root, err := CanonicalRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root, "state"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root, "chapters"), 0755); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{
		filepath.Join(root, "chapters", "001.md"),
		filepath.Join(root, "state", "..", "chapters", "001.md"),
		filepath.Join(root, "statefile.md"),
		root,
		filepath.Join(t.TempDir(), "x.md"),
	} {
		if _, err := ContainedUnder(root, "state", p, true); !errors.Is(err, ErrUnsafePath) {
			t.Fatalf("ContainedUnder(%s) err = %v, want ErrUnsafePath", p, err)
		}
	}
	for _, sub := range []string{"", "..", "/state", "../state"} {
		if _, err := ContainedUnder(root, sub, filepath.Join(root, "state", "a.md"), true); !errors.Is(err, ErrUnsafePath) {
			t.Fatalf("subdir %q err = %v, want ErrUnsafePath", sub, err)
		}
	}
}

// A symlinked state/ is exactly what ContainedPath(stateDir, ...) cannot see,
// because it never checks its own root. ContainedUnder starts at the project
// root, so it refuses, whether the link leaves the project or points inside it.
func TestContainedUnderRefusesASymlinkedSubdirectory(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlinks")
	}
	root, err := CanonicalRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root, "chapters"), 0755); err != nil {
		t.Fatal(err)
	}
	for _, target := range []string{t.TempDir(), filepath.Join(root, "chapters")} {
		state := filepath.Join(root, "state")
		_ = os.Remove(state)
		if err := os.Symlink(target, state); err != nil {
			t.Fatal(err)
		}
		victim := filepath.Join(state, "timeline.md")
		if err := os.WriteFile(filepath.Join(target, "timeline.md"), []byte("x"), 0644); err != nil {
			t.Fatal(err)
		}
		// The old pattern accepts it: this is the hole ContainedUnder closes.
		if _, err := ContainedPath(state, victim, true); err != nil {
			t.Fatalf("precondition: ContainedPath(stateDir) err = %v", err)
		}
		for _, allowMissing := range []bool{true, false} {
			if _, err := ContainedUnder(root, "state", victim, allowMissing); !errors.Is(err, ErrUnsafePath) {
				t.Fatalf("symlinked state/ -> %s, allowMissing=%v: err = %v, want ErrUnsafePath", target, allowMissing, err)
			}
		}
		if _, err := ContainedUnder(root, "state", filepath.Join(state, "new", "x.md"), true); !errors.Is(err, ErrUnsafePath) {
			t.Fatalf("new path under symlinked state/: err = %v", err)
		}
	}
}
