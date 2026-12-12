package app

import (
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/ShayCichocki/marginctl/internal/state"
	"github.com/ShayCichocki/marginctl/internal/statenav"
)

// A prompt's context lives exactly as long as the prompt: however it closes,
// nothing of it is left for the next prompt.
func TestClosingAPromptClearsItsContext(t *testing.T) {
	opens := map[string]func(Model) Model{
		"state entry": func(m Model) Model {
			return update(m, statenav.StateCreateMsg{Type: state.StateCustom, Category: "factions"})
		},
		"path": func(m Model) Model { return openPathPrompt(m, pathPrompt{purpose: pathSaveAs, quit: true}) },
		"setup": func(m Model) Model {
			_ = m.startSetup(true)
			m = typeText(m, "1")
			return update(m, tea.KeyMsg{Type: tea.KeyEnter}) // on to the key step
		},
	}
	closes := map[string]func(Model) Model{
		"esc":         func(m Model) Model { return update(m, tea.KeyMsg{Type: tea.KeyEscape}) },
		"empty enter": func(m Model) Model { return update(m, tea.KeyMsg{Type: tea.KeyEnter}) },
		"too small esc": func(m Model) Model {
			m = update(m, tea.WindowSizeMsg{Width: 10, Height: 5})
			return update(m, tea.KeyMsg{Type: tea.KeyEscape})
		},
	}
	for on, open := range opens {
		for cn, close := range closes {
			m := sizedModel(t)
			m = open(m)
			if m.activePrompt() == promptNone || m.prompt.promptContext == (promptContext{}) {
				t.Fatalf("%s: prompt not open with its context", on)
			}
			m = close(m)
			if on == "setup" && cn == "empty enter" {
				m = update(m, tea.KeyMsg{Type: tea.KeyEscape}) // an empty key re-asks
			}
			if m.activePrompt() != promptNone || m.prompt.promptContext != (promptContext{}) {
				t.Fatalf("%s closed by %s: prompt=%v context=%+v", on, cn, m.activePrompt(), m.prompt.promptContext)
			}
		}
	}
}
