package app

import (
	tea "github.com/charmbracelet/bubbletea"
)

// bottomBar is the bookkeeping behind the one-row bottom bar. Model embeds it,
// so its fields read as m.notice, m.err, and so on.
//
// Message surfaces (with different lifetimes):
//   - err: a hard failure; the only one promoted (on the next key) to a
//     persistent notification and shown until acknowledged.
//   - notice/noticeIsErr: a transient bottom-line message (hints, blocked
//     actions, soft errors), rendered until the next keystroke. Always set
//     through setNotice/setErrorNotice/clearNotice so the pair stays in sync;
//     transient notices are never promoted, even error-styled ones.
//   - deferredNotices: transient notices that arrived while a prompt row owned
//     the bottom row, shown one per keystroke once it closes.
//
// Every Update is bracketed by beginUpdate and endUpdate. In between, the one
// place that routes a key to an open prompt calls keyRoutedToPrompt; no
// handler sets a flag of its own. endUpdate then applies the rules of
// CLAUDE.md: while a prompt row is showing, only the prompt shows; a notice set
// meanwhile by anything but the prompt's own key handling is queued; and the
// cached pane frame survives only a message that did nothing but edit the
// prompt.
type bottomBar struct {
	err         error
	notice      string
	noticeIsErr bool
	// noticeSeq counts notices set, so endUpdate can tell a notice set during
	// this message from one that was already showing.
	noticeSeq       uint64
	deferredNotices []noticeLine

	// promptMainView is the pane frame View reuses while a prompt is open.
	// promptMainValid is true only while nothing but prompt editing has been
	// handled since Update stored it (keepPromptFrame). promptFrameRenders
	// counts the frames stored (tests observe the cache through it).
	promptMainView     string
	promptMainValid    bool
	promptFrameRenders uint64

	// This message's bookkeeping, reset by beginUpdate. keyToPrompt marks a key
	// routed to a prompt handler, whose own feedback is drawn beside the prompt
	// instead of being deferred; promptEditOnly marks a key that only edited the
	// prompt's input.
	keyToPrompt    bool
	promptEditOnly bool
	began          barSnapshot
}

// barSnapshot is the bottom row as a message found it.
type barSnapshot struct {
	noticeSeq   uint64
	showing     bool // a prompt row was showing
	notice      string
	noticeIsErr bool
}

// noticeLine is a transient message held back while a prompt owned the bottom
// row, to be shown once it closes.
type noticeLine struct {
	text  string
	isErr bool
}

// beginUpdate starts one message. showing reports whether a prompt row owns
// the bottom row.
func (b *bottomBar) beginUpdate(showing bool) {
	b.began = barSnapshot{noticeSeq: b.noticeSeq, showing: showing, notice: b.notice, noticeIsErr: b.noticeIsErr}
	b.keyToPrompt, b.promptEditOnly = false, false
}

// keyRoutedToPrompt records that this message is a key handed to the open
// prompt. Every prompt treats Enter and Esc as its decisions and every other
// key as an edit of its input (typing, cursor motion, Tab completion), so the
// key alone says whether the message only edited the prompt.
func (b *bottomBar) keyRoutedToPrompt(msg tea.KeyMsg) {
	b.keyToPrompt = true
	b.promptEditOnly = msg.Type != tea.KeyEnter && msg.Type != tea.KeyEscape
}

// endUpdate finishes one message. showing reports whether a prompt row owns
// the bottom row now.
func (b *bottomBar) endUpdate(showing bool) {
	if !b.promptEditOnly {
		b.promptMainValid = false
	}
	if b.notice != "" && !b.keyToPrompt && showing && (b.noticeSeq != b.began.noticeSeq || !b.began.showing) {
		b.deferNotice()
		if b.began.showing {
			// What stood in the slot was the prompt's own feedback (anything else is
			// deferred, never left in the slot), so it stays on the prompt row.
			b.notice, b.noticeIsErr = b.began.notice, b.began.noticeIsErr
		}
	}
}

// popDeferred acknowledges the oldest deferred notice.
func (b *bottomBar) popDeferred() {
	b.deferredNotices = b.deferredNotices[1:]
}

// storeFrame keeps view as the pane frame reused while the prompt is open.
func (b *bottomBar) storeFrame(view string) {
	b.promptMainView, b.promptMainValid = view, true
	b.promptFrameRenders++
}

// dropFrame blanks the cached frame AND its validity together.
func (b *bottomBar) dropFrame() {
	b.promptMainView, b.promptMainValid = "", false
}

// setNotice shows a transient, non-error bottom-line message.
func (b *bottomBar) setNotice(text string) {
	b.notice, b.noticeIsErr = text, false
	b.noticeSeq++
}

// setErrorNotice shows a transient, error-styled bottom-line message. It does
// not set err and is never promoted to a persistent notification.
func (b *bottomBar) setErrorNotice(text string) {
	b.notice, b.noticeIsErr = text, true
	b.noticeSeq++
}

// clearNotice removes the transient bottom-line message and its error styling.
func (b *bottomBar) clearNotice() {
	b.notice, b.noticeIsErr = "", false
}

// deferNotice moves the current notice into the queue shown after the prompt
// closes, so a message that arrived while the user was typing is not lost.
func (b *bottomBar) deferNotice() {
	b.deferredNotices = append(b.deferredNotices, noticeLine{b.notice, b.noticeIsErr})
	b.clearNotice()
}
