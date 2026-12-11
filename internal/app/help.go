package app

import (
	"fmt"
	"sort"
	"strings"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/ShayCichocki/marginctl/internal/command"
)

// showHelp renders the keybinding/command reference in the results pane.
func (m *Model) showHelp() tea.Cmd {
	m.results.Show(command.Result{Type: command.ResultText, Content: m.helpText()})
	m.focus = FocusResults
	m.editor.Blur()
	m.updateLayout()
	m.updateStatusBar()
	return nil
}

// helpAfterVerb holds the static ": commands" lines that sit between builtin
// rows, keyed by the first verb of the row they follow.
var helpAfterVerb = map[string]string{
	"ChapterRename": "  :ShowChapters / :ShowState / :ShowOutline  open a left-pane navigator\n",
	"recover": `  Tab / Shift+Tab  cycle command-name completions
  Prompt editing: Left/Right Home/End Delete Ctrl+W; Up/Down command history; path Tab completion
  Navigator j/k/g/G only move selection; Enter opens. Too-small mode blocks hidden actions.
  From Visual mode ":" keeps the selection — run :Tighten, :Expand, :AddCharacter, :note, …
  :Continuity aborts on unreadable state and reports checked/omitted state entries.
`,
}

// helpText builds the in-app reference: global keys, editor basics, ":"
// commands, and every named command grouped by category (pulled live from the
// verb index so new commands appear without touching this file).
func (m *Model) helpText() string {
	var b strings.Builder
	b.WriteString(`MARGINCTL HELP

Global keys (vim-only — panes and commands live at the : prompt)
  Esc        back out (pane → editor, cancel prompt/LLM request)
  Ctrl+C     cancel (like Esc; quitting is :q / :q!)

Editor (vim-like)
  i a o      enter Insert mode        v          Visual mode
  h j k l    move                     w b e      word motions
  0 $        line start/end           { }        paragraphs
  gg G       top / bottom             %          matching bracket
  d c y      operators (dw, cw, y}…)  dd yy cc   line forms
  p P        paste after/before       r          replace char
  u Ctrl+R   undo / redo              /pat n N   search
  Ctrl+F/B   page down / up           Ctrl+D/U   half-page down / up
  counts compose: 3j, 2dd, d3w

: commands
`)
	// The builtin commands are listed from their definitions, in table order,
	// with the hand-maintained lines of helpAfterVerb after the row of their verb.
	for _, h := range verbIndex.builtinHelp {
		b.WriteString(h.text + "\n")
		b.WriteString(helpAfterVerb[h.verb])
	}
	b.WriteString("\nLLM auth\n  :setup keeps API-key providers separate: " + setupProviderNames(setupProviderSource()) + ".\n")
	b.WriteString(`  :connect openai activates provider chatgpt and stores ChatGPT OAuth locally.
  Auth store path is auth.json under the platform data directory.
  Unix: ${XDG_DATA_HOME:-~/.local/share}/marginctl/auth.json
  macOS: ~/Library/Application Support/marginctl/auth.json
  Windows: %AppData%\marginctl\auth.json
  MARGINCTL_LLM_PROVIDER overrides config and can block chatgpt activation until unset.
  ChatGPT OAuth uses an opencode/Codex-style private contract, not a stable public OpenAI API.
  If that private contract changes, reconnect with :connect openai or switch to API-key openai.

: named commands (PascalCase verbs)
`)

	// List the PascalCase verbs (sorted) with their command names, so this stays in
	// sync with the command definitions.
	named := append([]command.Info(nil), verbIndex.named...)
	sort.Slice(named, func(i, j int) bool { return named[i].Verb < named[j].Verb })
	for _, c := range named {
		fmt.Fprintf(&b, "  :%-14s %s\n", c.Verb, c.Name)
	}

	b.WriteString("\nAll commands (run via : or the matching PascalCase verb)\n")

	// Group the named commands by category, preserving definition order.
	var categories []string
	byCategory := make(map[string][]command.Info)
	for _, c := range verbIndex.named {
		if _, seen := byCategory[c.Category]; !seen {
			categories = append(categories, c.Category)
		}
		byCategory[c.Category] = append(byCategory[c.Category], c)
	}
	for _, cat := range categories {
		fmt.Fprintf(&b, "\n  %s\n", cat)
		for _, c := range byCategory[cat] {
			fmt.Fprintf(&b, "    %-24s %s\n", c.Name, c.Description)
		}
	}
	return b.String()
}
