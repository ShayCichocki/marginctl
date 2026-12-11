package theme

import "github.com/charmbracelet/lipgloss"

// Palette is the full set of colors the UI is built from. Values are hex strings
// so they can come straight from a [theme] config block. NewStyles turns a
// Palette into the concrete Styles each model owns.
type Palette struct {
	Primary   string
	Secondary string
	Accent    string
	Muted     string
	Text      string
	TextDim   string
	Border    string
	BgDark    string
	BgPanel   string
	OnPrimary string
	OnAccent  string

	Amber   string // category headers
	ErrorFg string // error/notice text

	Heading1    string // editor H1 (defaults to Primary)
	Heading2    string
	Heading3    string
	EditorText  string
	CursorFg    string
	DiffAdded   string
	DiffRemoved string
}

// Default is the built-in dark palette.
func Default() Palette {
	return Palette{
		Primary:     "#7C3AED",
		Secondary:   "#6B7280",
		Accent:      "#10B981",
		Muted:       "#4B5563",
		Text:        "#F9FAFB",
		TextDim:     "#9CA3AF",
		Border:      "#374151",
		BgDark:      "#111827",
		BgPanel:     "#1F2937",
		OnPrimary:   "#FFFFFF",
		OnAccent:    "#052E16",
		Amber:       "#F59E0B",
		ErrorFg:     "#F87171",
		Heading1:    "#7C3AED",
		Heading2:    "#8B5CF6",
		Heading3:    "#A78BFA",
		EditorText:  "#E5E7EB",
		CursorFg:    "#FFFFFF",
		DiffAdded:   "#10B981",
		DiffRemoved: "#EF4444",
	}
}

// Light is a built-in light preset.
func Light() Palette {
	return Palette{
		Primary:     "#6D28D9",
		Secondary:   "#6B7280",
		Accent:      "#059669",
		Muted:       "#9CA3AF",
		Text:        "#111827",
		TextDim:     "#4B5563",
		Border:      "#D1D5DB",
		BgDark:      "#FFFFFF",
		BgPanel:     "#F3F4F6",
		OnPrimary:   "#FFFFFF",
		OnAccent:    "#000000",
		Amber:       "#B45309",
		ErrorFg:     "#B91C1C",
		Heading1:    "#6D28D9",
		Heading2:    "#7C3AED",
		Heading3:    "#8B5CF6",
		EditorText:  "#111827",
		CursorFg:    "#FFFFFF",
		DiffAdded:   "#047857",
		DiffRemoved: "#B91C1C",
	}
}

// Preset returns a named preset ("light" → Light, anything else → Default).
func Preset(name string) Palette {
	if name == "light" {
		return Light()
	}
	return Default()
}

// Styles is an immutable, model-owned concrete theme. Building a second style
// set never mutates models which already own one.
type Styles struct {
	Primary, Secondary, Accent, Muted, Text, TextDim, Border                lipgloss.Color
	BgDark, BgPanel, OnPrimary, OnAccent, Amber, ErrorFg                    lipgloss.Color
	CursorFg, DiffAdded, DiffRemov                                          lipgloss.Color
	StatusBar, StatusBarMode, StatusBarFile, StatusBarDirty, StatusBarError lipgloss.Style
	EditorNormal, EditorCursor                                              lipgloss.Style
	FileNavPane, FileNavSelected, FileNavItem, FileNavDir                   lipgloss.Style
	FileNavCategory, FileNavCategorySelected, Focused, Unfocused            lipgloss.Style
	EditorH1, EditorH2, EditorH3, EditorTextStyle                           lipgloss.Style
	EditorLineNumber, EditorCursorLine, EditorSelection                     lipgloss.Style
	NavTitle, NavEmpty                                                      lipgloss.Style
}

func NewStyles(p Palette) Styles {
	s := Styles{
		Primary: lipgloss.Color(p.Primary), Secondary: lipgloss.Color(p.Secondary), Accent: lipgloss.Color(p.Accent),
		Muted: lipgloss.Color(p.Muted), Text: lipgloss.Color(p.Text), TextDim: lipgloss.Color(p.TextDim),
		Border: lipgloss.Color(p.Border), BgDark: lipgloss.Color(p.BgDark), BgPanel: lipgloss.Color(p.BgPanel),
		OnPrimary: lipgloss.Color(p.OnPrimary), OnAccent: lipgloss.Color(p.OnAccent), Amber: lipgloss.Color(p.Amber),
		ErrorFg: lipgloss.Color(p.ErrorFg), CursorFg: lipgloss.Color(p.CursorFg),
		DiffAdded: lipgloss.Color(p.DiffAdded), DiffRemov: lipgloss.Color(p.DiffRemoved),
	}
	s.StatusBar = lipgloss.NewStyle().Background(s.BgPanel).Foreground(s.Text).Padding(0, 1)
	s.StatusBarMode = lipgloss.NewStyle().Background(s.Primary).Foreground(s.OnPrimary).Padding(0, 1).Bold(true)
	s.StatusBarFile = lipgloss.NewStyle().Foreground(s.TextDim)
	s.StatusBarDirty = lipgloss.NewStyle().Foreground(s.Accent).Bold(true)
	s.StatusBarError = lipgloss.NewStyle().Background(s.BgPanel).Foreground(s.ErrorFg).Bold(true).Padding(0, 1)
	s.EditorNormal = lipgloss.NewStyle().Background(s.BgDark)
	s.EditorCursor = lipgloss.NewStyle().Background(s.Primary).Foreground(s.CursorFg)
	s.FileNavPane = lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).BorderForeground(s.Border).Background(s.BgPanel)
	s.FileNavSelected = lipgloss.NewStyle().Background(s.Primary).Foreground(s.OnPrimary).Bold(true)
	s.FileNavItem = lipgloss.NewStyle().Foreground(s.TextDim).Background(s.BgPanel)
	s.FileNavDir = lipgloss.NewStyle().Foreground(s.Accent).Bold(true)
	s.FileNavCategory = lipgloss.NewStyle().Foreground(s.Amber).Bold(true).MarginTop(1)
	s.FileNavCategorySelected = lipgloss.NewStyle().Background(s.Amber).Foreground(s.BgDark).Bold(true).MarginTop(1)
	s.Focused = lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).BorderForeground(s.Primary).Background(s.BgDark)
	s.Unfocused = lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).BorderForeground(s.Border).Background(s.BgDark)
	s.EditorH1 = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color(p.Heading1))
	s.EditorH2 = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color(p.Heading2))
	s.EditorH3 = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color(p.Heading3))
	s.EditorTextStyle = lipgloss.NewStyle().Foreground(lipgloss.Color(p.EditorText))
	s.EditorLineNumber = lipgloss.NewStyle().Foreground(s.Muted)
	s.EditorCursorLine = lipgloss.NewStyle().Background(s.BgPanel)
	s.EditorSelection = lipgloss.NewStyle().Background(s.Border).Foreground(s.Text)
	s.NavTitle = lipgloss.NewStyle().Foreground(s.TextDim).Background(s.BgPanel).Bold(true)
	s.NavEmpty = lipgloss.NewStyle().Foreground(s.TextDim)
	return s
}

// Deprecated package colors are the immutable dark defaults, retained only for
// internal/results, which has not been given its own Styles yet. Models own a
// Styles value and never read these.
var (
	Primary   = lipgloss.Color(Default().Primary)
	Text      = lipgloss.Color(Default().Text)
	TextDim   = lipgloss.Color(Default().TextDim)
	BgPanel   = lipgloss.Color(Default().BgPanel)
	DiffAdded = lipgloss.Color(Default().DiffAdded)
	DiffRemov = lipgloss.Color(Default().DiffRemoved)
)
