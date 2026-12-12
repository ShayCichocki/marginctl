package fsutil

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

// ErrNotDurable reports that a rename (or a staged commit) took effect but a
// directory holding it could not be synced, so the change might not survive a
// crash. The file is already under its new name.
var ErrNotDurable = errors.New("the directory could not be synced to disk")

// Renamed reports whether err, as returned by RenameNoReplace or
// StagedFile.Commit, still means the rename happened: err is nil or wraps
// ErrNotDurable. Transactions use it to keep track of where every file is.
func Renamed(err error) bool {
	return err == nil || errors.Is(err, ErrNotDurable)
}

// syncDir is the directory sync every rename and commit uses. Tests replace it
// to observe or fail syncs.
var syncDir = SyncDir

// SetSyncDirForTesting replaces the directory sync used by RenameNoReplace and
// StagedFile.Commit and returns a function that restores it. It exists so
// tests in other packages can make a sync fail; production code never calls
// it. Not safe for parallel tests.
func SetSyncDirForTesting(f func(dir string) error) (restore func()) {
	prev := syncDir
	syncDir = f
	return func() { syncDir = prev }
}

// SyncDir fsyncs a directory so that entries created, renamed, or removed in it
// are durable.
func SyncDir(dir string) error {
	d, err := os.Open(dir)
	if err != nil {
		return err
	}
	err = d.Sync()
	closeErr := d.Close()
	if err != nil {
		return err
	}
	return closeErr
}

// RenameNoReplace renames from to to and refuses, with an *os.LinkError
// wrapping os.ErrExist, when to already exists (a symlink counts). After the
// rename it syncs the destination directory, and the source directory when it
// differs, so the move survives a crash; a failed sync returns an error
// wrapping ErrNotDurable (see Renamed). The existence check and the rename are
// not atomic: this stops marginctl from renaming onto its own files, not
// another process racing in the same directory.
func RenameNoReplace(from, to string) error {
	if _, err := os.Lstat(to); err == nil {
		return &os.LinkError{Op: "rename", Old: from, New: to, Err: os.ErrExist}
	} else if !os.IsNotExist(err) {
		return err
	}
	if err := os.Rename(from, to); err != nil {
		return err
	}
	dirs := []string{filepath.Dir(to)}
	if src := filepath.Dir(from); filepath.Clean(src) != filepath.Clean(dirs[0]) {
		dirs = append(dirs, src)
	}
	var errs []error
	for _, dir := range dirs {
		if err := syncDir(dir); err != nil {
			errs = append(errs, err)
		}
	}
	if len(errs) > 0 {
		return fmt.Errorf("%w: %s: %w", ErrNotDurable, filepath.Base(to), errors.Join(errs...))
	}
	return nil
}
