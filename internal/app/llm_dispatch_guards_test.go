package app

import (
	"strings"
	"testing"

	"github.com/ShayCichocki/marginctl/internal/command"
	"github.com/ShayCichocki/marginctl/internal/llmcmd"
)

func TestLLMVerbWhileRequestLoadingIsRefused(t *testing.T) {
	isolateAppEnv(t)
	m := sizedModel(t)
	_ = m.startLLM(llmDef(t, "llm.continuity"), noopLLM)
	if !m.llmReq.loading {
		t.Fatal("first request did not start")
	}
	firstID := m.llmReq.id

	m = runColon(m, "Summarize")

	if got := lastRow(m.View()); !strings.Contains(got, "LLM request already in progress") {
		t.Fatalf("status row = %q, want the in-progress refusal", got)
	}
	if !m.llmReq.loading || m.llmReq.id != firstID {
		t.Fatalf("a second request replaced the first: loading=%v id=%d, want id %d", m.llmReq.loading, m.llmReq.id, firstID)
	}
}

func TestLLMVerbWhileProposalAwaitsDecisionIsRefused(t *testing.T) {
	isolateAppEnv(t)
	m := sizedModel(t)
	_ = m.startLLM(llmDef(t, "llm.tighten"), noopLLM)
	op := m.llmReq.operation
	m = update(m, llmcmd.ResponseMsg{Operation: op, Result: command.Result{
		Type: command.ResultDiff, OriginalText: "# Chapter 1", ProposedText: "tighter"}})
	if !m.results.HasPendingProposal() || m.pendingAction == nil {
		t.Fatalf("diff did not arrive; notice=%q", m.notice)
	}
	if m.llmReq.loading {
		t.Fatal("request still loading after its result arrived")
	}
	reqID := m.llmReq.id
	actionID := m.pendingAction.ID
	// The diff pane has focus after the result arrives and does not open ":".
	m.focus = FocusEditor
	m.editor.Focus()

	m = runColon(m, "Summarize")

	if got := lastRow(m.View()); !strings.Contains(got, "Decide the pending proposal first (y/n)") {
		t.Fatalf("status row = %q, want the pending-proposal refusal", got)
	}
	if m.llmReq.loading || m.llmReq.id != reqID {
		t.Fatalf("a request started over an undecided proposal: loading=%v id=%d, want id %d", m.llmReq.loading, m.llmReq.id, reqID)
	}
	if !m.results.HasPendingProposal() || m.pendingAction == nil || m.pendingAction.ID != actionID {
		t.Fatal("the undecided proposal was replaced")
	}
}
