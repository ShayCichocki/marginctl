package statenav

import (
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/muesli/termenv"

	"github.com/ShayCichocki/marginctl/internal/state"
	"github.com/ShayCichocki/marginctl/internal/theme"
)

func forceTrueColor(t *testing.T) {
	t.Helper()
	prev := lipgloss.ColorProfile()
	lipgloss.SetColorProfile(termenv.TrueColor)
	t.Cleanup(func() { lipgloss.SetColorProfile(prev) })
}

func key(s string) tea.KeyMsg {
	if s == "enter" {
		return tea.KeyMsg{Type: tea.KeyEnter}
	}
	return tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(s)}
}

// The configured theme must reach this pane: a light palette and a custom
// accent each change what View draws.
func TestViewFollowsConfiguredTheme(t *testing.T) {
	forceTrueColor(t)
	build := func(p theme.Palette) string {
		m := NewWithStyles(theme.NewStyles(p))
		m.SetStateFilesWithCategories([]state.StateFile{
			{Name: "A", Path: "/a", Type: state.StateCharacter, Category: "characters"},
			{Name: "B", Path: "/b", Type: state.StateCharacter, Category: "characters"},
		}, []string{"characters"})
		m.SetCurrentFile("/a")
		m.SetSize(30, 10)
		m.Focus()
		m, _ = m.Update(key("j")) // cursor off the current file so its accent style shows
		return m.View()
	}
	base := build(theme.Default())
	if build(theme.Default()) != base {
		t.Fatal("rendering is not deterministic")
	}
	if build(theme.Light()) == base {
		t.Error("light preset renders identically to the default theme")
	}
	accent := theme.Default()
	accent.Accent = "#FF00FF"
	if build(accent) == base {
		t.Error("custom accent renders identically to the default theme")
	}
}
