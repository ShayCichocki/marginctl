package project

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/ShayCichocki/marginctl/internal/fsutil"
	"github.com/ShayCichocki/marginctl/internal/state"
)

// FirstChapterName and FirstChapterContent are the chapter Scaffold creates.
const (
	FirstChapterName    = "001_chapter_1.md"
	FirstChapterContent = "# Chapter 1\n\n"
)

// Scaffold creates a new project at path: chapters/ with a first chapter, and
// the state/ layout state.Manager.Initialize creates. It never scaffolds over
// existing work: path must be absent or an empty directory, and must not be a
// symlink (Open refuses those too). Missing parent directories are created. It
// returns the project's canonical root, ready for Open.
func Scaffold(path string) (string, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	if err := requireEmptyTarget(abs); err != nil {
		return "", err
	}
	if err := os.MkdirAll(abs, 0755); err != nil {
		return "", err
	}
	// Check again now that the directory exists: something may have been put
	// there since the first look.
	if err := requireEmptyTarget(abs); err != nil {
		return "", err
	}
	root, err := fsutil.CanonicalRoot(abs)
	if err != nil {
		return "", err
	}
	chapters := filepath.Join(root, "chapters")
	if err := fsutil.MkdirAllUnderRoot(root, chapters, 0755); err != nil {
		return "", err
	}
	first := filepath.Join(chapters, FirstChapterName)
	if err := requireFreeChapterName(first); err != nil {
		return "", err
	}
	if err := fsutil.WriteFileUnderRoot(root, first, []byte(FirstChapterContent), 0644, false); err != nil {
		return "", err
	}
	if err := state.New(root).Initialize(); err != nil {
		return "", err
	}
	return root, nil
}

// requireEmptyTarget accepts a missing path or an empty, non-symlinked
// directory.
func requireEmptyTarget(path string) error {
	info, err := os.Lstat(path)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("%w: %s", fsutil.ErrUnsafePath, path)
	}
	if !info.IsDir() {
		return fmt.Errorf("%s already exists and is not a directory", path)
	}
	entries, err := os.ReadDir(path)
	if err != nil {
		return err
	}
	if len(entries) > 0 {
		return fmt.Errorf("%s already exists and is not empty", path)
	}
	return nil
}
