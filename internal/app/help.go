package app

import (
	"fmt"
	"path/filepath"
	"sort"
	"strings"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/ShayCichocki/marginctl/internal/auth"
	"github.com/ShayCichocki/marginctl/internal/command"
)

// showHelp renders the keybinding/command reference in the results pane.
func (m *Model) showHelp() tea.Cmd {
	m.results.Show(command.Result{Type: command.ResultText, Content: m.helpText()})
	m.focusResults()
	return nil
}

// authStoreHelpPath is where the auth store lives for env, for :help.
func authStoreHelpPath(env auth.PathEnv) string {
	path, err := auth.AuthStorePathFor(env)
	if err != nil {
		return "(unknown: " + err.Error() + ")"
	}
	return path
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
  0 $        line start/end           g0 g$      screen row start/end
  gg G       top / bottom             { }        paragraphs
  %          matching bracket
  d c y      operators (dw, cw, y}…)  dd yy cc   line forms
  p P        paste after/before       r          replace char
  u Ctrl+R   undo / redo              /pat n N   search
  Ctrl+F/B   page down / up           Ctrl+D/U   half-page down / up
  counts compose: 3j, 2dd, d3w, and in Visual mode: v3j, v2w

: commands
`)
	// The builtin commands are listed from their definitions, in table order,
	// each row's static helpAfter lines after its own.
	for _, h := range verbIndex.builtinHelp {
		b.WriteString(h.text + "\n")
		if h.after != "" {
			b.WriteString(h.after + "\n")
		}
	}
	b.WriteString("\nLLM auth\n  :setup keeps API-key providers separate: " + setupProviderNames(setupProviderSource()) + ".\n")
	b.WriteString("  :connect openai activates provider chatgpt and stores ChatGPT OAuth locally.\n")
	b.WriteString("  Auth store path is auth.json under the platform data directory.\n")
	// The paths come from the resolver the auth store itself uses, given each
	// platform's base directory spelled as a user would write it.
	b.WriteString("  Unix: " + filepath.ToSlash(authStoreHelpPath(auth.PathEnv{GOOS: "linux", XDGDataHome: "${XDG_DATA_HOME:-~/.local/share}"})) + "\n")
	b.WriteString("  macOS: " + filepath.ToSlash(authStoreHelpPath(auth.PathEnv{GOOS: "darwin", HomeDir: "~"})) + "\n")
	b.WriteString("  Windows: " + strings.ReplaceAll(filepath.ToSlash(authStoreHelpPath(auth.PathEnv{GOOS: "windows", AppData: "%AppData%"})), "/", `\`) + "\n")
	b.WriteString(`  MARGINCTL_LLM_PROVIDER overrides config and can block chatgpt activation until unset.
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
