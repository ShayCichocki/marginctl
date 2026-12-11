package app

import (
	"errors"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/ShayCichocki/marginctl/internal/llm"
	"github.com/ShayCichocki/marginctl/internal/llmcmd"
	"github.com/ShayCichocki/marginctl/internal/project"
)

func TestPromptFrameShowsStreamErrorWhilePromptOpen(t *testing.T) {
	m, _, _ := openTestModel(t)
	m = update(m, tea.WindowSizeMsg{Width: 200, Height: 30})
	_ = m.startLLM(llmDef(t, "llm.summarize"), noopLLM)
	op := m.llmReq.operation
	m = update(m, keyRunes(":"))
	_ = m.View()
	m = update(m, llmcmd.StreamStartMsg{Operation: op, Ch: make(chan llm.StreamEvent)})
	_ = m.View()
	m = update(m, llmcmd.StreamEndMsg{Operation: op, Err: errors.New("EXPLODED")})
	v := m.View()
	if m.activePrompt() != promptCommand {
		t.Fatalf("prompt closed unexpectedly")
	}
	if !strings.Contains(v, "EXPLODED") {
		t.Fatalf("stale pane frame: stream error missing while the prompt is open")
	}
	if got := lastRow(v); !strings.HasPrefix(got, ":") {
		t.Fatalf("prompt row lost: %q", got)
	}
}

func TestPromptFrameShowsReplacedSearchResultsWhilePromptOpen(t *testing.T) {
	m, ch1, _ := openTestModel(t)
	m = update(m, tea.WindowSizeMsg{Width: 200, Height: 30})
	m = update(m, keyRunes(":"))
	_ = m.View()
	deliver := func(word string) {
		m = update(m, fsResultMsg{projectGen: m.projectGen, fsGen: m.fsGen, kind: "search",
			value: searchFSResult{pattern: word, matches: []project.SearchMatch{
				{Chapter: "001", Line: 1, Text: word + " hit", Path: ch1}}}})
	}
	deliver("alpha")
	if v := m.View(); !strings.Contains(v, "alpha hit") {
		t.Fatalf("first search result not drawn while the prompt is open")
	}
	deliver("beta")
	v := m.View()
	if !strings.Contains(v, "beta hit") || strings.Contains(v, "alpha hit") {
		t.Fatalf("replaced search results not drawn while the prompt is open")
	}
	if m.activePrompt() != promptCommand {
		t.Fatalf("prompt closed unexpectedly")
	}
}

func TestPromptTypingReusesFrame(t *testing.T) {
	m, _, _ := openTestModel(t)
	m = update(m, tea.WindowSizeMsg{Width: 120, Height: 30})
	m = update(m, keyRunes(":"))
	if !m.promptMainValid {
		t.Fatalf("opening the prompt did not store the prompt frame")
	}
	renders := m.promptFrameRenders
	m = update(m, keyRunes("a"))
	if !m.promptMainValid || m.promptFrameRenders != renders {
		t.Fatalf("typing into the prompt must keep the cached frame")
	}
	m = update(m, tea.KeyMsg{Type: tea.KeyTab})
	if !m.promptMainValid || m.promptFrameRenders != renders {
		t.Fatalf("Tab completion must keep the cached frame")
	}
	m = update(m, autosaveTickMsg{})
	if m.promptFrameRenders != renders+1 {
		t.Fatalf("any other message must render the cached frame again")
	}
}

// Reopening the ":" prompt without touching the editor in between must still
// render the full editor frame. The main-pane cache is blanked when no prompt is
// active; if its key were left pointing at the stale "" view, the next prompt
// opened in the same editor state would match that key and reuse the empty
// string — collapsing the main pane so the ":" bar renders up under the header.
func TestReopenCommandPromptKeepsEditorFrame(t *testing.T) {
	m, _, _ := openTestModel(t)
	m = update(m, tea.WindowSizeMsg{Width: 120, Height: 30})

	// First ":" session, then Esc — leaves the editor state untouched.
	m = update(m, keyRunes(":"))
	if out := m.View(); !strings.Contains(out, "EDITOR") {
		t.Fatalf("first command prompt dropped the editor frame:\n%s", out)
	}
	m = update(m, tea.KeyMsg{Type: tea.KeyEsc})

	// A normal editor frame renders between prompts (the TUI redraws every frame).
	// This is what blanks the cached prompt view while leaving its key behind.
	if out := m.View(); !strings.Contains(out, "EDITOR") {
		t.Fatalf("editor frame missing after closing the prompt:\n%s", out)
	}

	// Reopen ":" with the editor in the identical revision/cursor/layout state.
	m = update(m, keyRunes(":"))
	out := m.View()
	if !strings.Contains(out, "EDITOR") {
		t.Fatalf("reopening the command prompt collapsed the editor frame:\n%s", out)
	}
}
