package app

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/ShayCichocki/marginctl/internal/command"
	"github.com/ShayCichocki/marginctl/internal/llmcmd"
	"github.com/ShayCichocki/marginctl/internal/projectnav"
)

// selectChapter drives Enter on a chapter in the navigator: the selection message
// returns the load command, and its result goes back through Update.
func selectChapter(m Model, path string) Model {
	m, cmd := updateCmd(m, projectnav.ChapterSelectedMsg{Path: path})
	if cmd == nil {
		return m
	}
	return update(m, cmd())
}

func TestLoadingFileRetiresResultOnScreen(t *testing.T) {
	t.Run("report after loading another file", loadingFileRetiresReport)
	t.Run("report after reloading the same file", reloadingSameFileRetiresReport)
	t.Run("proposal awaiting decision", loadingFileRetiresProposal)
}

func loadingFileRetiresReport(t *testing.T) {
	isolateAppEnv(t)
	m, _, ch2 := openTestModel(t)
	m = update(m, tea.WindowSizeMsg{Width: 140, Height: 40})
	_ = m.startLLM(llmDef(t, "llm.summarize"), noopLLM)
	op := m.llmReq.operation
	m = update(m, llmcmd.ResponseMsg{Operation: op, Result: command.Result{
		Type: command.ResultText, Content: "A summary of chapter one."}})
	if !m.results.Visible() {
		t.Fatalf("report not on screen; notice=%q", m.notice)
	}
	if strings.Contains(m.View(), "STALE") {
		t.Fatal("report is stale before any file load")
	}

	m = selectChapter(m, ch2)
	if m.project.CurrentFile != ch2 {
		t.Fatalf("chapter 2 did not load; notice=%q", m.notice)
	}
	view := m.View()
	if !strings.Contains(view, "STALE - actions disabled") || !strings.Contains(view, "[Stale: source context changed]") {
		t.Fatalf("report left on screen after loading another file was not marked stale:\n%s", view)
	}
}

// reloadingSameFileRetiresReport starts from a fresh, non-stale report for the open
// file and reloads that same file, so only the reload itself can mark it stale.
func reloadingSameFileRetiresReport(t *testing.T) {
	isolateAppEnv(t)
	m, ch1, _ := openTestModel(t)
	m = update(m, tea.WindowSizeMsg{Width: 140, Height: 40})
	if m.project.CurrentFile != ch1 {
		t.Fatalf("chapter 1 is not open: %s", m.project.CurrentFile)
	}
	_ = m.startLLM(llmDef(t, "llm.summarize"), noopLLM)
	op := m.llmReq.operation
	m = update(m, llmcmd.ResponseMsg{Operation: op, Result: command.Result{
		Type: command.ResultText, Content: "A summary of chapter one."}})
	if !m.results.Visible() || strings.Contains(m.View(), "STALE") {
		t.Fatalf("no fresh report on screen; notice=%q", m.notice)
	}

	m = selectChapter(m, ch1)

	view := m.View()
	if !strings.Contains(view, "STALE - actions disabled") || !strings.Contains(view, "[Stale: source context changed]") {
		t.Fatalf("report left on screen after reloading its own file was not marked stale:\n%s", view)
	}
}

func loadingFileRetiresProposal(t *testing.T) {
	isolateAppEnv(t)
	m, _, ch2 := openTestModel(t)
	m = update(m, tea.WindowSizeMsg{Width: 140, Height: 40})
	_ = m.startLLM(llmDef(t, "llm.tighten"), noopLLM)
	op := m.llmReq.operation
	m = update(m, llmcmd.ResponseMsg{Operation: op, Result: command.Result{
		Type: command.ResultDiff, OriginalText: "# Chapter 1", ProposedText: "tighter"}})
	if m.pendingAction == nil || !m.results.HasPendingProposal() {
		t.Fatalf("diff did not arrive; notice=%q", m.notice)
	}

	m = selectChapter(m, ch2)

	if m.pendingAction != nil || m.results.HasPendingProposal() {
		t.Fatalf("proposal survived loading another file: pending=%v", m.pendingAction)
	}
	view := m.View()
	if !strings.Contains(view, "Stale proposal: source context changed") || strings.Contains(view, "y accept") {
		t.Fatalf("pane still offers the old proposal:\n%s", view)
	}
}
