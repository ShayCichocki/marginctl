package app

import (
	"context"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/ShayCichocki/marginctl/internal/command"
	"github.com/ShayCichocki/marginctl/internal/llmcmd"
)

// startLLM stamps the one identity on the result its runner returns: the request id, the
// project and source file, and the buffer revision the request was dispatched against.
func TestDispatchStampsOneIdentity(t *testing.T) {
	m, _, _ := pendingModel(t)
	run := func(context.Context) tea.Cmd {
		return func() tea.Msg { return llmcmd.ResponseMsg{} }
	}
	cmd := m.startLLM(llmDef(t, "llm.tighten"), run)
	batch, ok := cmd().(tea.BatchMsg)
	if !ok || len(batch) == 0 {
		t.Fatalf("startLLM command = %T, want a batch", cmd())
	}
	msg, ok := batch[0]().(llmcmd.ResponseMsg)
	if !ok {
		t.Fatalf("first batched message is %T, want llmcmd.ResponseMsg", batch[0]())
	}
	op := msg.Operation
	if op.RequestID == 0 || op.RequestID != m.llmReq.id {
		t.Errorf("RequestID = %d, want the in-flight id %d", op.RequestID, m.llmReq.id)
	}
	if op.ProjectRoot != m.project.Root || op.SourceFile != m.project.CurrentFile {
		t.Errorf("project/source = %q %q, want %q %q", op.ProjectRoot, op.SourceFile, m.project.Root, m.project.CurrentFile)
	}
	if op.BufferRevision != m.bufferGen {
		t.Errorf("BufferRevision = %d, want %d", op.BufferRevision, m.bufferGen)
	}
	if op.Binding != command.BindRevision {
		t.Errorf("Binding = %v, want BindRevision", op.Binding)
	}
	if op != m.llmReq.operation {
		t.Errorf("message operation %+v differs from the recorded request operation %+v", op, m.llmReq.operation)
	}
}
