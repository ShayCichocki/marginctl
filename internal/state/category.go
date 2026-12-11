package state

import (
	"sort"
	"strings"
)

// ProposalRule says whether an LLM state proposal may target a category.
type ProposalRule int

const (
	// ProposalNever: no proposal may target the category.
	ProposalNever ProposalRule = iota
	// ProposalAlways: any proposal may target it, including the legacy kind
	// that carries no action.
	ProposalAlways
	// ProposalWithAction: only an extended proposal, one that names an
	// explicit action, may target it.
	ProposalWithAction
)

// Category describes one built-in state category. The table returned by
// Categories is the single source for the category names, paths, labels, and
// navigator order; user-created directories under state/ are custom
// categories (StateCustom) and are not in it.
type Category struct {
	Type StateType
	// Name is how commands and LLM proposals name the category ("characters").
	Name string
	// Aliases are other names a proposal may use ("open_threads").
	Aliases []string
	// Path is relative to state/: the directory of entries when Dir is set,
	// otherwise the single file.
	Path string
	Dir  bool
	// Label is the display label (navigator header, StateType.String).
	Label string
	// NavOrder orders the navigator, lowest first. Custom categories follow
	// every built-in one.
	NavOrder int
	// Proposal says whether an LLM proposal may target the category.
	Proposal ProposalRule
	// Seed is the starter content Initialize writes for a single-file
	// category.
	Seed string
}

// StyleDir is the state/ subdirectory holding the voice guide. It is scanned
// as a custom category but created by Initialize; VoiceGuidePath is the guide,
// relative to state/.
const (
	StyleDir       = "style"
	VoiceGuidePath = StyleDir + "/voice.md"
)

var categories = []Category{
	{Type: StateTimeline, Name: "timeline", Path: "timeline.md", Label: "Timeline",
		NavOrder: 0, Proposal: ProposalWithAction, Seed: "# Timeline\n\n"},
	{Type: StateThreads, Name: "threads", Aliases: []string{"open_threads"}, Path: "open_threads.md", Label: "Threads",
		NavOrder: 1, Proposal: ProposalWithAction, Seed: "# Open Threads\n\n"},
	{Type: StateCharacter, Name: "characters", Path: "characters", Dir: true, Label: "Characters",
		NavOrder: 2, Proposal: ProposalAlways},
	{Type: StateLocation, Name: "locations", Path: "locations", Dir: true, Label: "Locations",
		NavOrder: 3, Proposal: ProposalAlways},
}

// Categories returns the built-in categories in navigator order. The slice is
// a copy; changing it changes nothing here.
func Categories() []Category {
	out := make([]Category, len(categories))
	copy(out, categories)
	for i := range out {
		out[i].Aliases = append([]string(nil), out[i].Aliases...)
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].NavOrder < out[j].NavOrder })
	return out
}

// CategoryFor returns the built-in category of t; false for StateCustom and
// unknown types.
func CategoryFor(t StateType) (Category, bool) {
	for _, c := range Categories() {
		if c.Type == t {
			return c, true
		}
	}
	return Category{}, false
}

// CategoryNamed returns the built-in category whose Name or one of whose
// Aliases equals name, ignoring case and surrounding space; false for a custom
// or unknown name.
func CategoryNamed(name string) (Category, bool) {
	name = strings.ToLower(strings.TrimSpace(name))
	for _, c := range Categories() {
		if c.Name == name {
			return c, true
		}
		for _, a := range c.Aliases {
			if a == name {
				return c, true
			}
		}
	}
	return Category{}, false
}

// IsBuiltinDir reports whether name is the directory of a built-in category,
// so a scan does not also list it as a custom category.
func IsBuiltinDir(name string) bool {
	for _, c := range categories {
		if c.Dir && c.Path == name {
			return true
		}
	}
	return false
}

// HoldsEntries reports whether t names a category of named entry files: a
// built-in directory category, or StateCustom.
func HoldsEntries(t StateType) bool {
	if t == StateCustom {
		return true
	}
	c, ok := CategoryFor(t)
	return ok && c.Dir
}
