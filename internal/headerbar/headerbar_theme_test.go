package headerbar

import (
	"testing"

	"github.com/charmbracelet/lipgloss"
	"github.com/muesli/termenv"

	"github.com/ShayCichocki/marginctl/internal/theme"
)

func forceTrueColor(t *testing.T) {
	t.Helper()
	prev := lipgloss.ColorProfile()
	lipgloss.SetColorProfile(termenv.TrueColor)
	t.Cleanup(func() { lipgloss.SetColorProfile(prev) })
}

// The configured theme must reach this pane: a light palette and a custom text
// color each change what View draws.
func TestViewFollowsConfiguredTheme(t *testing.T) {
	forceTrueColor(t)
	build := func(p theme.Palette) string {
		m := NewWithStyles(theme.NewStyles(p))
		m.SetWidth(40)
		return m.View()
	}
	base := build(theme.Default())
	if build(theme.Default()) != base {
		t.Fatal("rendering is not deterministic")
	}
	if build(theme.Light()) == base {
		t.Error("light preset renders identically to the default theme")
	}
	text := theme.Default()
	text.Text = "#FF00FF"
	if build(text) == base {
		t.Error("custom text color renders identically to the default theme")
	}
}
