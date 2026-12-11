package app

import (
	"github.com/ShayCichocki/marginctl/internal/command"
)

const (
	minNavTotal     = 20
	minEditorTotal  = 36
	minResultsTotal = 36
)

type Layout struct {
	Width, Height                              int
	ContentHeight                              int
	LeftVisible, EditorVisible, ResultsVisible bool
	LeftTotal, EditorTotal, ResultsTotal       int
	LeftWidth, EditorWidth, ResultsWidth       int
	PaneHeight                                 int
}

func calculateLayout(width, height int, wantLeft, wantResults, distractionFree bool, navWidth, resultsWidth int) Layout {
	l := Layout{Width: width, Height: height, ContentHeight: height - 2, EditorVisible: true}
	if l.ContentHeight < 0 {
		l.ContentHeight = 0
	}
	if distractionFree {
		wantLeft, wantResults = false, false
	}
	if navWidth < minNavTotal {
		navWidth = minNavTotal
	}
	if resultsWidth < minResultsTotal {
		resultsWidth = minResultsTotal
	}
	if wantLeft && wantResults && width >= minNavTotal+minEditorTotal+minResultsTotal {
		l.LeftVisible, l.ResultsVisible = true, true
		l.LeftTotal, l.ResultsTotal = navWidth, resultsWidth
		if l.LeftTotal+l.ResultsTotal > width-minEditorTotal {
			l.LeftTotal, l.ResultsTotal = minNavTotal, minResultsTotal
		}
	} else if wantResults && width >= minEditorTotal+minResultsTotal {
		l.ResultsVisible, l.ResultsTotal = true, resultsWidth
		if l.ResultsTotal > width-minEditorTotal {
			l.ResultsTotal = width - minEditorTotal
		}
	} else if wantLeft && width >= minNavTotal+minEditorTotal {
		l.LeftVisible, l.LeftTotal = true, navWidth
		if l.LeftTotal > width-minEditorTotal {
			l.LeftTotal = width - minEditorTotal
		}
	}
	l.EditorTotal = width - l.LeftTotal - l.ResultsTotal
	l.LeftWidth, l.EditorWidth, l.ResultsWidth = max(0, l.LeftTotal-2), max(0, l.EditorTotal-2), max(0, l.ResultsTotal-2)
	l.PaneHeight = max(0, l.ContentHeight-2)
	return l
}

func (m *Model) setResultsVisible(visible bool) {
	if !visible {
		m.results.Hide()
		m.clearPendingAction()
		m.pendingResultsFocus = false // deliberate close: don't re-grab focus later
		if m.focus == FocusResults {
			m.focusEditor()
			return
		}
	}
	m.updateLayout()
	m.updateStatusBar()
}

func (m *Model) toggleLeftPane() {
	m.leftPaneVisible = !m.leftPaneVisible
	if !m.leftPaneVisible {
		m.pendingPaneFocus = false
		if m.focus == FocusLeftPane {
			m.focusEditor()
			return
		}
	}
	m.updateLayout()
}

func (m *Model) toggleDistractionFree() {
	m.distractionFree = !m.distractionFree
	if m.distractionFree {
		m.pendingResultsFocus, m.pendingPaneFocus = false, false
		m.focusEditor()
		return
	}
	m.updateLayout()
}

func (m *Model) showResult(result command.Result) {
	m.showResultAction(result, 0, command.Operation{})
}

// showResultAction is showResult for a display bound to an operation, so the
// pane takes part in the stale/invalidate paths.
func (m *Model) showResultAction(result command.Result, id uint64, op command.Operation) {
	m.results.ShowAction(result, id, op)
	m.focusResults()
}

func (m *Model) showPane(pane command.Pane) {
	m.leftPaneVisible, m.distractionFree = true, false
	if int(pane) >= len(leftPanes) {
		pane = PaneModeOutline // an unknown pane shows the outline
	}
	switch pane {
	case PaneModeProject:
		m.refreshProjectNav()
	case PaneModeState:
		m.refreshStateNav()
	}
	m.focusLeftPane(pane)
}
