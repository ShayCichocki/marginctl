package fsutil

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestResolveUserFileFollowsLinkChains(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlinks")
	}
	dir := t.TempDir()
	final := filepath.Join(dir, "repo", "config.toml")
	if err := os.MkdirAll(filepath.Dir(final), 0755); err != nil {
		t.Fatal(err)
	}
	covWrite(t, final, "x", 0600)
	mid := filepath.Join(dir, "mid.toml")
	if err := os.Symlink("repo/config.toml", mid); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "config.toml")
	if err := os.Symlink(mid, link); err != nil {
		t.Fatal(err)
	}
	for in, want := range map[string]string{link: final, final: final, filepath.Join(dir, "new.toml"): filepath.Join(dir, "new.toml")} {
		got, err := ResolveUserFile(in)
		if err != nil || got != want {
			t.Fatalf("ResolveUserFile(%s) = %q, %v; want %q", in, got, err, want)
		}
	}
	// A dangling link names the file to create.
	dangling := filepath.Join(dir, "dangling.toml")
	if err := os.Symlink("repo/missing.toml", dangling); err != nil {
		t.Fatal(err)
	}
	if err := WriteUserFilePrivate(dangling, []byte("new")); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "repo", "missing.toml")); string(b) != "new" {
		t.Fatalf("dangling target = %q", b)
	}
	if info, _ := os.Lstat(dangling); info.Mode()&os.ModeSymlink == 0 {
		t.Fatal("dangling link replaced")
	}
}

func TestResolveUserFileRefusesLoopsAndDirectories(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlinks")
	}
	dir := t.TempDir()
	a, b := filepath.Join(dir, "a"), filepath.Join(dir, "b")
	if err := os.Symlink(b, a); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(a, b); err != nil {
		t.Fatal(err)
	}
	if _, err := ResolveUserFile(a); err == nil {
		t.Fatal("a symlink loop resolved")
	}
	toDir := filepath.Join(dir, "todir")
	if err := os.Symlink(t.TempDir(), toDir); err != nil {
		t.Fatal(err)
	}
	if err := WriteUserFilePrivate(toDir, []byte("x")); err == nil {
		t.Fatal("wrote over a directory")
	}
}
