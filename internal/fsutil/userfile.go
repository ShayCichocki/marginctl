package fsutil

import (
	"fmt"
	"os"
	"path/filepath"
)

// maxLinkHops bounds symlink chains followed by ResolveUserFile.
const maxLinkHops = 40

// ResolveUserFile returns the file a write to path should replace so that a
// symlink at path survives. Users manage files in their own config and data
// directories with symlinking tools (stow, chezmoi); an atomic rename over the
// link would turn it into a plain file and leave the managed copy stale. The
// chain of links is followed to its final target, which may not exist yet (a
// dangling link names the file to create). A target that exists and is not a
// regular file is refused.
//
// Use it only for the user's own files (config.toml, sessions.json). Project
// chapter and state paths must keep rejecting symlinks through ContainedPath.
func ResolveUserFile(path string) (string, error) {
	current, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	for hop := 0; ; hop++ {
		info, err := os.Lstat(current)
		if os.IsNotExist(err) {
			return current, nil
		}
		if err != nil {
			return "", err
		}
		if info.Mode()&os.ModeSymlink == 0 {
			if !info.Mode().IsRegular() {
				return "", fmt.Errorf("not a regular file: %s", current)
			}
			return current, nil
		}
		if hop >= maxLinkHops {
			return "", fmt.Errorf("too many levels of symbolic links: %s", path)
		}
		dest, err := os.Readlink(current)
		if err != nil {
			return "", err
		}
		if !filepath.IsAbs(dest) {
			dest = filepath.Join(filepath.Dir(current), dest)
		}
		current = filepath.Clean(dest)
	}
}

// WriteUserFilePrivate is WriteFilePrivate for a file in the user's own
// directories that may be a symlink: it writes the link's final target
// atomically with mode 0600 and leaves the link in place. See ResolveUserFile.
func WriteUserFilePrivate(path string, data []byte) error {
	target, err := ResolveUserFile(path)
	if err != nil {
		return err
	}
	return WriteFilePrivate(target, data)
}
