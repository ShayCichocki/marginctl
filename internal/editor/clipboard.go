package editor

import (
	"sync"
	"sync/atomic"

	"github.com/atotto/clipboard"
	tea "github.com/charmbracelet/bubbletea"
)

// osClipboardWrite and osClipboardRead bridge the editor's register to the OS
// clipboard. They are package variables so tests can stub them out and stay
// hermetic (a headless CI box has no clipboard). Both are best-effort: a
// failure never propagates, it just falls back to the in-app register.
var (
	osClipboardWrite = func(s string) {
		if clipboard.Unsupported {
			return
		}
		_ = clipboard.WriteAll(s)
	}

	osClipboardRead = func() (string, bool) {
		if clipboard.Unsupported {
			return "", false
		}
		s, err := clipboard.ReadAll()
		if err != nil {
			return "", false
		}
		return s, true
	}
)

// A yank or delete mirrors its text to the OS clipboard off the update path:
// Update returns the write as a tea.Cmd. The unnamed register stays the source
// of truth until the write lands, so a paste right after a yank never reads an
// older OS clipboard. Writes carry a sequence number and land in request
// order: one that finds a newer write already done is skipped.
var (
	clipWriteMu   sync.Mutex
	clipRequested atomic.Uint64 // last sequence number handed out
	clipWritten   atomic.Uint64 // highest sequence number written or superseded
)

// takeClipboardWrite returns the command that mirrors the register to the OS
// clipboard, if a yank or delete queued one, and records its sequence number.
func (m *Model) takeClipboardWrite() tea.Cmd {
	if !m.clipQueued {
		return nil
	}
	m.clipQueued = false
	seq := clipRequested.Add(1)
	m.clipSeq = seq
	text := m.register
	return func() tea.Msg {
		clipWriteMu.Lock()
		defer clipWriteMu.Unlock()
		if seq > clipWritten.Load() {
			osClipboardWrite(text)
			clipWritten.Store(seq)
		}
		return nil
	}
}

// clipboardBehindRegister reports whether this model's last yank has not yet
// reached the OS clipboard, so whatever the clipboard holds is older than the
// register.
func (m Model) clipboardBehindRegister() bool {
	return m.clipQueued || clipWritten.Load() < m.clipSeq
}

// memClip is the process-local clipboard installed by UseMemoryClipboard.
var memClip struct {
	mu  sync.Mutex
	buf string
}

// UseMemoryClipboard replaces the OS clipboard bridge with a process-local
// buffer. TEST-ONLY: it must be called solely from a TestMain (this package's
// and any package whose tests drive the editor, e.g. internal/app) so `go test`
// never reads or overwrites the developer's real clipboard. Production code must
// never call it, and it is not safe to call concurrently with editor use.
func UseMemoryClipboard() {
	osClipboardWrite = func(s string) {
		memClip.mu.Lock()
		defer memClip.mu.Unlock()
		memClip.buf = s
	}
	osClipboardRead = func() (string, bool) {
		memClip.mu.Lock()
		defer memClip.mu.Unlock()
		return memClip.buf, memClip.buf != ""
	}
}
