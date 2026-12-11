package app

import (
	"os"
	"path/filepath"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/muesli/termenv"
)

// The configured theme reaches the chrome, not just the editor: the header
// bar, status bar, and left panes change with preset = "light".
func TestConfiguredThemeReachesChrome(t *testing.T) {
	prev := lipgloss.ColorProfile()
	lipgloss.SetColorProfile(termenv.TrueColor)
	t.Cleanup(func() { lipgloss.SetColorProfile(prev) })

	render := func(preset string) Model {
		cfgPath := isolateConfigEnv(t)
		if preset != "" {
			if err := os.MkdirAll(filepath.Dir(cfgPath), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(cfgPath, []byte("[theme]\npreset = \""+preset+"\"\n"), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		m := New()
		return update(m, tea.WindowSizeMsg{Width: 100, Height: 30})
	}
	dark, light := render(""), render("light")
	if dark.headerbar.View() == light.headerbar.View() {
		t.Error("header bar ignores the configured theme")
	}
	if dark.statusbar.View() == light.statusbar.View() {
		t.Error("status bar ignores the configured theme")
	}
	if dark.outline.View() == light.outline.View() {
		t.Error("outline ignores the configured theme")
	}
	if dark.projectnav.View() == light.projectnav.View() {
		t.Error("project navigator ignores the configured theme")
	}
	if dark.statenav.View() == light.statenav.View() {
		t.Error("state navigator ignores the configured theme")
	}
}
