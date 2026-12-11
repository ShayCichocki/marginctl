package projectnav

import (
	"testing"

	"github.com/charmbracelet/lipgloss"
	"github.com/muesli/termenv"

	"github.com/ShayCichocki/marginctl/internal/project"
	"github.com/ShayCichocki/marginctl/internal/theme"
)

func forceTrueColor(t *testing.T) {
	t.Helper()
	prev := lipgloss.ColorProfile()
	lipgloss.SetColorProfile(termenv.TrueColor)
	t.Cleanup(func() { lipgloss.SetColorProfile(prev) })
}

// The configured theme must reach this pane: a light palette and a custom
// accent each change what View draws.
func TestViewFollowsConfiguredTheme(t *testing.T) {
	forceTrueColor(t)
	build := func(p theme.Palette) string {
		m := NewWithStyles(theme.NewStyles(p))
		m.SetChapters([]project.FileEntry{{Name: "001_a.md", Path: "/a", Title: "A"}, {Name: "002_b.md", Path: "/b", Title: "B"}})
		m.SetCurrentFile("/a")
		m.SetSize(30, 6)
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
