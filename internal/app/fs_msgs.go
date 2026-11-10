package app

import (
	tea "github.com/charmbracelet/bubbletea"

	"github.com/ShayCichocki/marginctl/internal/command"
)

func (m *Model) handleFSResult(msg fsResultMsg) (tea.Model, tea.Cmd) {
	if msg.projectGen != m.projectGen {
		return m, nil // a different project is loaded; this result is meaningless
	}
	superseded := msg.fsGen != m.fsGen
	if msg.err != nil {
		// Errors of superseded work are dropped.
		if !superseded {
			m.err = msg.err
		}
		return m, nil
	}
	if superseded {
		return m, nil
	}
	switch msg.kind {
	case "open-file":
		// Re-check dirtiness: the Enter-time guard is stale if the user typed
		// into the current buffer while the load was in flight. Never clobber
		// unsaved edits with the async result (CLAUDE.md: loads preserve a dirty
		// active buffer).
		if m.editor.Dirty {
			m.setErrorNotice("Open cancelled — unsaved changes in the current buffer")
			break
		}
		m.applyLoadedFile(msg.value.(loadResult))
		m.projectnav.SetCurrentFile(m.project.CurrentFile)
		m.statenav.SetCurrentFile(m.project.CurrentFile)
		m.leftPaneMode, m.focus = PaneModeOutline, FocusEditor
		m.editor.Focus()
		m.projectnav.Blur()
		m.statenav.Blur()
	case "compile":
		m.showResult(command.Result{Type: command.ResultText, Content: "Compiled manuscript → " + msg.value.(string)})
	case "search":
		m.showSearchMatches(msg.value.(searchFSResult))
	}
	m.updateStatusBar()
	return m, nil
}

// searchManuscript runs a project-wide search and shows the hits in the results
