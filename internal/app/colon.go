package app

import (
	"errors"
	"fmt"
	"sort"
	"strings"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/ShayCichocki/marginctl/internal/command"
	"github.com/ShayCichocki/marginctl/internal/llmcmd"
)

// colonVerb is what one ":" verb runs.
type colonVerb struct {
	run         func(m *Model, verb, arg string) tea.Cmd
	completes   bool // false only for a registry command's Aliases
	fromResults bool // builtin rows only: may run from the prompt opened on the results pane
}

// colonIndex is the one index of ":" verbs. verbs drives dispatch and the
// results-pane allowlist, completable drives Tab completion, and named drives the
// generated lists in :help.
type colonIndex struct {
	verbs       map[string]colonVerb
	completable []string       // sorted completable verbs
	named       []command.Info // registry definitions, then LLM definitions, in definition order
	builtinHelp []builtinHelp  // each builtin row's non-empty :help lines, in table order
}

// builtinHelp is one builtin row's :help lines and the static lines after them.
type builtinHelp struct {
	text  string
	after string
}

// verbIndex is read-only after init.
var verbIndex colonIndex

// The index is built in init, not in a package-level initializer: the builtin
// rows reach showHelp and helpText, which read verbIndex.named, and an
// initializer that depends on itself is a compile-time initialization cycle.
func init() {
	reg := command.NewRegistry()
	reg.RegisterDefaults()
	idx, err := buildColonIndex(builtinCommands, reg.All(), llmcmd.Commands())
	if err != nil {
		panic(err) // a programming error that every test run hits
	}
	verbIndex = idx
}

// buildColonIndex indexes every builtin row verb, every registry Verb and Alias,
// and every LLM Verb. It fails on an empty verb or a verb defined more than once.
func buildColonIndex(rows []builtinCommand, registry []command.Command, llmDefs []llmcmd.Command) (colonIndex, error) {
	idx := colonIndex{verbs: make(map[string]colonVerb)}
	add := func(verb string, v colonVerb) error {
		if verb == "" {
			return errors.New("colon index: a command has an empty verb")
		}
		if _, dup := idx.verbs[verb]; dup {
			return fmt.Errorf("colon index: verb %q is defined more than once", verb)
		}
		idx.verbs[verb] = v
		if v.completes {
			idx.completable = append(idx.completable, verb)
		}
		return nil
	}
	for _, bc := range rows {
		if bc.helpAfter != "" && bc.help == "" {
			return colonIndex{}, fmt.Errorf("colon index: row %v has helpAfter but no help", bc.verbs)
		}
		if bc.help != "" && len(bc.verbs) > 0 {
			idx.builtinHelp = append(idx.builtinHelp, builtinHelp{text: bc.help, after: bc.helpAfter})
		}
		for _, verb := range bc.verbs {
			if err := add(verb, colonVerb{run: bc.run, completes: true, fromResults: bc.fromResults}); err != nil {
				return colonIndex{}, err
			}
		}
	}
	// The closures take the address of the per-iteration range variable (Go 1.22
	// semantics), so each verb runs its own definition.
	for _, c := range registry {
		run := func(m *Model, _, _ string) tea.Cmd { return m.runRegistryCommand(&c) }
		if err := add(c.Verb, colonVerb{run: run, completes: true}); err != nil {
			return colonIndex{}, err
		}
		for _, alias := range c.Aliases {
			if err := add(alias, colonVerb{run: run}); err != nil {
				return colonIndex{}, err
			}
		}
		idx.named = append(idx.named, c.Info)
	}
	for _, d := range llmDefs {
		run := func(m *Model, _, _ string) tea.Cmd { return m.runLLMCommand(&d) }
		if err := add(d.Verb, colonVerb{run: run, completes: true}); err != nil {
			return colonIndex{}, err
		}
		for _, alias := range d.Aliases {
			if err := add(alias, colonVerb{run: run}); err != nil {
				return colonIndex{}, err
			}
		}
		idx.named = append(idx.named, d.Info)
	}
	sort.Strings(idx.completable)
	return idx, nil
}

// allColonVerbs returns the sorted set of completable ":" verbs. Back-compat
// aliases are excluded.
func allColonVerbs() []string {
	return verbIndex.completable
}

// matchColonPrefix returns the completable verbs starting with prefix
// (case-sensitive, as vim user commands require their leading capital), sorted.
// An empty prefix returns every verb.
func matchColonPrefix(prefix string) []string {
	var out []string
	for _, v := range allColonVerbs() {
		if strings.HasPrefix(v, prefix) {
			out = append(out, v)
		}
	}
	return out
}
