package app

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ShayCichocki/marginctl/internal/command"
	"github.com/ShayCichocki/marginctl/internal/fsutil"
	"github.com/ShayCichocki/marginctl/internal/llm"
	"github.com/ShayCichocki/marginctl/internal/llmcmd"
	"github.com/ShayCichocki/marginctl/internal/projectnav"
	"github.com/ShayCichocki/marginctl/internal/results"
)

func operationFor(m Model, id int, binding command.Binding) command.Operation {
	return command.Operation{RequestID: id, Binding: binding, ProjectRoot: m.project.Root,
		SourceFile: m.project.CurrentFile, BufferRevision: m.bufferGen,
		Provider: m.llmClient.Provider(), Model: m.llmClient.Model()}
}

func TestDelayedProjectScopedResultsCannotCrossProjects(t *testing.T) {
	m, _, _ := openTestModel(t)
	op := operationFor(m, 1, command.BindSource)
	m.llmReq.id = 1
	rootB, _, _ := newTestProject(t)
	if err := m.OpenPath(rootB); err != nil {
		t.Fatal(err)
	}

	m = update(m, llmcmd.ResponseMsg{Operation: op, Result: command.Result{
		Type: command.ResultStateProposals, StateProposals: []command.StateProposal{{Category: "characters", Name: "Late"}},
	}})
	if m.pendingAction != nil || m.results.HasPendingProposal() {
		t.Fatal("delayed project-A result became actionable in project B")
	}
	if m.state != nil && m.state.EntryExists(0, "", "Late") {
		t.Fatal("delayed proposal mutated project B")
	}
}

func TestVoiceGuideTargetFingerprintRevalidatedOnAccept(t *testing.T) {
	m, _, _ := openTestModel(t)
	if err := m.state.Initialize(); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(m.project.Root, "state", "style", "voice.md")
	fp, err := fsutil.FileFingerprint(target)
	if err != nil {
		t.Fatal(err)
	}
	op := operationFor(m, 1, command.BindSource)
	op.Target = target
	m.llmReq.id = 1
	m.llmReq.targetFingerprint = fp
	m.setPendingAction(pendingLLMResult, op, command.Result{Type: command.ResultVoiceGuide, ProposedText: "generated"})
	id := m.pendingAction.ID
	if err := os.WriteFile(target, []byte("external"), 0644); err != nil {
		t.Fatal(err)
	}
	m = update(m, results.VoiceGuideAcceptedMsg{ActionID: id, Operation: op, Content: "generated"})
	b, _ := os.ReadFile(target)
	if string(b) != "external" {
		t.Fatalf("externally changed target overwritten: %q", b)
	}
}

func TestPendingActionIDsPreventHiddenAndDuplicateAcceptance(t *testing.T) {
	m, chapter, _ := openTestModel(t)
	if err := os.WriteFile(chapter, []byte("dragon"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := m.loadIntoEditor(chapter); err != nil {
		t.Fatal(err)
	}
	m.executeCommand("replace dragon/griffin")
	oldID := m.pendingAction.ID
	m.clearPendingAction()
	m.results.Hide()
	m = update(m, results.ConfirmAcceptedMsg{ActionID: oldID})
	b, _ := os.ReadFile(chapter)
	if string(b) != "dragon" {
		t.Fatal("hidden action was accepted")
	}

	m.executeCommand("replace dragon/griffin")
	id := m.pendingAction.ID
	m = update(m, results.ConfirmAcceptedMsg{ActionID: id})
	m = update(m, results.ConfirmAcceptedMsg{ActionID: id})
	b, _ = os.ReadFile(chapter)
	if string(b) != "griffin" {
		t.Fatalf("matching action was not applied exactly once: %q", b)
	}
}

func TestPartialStreamFailureAndCancellationRemainVisibleNonActionable(t *testing.T) {
	for _, tc := range []struct {
		name string
		err  error
		want string
	}{
		{"protocol", llm.ErrStreamProtocol, "Incomplete response"},
		{"timeout", context.DeadlineExceeded, "Timed out"},
		{"provider", llm.ErrStreamProvider, "Provider failed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m, _, _ := openTestModel(t)
			m.width, m.height = 120, 30
			m.updateLayout()
			op := operationFor(m, 1, command.BindSource)
			m.llmReq.id, m.llmReq.phase, m.llmReq.streamBuf = 1, llmWaiting, "partial text"
			m.results.StreamText(m.llmReq.streamBuf)
			m = update(m, llmcmd.StreamEndMsg{Operation: op, Err: tc.err})
			view := strings.Join(strings.Fields(m.results.View()), " ")
			if !strings.Contains(view, "partial text") || !strings.Contains(view, tc.want) {
				t.Fatalf("view = %q", view)
			}
			if m.results.HasPendingProposal() {
				t.Fatal("failed stream became actionable")
			}
		})
	}
}

func TestStaleFilesystemResultCannotReplaceBuffer(t *testing.T) {
	m, _, ch2 := openTestModel(t)
	before := m.editor.Content()
	next, cmd := m.Update(projectnav.ChapterSelectedMsg{Path: ch2})
	m = asModel(next)
	stale := cmd()
	m.fsGen++
	m = update(m, stale)
	if m.editor.Content() != before {
		t.Fatal("stale filesystem result replaced current buffer")
	}
	if _, err := os.Stat(ch2); err != nil {
		t.Fatal(err)
	}
}
