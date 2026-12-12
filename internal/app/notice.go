package app

import (
	"path/filepath"
	"strings"

	"github.com/ShayCichocki/marginctl/internal/auth"
	"github.com/ShayCichocki/marginctl/internal/notification"
)

// barSource names which message source won the bottom row.
type barSource uint8

const (
	barNone barSource = iota
	barNotice
	barErr
	barDeferred
	barNotification
)

// promptRowShowing reports whether a bottom-line prompt row (including the
// connect wait rows) currently owns the bottom row.
func (m *Model) promptRowShowing() bool {
	return m.activePrompt() != promptNone || m.connect.active()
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

// acknowledgeKey is the bottom row's part of every key press. A deferred
// notice on screen is acknowledged by the key. A hard error (m.err, set by
// save/load/state writes) is promoted to a persistent typed notification
// before it is cleared, so an async failure is not lost. Transient notices are
// cleared, never promoted, even error-styled ones: they are command-line status
// like vim's, shown while present and cleared on the next key. Promoting them
// turned informational prompts (recovery hint, connect prompts) into
// UntilAcknowledged errors that stuck red and masked every later message.
func (m *Model) acknowledgeKey() {
	// Pop the deferred notice before m.err is cleared, which bottomMessage reads.
	if !m.promptRowShowing() {
		if _, _, src := m.bottomMessage(); src == barDeferred {
			m.popDeferred()
		}
	}
	if m.err != nil {
		m.notifications.Push(notification.Notification{Severity: notification.Error, Summary: m.err.Error(), Persistence: notification.UntilAcknowledged})
	}
	m.err = nil
	m.clearNotice()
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
