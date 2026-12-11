// Package testenv isolates test processes from the developer's user-level
// directories. It is used only by _test.go files; it imports no other internal
// package.
package testenv

import (
	"os"
)

// isolatedVars are the environment variables that point user-level directories
// (config, sessions, auth store, caches) at the isolation directory.
var isolatedVars = []string{
	"HOME",
	"USERPROFILE",
	"XDG_CONFIG_HOME",
	"XDG_DATA_HOME",
	"XDG_CACHE_HOME",
	"XDG_STATE_HOME",
	"APPDATA",
	"LOCALAPPDATA",
}

// Isolate creates a temporary directory, points every user-level variable at
// it, and returns a cleanup function that removes the directory. Call it from
// TestMain before m.Run and run cleanup after it.
func Isolate() (cleanup func(), err error) {
	dir, err := os.MkdirTemp("", "marginctl-test-home-")
	if err != nil {
		return nil, err
	}
	for _, k := range isolatedVars {
		if err := os.Setenv(k, dir); err != nil {
			_ = os.RemoveAll(dir)
			return nil, err
		}
	}
	return func() { _ = os.RemoveAll(dir) }, nil
}
