package app

import (
	"github.com/ShayCichocki/marginctl/internal/editor"
)

// Keyboard focus moves only through the transitions in this file. focusEditor,
// focusResults, and focusLeftPane are the moves the rest of the package makes;
// each one marks exactly one pane focused, lays the panes out (reconcileFocus
// may bounce focus off a pane the terminal cannot draw), applies the pending
// focus rules, and refreshes the status bar. setFocus is the one writer of
// m.focus (TestFocusAssignedOnlyInSetFocus).

// setFocus records f as the focused pane and marks every pane accordingly: the
// one that has focus is focused, every other pane is blurred. It does not lay
// out; callers outside this file use the transitions below.
func (m *Model) setFocus(f Focus) {
	m.focus = f
	m.editor.Blur()
	m.results.Blur()
	m.outline.Blur()
	m.projectnav.Blur()
	m.statenav.Blur()
	switch f {
	case FocusEditor:
		m.editor.Focus()
	case FocusResults:
		m.results.Focus()
	case FocusLeftPane:
		switch m.leftPaneMode {
		case PaneModeProject:
			m.projectnav.Focus()
		case PaneModeState:
			m.statenav.Focus()
		default:
			m.outline.Focus()
		}
	}
}

// focusEditor returns keyboard focus to the editor.
func (m *Model) focusEditor() {
	m.setFocus(FocusEditor)
	m.updateLayout()
	m.updateStatusBar()
}

// focusResults moves focus to the results pane, which must already hold the
// content to review. A navigator waiting for focus gives way to it. When the
// terminal is too narrow to draw the pane, focus stays off it (reconcileFocus)
// and the user is told how to reach it.
func (m *Model) focusResults() {
	m.pendingPaneFocus = false
	m.setFocus(FocusResults)
	m.updateLayout()
	if m.focus != FocusResults {
		m.setNotice("Result ready — widen the terminal to review it")
	}
	m.updateStatusBar()
}

// focusLeftPane shows the navigator for mode and moves focus to it. A results
// pane waiting for focus gives way to it. When the terminal is too narrow to
// draw the navigator, focus stays off it and the user is told why.
func (m *Model) focusLeftPane(mode LeftPaneMode) {
	m.pendingResultsFocus = false
	m.leftPaneMode = mode
	m.setFocus(FocusLeftPane)
	m.updateLayout()
	if m.focus != FocusLeftPane {
		m.setNotice("Navigator needs a wider terminal")
	}
	m.updateStatusBar()
}

// reconcileFocus keeps keyboard focus off a pane the current layout does not
// render. Focusing an unrendered results pane would let a diff or cross-file
// replace be accepted sight-unseen (y/n), and an unrendered navigator would take
// Enter for a file load. When the owning pane reappears (e.g. the terminal is
// widened) focus returns to it, so a pending result stays reachable rather than
// stranded. Called at the end of every updateLayout, so focus and visibility can
// never drift apart.
//
// Note: the FocusEditor case consults activePrompt, which includes the connect
// prompt derived from connect state (not just the stored prompt.kind). So an
// open connect picker also holds off pending-pane re-focus, like any other
// bottom-line prompt.
func (m *Model) reconcileFocus() {
	switch m.focus {
	case FocusResults:
		if !m.layout.ResultsVisible {
			m.setFocus(FocusEditor)
			// Content is still shown (results.Visible()) — remember to return once
			// it fits. A deliberate close clears visibility first, so this stays false.
			m.pendingResultsFocus = m.results.Visible()
		}
	case FocusLeftPane:
		if !m.layout.LeftVisible {
			m.setFocus(FocusEditor)
			m.pendingPaneFocus = true
		}
	case FocusEditor:
		// Don't pull focus out from under active typing or a bottom-line prompt;
		// the pending pane will be re-grabbed on the next layout pass once the user
		// is idle in normal mode. Esc always returns to the editor regardless.
		if m.activePrompt() != promptNone || m.editor.Mode == editor.ModeInsert {
			return
		}
		switch {
		case m.pendingResultsFocus && m.layout.ResultsVisible:
			m.pendingResultsFocus = false
			m.setFocus(FocusResults)
		case m.pendingPaneFocus && m.layout.LeftVisible:
			m.pendingPaneFocus = false
			m.setFocus(FocusLeftPane)
		}
	}
}
