package session

import (
	"fmt"
	"github.com/ShayCichocki/marginctl/internal/testenv"
	"os"
	"testing"
)

// TestMain points every user-level directory at a throwaway location so no test
// can read or write the developer's real config, sessions, auth or swap files.
func TestMain(m *testing.M) {
	cleanup, err := testenv.Isolate()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	code := m.Run()
	cleanup()
	os.Exit(code)
}
