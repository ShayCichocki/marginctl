package app

import (
	"errors"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/ShayCichocki/marginctl/internal/config"
	"github.com/ShayCichocki/marginctl/internal/headerbar"
	"github.com/ShayCichocki/marginctl/internal/llm"
	"github.com/ShayCichocki/marginctl/internal/notification"
	"github.com/ShayCichocki/marginctl/internal/outline"
	"github.com/ShayCichocki/marginctl/internal/statusbar"
	"github.com/ShayCichocki/marginctl/internal/theme"
)

type Focus int

const (
	FocusEditor Focus = iota
	FocusLeftPane
	FocusResults
)

// Model is the root model. Everything that belongs to the open project lives
// in the embedded workspace, which OpenPath replaces as a whole; the rest is
// app-scoped and survives a project switch (TestModelFieldsAreClassified).
type Model struct {
	workspace

	headerbar   headerbar.Model
	statusbar   statusbar.Model
	config      config.Config
	llmClient   *llm.Client
	persistence persistenceCoordinator
	styles      theme.Styles

	focus                  Focus
	width                  int
	height                 int
	layout                 Layout
	leftPaneVisible        bool
	distractionFree        bool
	navWidth, resultsWidth int

	// bufferGen changes on every buffer load or mutation. An LLM diff carries
	// the gen it was produced against; if the gen has moved on by the time the
	// diff comes back (or is accepted), the diff is stale and dropped so it can
	// never splice into the wrong lines/file. Like the other generations and
	// nextActionID it keeps counting across projects, so a late message from the
	// previous project can never match.
	bufferGen int
	// bufferLoadGen is the bufferGen value at the last file load. Results of
	// requests dispatched before it are discarded even when they do not splice.
	bufferLoadGen int
	outlineGen    uint64
	projectGen    uint64
	fsGen         uint64

	// unnamedBufferID identifies the unnamed buffer's swap across restarts.
	unnamedBufferID string

	nextActionID uint64

	// Interactive OAuth/device auth connection (:connect openai). The state
	// machine mirrors setup while long-running auth work runs through tea.Cmds.
	connect     connectState
	connectDeps connectDeps

	// bottomBar owns the bottom row's messages (err, notice, deferred notices)
	// and the prompt frame cache; its fields are promoted (m.notice, m.err).
	bottomBar
	// notifications is the persistent, typed notification queue.
	notifications notification.Model
	// prompt is the bottom-line prompt: the open prompt's kind, its text (owned
	// by prompt.input alone), and the context its handler needs.
	prompt bottomPrompt
}

type outlineDebounceMsg struct{ generation uint64 }

type outlineParsedMsg struct {
	generation uint64
	headings   []outline.Heading
}

const outlineDebounce = 75 * time.Millisecond

func New() Model {
	cfg, cfgErr := config.Load()

	styles := theme.NewStyles(paletteFromConfig(cfg.Theme))

	// Create LLM client
	llmClient := llm.NewClient(cfg.LLM)

	// Surface config problems on the bottom bar at startup (rendered until the
	// first keystroke) rather than swallowing them: a parse error or an unknown
	// key otherwise leaves the LLM silently misconfigured.
	var notice string
	noticeIsErr := false
	if cfgErr != nil {
		notice = "config error: " + cfgErr.Error()
		noticeIsErr = true
	} else if len(cfg.Notes) > 0 {
		notice = strings.Join(cfg.Notes, "; ")
		noticeIsErr = true
	} else if !config.FileExists() && !llmClient.IsConfigured() {
		// First run: no config file and no key from the environment. The editor
		// is fully usable without an LLM, so this is a hint, not an error.
		notice = "No LLM provider configured — :setup to connect one, :help for keybindings (the editor works without an LLM)"
	}

	m := Model{
		workspace:       newWorkspace(styles),
		headerbar:       headerbar.NewWithStyles(styles),
		statusbar:       statusbar.NewWithStyles(styles),
		config:          cfg,
		llmClient:       llmClient,
		styles:          styles,
		connectDeps:     defaultConnectDeps(),
		unnamedBufferID: loadUnnamedBufferID(),
		leftPaneVisible: true,
		navWidth:        24,
		resultsWidth:    60,
		bottomBar:       bottomBar{notice: notice, noticeIsErr: noticeIsErr},
	}
	// focus starts at its zero value, FocusEditor, matching the panes: a new
	// editor is focused and every other pane starts blurred.
	m.recovery = detectRecovery("", m.unnamedBufferID)
	if m.recovery.present {
		// An informational prompt, not a failure: keep it out of the red error
		// style (and off the error-promotion path) so it reads as guidance.
		m.setNotice("Unsaved changes recovered from a previous session — :recover to restore, :discard to delete")
	}
	return m
}

// paletteFromConfig builds a theme palette from the [theme] config: a preset
// ("dark"/"light") with optional per-color hex overrides layered on top.
func paletteFromConfig(tc config.ThemeConfig) theme.Palette {
	p := theme.Preset(tc.Preset)
	if tc.Primary != "" {
		p.Primary = tc.Primary
		p.Heading1 = tc.Primary
	}
	if tc.Accent != "" {
		p.Accent = tc.Accent
	}
	if tc.Text != "" {
		p.Text = tc.Text
		p.EditorText = tc.Text
	}
	if tc.Background != "" {
		p.BgDark = tc.Background
	}
	if tc.Heading != "" {
		p.Heading1 = tc.Heading
		p.Heading2 = tc.Heading
		p.Heading3 = tc.Heading
	}
	return p
}

func (m Model) Init() tea.Cmd {
	// Start the periodic swap-file autosave so a crash mid-edit is recoverable.
	return autosaveTick()
}

// errExternalChange is returned by a plain :w when CurrentFile changed on disk
// since it was loaded, so the write is refused until the user forces it (:w!).
var errExternalChange = errors.New("file changed on disk since load — :w! to overwrite")

var errSaveAsExists = errors.New("save-as target already exists — :w! <path> to overwrite")
