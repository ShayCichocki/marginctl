package app

import "github.com/ShayCichocki/marginctl/internal/notification"

// recoverInterruptedRenumber restores chapters left under staging names by an
// interrupted renumber and tells the user what it did or could not do.
func (m *Model) recoverInterruptedRenumber() {
	if m.project == nil || !m.project.IsProject {
		return
	}
	rec := m.project.RecoverInterruptedRenumber()
	if !rec.Notify {
		return
	}
	m.notifications.Push(notification.Notification{
		Severity:    notification.Warning,
		Summary:     rec.Summary(),
		Details:     rec.Details(),
		Operation:   "chapter renumber recovery",
		Persistence: notification.UntilAcknowledged,
	})
	// The persistent notification sits behind any transient notice (the first-run
	// LLM hint, for one), so show the summary right away as well.
	m.setNotice(rec.Summary())
}
