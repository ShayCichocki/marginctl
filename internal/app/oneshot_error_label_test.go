package app

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/ShayCichocki/marginctl/internal/command"
	"github.com/ShayCichocki/marginctl/internal/llm"
	"github.com/ShayCichocki/marginctl/internal/llmcmd"
)

func oneShotModel(t *testing.T) (Model, command.Operation) {
	t.Helper()
	isolateAppEnv(t)
	m, _, _ := openTestModel(t)
	m = update(m, tea.WindowSizeMsg{Width: 140, Height: 40})
	m.llmReq.loading, m.llmReq.id = true, 1
	op := command.Operation{RequestID: 1, ProjectRoot: m.project.Root, SourceFile: m.project.CurrentFile, BufferRevision: m.bufferGen}
	m.llmReq.operation = op
	return m, op
}

func failedResponse(op command.Operation, err error) llmcmd.ResponseMsg {
	return llmcmd.ResponseMsg{Operation: op, Err: err,
		Result: command.Result{Type: command.ResultError, Content: err.Error()}}
}

// A one-shot failure reads like a stream failure: its kind, then the text.
func TestOneShotFailureShowsLabelAndText(t *testing.T) {
	for _, tc := range []struct {
		name  string
		err   error
		label string
	}{
		{"truncated", fmt.Errorf("%w: hit the output limit", llm.ErrTruncated), "Truncated"},
		{"refused", fmt.Errorf("%w: policy", llm.ErrRefused), "Refused"},
		{"timeout", context.DeadlineExceeded, "Timed out"},
		{"cancelled", context.Canceled, "Cancelled"},
		{"provider", errors.New("HTTP 500: boom"), "Provider failed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m, op := oneShotModel(t)
			m = update(m, failedResponse(op, tc.err))
			v := m.View()
			// The pane wraps long text, so check the label and the error's first word.
			first := strings.Fields(tc.err.Error())[0]
			if want := tc.label + ": " + first; !strings.Contains(v, want) {
				t.Fatalf("view lacks %q:\n%s", want, v)
			}
			if m.llmReq.loading {
				t.Fatal("request still loading after its result arrived")
			}
		})
	}
}

// A guard failure has no underlying error and keeps its plain text.
func TestOneShotGuardFailureHasNoLabel(t *testing.T) {
	m, op := oneShotModel(t)
	m = update(m, llmcmd.ResponseMsg{Operation: op, Result: command.Result{Type: command.ResultError, Content: "No text selected"}})
	v := m.View()
	if !strings.Contains(v, "No text selected") || strings.Contains(v, "Provider failed") {
		t.Fatalf("guard failure rendered wrongly:\n%s", v)
	}
}

// A result from a cancelled request is still discarded, not shown as an error.
func TestCancelledRequestsFailureIsStillDiscarded(t *testing.T) {
	m, op := oneShotModel(t)
	m.cancelLLM()
	m = update(m, failedResponse(op, context.Canceled))
	if v := m.View(); strings.Contains(v, "Cancelled:") {
		t.Fatalf("stale failure was shown:\n%s", v)
	}
}
