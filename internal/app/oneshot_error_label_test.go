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
	m.llmReq.phase, m.llmReq.id = llmWaiting, 1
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
		name   string
		err    error
		want   string   // the shown line (or its first row, the pane wraps)
		absent []string // noise that must not be shown
	}{
		{"truncated", llm.ErrTruncated, "Truncated: the output limit was reached;", []string{"cut off"}},
		{"refused", llm.ErrRefused, "Refused", []string{"refused to respond"}},
		{"timeout", fmt.Errorf("LLM request timed out after 2m0s: %w", context.DeadlineExceeded), "Timed out after 2m0s", []string{"deadline exceeded", "LLM request timed out"}},
		{"cancelled", context.Canceled, "Cancelled", []string{"context canceled"}},
		{"provider 5xx", errors.New("API returned status 500: boom"), "Provider failed: API returned status 500: boom", nil},
		{"connection", errors.New("request failed: dial tcp 127.0.0.1:1: refused"), "Request failed: dial tcp 127.0.0.1:1: refused", []string{"Provider failed", "failed: request failed"}},
		{"configuration", errors.New("invalid LLM endpoint"), "Request failed: invalid LLM endpoint", []string{"Provider failed"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m, op := oneShotModel(t)
			m = update(m, failedResponse(op, tc.err))
			v := m.View()
			if !strings.Contains(v, tc.want) {
				t.Fatalf("view lacks %q:\n%s", tc.want, v)
			}
			for _, noise := range tc.absent {
				if strings.Contains(v, noise) {
					t.Fatalf("view still shows %q:\n%s", noise, v)
				}
			}
			if m.llmReq.busy() {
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
