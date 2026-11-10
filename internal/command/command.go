package command

import (
	"strings"
)

// ResultType indicates what kind of output a command produces
type ResultType int

const (
	ResultNone ResultType = iota
	ResultText
	ResultList
	ResultError
	ResultDiff           // Shows diff with accept/reject options
	ResultVoiceGuide     // Proposed voice guide with accept/reject (writes a file on accept)
	ResultConfirm        // A yes/no confirmation prompt (Content is the question)
	ResultStateProposals // Proposed new state-bible entries (create-on-accept)
)

// StateProposal is a candidate story-bible entry extracted from prose.
type StateProposal struct {
	Category string // characters, locations, timeline, relationships, objects, threads, or custom
	Name     string
	Summary  string // a short description that seeds the new file's body
	Action   string // create, update, or append
	Target   string // project-relative state target when updating/appending
	Original string // exact target content used to build the review diff
	Proposed string // exact content to persist on accept
}

// SearchTarget locates a search hit so the results pane can jump to it. A zero
// value (empty Path) marks a non-navigable display line (a header/blank).
type SearchTarget struct {
	Path string
	Line int // 1-based line number within Path
}

// Result holds command execution output
type Result struct {
	Type    ResultType
	Content string   // For text and error types
	Items   []string // For list type

	// SearchTargets, when set, aligns 1:1 with Items and makes the list
	// navigable: pressing Enter on a line with a non-empty Path jumps to it.
	SearchTargets []SearchTarget

	// StateProposals holds candidate bible entries (Type == ResultStateProposals).
	StateProposals []StateProposal
	// StateSkipped counts model proposals dropped as malformed at parse time
	// (empty name, unknown category or action, control characters, bad target).
	StateSkipped int

	// Diff fields (used when Type == ResultDiff)
	OriginalText string // The text being replaced
	ProposedText string // The LLM's suggestion
	StartLine    int    // Where to apply the change (0-indexed)
	EndLine      int    // End of text range (inclusive)
	StartCol     int    // Column of the first selected char on StartLine
	EndCol       int    // Column of the last selected char on EndLine (inclusive)

	// DiffLabel names what a diff compares in the narrow header ("" means
	// "selection"). ReviewOnly marks a display-only diff: the pane never accepts
	// or rejects it itself, the app maps its keys to per-proposal actions.
	DiffLabel  string
	ReviewOnly bool

	Intent Intent
}

// Intent is a closed set of side-effect requests. Commands only validate an
// immutable Context and return one of these values; the root app owns policy,
// persistence, conflict handling, and asynchronous execution.
type Intent interface{ commandIntent() }

// PromptKind names the bottom-line prompt a PromptIntent opens.
type PromptKind uint8

const (
	PromptNewProject PromptKind = iota + 1
	PromptOpenProject
	PromptNewChapter
)

// Pane names the left-pane navigator a PaneIntent shows.
type Pane uint8

const (
	PaneOutline Pane = iota
	PaneProject
	PaneState
)

type (
	PromptIntent          struct{ Kind PromptKind }
	PaneIntent            struct{ Pane Pane }
	QuitIntent            struct{ Force bool }
	CompileIntent         struct{ Force bool }
	WordCountIntent       struct{}
	InitializeStateIntent struct{}
	CreateStateIntent     struct{ Category, Name, Body string }
	AppendStateIntent     struct{ Path, Text string }
)

func (PromptIntent) commandIntent()          {}
func (PaneIntent) commandIntent()            {}
func (QuitIntent) commandIntent()            {}
func (CompileIntent) commandIntent()         {}
func (WordCountIntent) commandIntent()       {}
func (InitializeStateIntent) commandIntent() {}
func (CreateStateIntent) commandIntent()     {}
func (AppendStateIntent) commandIntent()     {}

// Context provides commands with access to app state
type Context struct {
	// These will be set by the app before executing
	EditorContent string
	EditorDirty   bool
	CurrentFile   string
	IsProject     bool
	HasState      bool

	// Selection info (for LLM commands)
	HasSelection      bool
	SelectedText      string
	SelectionStart    int // line number of the first selected char
	SelectionEnd      int // line number of the last selected char
	SelectionStartCol int // column of the first selected char on SelectionStart
	SelectionEndCol   int // column of the last selected char on SelectionEnd (inclusive)

	// State files (for continuity checking)
	StateFilePaths map[string]string // immutable logical name -> path snapshot
	VoiceGuide     string
	VoiceGuidePath string

	// Project management
}

// ExecuteFunc is the signature for command execution
type ExecuteFunc func(ctx *Context) Result

// Info is what dispatch, completion, and :help know about a named command.
// Registry commands here and the LLM commands in internal/llmcmd share it.
type Info struct {
	ID          string   // Unique identifier (e.g., "manuscript.compile")
	Verb        string   // The ":" verb; it completes and :help lists it
	Aliases     []string // Back-compat verbs: they dispatch but never complete
	Name        string   // Display name (e.g., "Compile Manuscript")
	Description string   // Short help text
	Category    string   // For grouping (e.g., "Chapter", "State")
}

// Command is a synchronous named command: Execute validates an immutable Context
// snapshot and returns a Result, usually carrying a typed Intent.
type Command struct {
	Info
	Execute ExecuteFunc
}

// Binding says which buffer state an asynchronous result stays valid for.
type Binding uint8

const (
	// BindRevision binds a result to the exact buffer revision it was requested
	// against. Results that splice into the buffer (selection edits) use it. It is
	// the zero value, so an operation without a binding gets the strict rule.
	BindRevision Binding = iota
	// BindSource lets a result survive edits made while its request ran. It stays
	// bound to its request, project, and source file, and dies on a reload.
	BindSource
)

// Operation identifies the immutable context in which asynchronous output was
// requested. The app creates it at dispatch, and it travels with the request, its
// result, and the accept message; the app validates it before both display and
// acceptance. It is plain comparable data: request-side state that needs another
// package (the target's file fingerprint) stays with the app's request state.
type Operation struct {
	RequestID      int
	Binding        Binding
	ProjectRoot    string
	SourceFile     string
	BufferRevision int
	Target         string
	Provider       string
	Model          string
}

// Registry holds all registered commands
type Registry struct {
	commands []Command
	// byID maps a command ID to its index in commands. Storing an index rather
	// than a *Command avoids dangling pointers: appending to commands can move
	// its backing array, which would invalidate any cached element pointers.
	byID map[string]int
}

// NewRegistry creates a new command registry
func NewRegistry() *Registry {
	return &Registry{
		commands: make([]Command, 0),
		byID:     make(map[string]int),
	}
}

// Register adds a command to the registry
func (r *Registry) Register(cmd Command) {
	r.commands = append(r.commands, cmd)
	r.byID[cmd.ID] = len(r.commands) - 1
}

// Get retrieves a command by ID (nil if none). The pointer is computed from the
// current backing array on each call, so it is always valid.
func (r *Registry) Get(id string) *Command {
	idx, ok := r.byID[id]
	if !ok {
		return nil
	}
	return &r.commands[idx]
}

// All returns all registered commands
func (r *Registry) All() []Command {
	return r.commands
}

// RegisterDefaults adds the standard commands to the registry
func (r *Registry) RegisterDefaults() {
	// Project commands
	r.Register(Command{
		Info: Info{
			ID:          "project.new",
			Verb:        "NewProject",
			Name:        "New Project",
			Description: "Create a new project at a path",
			Category:    "Project",
		},
		Execute: func(ctx *Context) Result {
			if ctx.EditorDirty {
				return Result{Type: ResultError, Content: "Unsaved changes. Save first or use :q!"}
			}
			return Result{Type: ResultNone, Intent: PromptIntent{Kind: PromptNewProject}}
		},
	})

	r.Register(Command{
		Info: Info{
			ID:          "project.open",
			Verb:        "OpenProject",
			Name:        "Open Project",
			Description: "Open an existing project or file",
			Category:    "Project",
		},
		Execute: func(ctx *Context) Result {
			if ctx.EditorDirty {
				return Result{Type: ResultError, Content: "Unsaved changes. Save first or use :q!"}
			}
			return Result{Type: ResultNone, Intent: PromptIntent{Kind: PromptOpenProject}}
		},
	})

	r.Register(Command{
		Info: Info{
			ID:          "file.close",
			Verb:        "CloseFile",
			Name:        "Close File",
			Description: "Close current file (with dirty check)",
			Category:    "File",
		},
		Execute: func(ctx *Context) Result {
			if ctx.EditorDirty {
				return Result{Type: ResultError, Content: "Unsaved changes. Save first or use :q!"}
			}
			return Result{Type: ResultNone, Intent: QuitIntent{}}
		},
	})

	// Chapter commands
	r.Register(Command{
		Info: Info{
			ID:          "chapter.new",
			Verb:        "NewChapter",
			Name:        "New Chapter",
			Description: "Create a new chapter",
			Category:    "Chapter",
		},
		Execute: func(ctx *Context) Result {
			if !ctx.IsProject {
				return Result{Type: ResultError, Content: "Not in a project"}
			}
			if ctx.EditorDirty {
				return Result{Type: ResultError, Content: "Unsaved changes"}
			}
			return Result{Type: ResultNone, Intent: PromptIntent{Kind: PromptNewChapter}}
		},
	})

	r.Register(Command{
		Info: Info{
			ID:          "chapter.list",
			Verb:        "ShowChapters",
			Name:        "Show Chapters",
			Description: "Switch to project navigator",
			Category:    "Chapter",
		},
		Execute: func(ctx *Context) Result {
			if !ctx.IsProject {
				return Result{Type: ResultError, Content: "Not in a project"}
			}
			return Result{Type: ResultNone, Intent: PaneIntent{Pane: PaneProject}}
		},
	})

	// Whole-manuscript commands
	r.Register(Command{
		Info: Info{
			ID:          "manuscript.wordcount",
			Verb:        "WordCount",
			Aliases:     []string{"words"},
			Name:        "Word Count",
			Description: "Total and per-chapter word count for the whole manuscript",
			Category:    "Manuscript",
		},
		Execute: func(ctx *Context) Result {
			if !ctx.IsProject {
				return Result{Type: ResultError, Content: "Not in a project"}
			}
			return Result{Type: ResultNone, Intent: WordCountIntent{}}
		},
	})

	r.Register(Command{
		Info: Info{
			ID:          "manuscript.compile",
			Verb:        "Compile",
			Aliases:     []string{"compile"},
			Name:        "Compile Manuscript",
			Description: "Concatenate all chapters into a single Markdown document",
			Category:    "Manuscript",
		},
		Execute: func(ctx *Context) Result {
			if !ctx.IsProject {
				return Result{Type: ResultError, Content: "Not in a project"}
			}
			return Result{Type: ResultNone, Intent: CompileIntent{}}
		},
	})

	r.Register(Command{
		Info: Info{
			ID:          "manuscript.compile-force",
			Verb:        "Compile!",
			Name:        "Compile Manuscript (overwrite)",
			Description: "Compile and replace a manuscript.md that :Compile did not write (keeps a .bak)",
			Category:    "Manuscript",
		},
		Execute: func(ctx *Context) Result {
			if !ctx.IsProject {
				return Result{Type: ResultError, Content: "Not in a project"}
			}
			return Result{Type: ResultNone, Intent: CompileIntent{Force: true}}
		},
	})

	// View commands
	r.Register(Command{
		Info: Info{
			ID:          "outline.show",
			Verb:        "ShowOutline",
			Name:        "Show Outline",
			Description: "Switch to document outline",
			Category:    "View",
		},
		Execute: func(ctx *Context) Result {
			return Result{Type: ResultNone, Intent: PaneIntent{Pane: PaneOutline}}
		},
	})

	r.Register(Command{
		Info: Info{
			ID:          "state.init",
			Verb:        "InitState",
			Name:        "Initialize State",
			Description: "Create missing state directories and starter files",
			Category:    "State",
		},
		Execute: func(ctx *Context) Result {
			if !ctx.IsProject {
				return Result{Type: ResultError, Content: "Not in a project"}
			}
			return Result{Type: ResultNone, Intent: InitializeStateIntent{}}
		},
	})

	r.Register(Command{
		Info: Info{
			ID:          "state.show",
			Verb:        "ShowState",
			Name:        "Show State Files",
			Description: "Switch to state navigator",
			Category:    "State",
		},
		Execute: func(ctx *Context) Result {
			if !ctx.IsProject {
				return Result{Type: ResultError, Content: "Not in a project"}
			}
			if !ctx.HasState {
				return Result{Type: ResultError, Content: "No state/ directory. Run :InitState first"}
			}
			return Result{Type: ResultNone, Intent: PaneIntent{Pane: PaneState}}
		},
	})

	// State management from the selection (":" from Visual mode keeps it)
	r.Register(Command{
		Info: Info{
			ID:          "state.add-character",
			Verb:        "AddCharacter",
			Name:        "Add as Character",
			Description: "Create character from selected text",
			Category:    "State",
		},
		Execute: func(ctx *Context) Result {
			if !ctx.HasSelection || strings.TrimSpace(ctx.SelectedText) == "" {
				return Result{Type: ResultError, Content: "No text selected"}
			}
			if !ctx.HasState {
				return Result{Type: ResultError, Content: "No state/ directory. Run :InitState first"}
			}
			return Result{Type: ResultNone, Intent: CreateStateIntent{Category: "characters", Name: ctx.SelectedText}}
		},
	})

	r.Register(Command{
		Info: Info{
			ID:          "state.add-location",
			Verb:        "AddLocation",
			Name:        "Add as Location",
			Description: "Create location from selected text",
			Category:    "State",
		},
		Execute: func(ctx *Context) Result {
			if !ctx.HasSelection || strings.TrimSpace(ctx.SelectedText) == "" {
				return Result{Type: ResultError, Content: "No text selected"}
			}
			if !ctx.HasState {
				return Result{Type: ResultError, Content: "No state/ directory. Run :InitState first"}
			}
			return Result{Type: ResultNone, Intent: CreateStateIntent{Category: "locations", Name: ctx.SelectedText}}
		},
	})

	r.Register(Command{
		Info: Info{
			ID:          "state.add-timeline",
			Verb:        "AddTimeline",
			Name:        "Add to Timeline",
			Description: "Append selected text to timeline",
			Category:    "State",
		},
		Execute: func(ctx *Context) Result {
			if !ctx.HasSelection || strings.TrimSpace(ctx.SelectedText) == "" {
				return Result{Type: ResultError, Content: "No text selected"}
			}
			if !ctx.HasState {
				return Result{Type: ResultError, Content: "No state/ directory. Run :InitState first"}
			}
			return Result{Type: ResultNone, Intent: AppendStateIntent{Path: "timeline.md", Text: ctx.SelectedText}}
		},
	})
}
