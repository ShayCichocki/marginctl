package headerbar

import (
	"github.com/charmbracelet/lipgloss"
	"strings"

	"github.com/ShayCichocki/marginctl/internal/theme"
)

type Model struct {
	width     int
	Title     string
	Project   string
	File      string
	Operation string
	// Alert is persistent attention text (for example an unresolved recovery
	// offer). It leads the bar so truncation keeps it.
	Alert  string
	styles theme.Styles
}

// New builds a header bar with the default dark theme.
func New() Model {
	return NewWithStyles(theme.NewStyles(theme.Default()))
}

// NewWithStyles builds a header bar that draws with styles.
func NewWithStyles(styles theme.Styles) Model {
	return Model{Title: "marginctl", styles: styles}
}

func (m *Model) SetWidth(width int) {
	m.width = width
}

func (m Model) View() string {
	if m.width == 0 {
		return ""
	}

	style := lipgloss.NewStyle().
		Background(m.styles.BgPanel).
		Foreground(m.styles.Text).
		Bold(true).
		Width(m.width).
		Align(lipgloss.Center)

	var parts []string
	if m.Alert != "" {
		parts = append(parts, m.Alert)
	}
	parts = append(parts, m.Title)
	if m.Project != "" {
		parts = append(parts, m.Project)
	}
	if m.File != "" {
		parts = append(parts, m.File)
	}
	if m.Operation != "" {
		parts = append(parts, "["+m.Operation+"]")
	}
	return style.Render(theme.Truncate(theme.Sanitize(strings.Join(parts, " / ")), m.width))
}
