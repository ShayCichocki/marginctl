package project

import (
	"errors"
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

// scaffoldFault, when set, can fail Scaffold after a step ("chapter" once the
// first chapter is written, "state" once the state layout is). Tests only.
var scaffoldFault func(step string) error

// Scaffold creates a new project at path: chapters/ with a first chapter, and
// the state/ layout state.Manager.Initialize creates. It never scaffolds over
// existing work: path must be absent or an empty directory, and must not be a
// symlink (Open refuses those too). Missing parent directories are created. It
// returns the project's canonical root, ready for Open.
//
// On failure it removes what this call created, newest first, and nothing
// else: a directory is removed only when empty, so a file someone else put
// there meanwhile survives. A removal that fails is named in the error.
func Scaffold(path string) (root string, err error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	if err := requireEmptyTarget(abs); err != nil {
		return "", err
	}
	var created []string // in creation order
	defer func() {
		if err != nil {
			err = undoScaffold(err, created)
			root = ""
		}
	}()

	created = append(created, missingDirs(abs)...)
	if err := os.MkdirAll(abs, 0755); err != nil {
		return "", err
	}
	// Check again now that the directory exists: something may have been put
	// there since the first look.
	if err := requireEmptyTarget(abs); err != nil {
		// Not ours to undo beyond the directories this call made, which are
		// no longer empty and so stay.
		return "", err
	}
	root, err = fsutil.CanonicalRoot(abs)
	if err != nil {
		return "", err
	}
	chapters := filepath.Join(root, "chapters")
	if err := fsutil.MkdirAllUnderRoot(root, chapters, 0755); err != nil {
		return "", err
	}
	created = append(created, chapters)
	first := filepath.Join(chapters, FirstChapterName)
	if err := requireFreeChapterName(first); err != nil {
		return "", err
	}
	if err := fsutil.WriteFileUnderRoot(root, first, []byte(FirstChapterContent), 0644, false); err != nil {
		return "", err
	}
	created = append(created, first)
	if err := injectScaffoldFault("chapter"); err != nil {
		return "", err
	}

	// Initialize creates only what is missing; record those paths first so a
	// failure undoes exactly them.
	stateMissing, err := missingStatePaths(root)
	if err != nil {
		return "", err
	}
	initErr := state.New(root).Initialize()
	for _, p := range stateMissing {
		if _, lerr := os.Lstat(p); lerr == nil {
			created = append(created, p)
		}
	}
	if initErr != nil {
		return "", initErr
	}
	if err := injectScaffoldFault("state"); err != nil {
		return "", err
	}
	return root, nil
}

func injectScaffoldFault(step string) error {
	if scaffoldFault != nil {
		return scaffoldFault(step)
	}
	return nil
}

// missingDirs returns path and each missing ancestor, outermost first.
func missingDirs(path string) []string {
	var out []string
	for p := path; ; p = filepath.Dir(p) {
		if _, err := os.Lstat(p); err == nil || filepath.Dir(p) == p {
			break
		}
		out = append([]string{p}, out...)
	}
	return out
}

// missingStatePaths lists, in creation order, the state/ directories and files
// Initialize would create that do not exist yet.
func missingStatePaths(root string) ([]string, error) {
	stateDir := filepath.Join(root, "state")
	dirs := []string{stateDir, filepath.Join(stateDir, state.StyleDir)}
	var files []string
	for _, c := range state.Categories() {
		p := filepath.Join(stateDir, filepath.FromSlash(c.Path))
		if c.Dir {
			dirs = append(dirs, p)
		} else {
			files = append(files, p)
		}
	}
	files = append(files, filepath.Join(stateDir, filepath.FromSlash(state.VoiceGuidePath)))
	var out []string
	for _, p := range append(dirs, files...) {
		if _, err := os.Lstat(p); os.IsNotExist(err) {
			out = append(out, p)
		} else if err != nil {
			return nil, err
		}
	}
	return out, nil
}

// undoScaffold removes created, newest first, and returns cause with any
// removal that failed.
func undoScaffold(cause error, created []string) error {
	var errs []error
	for i := len(created) - 1; i >= 0; i-- {
		if err := os.Remove(created[i]); err != nil && !os.IsNotExist(err) {
			errs = append(errs, err)
		}
	}
	if len(errs) == 0 {
		return cause
	}
	return fmt.Errorf("%w; could not remove the partial project: %w", cause, errors.Join(errs...))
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
