package app

import (
	"path/filepath"
	"strings"

	"github.com/ShayCichocki/marginctl/internal/auth"
	"github.com/ShayCichocki/marginctl/internal/notification"
)

// noticeLine is a transient message held back while a prompt owned the bottom
// row, to be shown once it closes.
type noticeLine struct {
	text  string
	isErr bool
}

// barSource names which message source won the bottom row.
type barSource uint8

const (
	barNone barSource = iota
	barNotice
	barErr
	barDeferred
	barNotification
)

// setNotice shows a transient, non-error bottom-line message.
func (m *Model) setNotice(text string) {
	m.notice, m.noticeIsErr = text, false
	m.noticeSeq++
}

// setErrorNotice shows a transient, error-styled bottom-line message. It does
// not set m.err and is never promoted to a persistent notification.
func (m *Model) setErrorNotice(text string) {
	m.notice, m.noticeIsErr = text, true
	m.noticeSeq++
}

// promptRowShowing reports whether a bottom-line prompt row (including the
// connect wait rows) currently owns the bottom row.
func (m *Model) promptRowShowing() bool {
	return m.activePrompt() != promptNone || m.connect.active()
}

// deferNotice moves the current notice into the queue shown after the prompt
// closes, so a message that arrived while the user was typing is not lost.
func (m *Model) deferNotice() {
	m.deferredNotices = append(m.deferredNotices, noticeLine{m.notice, m.noticeIsErr})
	m.clearNotice()
}

// bottomMessage returns the message the bottom bar shows outside prompts and
// where it came from. Order: notice, hard error, then the oldest deferred
// notice. An unacknowledged or error notification overrides a non-error
// candidate (transient Info/Success/Warning notifications are inspect-only via
// :notifications; drawing them would pin the bar until :ack).
func (m *Model) bottomMessage() (string, bool, barSource) {
	text, isErr, src := m.notice, m.noticeIsErr, barNotice
	if text == "" && m.err != nil {
		text, isErr, src = m.err.Error(), true, barErr
	}
	if text == "" && len(m.deferredNotices) > 0 {
		d := m.deferredNotices[0]
		text, isErr, src = d.text, d.isErr, barDeferred
	}
	if text == "" {
		src = barNone
	}
	if n, ok := m.notifications.Current(); ok && (n.Persistence == notification.UntilAcknowledged || n.Severity == notification.Error || n.Severity == notification.Partial) {
		if text == "" || (!isErr && (n.Severity == notification.Error || n.Severity == notification.Partial)) {
			text, isErr, src = n.Summary, n.Severity == notification.Error || n.Severity == notification.Partial, barNotification
		}
	}
	return text, isErr, src
}

// clearNotice removes the transient bottom-line message and its error styling.
func (m *Model) clearNotice() {
	m.notice, m.noticeIsErr = "", false
}

// reportConfigRewrite tells the user a config save fell back to a full rewrite.
// The one-row bottom bar leads with a concise line naming the backup file; the
// full explanation (absolute backup path, what was lost) is pushed as a
// transient Warning notification, inspectable with :notifications but never
// drawn in the bar (see View), so it cannot stick or mask later messages.
// It reports whether it handled the notice (false when nothing was rewritten).
func (m *Model) reportConfigRewrite(backup, saveNotice, context string) bool {
	if backup == "" && saveNotice == "" {
		return false
	}
	name := "config.toml.bak-*"
	if backup != "" {
		name = filepath.Base(backup)
	}
	summary := "Config rewritten; backup: " + name + " (:notifications)"
	details := context
	if saveNotice != "" {
		details += "\n\n" + saveNotice
	}
	if backup != "" && !strings.Contains(details, backup) {
		details += "\n\nOriginal saved to " + backup
	}
	m.notifications.Push(notification.Notification{
		Severity:    notification.Warning,
		Summary:     summary,
		Details:     auth.RedactSecrets(details),
		Operation:   "config rewrite",
		Persistence: notification.Transient,
	})
	m.setNotice(summary)
	return true
}
