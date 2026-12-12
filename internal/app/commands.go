package app

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/ShayCichocki/marginctl/internal/command"
	"github.com/ShayCichocki/marginctl/internal/fsutil"
	"github.com/ShayCichocki/marginctl/internal/llmcmd"
	"github.com/ShayCichocki/marginctl/internal/notification"
	"github.com/ShayCichocki/marginctl/internal/project"
	"github.com/ShayCichocki/marginctl/internal/state"
)

// builtinCommand is one row of the ":" builtin command table. Every verb in
// verbs dispatches to run; run receives the verb that was typed so a family of
// related verbs can share one handler. The table is the single source for both
// dispatch (executeCommand), completion (buildColonIndex, colon.go), and the
// ": commands" section of :help (helpText), in table order.
// fromResults marks the rows that may run from the ":" prompt opened on the
// results pane while proposals are pending. help is the row's :help lines,
// already indented, with no trailing newline. One :help line may name several
// rows' verbs; it sits on the row of the first verb it names, and the other
// rows carry empty help, so :help keeps its two-column layout.
type builtinCommand struct {
	verbs       []string
	run         func(m *Model, verb, arg string) tea.Cmd
	fromResults bool
	help        string
	// helpAfter is static ": commands" text :help prints after this row's help
	// (lines about something other than the row's verbs). It needs non-empty help.
	helpAfter string
}

var builtinCommands = []builtinCommand{
	{[]string{"w", "w!", "wq", "wq!"}, (*Model).cmdWrite, true, `  :w [path]    save (path = save-as)     :w! overwrite changed/existing target`, ``},
	{[]string{"q"}, (*Model).cmdQuit, true, `  :q :q!       quit / force quit         :wq :wq! save and quit`, ``},
	{[]string{"q!"}, (*Model).cmdForceQuit, true, ``, ``},
	{[]string{"help"}, func(m *Model, _, _ string) tea.Cmd { return m.showHelp() }, false, `  :help        this screen               :setup   configure API-key provider`, ``},
	{[]string{"setup"}, func(m *Model, _, _ string) tea.Cmd { return m.startSetup(false) }, false, ``, ``},
	{[]string{"setup!"}, func(m *Model, _, _ string) tea.Cmd { return m.startSetup(true) }, false, `  :setup!      change provider or key when a config file exists`, ``},
	{[]string{"connect"}, func(m *Model, _, arg string) tea.Cmd { return m.startConnect(arg) }, false, `  :connect openai  browser ChatGPT OAuth login   :connect openai --device  device login`, ``},
	{[]string{"auth"}, func(m *Model, _, arg string) tea.Cmd { return m.showAuthStatus(arg) }, false, `  :auth        show local ChatGPT auth status     :disconnect  delete local auth store`, ``},
	{[]string{"disconnect"}, func(m *Model, _, _ string) tea.Cmd { m.disconnectAuth(); return nil }, false, ``, ``},
	{[]string{"model"}, (*Model).cmdModel, false, `  :model [id]  show / switch model       :search <text>  search all chapters`, ``},
	{[]string{"search"}, func(m *Model, _, arg string) tea.Cmd { return m.searchManuscript(arg) }, false, ``, ``},
	{[]string{"replace"}, func(m *Model, _, arg string) tea.Cmd { return m.replaceCommand(arg) }, false, `  :replace old/new  replace across chapters (confirm first)`, ``},
	{[]string{"note"}, func(m *Model, _, arg string) tea.Cmd { return m.addNoteCommand(arg) }, false, `  :note <text>  attach a note to the Visual selection   :notes [open|resolved|orphans]`, ``},
	{[]string{"notes"}, func(m *Model, _, arg string) tea.Cmd { return m.listNotesCommand(arg) }, false, ``, ``},
	{[]string{"note-edit"}, (*Model).cmdNoteEdit, false, `  :note-edit N text   :note-resolve N   :note-delete N   :notes-project [filter]`, ``},
	{[]string{"note-resolve"}, (*Model).cmdNoteResolve, false, ``, ``},
	{[]string{"note-delete"}, (*Model).cmdNoteDelete, false, ``, ``},
	{[]string{"notes-project"}, func(m *Model, _, arg string) tea.Cmd { return m.listProjectNotesCommand(arg) }, false, ``, ``},
	{[]string{"ChapterRename", "ChapterDuplicate", "ChapterArchive", "ChapterTrash", "ChapterRestore", "ChapterReorder", "ChapterInsert"},
		func(m *Model, verb, arg string) tea.Cmd { return m.chapterLifecycleCommand(verb, arg) }, false, `  :ChapterRename name   :ChapterReorder N   :ChapterInsert N name
  :ChapterDuplicate [name]   :ChapterArchive   :ChapterTrash   :ChapterRestore path`, `  :ShowChapters / :ShowState / :ShowOutline  open a left-pane navigator`},
	{[]string{"panes", "ToggleNav"}, func(m *Model, _, _ string) tea.Cmd { m.toggleLeftPane(); return nil }, false, `  :ToggleNav / :panes  hide/show navigator   :DistractionFree  editor-only canvas`, ``},
	{[]string{"DistractionFree"}, func(m *Model, _, _ string) tea.Cmd { m.toggleDistractionFree(); return nil }, false, ``, ``},
	{[]string{"navwidth"}, (*Model).cmdNavWidth, false, `  :navwidth N / :resultswidth N  resize panes (persisted per project)`, ``},
	{[]string{"resultswidth"}, (*Model).cmdResultsWidth, false, ``, ``},
	{[]string{"notifications"}, (*Model).cmdNotifications, false, `  :notifications inspect persistent failure  :ack acknowledge it`, ``},
	{[]string{"ack"}, func(m *Model, _, _ string) tea.Cmd { m.notifications.Acknowledge(); return nil }, false, ``, ``},
	{[]string{"recover"}, func(m *Model, _, _ string) tea.Cmd { return m.recoverSwap() }, false, `  :recover     restore crash-recovered changes   :discard  delete them`, `  Tab / Shift+Tab  cycle command-name completions
  Prompt editing: Left/Right Home/End Delete Ctrl+W; Up/Down command history; path Tab completion
  Navigator j/k/g/G only move selection; Enter opens. Too-small mode blocks hidden actions.
  From Visual mode ":" keeps the selection — run :Tighten, :Expand, :AddCharacter, :note, …
  :Continuity aborts on unreadable state and reports checked/omitted state entries.`},
	{[]string{"discard"}, func(m *Model, _, _ string) tea.Cmd { return m.discardRecovery() }, false, ``, ``},
	{[]string{"proposal-review", "proposal-accept", "proposal-edit", "proposal-merge", "proposal-skip"},
		func(m *Model, verb, arg string) tea.Cmd { return m.proposalCommand(verb, arg) }, true, `  :ExtractState proposals: y apply all, n discard all, or ":" from the results pane
  (only while proposals are pending; just these, :w and :q run there):
  :proposal-review N   :proposal-accept N   :proposal-edit N text   :proposal-merge N
  :proposal-skip N     :proposals  show the list again`, ``},
	{[]string{"proposals"}, func(m *Model, _, _ string) tea.Cmd { m.showProposalList(); return nil }, true, `  In a review: y accept it, n skip it, Esc or q back to the list (nothing is discarded).`, ``},
}

func (m *Model) cmdWrite(verb, arg string) tea.Cmd {
	quit := verb == "wq" || verb == "wq!"
	force := verb == "w!" || verb == "wq!"
	if arg != "" {
		expanded, err := fsutil.ExpandHome(arg)
		if err != nil {
			m.err = err
			return nil
		}
		arg = expanded
	}
	return m.saveCommand(arg, quit, force)
}

// cmdQuit quits, blocking when the buffer is dirty (:q! force-quits).
func (m *Model) cmdQuit(_, _ string) tea.Cmd {
	return m.quitCmd()
}

// quitCmd is the shared ordinary-quit path for :q and :CloseFile.
func (m *Model) quitCmd() tea.Cmd {
	if m.editor.Dirty {
		m.setErrorNotice("Unsaved changes — :w to save, :q! to discard")
		return nil
	}
	// An unresolved recovery offer survives every quit. Only :discard or a
	// save removes it; a quit removes just this session's own swap. A swap
	// that cannot be removed would be offered for recovery next time, and the
	// notification that says so is never seen once the program exits, so a
	// plain quit refuses and names the file; :q! quits anyway.
	if live := m.liveSwapPath(); live != "" && live != m.recovery.swapPath {
		if err := removeFile(live); err != nil && !errors.Is(err, os.ErrNotExist) {
			// The one-row bar clips, so the way out comes first and the reason is
			// the bare errno text; the file name and full error go to a
			// notification (:notifications). :CloseFile is this same quit, so
			// :q! is its escape too.
			reason := err.Error()
			var pe *fs.PathError
			if errors.As(err, &pe) {
				reason = pe.Err.Error()
			}
			m.setErrorNotice(":q! quits anyway: swap not removed (" + reason + ")")
			m.notifications.Push(notification.Notification{
				Severity:    notification.Error,
				Summary:     fmt.Sprintf("Could not remove %s; :q refuses, :q! quits anyway", filepath.Base(live)),
				Details:     err.Error(),
				Operation:   "remove " + filepath.Base(live),
				Persistence: notification.UntilAcknowledged,
			})
			return nil
		}
	}
	m.saveSession()
	m.removeLiveSwap()
	return tea.Quit
}

// chapterOverlay returns the active buffer as a manuscript overlay, but only
// when it is a chapter of the current project.
func (m *Model) chapterOverlay() (path, content string) {
	// A clean buffer equals what it loaded; disk may be newer, so only a dirty
	// buffer overrides it.
	if m.project == nil || !m.editor.Dirty || !m.project.IsChapter(m.project.CurrentFile) {
		return "", ""
	}
	return m.project.CurrentFile, m.editor.Content()
}

// cmdForceQuit discards this session's edits, so it drops the session's own
// swap. It never touches an unresolved crash artifact.
func (m *Model) cmdForceQuit(_, _ string) tea.Cmd {
	m.saveSession()
	m.removeLiveSwap()
	return tea.Quit
}

func (m *Model) cmdNotifications(_, _ string) tea.Cmd {
	n, ok := m.notifications.Current()
	if !ok {
		m.setNotice("No notifications")
		return nil
	}
	content := n.Summary
	if n.Details != "" {
		content += "\n\n" + n.Details
	}
	if n.Operation != "" {
		content = n.Operation + "\n\n" + content
	}
	m.results.Show(command.Result{Type: command.ResultError, Content: content})
	m.focusResults()
	return nil
}

func (m *Model) cmdNavWidth(_, arg string) tea.Cmd {
	var width int
	if _, err := fmt.Sscanf(arg, "%d", &width); err != nil || width < minNavTotal {
		m.setErrorNotice(fmt.Sprintf("usage: :navwidth <%d+>", minNavTotal))
		return nil
	}
	m.navWidth = width
	m.updateLayout()
	return nil
}

func (m *Model) cmdResultsWidth(_, arg string) tea.Cmd {
	var width int
	if _, err := fmt.Sscanf(arg, "%d", &width); err != nil || width < minResultsTotal {
		m.setErrorNotice(fmt.Sprintf("usage: :resultswidth <%d+>", minResultsTotal))
		return nil
	}
	m.resultsWidth = width
	m.updateLayout()
	return nil
}

// cmdModel is the in-app model picker. No arg reports the current model; an
// arg switches it for the session (not persisted — writing config.toml would
// risk serializing an env-sourced api_key to disk; edit the file for a
// permanent change).
func (m *Model) cmdModel(_, arg string) tea.Cmd {
	if arg == "" {
		m.setNotice(fmt.Sprintf("model: %s (%s) — :model <id> to switch", m.llmClient.Model(), m.llmClient.Provider()))
		return nil
	}
	m.llmClient.SetModel(arg)
	m.config.LLM.Model = m.llmClient.Model()
	m.setNotice("model → " + m.llmClient.Model() + " (this session)")
	return nil
}

// commandContext snapshots the model into an immutable command.Context and
// changes nothing. The voice guide's content is loaded here, on the main
// goroutine, so every LLM prompt builder receives it; an unreadable guide
// degrades to none, and warning says so for the caller to show.
func (m *Model) commandContext() (ctx *command.Context, warning string) {
	selectedText, selStart, selEnd := m.editor.GetSelection()
	selStartPos, selEndPos, _ := m.editor.SelectionRange()

	statePaths := make(map[string]string)
	voiceGuidePath := ""
	if m.state != nil && m.state.Exists() {
		// Display names (entry headings) are not unique, so entries sharing a
		// name in one category get their file stem appended to stay distinct.
		files := m.state.All()
		seen := make(map[string]int, len(files))
		for _, sf := range files {
			seen[sf.Category+"/"+sf.Name]++
		}
		for _, sf := range files {
			name := sf.Category + "/" + sf.Name
			if seen[name] > 1 {
				name += " [" + sf.Stem + ".md]"
			}
			if sf.Category == "style" && sf.Stem == "voice" {
				voiceGuidePath = sf.Path
			} else {
				statePaths[name] = sf.Path
			}
		}
	}
	voiceGuide := ""
	if voiceGuidePath != "" {
		if data, err := os.ReadFile(voiceGuidePath); err == nil {
			voiceGuide = string(data)
		} else {
			warning = "Voice guide unreadable, proceeding without it: " + err.Error()
		}
	}

	return &command.Context{
		EditorContent:     m.editor.Content(),
		EditorDirty:       m.editor.Dirty,
		CurrentFile:       m.project.CurrentFile,
		IsProject:         m.project.IsProject,
		ProjectRoot:       m.project.Root,
		HasState:          m.state != nil && m.state.Exists(),
		HasSelection:      m.editor.HasSelection(),
		SelectedText:      selectedText,
		SelectionStart:    selStart,
		SelectionEnd:      selEnd,
		SelectionStartCol: selStartPos.Col,
		SelectionEndCol:   selEndPos.Col,
		StateFilePaths:    statePaths,
		VoiceGuide:        voiceGuide,
		VoiceGuidePath:    voiceGuidePath,
	}, warning
}

// runRegistryCommand runs a synchronous named command on a Context snapshot and
// carries out its intent or shows its result.
func (m *Model) runRegistryCommand(c *command.Command) tea.Cmd {
	ctx, warning := m.commandContext()
	if warning != "" {
		m.setErrorNotice(warning)
	}
	result := c.Execute(ctx)
	if result.Intent != nil {
		_, cmd := m.handleCommandIntent(result.Intent)
		return cmd
	}

	// Show results if there's output
	if result.Type == command.ResultText || result.Type == command.ResultList || result.Type == command.ResultError || result.Type == command.ResultDiff {
		if result.Content != "" || len(result.Items) > 0 || result.ProposedText != "" {
			m.results.Show(result)
			m.focusResults()
		}
	}

	m.updateStatusBar()
	return nil
}

// runLLMCommand starts an LLM command from its definition. The client is read
// here, at dispatch, so a replaced m.llmClient is always the one used.
func (m *Model) runLLMCommand(d *llmcmd.Command) tea.Cmd {
	// First, so the checks below can replace the unreadable-voice-guide notice.
	ctx, warning := m.commandContext()
	if warning != "" {
		m.setErrorNotice(warning)
	}

	// Single-flight: never stack two LLM calls, and never start a new one while a
	// diff/voice-guide proposal is still awaiting the user's accept/reject —
	// otherwise a second result could replace an undecided one.
	if m.llmReq.busy() {
		m.setErrorNotice("LLM request already in progress")
		m.updateStatusBar()
		return nil
	}
	if m.results.HasPendingProposal() {
		m.setErrorNotice("Decide the pending proposal first (y/n)")
		m.updateStatusBar()
		return nil
	}

	// Each command goes through startLLM so it is cancelable (Esc while loading)
	// and its response carries a dispatch ID.
	return m.startLLM(d, func(rc context.Context) tea.Cmd {
		return d.Run(m.llmClient, ctx, rc)
	})
}

func (m *Model) handleCommandIntent(intent command.Intent) (tea.Model, tea.Cmd) {
	switch v := intent.(type) {
	case command.PromptIntent:
		m.prompt.input.Reset()
		switch v.Kind {
		case command.PromptNewProject:
			m.openPrompt(promptPath, promptContext{path: pathPrompt{purpose: pathNewProject}})
		case command.PromptOpenProject:
			m.openPrompt(promptPath, promptContext{path: pathPrompt{purpose: pathOpen}})
		case command.PromptNewChapter:
			m.openPrompt(promptChapter, promptContext{})
		}
	case command.PaneIntent:
		m.showPane(v.Pane)
	case command.QuitIntent:
		if v.Force { // defensive: no command currently builds QuitIntent{Force: true}
			return m, m.cmdForceQuit("", "")
		}
		return m, m.quitCmd()
	case command.WordCountIntent:
		op, oc := m.chapterOverlay()
		total, per, err := m.project.WordCountWithOverlay(op, oc)
		if err != nil {
			m.err = err
			return m, nil
		}
		var b strings.Builder
		fmt.Fprintf(&b, "Manuscript: %d words across %d chapters\n\n", total, len(per))
		for _, c := range per {
			fmt.Fprintf(&b, "%7d  %s\n", c.Words, c.Chapter)
		}
		m.showResult(command.Result{Type: command.ResultText, Content: b.String()})
	case command.CompileIntent:
		pg, fg := m.nextFSGeneration()
		root := m.project.Root
		op, oc := m.chapterOverlay()
		force := v.Force
		return m, fsCommand(pg, fg, "compile", func() (any, error) {
			p := project.New()
			if err := p.Open(root); err != nil {
				return nil, err
			}
			return p.CompileToFileWithOverlay(op, oc, force)
		})
	case command.InitializeStateIntent:
		if m.state == nil {
			m.state = state.New(m.project.Root)
		}
		if err := m.state.Initialize(); err != nil {
			m.err = err
		} else {
			m.refreshStateNav()
			m.showResult(command.Result{Type: command.ResultText, Content: "State initialized"})
		}
	case command.CreateStateIntent:
		if m.state != nil {
			typ := state.StateCharacter
			if v.Category == "locations" {
				typ = state.StateLocation
			}
			path, err := m.state.CreateStateFileWithBody(v.Name, typ, "", v.Body)
			switch {
			case err != nil && path == "":
				m.err = err
			case err != nil:
				// The entry was written; only the rescan afterwards failed.
				m.statenav.SetStateFilesWithCategories(m.state.All(), m.state.Categories())
				m.setNotice("Created " + filepath.Base(path) + " (warning: " + err.Error() + ")")
			default:
				m.refreshStateNav()
			}
		}
	case command.AppendStateIntent:
		if m.state != nil {
			if err := m.appendToStateFile(v.Path, v.Text); err != nil {
				m.err = err
			}
		}
	default:
		// A new intent type with no case above would otherwise do nothing at
		// all; say so (TestEveryRegisteredCommandIntentIsHandled fails first).
		m.setErrorNotice(fmt.Sprintf("internal error: unhandled command intent %T", intent))
	}
	m.updateStatusBar()
	return m, nil
}

// appendToStateFile appends text to a fixed top-level state file (timeline.md)
// through the save coordinator, like a proposal append: the write carries the
// fingerprint of what was read, a clean open buffer of the same file is
// reloaded, and a dirty one refuses the write.
func (m *Model) appendToStateFile(name, text string) error {
	if err := fsutil.PlainName(name); err != nil {
		return fmt.Errorf("invalid state file name %q", name)
	}
	path := filepath.Join(m.project.Root, "state", name)
	loaded, err := m.persistence.load(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("state/%s does not exist; run :InitState first", name)
		}
		return err
	}
	content := loaded.content
	if !strings.HasSuffix(content, "\n") {
		content += "\n"
	}
	content += "\n" + text + "\n"
	// A clean open buffer of this file is reloaded by the write; keep the
	// user's place in it.
	row, col := m.editor.CursorPosition()
	reopen := !m.editor.Dirty && filepath.Clean(m.project.CurrentFile) == filepath.Clean(loaded.path)
	if err := m.writeExternal(path, content, loaded.fingerprint, true); err != nil {
		return err
	}
	if reopen {
		m.editor.SetCursorPosition(row, col)
	}
	m.setNotice("Appended to state/" + name)
	return nil
}

func (m *Model) executeCommand(cmd string) tea.Cmd {
	cmd = strings.TrimSpace(cmd)

	// Split off an optional argument so ":w path.md" / ":wq path.md" work.
	verb, arg := cmd, ""
	if i := strings.IndexByte(cmd, ' '); i >= 0 {
		verb = cmd[:i]
		arg = strings.TrimSpace(cmd[i+1:])
	}

	if v, ok := verbIndex.verbs[verb]; ok {
		return v.run(m, verb, arg)
	}
	// Feedback for a mistyped command rather than a silent no-op.
	if verb != "" {
		m.setErrorNotice("unknown command: :" + verb)
	}
	return nil
}
