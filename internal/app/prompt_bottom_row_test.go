package app

import (
	"context"
	"errors"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/ShayCichocki/marginctl/internal/command"
	"github.com/ShayCichocki/marginctl/internal/llm"
	"github.com/ShayCichocki/marginctl/internal/llmcmd"
	"github.com/ShayCichocki/marginctl/internal/notification"
	"github.com/ShayCichocki/marginctl/internal/projectnav"
	"github.com/ShayCichocki/marginctl/internal/state"
	"github.com/ShayCichocki/marginctl/internal/statenav"
)

// lastRow returns the last line of v with runs of spaces collapsed, so
// assertions do not depend on the status bar's padding or the cursor cell.
func lastRow(v string) string {
	lines := strings.Split(v, "\n")
	return strings.Join(strings.Fields(lines[len(lines)-1]), " ")
}

func sizedModel(t *testing.T) Model {
	t.Helper()
	m, _, _ := openTestModel(t)
	return update(m, tea.WindowSizeMsg{Width: 100, Height: 30})
}

func noopLLM(context.Context) tea.Cmd { return func() tea.Msg { return nil } }

// llmDef returns the LLM command definition with the given ID, so a test can
// start a request exactly as the command itself would.
func llmDef(t *testing.T, id string) *llmcmd.Command {
	t.Helper()
	for _, d := range llmcmd.Commands() {
		if d.ID == id {
			return &d
		}
	}
	t.Fatalf("%s is not an LLM command", id)
	return nil
}

func typeKeys(m Model, s string) Model {
	for _, r := range s {
		m = update(m, keyRunes(string(r)))
	}
	return m
}

func noMatchSearch(m Model, pattern string) Model {
	return update(m, fsResultMsg{projectGen: m.projectGen, fsGen: m.fsGen, kind: "search",
		value: searchFSResult{pattern: pattern}})
}

func TestPromptRowShownOverUnacknowledgedNotification(t *testing.T) {
	for _, closeKey := range []tea.KeyType{tea.KeyEnter, tea.KeyEscape} {
		m := sizedModel(t)
		m.err = errors.New("disk full: save failed")
		m = update(m, keyRunes("j")) // promotes m.err to an UntilAcknowledged notification
		if m.notifications.Count() != 1 {
			t.Fatalf("notification not promoted: count=%d", m.notifications.Count())
		}
		if got := lastRow(m.View()); !strings.Contains(got, "disk full") {
			t.Fatalf("notification should show outside a prompt, got %q", got)
		}
		m = update(m, keyRunes(":"))
		m = typeKeys(m, "ack")
		if got := lastRow(m.View()); !strings.HasPrefix(got, ":ack") || strings.Contains(got, "disk full") {
			t.Fatalf("prompt must own the row, got %q", got)
		}
		m = update(m, tea.KeyMsg{Type: closeKey})
		if closeKey == tea.KeyEnter {
			if m.notifications.Count() != 0 {
				t.Fatalf(":ack left %d notifications", m.notifications.Count())
			}
			if got := lastRow(m.View()); strings.Contains(got, "disk full") {
				t.Fatalf("acknowledged notification still shown: %q", got)
			}
		} else if got := lastRow(m.View()); !strings.Contains(got, "disk full") {
			t.Fatalf("notification lost after the prompt closed: %q", got)
		}
	}
}

func TestAsyncNoticeDeferredWhilePromptOpen(t *testing.T) {
	m := sizedModel(t)
	_ = m.startLLM(llmDef(t, "llm.voice-guide"), noopLLM)
	op := m.llmOperation
	m = update(m, keyRunes(":"))
	m = update(m, keyRunes("w"))
	m = update(m, llmcmd.ResponseMsg{CommandID: "llm.voice-guide", ReqID: op.RequestID, Operation: op,
		Usage:  llm.Usage{InputTokens: 1200, OutputTokens: 300},
		Result: command.Result{Type: command.ResultVoiceGuide, ProposedText: "guide"}})
	if got := lastRow(m.View()); !strings.HasPrefix(got, ":w") || strings.Contains(got, "1.2k in") {
		t.Fatalf("prompt hidden by async notice: %q", got)
	}
	m = update(m, keyRunes("x"))
	if got := lastRow(m.View()); !strings.HasPrefix(got, ":wx") || strings.Contains(got, "1.2k in") {
		t.Fatalf("typing must not clear or show the deferred notice: %q", got)
	}
	m = update(m, tea.KeyMsg{Type: tea.KeyEscape})
	if got := lastRow(m.View()); !strings.Contains(got, "1.2k in / 300 out") {
		t.Fatalf("deferred notice not shown after the prompt closed: %q", got)
	}
	m = update(m, keyRunes("j"))
	if got := lastRow(m.View()); strings.Contains(got, "1.2k in") {
		t.Fatalf("deferred notice should clear on the next key: %q", got)
	}
}

func TestDeferredNoticeShownAfterCommandNotice(t *testing.T) {
	m := sizedModel(t)
	m = update(m, keyRunes(":"))
	m = noMatchSearch(m, "zzz")
	if got := lastRow(m.View()); !strings.HasPrefix(got, ":") || strings.Contains(got, "no matches") {
		t.Fatalf("async notice replaced the prompt: %q", got)
	}
	m = typeKeys(m, "navwidth x")
	m = update(m, tea.KeyMsg{Type: tea.KeyEnter})
	if got := lastRow(m.View()); !strings.Contains(got, "navwidth") {
		t.Fatalf("command's own notice not shown first: %q", got)
	}
	m = update(m, keyRunes("j"))
	if got := lastRow(m.View()); !strings.Contains(got, `no matches for "zzz"`) {
		t.Fatalf("deferred notice lost behind the command notice: %q", got)
	}
	m = update(m, keyRunes("j"))
	if got := lastRow(m.View()); strings.Contains(got, "no matches") || len(m.deferredNotices) != 0 {
		t.Fatalf("expected the status bar and an empty queue, got %q (%d queued)", got, len(m.deferredNotices))
	}
}

func TestEveryPromptKindOwnsBottomRow(t *testing.T) {
	cases := []struct {
		name   string
		open   func(Model) Model
		typed  bool
		prefix string
	}{
		{"command", func(m Model) Model { return update(m, keyRunes(":")) }, true, ":ab"},
		{"search", func(m Model) Model { return update(m, keyRunes("/")) }, true, "/ ab"},
		{"chapter", func(m Model) Model { return update(m, projectnav.ChapterCreateMsg{}) }, true, "New chapter: ab"},
		{"state", func(m Model) Model {
			return update(m, statenav.StateCreateMsg{Type: state.StateCharacter})
		}, true, "New character: ab"},
		{"category", func(m Model) Model { return update(m, statenav.CategoryCreateMsg{}) }, true, "New category: ab"},
		{"path", func(m Model) Model {
			m.setPrompt(promptPath)
			m.prompt.path = pathPrompt{purpose: pathOpen}
			return m
		}, true, "Open path: ab"},
		{"setup", func(m Model) Model {
			m.setPrompt(promptSetup)
			return m
		}, true, "LLM provider"},
		{"connect", func(m Model) Model {
			m.connect = connectState{step: connectStepProvider}
			return m
		}, true, "Connect provider"},
		{"connect browser wait", func(m Model) Model {
			m.connect = connectState{step: connectStepBrowserWait, authorizeURL: "https://x.example/auth"}
			return m
		}, false, "Open this URL to connect"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			m := tc.open(sizedModel(t))
			if tc.typed {
				m = typeKeys(m, "ab")
			}
			check := func(stage string) {
				t.Helper()
				got := lastRow(m.View())
				if !strings.Contains(got, tc.prefix) {
					t.Fatalf("%s: prompt row lost, got %q want %q", stage, got, tc.prefix)
				}
				for _, leak := range []string{"disk full", "unacked", "no matches"} {
					if strings.Contains(got, leak) {
						t.Fatalf("%s: row shows %q: %q", stage, leak, got)
					}
				}
			}
			check("open")
			m.err = errors.New("disk full")
			check("hard error")
			m.err = nil
			m.notifications.Push(notification.Notification{Severity: notification.Error,
				Summary: "unacked", Persistence: notification.UntilAcknowledged})
			check("notification")
			m = noMatchSearch(m, "zzz")
			check("async notice")
		})
	}
}

// A prompt's feedback about its own input stays visible beside the input.
func TestPromptOwnFeedbackShownBesideInput(t *testing.T) {
	m := sizedModel(t)
	m.setPrompt(promptSetup)
	m = update(m, tea.KeyMsg{Type: tea.KeyEnter}) // empty provider choice
	got := lastRow(m.View())
	if !strings.Contains(got, "LLM provider") || !strings.Contains(got, "Choose a provider") {
		t.Fatalf("setup prompt and its validation hint must share the row, got %q", got)
	}
	if lipgloss.Width(got) > 100 {
		t.Fatalf("row too wide: %d", lipgloss.Width(got))
	}
	// Typing a valid choice moves to the key step; the hint is gone with the next key.
	m = update(m, keyRunes("1"))
	if got := lastRow(m.View()); strings.Contains(got, "Choose a provider") {
		t.Fatalf("hint should clear on the next key: %q", got)
	}
	m = update(m, tea.KeyMsg{Type: tea.KeyEnter})
	m = update(m, tea.KeyMsg{Type: tea.KeyEnter}) // empty key
	got = lastRow(m.View())
	if !strings.Contains(got, "anthropic API key") || !strings.Contains(got, "API key required") {
		t.Fatalf("key prompt and its hint must share the row, got %q", got)
	}
}

func TestConnectValidationHintShownBesidePrompt(t *testing.T) {
	m := sizedModel(t)
	m.connect = connectState{step: connectStepProvider}
	m = update(m, tea.KeyMsg{Type: tea.KeyEnter})
	got := lastRow(m.View())
	if !strings.Contains(got, "Connect provider") || !strings.Contains(got, "1 openai (esc to cancel)") {
		t.Fatalf("connect prompt and its hint must share the row, got %q", got)
	}
}

func TestValidationHintNotDeferred(t *testing.T) {
	m := sizedModel(t)
	m.setPrompt(promptSetup)
	m = update(m, tea.KeyMsg{Type: tea.KeyEnter})
	m = update(m, tea.KeyMsg{Type: tea.KeyEscape})
	if got := lastRow(m.View()); !strings.Contains(got, "Setup cancelled") {
		t.Fatalf("expected the cancel notice, got %q", got)
	}
	m = update(m, keyRunes("j"))
	if got := lastRow(m.View()); strings.Contains(got, "Choose a provider") || len(m.deferredNotices) != 0 {
		t.Fatalf("validation hint leaked past its prompt: %q (%d queued)", got, len(m.deferredNotices))
	}
}

func TestBottomRowNeverWraps(t *testing.T) {
	long := strings.Repeat("w", 300)
	m, _, _ := openTestModel(t)
	m = update(m, tea.WindowSizeMsg{Width: 60, Height: 20})
	check := func(stage string) {
		t.Helper()
		v := m.View()
		if n := len(strings.Split(v, "\n")); n != 20 {
			t.Fatalf("%s: view has %d lines, want 20", stage, n)
		}
		if w := lipgloss.Width(lastRow(v)); w > 60 {
			t.Fatalf("%s: bottom row is %d wide", stage, w)
		}
	}
	m = update(m, keyRunes(":"))
	m.prompt.input.SetValue(long)
	check("long command")
	m = noMatchSearch(m, long)
	check("long deferred notice")
	m = update(m, tea.KeyMsg{Type: tea.KeyEscape})
	check("deferred notice shown")
	m.setPrompt(promptSetup)
	m.setErrorNotice(long)
	check("long hint beside prompt")
}

// An asynchronous notice that arrives while a prompt shows its own feedback is queued; it
// must not erase that feedback.
func TestAsyncNoticeKeepsPromptFeedback(t *testing.T) {
	m := sizedModel(t)
	_ = m.startLLM(llmDef(t, "llm.summarize"), noopLLM)
	op := m.llmOperation
	m = update(m, llmcmd.StreamStartMsg{ReqID: op.RequestID, Operation: op, Ch: make(chan llm.StreamEvent)})
	m.setPrompt(promptSetup)
	m = update(m, tea.KeyMsg{Type: tea.KeyEnter}) // empty provider choice
	if got := lastRow(m.View()); !strings.Contains(got, "Choose a provider") {
		t.Fatalf("precondition: hint missing, got %q", got)
	}
	m = update(m, streamEndMsg{operation: op, usage: llm.Usage{InputTokens: 10, OutputTokens: 20}})
	got := lastRow(m.View())
	if !strings.Contains(got, "LLM provider") || !strings.Contains(got, "Choose a provider") {
		t.Fatalf("async notice erased the prompt feedback, got %q", got)
	}
	if len(m.deferredNotices) != 1 {
		t.Fatalf("usage notice should be queued, have %d", len(m.deferredNotices))
	}
}
