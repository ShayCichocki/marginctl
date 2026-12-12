package editor

import (
	"os"
	"testing"
)

// TestMain swaps the OS clipboard bridge for an in-memory one so no test in this
// package reads or overwrites the developer's real clipboard. Tests that need
// specific clipboard behavior still override the seam per test. It also makes
// a buffer change outside beginEdit/endEdit panic, so every test that edits
// checks that the edit records its undo point and relocates notes.
func TestMain(m *testing.M) {
	UseMemoryClipboard()
	panicOnEditOutsideEdit = true
	os.Exit(m.Run())
}

// resetMemoryClipboard empties the in-memory clipboard so one test or fuzz
// iteration's yank cannot become the next one's paste.
func resetMemoryClipboard() {
	memClip.mu.Lock()
	defer memClip.mu.Unlock()
	memClip.buf = ""
}
