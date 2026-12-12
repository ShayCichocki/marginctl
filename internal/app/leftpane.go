package app

import (
	tea "github.com/charmbracelet/bubbletea"

	"github.com/ShayCichocki/marginctl/internal/command"
)

// LeftPaneMode selects the navigator the left pane shows. It is command.Pane,
// so a PaneIntent names a mode directly and there is no second enum to map.
type LeftPaneMode = command.Pane

const (
	PaneModeOutline = command.PaneOutline
	PaneModeProject = command.PaneProject
	PaneModeState   = command.PaneState
)

// navigator is what the app needs from a left-pane navigator.
type navigator interface {
	Focus()
	Blur()
	SetSize(width, height int)
	View() string
	// update routes msg to the navigator and stores the navigator it returns.
	update(msg tea.Msg) tea.Cmd
}

// leftPanes is the one table of left-pane modes, indexed by mode: the label
// the status bar shows and the sessions file stores, and the navigator the mode
// shows. Adding a mode is one entry here (and its navigator field on Model).
var leftPanes = [...]struct {
	label string
	nav   func(m *Model) navigator
}{
	PaneModeOutline: {"outline", func(m *Model) navigator { return navOf(&m.outline) }},
	PaneModeProject: {"project", func(m *Model) navigator { return navOf(&m.projectnav) }},
	PaneModeState:   {"state", func(m *Model) navigator { return navOf(&m.statenav) }},
}

// leftPaneLabel is mode's stable label; an unknown mode reads as the outline.
func leftPaneLabel(mode LeftPaneMode) string {
	if int(mode) >= len(leftPanes) {
		return leftPanes[PaneModeOutline].label
	}
	return leftPanes[mode].label
}

// leftPaneFromLabel maps a stored label back to its mode.
func leftPaneFromLabel(s string) (LeftPaneMode, bool) {
	for mode, p := range leftPanes {
		if p.label == s {
			return LeftPaneMode(mode), true
		}
	}
	return PaneModeOutline, false
}

// leftNav is the navigator of the current mode.
func (m *Model) leftNav() navigator {
	if int(m.leftPaneMode) >= len(leftPanes) {
		return leftPanes[PaneModeOutline].nav(m)
	}
	return leftPanes[m.leftPaneMode].nav(m)
}

// eachNav calls f with every navigator.
func (m *Model) eachNav(f func(navigator)) {
	for _, p := range leftPanes {
		f(p.nav(m))
	}
}

// navModel is a Bubbletea-style navigator sub-model: pointer methods for
// mutation, and Update returning the next value.
type navModel[T any] interface {
	*T
	Focus()
	Blur()
	SetSize(width, height int)
	View() string
	Update(msg tea.Msg) (T, tea.Cmd)
}

// navAdapter presents a navigator field of Model as a navigator.
type navAdapter[T any, P navModel[T]] struct{ p P }

func navOf[T any, P navModel[T]](p P) navAdapter[T, P] { return navAdapter[T, P]{p} }

func (a navAdapter[T, P]) Focus()                    { a.p.Focus() }
func (a navAdapter[T, P]) Blur()                     { a.p.Blur() }
func (a navAdapter[T, P]) SetSize(width, height int) { a.p.SetSize(width, height) }
func (a navAdapter[T, P]) View() string              { return a.p.View() }
func (a navAdapter[T, P]) update(msg tea.Msg) tea.Cmd {
	next, cmd := a.p.Update(msg)
	*a.p = next
	return cmd
}
