package fsutil

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

// recordSyncs replaces the directory sync for one test and returns the
// directories synced, in order. failWith, when non-nil, fails every sync.
func recordSyncs(t *testing.T, failWith error) *[]string {
	t.Helper()
	var synced []string
	prev := syncDir
	syncDir = func(dir string) error {
		synced = append(synced, filepath.Clean(dir))
		if failWith != nil {
			return failWith
		}
		return SyncDir(dir)
	}
	t.Cleanup(func() { syncDir = prev })
	return &synced
}

func TestRenameNoReplaceSyncsBothDirectories(t *testing.T) {
	root := t.TempDir()
	src, dst := filepath.Join(root, "chapters"), filepath.Join(root, "archive")
	for _, d := range []string{src, dst} {
		if err := os.Mkdir(d, 0755); err != nil {
			t.Fatal(err)
		}
	}
	from, to := filepath.Join(src, "a.md"), filepath.Join(dst, "a.md")
	covWrite(t, from, "body", 0644)
	synced := recordSyncs(t, nil)
	if err := RenameNoReplace(from, to); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(to); string(b) != "body" {
		t.Fatalf("destination = %q", b)
	}
	want := []string{filepath.Clean(dst), filepath.Clean(src)}
	if len(*synced) != 2 || (*synced)[0] != want[0] || (*synced)[1] != want[1] {
		t.Fatalf("synced %v, want %v", *synced, want)
	}
}

func TestRenameNoReplaceRefusesAnyExistingDestination(t *testing.T) {
	dir := t.TempDir()
	from := filepath.Join(dir, "a.md")
	covWrite(t, from, "a", 0644)
	// A dangling symlink still occupies the name.
	to := filepath.Join(dir, "b.md")
	if err := os.Symlink(filepath.Join(dir, "missing"), to); err != nil {
		t.Skip("symlinks unsupported")
	}
	err := RenameNoReplace(from, to)
	if !errors.Is(err, os.ErrExist) || Renamed(err) {
		t.Fatalf("RenameNoReplace onto a dangling symlink = %v", err)
	}
	if b, _ := os.ReadFile(from); string(b) != "a" {
		t.Fatalf("source changed: %q", b)
	}
}

func TestRenameNoReplaceSyncFailureStillReportsTheMove(t *testing.T) {
	dir := t.TempDir()
	from, to := filepath.Join(dir, "a.md"), filepath.Join(dir, "b.md")
	covWrite(t, from, "a", 0644)
	recordSyncs(t, errors.New("injected sync"))
	err := RenameNoReplace(from, to)
	if err == nil || !errors.Is(err, ErrNotDurable) || !Renamed(err) {
		t.Fatalf("err = %v, want ErrNotDurable", err)
	}
	if _, statErr := os.Stat(to); statErr != nil {
		t.Fatalf("file did not move: %v", statErr)
	}
}

func TestStagedFileCommitReplacesTargetAndSyncs(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "ch.md")
	covWrite(t, target, "old", 0640)
	staged, err := StageFile(target, []byte("new"), 0640)
	if err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(target); string(b) != "old" {
		t.Fatalf("staging changed the target: %q", b)
	}
	synced := recordSyncs(t, nil)
	if err := staged.Commit(); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(target); string(b) != "new" {
		t.Fatalf("target = %q", b)
	}
	if info, _ := os.Stat(target); info.Mode().Perm() != 0640 {
		t.Fatalf("mode = %v", info.Mode().Perm())
	}
	if len(*synced) != 1 || (*synced)[0] != filepath.Clean(dir) {
		t.Fatalf("synced %v", *synced)
	}
	if err := staged.Discard(); err != nil {
		t.Fatalf("Discard after commit = %v", err)
	}
	covNoTemps(t, dir)
}

func TestStagedFileDiscardLeavesTargetAlone(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "ch.md")
	covWrite(t, target, "old", 0644)
	staged, err := StageFile(target, []byte("new"), 0644)
	if err != nil {
		t.Fatal(err)
	}
	if err := staged.Discard(); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(target); string(b) != "old" {
		t.Fatalf("target = %q", b)
	}
	covNoTemps(t, dir)
}
