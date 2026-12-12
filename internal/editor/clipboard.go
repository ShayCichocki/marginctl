package editor

import (
	"errors"
	"sync"
	"sync/atomic"

	"github.com/atotto/clipboard"
	tea "github.com/charmbracelet/bubbletea"
)

// osClipboardWrite and osClipboardRead bridge the editor's register to the OS
// clipboard. They are package variables so tests can stub them out and stay
// hermetic (a headless CI box has no clipboard). Both are best-effort: a
// failure never reaches the user, it just falls back to the in-app register.
var (
	osClipboardWrite = func(s string) error {
		if clipboard.Unsupported {
			return errClipboardUnsupported
		}
		return clipboard.WriteAll(s)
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
//
// A write that fails leaves the OS clipboard holding older text, so the
// register stays authoritative: clipFailure remembers the failed write and
// what the clipboard held just after it. A paste uses the register until the
// clipboard holds something else (an external copy) or a later write
// succeeds.
var (
	clipWriteMu   sync.Mutex
	clipRequested atomic.Uint64 // last sequence number handed out
	clipWritten   atomic.Uint64 // highest sequence number written, failed or superseded

	clipFailure struct {
		mu     sync.Mutex
		seq    uint64 // the failed write, or 0 after a later write succeeded
		osText string // the clipboard just after the failure
		osRead bool   // osText could be read
	}

	errClipboardUnsupported = errors.New("no clipboard tool")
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
		if seq <= clipWritten.Load() {
			return nil
		}
		err := osClipboardWrite(text)
		clipFailure.mu.Lock()
		if err != nil {
			clipFailure.seq = seq
			clipFailure.osText, clipFailure.osRead = osClipboardRead()
		} else {
			clipFailure.seq = 0
		}
		clipFailure.mu.Unlock()
		clipWritten.Store(seq)
		return nil
	}
}

// externalClipboard returns the OS clipboard text when it holds an external
// copy newer than the register, reading the clipboard at most once. It reports
// none while this model's last yank has not reached the clipboard, or when
// that write failed and the clipboard has not changed since: the clipboard
// then holds only older text.
func (m Model) externalClipboard() (string, bool) {
	if m.clipQueued || clipWritten.Load() < m.clipSeq {
		return "", false
	}
	clipFailure.mu.Lock()
	failedSeq, failText, failRead := clipFailure.seq, clipFailure.osText, clipFailure.osRead
	clipFailure.mu.Unlock()
	failed := m.clipSeq != 0 && failedSeq == m.clipSeq
	if failed && !failRead {
		return "", false // no way to tell an external copy apart; keep the register
	}
	s, ok := osClipboardRead()
	if !ok || s == "" || s == m.clipMirror || (failed && s == failText) {
		return "", false
	}
	return s, true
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
	osClipboardWrite = func(s string) error {
		memClip.mu.Lock()
		defer memClip.mu.Unlock()
		memClip.buf = s
		return nil
	}
	osClipboardRead = func() (string, bool) {
		memClip.mu.Lock()
		defer memClip.mu.Unlock()
		return memClip.buf, memClip.buf != ""
	}
}
