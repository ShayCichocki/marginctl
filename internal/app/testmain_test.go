package app

import (
	"fmt"
	"os"
	"testing"

	"github.com/ShayCichocki/marginctl/internal/editor"
	"github.com/ShayCichocki/marginctl/internal/testenv"
)

// TestMain points every user-level directory at a throwaway location so no test
// can read or write the developer's real config, sessions, auth or swap files,
// and swaps the editor's OS clipboard bridge for an in-memory one so yank/paste
// tests never touch the developer's real clipboard.
func TestMain(m *testing.M) {
	editor.UseMemoryClipboard()
	cleanup, err := testenv.Isolate()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	code := m.Run()
	cleanup()
	os.Exit(code)
}
