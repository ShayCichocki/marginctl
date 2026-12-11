package app

import (
	"fmt"
	"path/filepath"
	"strings"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"

	"github.com/ShayCichocki/marginctl/internal/theme"
)

func (m *Model) updateLayout() {
	m.layout = calculateLayout(m.width, m.height, m.leftPaneVisible, m.results.Visible(), m.distractionFree, m.navWidth, m.resultsWidth)
	m.headerbar.SetWidth(m.width)
	m.outline.SetSize(m.layout.LeftWidth, m.layout.PaneHeight)
	m.projectnav.SetSize(m.layout.LeftWidth, m.layout.PaneHeight)
	m.statenav.SetSize(m.layout.LeftWidth, m.layout.PaneHeight)
	m.editor.SetSize(m.layout.EditorWidth, max(0, m.layout.PaneHeight-1))
	m.results.SetSize(m.layout.ResultsWidth, m.layout.PaneHeight)
	m.prompt.input.SetWidth(max(1, m.width-2))
	m.statusbar.SetWidth(m.width)
	m.reconcileFocus()
}

func (m *Model) parseOutlineNow(content string) {
	m.outlineGen++
	m.outline.ParseContent(content)
}

func (m *Model) updateStatusBar() {
	// Show chapter-relative path if this is a project with a chapter file open
	if m.project.IsProject && m.project.CurrentFile != "" {
		m.statusbar.FilePath = m.project.ChapterRelativePath(m.project.CurrentFile)
	} else {
		m.statusbar.FilePath = m.project.RelativePath(m.project.CurrentFile)
	}
	m.statusbar.Mode = m.editor.Mode.String()
	m.statusbar.WordCount = m.editor.WordCount()
	m.statusbar.Dirty = m.editor.Dirty
	m.statusbar.IsProject = m.project.IsProject
	m.statusbar.LeftPaneMode = m.leftPaneModeString()
	m.statusbar.Line, m.statusbar.Column = m.editor.CursorPosition()
	m.statusbar.PendingCount, m.statusbar.PendingOperator = m.editor.PendingState()
	m.statusbar.SearchQuery, m.statusbar.SearchCurrent, m.statusbar.SearchTotal = m.editor.SearchStatus()
	m.statusbar.ActivePane = map[Focus]string{FocusEditor: "EDIT", FocusLeftPane: "NAV", FocusResults: "RESULT"}[m.focus]
	m.headerbar.Project = filepath.Base(m.project.Root)
	m.headerbar.File = m.project.RelativePath(m.project.CurrentFile)
	if m.llmReq.busy() {
		m.headerbar.Operation = m.llmReq.status
	} else {
		m.headerbar.Operation = ""
	}
}

// Minimum terminal size below which the multi-pane layout can't render without
// zero/negative widths. Below this we show a friendly message instead.
const (
	minTermWidth  = 40
	minTermHeight = 10
)

// View renders the model. It has a value receiver and writes nothing: the
// prompt frame it may reuse is kept by Update (keepPromptFrame), and the
// recovery alert is derived into a copy of the header.
func (m Model) View() string {
	if m.width == 0 || m.height == 0 {
		return ""
	}
	if m.width < minTermWidth || m.height < minTermHeight {
		msg := fmt.Sprintf("Terminal too small — need %d×%d", minTermWidth, minTermHeight)
		// Width() wraps the message to the (narrow) terminal so no line overflows.
		box := lipgloss.NewStyle().Width(m.width).Align(lipgloss.Center).Render(msg)
		return lipgloss.Place(m.width, m.height, lipgloss.Center, lipgloss.Center, box)
	}

	// Header bar. The recovery alert is derived from the recovery state on every
	// render, into this copy of the header, so it is never stale.
	header := m.headerbar
	header.Alert = m.recoveryAlert()

	// Prompt edits only change the bottom row. Reuse the expensive pane frame
	// Update keeps while a prompt is open (see keepPromptFrame).
	mainContent := ""
	if m.activePrompt() != promptNone && m.promptMainValid {
		mainContent = m.promptMainView
	} else {
		mainContent = m.panesView()
	}

	// Bottom row. An open prompt always owns it: nothing replaces the prompt
	// and what the user typed. A message that arrived meanwhile is deferred
	// (see Update); the prompt's own feedback is drawn beside the input.
	// Otherwise a transient notice/error takes priority so failures and blocked
	// actions are never silently swallowed.
	var bottomBar string
	if row := m.promptRow(); row != nil {
		bottomBar = m.promptRowWithHint(row)
	} else if notice, noticeIsErr, _ := m.bottomMessage(); notice != "" {
		style := m.styles.StatusBar
		if noticeIsErr {
			style = m.styles.StatusBarError
		}
		bottomBar = style.Width(m.width).Render(theme.Sanitize(notice))
	} else if m.llmReq.busy() {
		// Ranked below every active text prompt: a spinner must never mask a prompt
		// the user is typing into while a request runs in the background.
		bottomBar = m.styles.StatusBar.Width(m.width).Render(theme.Sanitize(m.llmStatusLine()))
	} else {
		bottomBar = m.statusbar.View()
	}

	// The bottom bar is a single row. A long notice/prompt rendered at full width
	// would otherwise wrap onto extra rows and push the composed view past the
	// terminal height (scrolling/clipping the editor). Hard-cap it to one line.
	bottomBar = lipgloss.NewStyle().MaxWidth(m.width).MaxHeight(1).Render(bottomBar)

	content := lipgloss.JoinVertical(lipgloss.Left, header.View(), mainContent, bottomBar)

	// Ensure we fit exactly in the terminal
	return lipgloss.Place(m.width, m.height, lipgloss.Left, lipgloss.Top, content)
}

// panesView composes the left pane, editor, and results pane as laid out.
func (m *Model) panesView() string {
	editorView := m.editorView()
	panes := make([]string, 0, 3)
	if m.layout.LeftVisible {
		panes = append(panes, m.leftPaneView())
	}
	panes = append(panes, editorView)
	if m.layout.ResultsVisible {
		panes = append(panes, m.resultsView())
	}
	return lipgloss.JoinHorizontal(lipgloss.Top, panes...)
}

// keepPromptFrame runs at the end of every Update. While a prompt is open it
// stores the pane frame View reuses, rendering it again only when something
// other than a prompt edit was handled (Update cleared promptMainValid). With
// no prompt open the cache AND its validity are blanked together: a stale
// "valid" flag with an empty view would let the next prompt reuse the empty
// string, collapsing the whole main pane so the ":" bar renders up under the
// header instead of a real editor frame.
func (m *Model) keepPromptFrame() {
	if m.activePrompt() == promptNone {
		m.promptMainView, m.promptMainValid = "", false
		return
	}
	if m.promptMainValid || m.width == 0 || m.height == 0 || m.tooSmall() {
		return
	}
	m.promptMainView, m.promptMainValid = m.panesView(), true
	m.promptFrameRenders++
}

// promptRow returns the renderer of the open bottom-line prompt row, or nil when
// no prompt row is showing. The renderer draws at the width it is given.
func (m *Model) promptRow() func(width int) string {
	switch pk := m.activePrompt(); {
	case pk == promptCommand:
		return m.commandBarView
	case pk == promptSearch:
		return m.promptLine
	case pk == promptSetup:
		return func(width int) string {
			return m.styles.StatusBar.Width(width).Render(theme.Sanitize(m.setupPromptLine(width)))
		}
	case m.connect.active():
		return func(width int) string {
			return m.styles.StatusBar.Width(width).Render(theme.Sanitize(m.connectPromptLine()))
		}
	case pk == promptChapter, pk == promptStateName, pk == promptCategory, pk == promptPath:
		return m.promptLine
	}
	return nil
}

// promptRowWithHint renders the prompt row and, when the prompt has just given
// feedback about its own input (m.notice, for example "API key required"),
// draws that feedback after the input on the same row. The prompt is rendered
// narrower to make room, so the cursor stays visible; the feedback gets the
// space the typed text leaves free, but at least a third of the row.
func (m *Model) promptRowWithHint(row func(width int) string) string {
	full := row(m.width)
	if m.notice == "" || m.width < 3 {
		return full
	}
	style := m.styles.StatusBar
	if m.noticeIsErr {
		style = m.styles.StatusBarError
	}
	frame := style.GetHorizontalFrameSize()
	hint := theme.Sanitize(m.notice)
	plain := strings.ReplaceAll(ansi.Strip(full), "\n", "")
	natural := ansi.StringWidth(strings.TrimRight(plain, " ")) + 1
	hintCols := min(lipgloss.Width(hint)+frame, max(m.width-natural, m.width/3))
	if hintCols <= frame {
		return full
	}
	promptCols := m.width - hintCols

	seg := row(promptCols)
	seg = lipgloss.NewStyle().Width(promptCols).MaxWidth(promptCols).MaxHeight(1).Render(seg)

	hintSeg := style.Width(hintCols).MaxWidth(hintCols).MaxHeight(1).Render(theme.Truncate(hint, hintCols-frame))
	return lipgloss.JoinHorizontal(lipgloss.Top, seg, hintSeg)
}

func (m Model) leftPaneView() string {
	switch m.leftPaneMode {
	case PaneModeProject:
		return m.projectnav.View()
	case PaneModeState:
		return m.statenav.View()
	default:
		return m.outline.View()
	}
}

func (m Model) leftPaneModeString() string {
	switch m.leftPaneMode {
	case PaneModeProject:
		return "project"
	case PaneModeState:
		return "state"
	default:
		return "outline"
	}
}

func (m Model) editorView() string {
	editorStyle := m.styles.Unfocused
	if m.focus == FocusEditor {
		editorStyle = m.styles.Focused
	}

	// MaxHeight bounds the *whole* box (content + border). The border is added
	// outside Height, so it must be editorContentHeight+2 (== contentHeight);
	// MaxHeight(editorContentHeight) would clip the bottom border and the last
	// content row — leaving the editor's final row (and a cursor on it) off-screen.
	marker := "  EDITOR"
	if m.focus == FocusEditor {
		marker = "> EDITOR"
	}
	content := lipgloss.JoinVertical(lipgloss.Left, lipgloss.NewStyle().Width(m.layout.EditorWidth).Background(m.styles.BgDark).Foreground(m.styles.TextDim).Bold(true).Render(marker), m.editor.View())
	return editorStyle.
		Width(m.layout.EditorWidth).
		Height(m.layout.PaneHeight).
		MaxHeight(m.layout.ContentHeight).
		Render(content)
}

func (m Model) resultsView() string {
	resultsStyle := m.styles.Unfocused
	if m.focus == FocusResults {
		resultsStyle = m.styles.Focused
	}

	// MaxHeight must bound the whole box (content + border); see editorView.
	return resultsStyle.
		Width(m.layout.ResultsWidth).
		Height(m.layout.PaneHeight).
		MaxHeight(m.layout.ContentHeight).
		Render(m.results.View())
}
