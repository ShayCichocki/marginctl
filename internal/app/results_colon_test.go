package app

import (
	"strings"
	"testing"

	"github.com/ShayCichocki/marginctl/internal/command"
	tea "github.com/charmbracelet/bubbletea"
)

func TestResultsColonRefusesNonProposalVerbs(t *testing.T) {
	for _, cmd := range []string{"help", "WordCount", "Tighten", "search x", "Compile"} {
		m := proposalPane(t)
		id := m.pendingAction.ID
		m = runColon(m, cmd)
		if !strings.Contains(m.notice, "Only :proposal-*, :proposals, :w and :q here") {
			t.Fatalf(":%s notice = %q", cmd, m.notice)
		}
		if m.pendingAction == nil || m.pendingAction.ID != id || len(m.pendingAction.batch().Proposals) != 2 ||
			m.focus != FocusResults || !strings.Contains(m.results.View(), "1. create characters/Zed") {
			t.Fatalf(":%s disturbed the batch", cmd)
		}
		if m.prompt.fromResults {
			t.Fatal("results-origin flag not reset after the prompt closed")
		}
	}
	// Allowed verbs still work, and the flag does not leak into the editor prompt.
	m := proposalPane(t)
	m = runColon(m, "proposal-skip 1")
	if len(m.pendingAction.batch().Proposals) != 1 {
		t.Fatal("proposal-skip refused")
	}
	m = runColon(m, "proposals")
	if m.notice != "" && strings.Contains(m.notice, "Only") {
		t.Fatalf(":proposals refused: %q", m.notice)
	}
	m = pressEsc(m) // leave the pane
	m = runColon(m, "help")
	if !strings.Contains(m.results.View(), "Editor") && !strings.Contains(m.results.View(), "help") {
		t.Fatalf("editor-origin :help should run:\n%s", m.results.View())
	}
}

// A mistyped proposal verb reports "unknown command", as it does everywhere
// else, and leaves the batch alone.
func TestResultsColonReportsMistypedProposalVerbAsUnknown(t *testing.T) {
	m := proposalPane(t)
	id := m.pendingAction.ID
	m = runColon(m, "proposal-acept 1")
	if m.notice != "unknown command: :proposal-acept" {
		t.Fatalf("notice = %q", m.notice)
	}
	if m.pendingAction == nil || m.pendingAction.ID != id || len(m.pendingAction.batch().Proposals) != 2 {
		t.Fatal("a mistyped proposal verb disturbed the batch")
	}
}

func TestResultsColonEscResetsOriginFlag(t *testing.T) {
	m := proposalPane(t)
	m = key(m, ":")
	if !m.prompt.fromResults {
		t.Fatal("origin not tracked")
	}
	m = pressEsc(m)
	if m.prompt.fromResults || m.pendingAction == nil {
		t.Fatal("esc must reset the flag and keep the batch")
	}
}

func TestColonNotOpenFromNonProposalResultsPanes(t *testing.T) {
	// A :replace confirm.
	m, _, _ := pendingModel(t)
	m = update(m, tea.WindowSizeMsg{Width: 200, Height: 40})
	m.executeCommand("replace Hello/Howdy")
	if m.pendingAction == nil || m.pendingAction.kind() != pendingReplace || m.focus != FocusResults {
		t.Fatalf("replace confirm not shown: %+v", m.pendingAction)
	}
	if m = key(m, ":"); m.activePrompt() != promptNone {
		t.Fatal(": must not open over a replace confirm")
	}
	// An LLM diff.
	m, _, _ = pendingModel(t)
	m = update(m, tea.WindowSizeMsg{Width: 200, Height: 40})
	armDiff(&m)
	m.focus = FocusResults
	if m = key(m, ":"); m.activePrompt() != promptNone {
		t.Fatal(": must not open over an LLM diff")
	}
	// Search results.
	m, _, _ = pendingModel(t)
	m = update(m, tea.WindowSizeMsg{Width: 200, Height: 40})
	m.showResult(command.Result{Type: command.ResultList, Items: []string{"a"}})
	if m = key(m, ":"); m.activePrompt() != promptNone {
		t.Fatal(": must not open over search results")
	}
}

func TestResultsPromptEmptyEnterSilent(t *testing.T) {
	m := proposalPane(t)
	m = runColon(m, "")
	if m.notice != "" || m.activePrompt() != promptNone {
		t.Fatalf("notice=%q prompt=%v", m.notice, m.activePrompt())
	}
}
