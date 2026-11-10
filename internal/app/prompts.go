package app

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/ShayCichocki/marginctl/internal/fsutil"
	inputmodel "github.com/ShayCichocki/marginctl/internal/input"
	"github.com/ShayCichocki/marginctl/internal/state"
	"github.com/ShayCichocki/marginctl/internal/theme"
)

// bottomPrompt is the bottom-line prompt. input is the only owner of the open
// prompt's text: handlers read input.Value() and renderers draw a copy of input,
// so drawing never writes prompt state.
type bottomPrompt struct {
	kind  promptKind       // set only through setPrompt; promptConnect is never stored
	input inputmodel.Model // text, cursor, scroll offset, and the ":" history

	// Tab completion of ":" verbs: the candidate verbs matching the typed
	// prefix, the selected index, and whether a cycle is active (reset on any
	// edit of the text so the next Tab recomputes from the new prefix).
	completionMatches []string
	completionIdx     int
	completionActive  bool

	// fromResults records that the ":" prompt was opened from the results pane,
	// where only proposal commands and :w/:q are accepted.
	fromResults bool

	path pathPrompt // what Enter does in the path prompt

	// The state-entry prompt's type and custom category.
	stateType     state.StateType
	stateCategory string

	// Interactive LLM provider setup (:setup / first run): setupStep walks
	// provider, then API key; the key is masked in the view.
	setupStep     int
	setupProvider string
}

// pathPurpose says what the path prompt's Enter does.
type pathPurpose uint8

const (
	pathNone       pathPurpose = iota // no path prompt; Enter falls back to opening
	pathOpen                          // :OpenProject
	pathNewProject                    // :NewProject
	pathSaveAs                        // :w, :w!, :wq, :wq! on an unnamed buffer
)

type pathPrompt struct {
	purpose     pathPurpose
	quit, force bool // only with pathSaveAs
}

// openPrompt opens kind with an empty input. Callers set the prompt's context
// (fromResults, path, stateType/stateCategory, setup step) after it.
func (m *Model) openPrompt(kind promptKind) {
	m.setPrompt(kind)
	m.prompt.input.Reset()
	m.resetCompletion()
}

// closePrompt closes the open prompt and empties its input. It leaves the
// per-prompt context (path, state type and category, setup step and provider)
// alone: handlers clear it exactly where they did before, after reading it.
func (m *Model) closePrompt() {
	m.setPrompt(promptNone)
	m.prompt.input.Reset()
	m.resetCompletion()
}

// editPrompt applies one editing key to the open prompt's input at the width
// the prompt is drawn at, so the input scrolls exactly as it appears. Up and
// Down recall history only in the ":" prompt.
func (m *Model) editPrompt(msg tea.KeyMsg) {
	m.promptEditOnly = true
	if k := msg.String(); (k == "up" || k == "down") && m.activePrompt() != promptCommand {
		return
	}
	m.prompt.input.SetWidth(m.promptInputWidth())
	m.prompt.input.Update(msg)
}

// promptPrefix is the label promptLine draws before the input.
func (m *Model) promptPrefix() string {
	switch m.activePrompt() {
	case promptSearch:
		return "/"
	case promptChapter:
		return "New chapter: "
	case promptStateName:
		typeLabel := "character"
		if m.prompt.stateType == state.StateLocation {
			typeLabel = "location"
		} else if m.prompt.stateType == state.StateCustom && m.prompt.stateCategory != "" {
			typeLabel = m.prompt.stateCategory
		}
		return "New " + typeLabel + ": "
	case promptCategory:
		return "New category: "
	case promptPath:
		switch m.prompt.path.purpose {
		case pathNewProject:
			return "New project path: "
		case pathSaveAs:
			return "Save as: "
		}
		return "Open path: "
	}
	return ""
}

// promptInputWidth is the width the open prompt's input is drawn at. Renderers
// and editPrompt both use it.
func (m *Model) promptInputWidth() int {
	switch m.activePrompt() {
	case promptCommand:
		return max(1, m.width-1)
	case promptSetup:
		if m.width <= 0 {
			return 120
		}
		return m.width
	case promptConnect:
		// Drawn as plain text; the width only bounds scrolling.
		return max(1, m.width-2)
	default:
		return max(1, m.width-lipgloss.Width(m.promptPrefix()))
	}
}

// promptLine draws the open line prompt (search, chapter, state entry,
// category, path) from a copy of the input, so drawing never writes prompt state.
func (m *Model) promptLine() string {
	prefix := m.promptPrefix()
	in := m.prompt.input
	in.SetWidth(m.promptInputWidth())
	line := m.styles.StatusBar.Render(theme.Sanitize(prefix)) + in.View()
	return m.styles.StatusBar.Width(m.width).Render(line)
}

func (m *Model) handleCommandInput(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch msg.Type {
	case tea.KeyEscape:
		m.closePrompt()
		return m, nil

	case tea.KeyEnter:
		m.prompt.input.CommitHistory()
		commandText := m.prompt.input.Value()
		fromResults := m.prompt.fromResults
		m.closePrompt()
		if fromResults && strings.TrimSpace(commandText) == "" {
			return m, nil
		}
		if fromResults && !resultsPaneVerbAllowed(commandText) {
			m.setErrorNotice("Only :proposal-*, :proposals, :w and :q here")
			return m, nil
		}
		cmd := m.executeCommand(commandText)
		return m, cmd

	case tea.KeyTab:
		m.completeCommand(true)
		return m, nil

	case tea.KeyShiftTab:
		m.completeCommand(false)
		return m, nil

	default:
		// Completion restarts whenever the buffer's text actually changes
		// (typing, deletes, ctrl+w, history recall); pure cursor motion keeps it.
		before := m.prompt.input.Value()
		m.editPrompt(msg)
		if m.prompt.input.Value() != before {
			m.resetCompletion()
		}
		return m, nil
	}
}

// resultsPaneVerbAllowed reports whether a ":" command typed from the results
// pane may run: the proposal commands plus the :w/:q family. A mistyped
// proposal-* verb is let through so it reports "unknown command" rather than a
// restriction its prefix appears to satisfy.
func resultsPaneVerbAllowed(text string) bool {
	verb, _, _ := strings.Cut(strings.TrimSpace(text), " ")
	v, ok := verbIndex.verbs[verb]
	if !ok {
		return strings.HasPrefix(verb, "proposal-")
	}
	return v.fromResults
}

// resetCompletion clears any in-progress Tab-completion cycle. Called on every
// change to the buffer text (and on leaving command mode) so the next Tab recomputes matches
// from the current prefix.
func (m *Model) resetCompletion() {
	m.prompt.completionActive = false
	m.prompt.completionMatches = nil
	m.prompt.completionIdx = 0
}

// completeCommand drives Tab-completion of the ":" command verb. forward=false
// cycles backward (Shift+Tab). It completes only the command name — once a space
// (i.e. an argument) is present it does nothing. The first Tab computes the
// matches for the typed prefix and selects one; subsequent Tabs cycle through
// them (the stored matches, not the now-completed buffer, drive the cycle).
func (m *Model) completeCommand(forward bool) {
	m.promptEditOnly = true
	typed := m.prompt.input.Value()
	if strings.ContainsRune(typed, ' ') {
		return
	}
	p := &m.prompt
	if p.completionActive && len(p.completionMatches) > 0 {
		n := len(p.completionMatches)
		if forward {
			p.completionIdx = (p.completionIdx + 1) % n
		} else {
			p.completionIdx = (p.completionIdx - 1 + n) % n
		}
		p.input.SetValue(p.completionMatches[p.completionIdx])
		return
	}
	matches := matchColonPrefix(typed)
	if len(matches) == 0 {
		m.resetCompletion()
		return
	}
	p.completionMatches = matches
	p.completionActive = true
	if forward {
		p.completionIdx = 0
	} else {
		p.completionIdx = len(matches) - 1
	}
	p.input.SetValue(matches[p.completionIdx])
}

// commandBarView renders the ":" prompt line. While a Tab-completion cycle with
// more than one candidate is active, it appends a dim, width-truncated hint
// listing the candidates with the selected one bracketed (e.g.
// ":Show   [ShowChapters] ShowOutline ShowState").
func (m *Model) commandBarView() string {
	in := m.prompt.input
	in.SetWidth(m.promptInputWidth())
	prompt := ":" + in.View()
	if !m.prompt.completionActive || len(m.prompt.completionMatches) <= 1 {
		return m.styles.StatusBar.Width(m.width).Render(prompt)
	}
	parts := make([]string, len(m.prompt.completionMatches))
	for i, v := range m.prompt.completionMatches {
		if i == m.prompt.completionIdx {
			parts[i] = "[" + v + "]"
		} else {
			parts[i] = v
		}
	}
	promptSeg := m.styles.StatusBar.Render(prompt + "  ")
	remaining := m.width - lipgloss.Width(promptSeg)
	if remaining < 1 {
		return m.styles.StatusBar.Width(m.width).Render(prompt)
	}
	hint := theme.Truncate(strings.Join(parts, " "), remaining)
	hintSeg := m.styles.StatusBar.Foreground(m.styles.TextDim).Width(remaining).Render(hint)
	return lipgloss.JoinHorizontal(lipgloss.Top, promptSeg, hintSeg)
}

func (m *Model) handleSearchInput(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch msg.Type {
	case tea.KeyEscape:
		m.closePrompt()
		return m, nil

	case tea.KeyEnter:
		query := m.prompt.input.Value()
		m.closePrompt()
		if query != "" && !m.editor.StartSearch(query, true) {
			m.setErrorNotice("Pattern not found: " + query)
		}
		m.updateStatusBar()
		return m, nil

	default:
		m.editPrompt(msg)
		return m, nil
	}
}

// handleNamePrompt drives the chapter, state-entry, and category name prompts.
// Esc and an empty Enter close the prompt; a non-empty Enter closes it and hands
// the typed name to submit. Cancel is the same for all three, so only submit
// varies.
func (m *Model) handleNamePrompt(msg tea.KeyMsg, submit func(name string) (tea.Model, tea.Cmd)) (tea.Model, tea.Cmd) {
	switch msg.Type {
	case tea.KeyEscape:
		m.closePrompt()
		return m, nil

	case tea.KeyEnter:
		name := m.prompt.input.Value()
		m.closePrompt()
		if name == "" {
			return m, nil
		}
		return submit(name)

	default:
		m.editPrompt(msg)
		return m, nil
	}
}

func (m *Model) submitNewChapter(name string) (tea.Model, tea.Cmd) {
	// Create the new chapter
	path, err := m.project.CreateChapter(name)
	if err != nil {
		m.err = err
		return m, nil
	}
	// Load the new chapter
	if err := m.loadIntoEditor(path); err != nil {
		m.err = err
		return m, nil
	}
	m.projectnav.SetChapters(m.project.ListChapters())
	m.projectnav.SetCurrentFile(path)
	// Switch to outline mode and focus editor
	m.leftPaneMode = PaneModeOutline
	m.focus = FocusEditor
	m.editor.Focus()
	m.projectnav.Blur()
	return m, nil
}

func (m *Model) submitNewStateEntry(name string) (tea.Model, tea.Cmd) {
	// Create the new state file
	path, err := m.state.CreateStateFileInCategory(name, m.prompt.stateType, m.prompt.stateCategory)
	m.prompt.stateCategory = ""
	if err != nil {
		m.err = err
		return m, nil
	}
	// Load the new state file
	if err := m.loadIntoEditor(path); err != nil {
		m.err = err
		return m, nil
	}
	m.statenav.SetStateFilesWithCategories(m.state.All(), m.state.Categories())
	m.statenav.SetCurrentFile(path)
	// Switch to outline mode and focus editor
	m.leftPaneMode = PaneModeOutline
	m.focus = FocusEditor
	m.editor.Focus()
	m.statenav.Blur()
	return m, nil
}

func (m *Model) submitNewCategory(name string) (tea.Model, tea.Cmd) {
	// Create the new category
	if err := m.state.CreateCategory(name); err != nil {
		m.err = err
		return m, nil
	}
	// Refresh state nav
	m.statenav.SetStateFilesWithCategories(m.state.All(), m.state.Categories())
	return m, nil
}

func (m *Model) handlePathInput(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch msg.Type {
	case tea.KeyEscape:
		m.closePrompt()
		m.prompt.path = pathPrompt{}
		return m, nil

	case tea.KeyEnter:
		path := m.prompt.input.Value()
		if path == "" {
			m.closePrompt()
			m.prompt.path = pathPrompt{}
			return m, nil
		}

		p := m.prompt.path
		m.closePrompt()
		m.prompt.path = pathPrompt{}
		expanded, err := fsutil.ExpandHome(path)
		if err != nil {
			m.err = err
			return m, nil
		}
		path = expanded

		switch p.purpose {
		case pathNewProject:
			// Create new project
			if err := m.createNewProject(path); err != nil {
				m.err = err
				return m, nil
			}
		case pathSaveAs:
			if err := m.saveBufferTo(path, p.force); err != nil {
				m.err = err
				return m, nil
			}
			if p.quit {
				m.saveSession()
				return m, tea.Quit
			}
		default:
			// Open existing path
			if err := m.OpenPath(path); err != nil {
				m.err = err
				return m, nil
			}
		}

		m.updateLayout()
		m.updateStatusBar()
		return m, nil
	case tea.KeyTab:
		m.promptEditOnly = true
		m.prompt.input.CompletePath()
		return m, nil

	default:
		m.editPrompt(msg)
		return m, nil
	}
}

func (m *Model) createNewProject(path string) error {
	// Never scaffold over an existing project: require the target to be absent
	// or an empty directory, so no existing chapter/state file is overwritten.
	if info, err := os.Stat(path); err == nil {
		if !info.IsDir() {
			return fmt.Errorf("%s already exists and is not a directory", path)
		}
		entries, err := os.ReadDir(path)
		if err != nil {
			return err
		}
		if len(entries) > 0 {
			return fmt.Errorf("%s already exists and is not empty", path)
		}
	} else if !os.IsNotExist(err) {
		return err
	}

	// Create the project directory structure
	chaptersDir := filepath.Join(path, "chapters")
	if err := os.MkdirAll(chaptersDir, 0755); err != nil {
		return err
	}

	// Create state directory structure
	stateDir := filepath.Join(path, "state")
	for _, sub := range []string{"characters", "locations", "style"} {
		if err := os.MkdirAll(filepath.Join(stateDir, sub), 0755); err != nil {
			return err
		}
	}

	// Create default state files and chapter 1. The empty-target check above
	// guarantees none of these exist yet, so a plain atomic write is safe.
	files := []struct {
		path    string
		content string
	}{
		{filepath.Join(stateDir, "timeline.md"), "# Timeline\n\n"},
		{filepath.Join(stateDir, "open_threads.md"), "# Open Threads\n\n"},
		{filepath.Join(stateDir, "style", "voice.md"), state.DefaultVoiceGuideContent()},
		{filepath.Join(chaptersDir, "001_chapter_1.md"), "# Chapter 1\n\n"},
	}
	for _, f := range files {
		if err := fsutil.WriteFile(f.path, []byte(f.content), 0644); err != nil {
			return err
		}
	}

	// Open the new project
	return m.OpenPath(path)
}
