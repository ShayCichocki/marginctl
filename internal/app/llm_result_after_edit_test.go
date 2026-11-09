package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/ShayCichocki/marginctl/internal/command"
	"github.com/ShayCichocki/marginctl/internal/llm"
	"github.com/ShayCichocki/marginctl/internal/llmcmd"
	"github.com/ShayCichocki/marginctl/internal/results"
	"github.com/ShayCichocki/marginctl/internal/state"
)

const staleNotice = "Stale LLM result — source context changed"

// noteStart is the part of results.EarlierRevisionNote that never wraps across pane rows.
const noteStart = "Note: you edited the text"

func afterEditModel(t *testing.T) (Model, string, string) {
	t.Helper()
	isolateAppEnv(t)
	m, ch1, ch2 := openTestModel(t)
	m = update(m, tea.WindowSizeMsg{Width: 140, Height: 40})
	return m, ch1, ch2
}

// typeIntoBuffer makes a real edit with keys: enter insert mode and type a character. It
// stays in insert mode, because Esc while a request runs cancels the request.
func typeIntoBuffer(m Model) Model {
	m = update(m, keyRunes("i"))
	m = update(m, keyRunes("x"))
	if !m.editor.Dirty {
		panic("typing did not edit the buffer")
	}
	return m
}

func TestReportStreamSurvivesTypingDuringRequest(t *testing.T) {
	for _, kind := range []string{"llm.summarize", "llm.continuity"} {
		for _, typed := range []bool{false, true} {
			name := kind
			if !typed {
				name += "/control"
			}
			t.Run(name, func(t *testing.T) {
				m, _, _ := afterEditModel(t)
				_ = m.startLLM("Working", kind, noopLLM)
				op := m.llmOperation
				if typed {
					m = typeIntoBuffer(m)
				}
				m = update(m, llmcmd.StreamStartMsg{ReqID: op.RequestID, Operation: op, Ch: make(chan llm.StreamEvent)})
				if !m.results.Streaming() {
					t.Fatalf("stream did not start; notice=%q", m.notice)
				}
				m = update(m, streamDeltaMsg{operation: op, text: "first delta\n"})
				if typed {
					// The editor can regain focus mid-stream; keep typing.
					m.focus = FocusEditor
					m.editor.Focus()
					m = typeIntoBuffer(m)
				}
				m = update(m, streamDeltaMsg{operation: op, text: "second delta\n"})
				m = update(m, streamEndMsg{operation: op, usage: llm.Usage{InputTokens: 10, OutputTokens: 20}})

				view := m.View()
				for _, want := range []string{"first delta", "second delta"} {
					if !strings.Contains(view, want) {
						t.Fatalf("view lacks %q:\n%s", want, view)
					}
				}
				if m.llmLoading {
					t.Fatal("request still loading after stream end")
				}
				if strings.Contains(view, "Stale") || strings.Contains(m.notice, "Stale") {
					t.Fatalf("result reported stale; notice=%q", m.notice)
				}
				if !strings.Contains(lastRow(view), "10 in / 20 out") {
					t.Fatalf("usage notice missing from bottom row: %q", lastRow(view))
				}
				if got := strings.Contains(view, noteStart); got != typed {
					t.Fatalf("earlier-revision note present = %v, want %v:\n%s", got, typed, view)
				}
			})
		}
	}
}

func TestVoiceGuideAcceptedAfterTypingDuringRequest(t *testing.T) {
	m, _, _ := afterEditModel(t)
	if err := m.state.Initialize(); err != nil {
		t.Fatal(err)
	}
	voice := filepath.Join(m.project.Root, "state", "style", "voice.md")
	_ = m.startLLM("Voice guide", "llm.voice-guide", noopLLM)
	op := m.llmOperation
	m = typeIntoBuffer(m)
	m = update(m, llmcmd.ResponseMsg{ReqID: op.RequestID, Operation: op,
		Result: command.Result{Type: command.ResultVoiceGuide, ProposedText: "GUIDE TEXT"}})

	view := m.View()
	if !strings.Contains(view, "PROPOSED VOICE GUIDE") || !strings.Contains(view, noteStart) {
		t.Fatalf("voice guide proposal or note missing:\n%s", view)
	}
	if m.focus != FocusResults || m.pendingAction == nil {
		t.Fatalf("focus=%v pending=%v", m.focus, m.pendingAction)
	}
	m, cmd := updateCmd(m, keyRunes("y"))
	if cmd == nil {
		t.Fatal("accepting produced no command")
	}
	m = update(m, cmd())
	data, err := os.ReadFile(voice)
	if err != nil || string(data) != "GUIDE TEXT" {
		t.Fatalf("voice.md = %q, err=%v (the note must never reach disk)", data, err)
	}
}

func TestExtractStateAppliedAfterTypingDuringRequest(t *testing.T) {
	m, _, _ := afterEditModel(t)
	_ = m.startLLM("Extracting", "llm.extract-state", noopLLM)
	op := m.llmOperation
	m = typeIntoBuffer(m)
	m = update(m, llmcmd.ResponseMsg{ReqID: op.RequestID, Operation: op, Result: command.Result{
		Type: command.ResultStateProposals,
		StateProposals: []command.StateProposal{
			{Category: "characters", Name: "Mara", Summary: "x", Action: "create"},
		},
	}})
	view := m.View()
	if !strings.Contains(view, "Mara") || !strings.Contains(view, noteStart) {
		t.Fatalf("proposal list or note missing:\n%s", view)
	}
	m, cmd := updateCmd(m, keyRunes("y"))
	if cmd == nil {
		t.Fatal("accepting produced no command")
	}
	m = update(m, cmd())
	if !m.state.EntryExists(state.StateCharacter, "", "Mara") {
		t.Fatalf("entry not created; notice=%q", m.notice)
	}
}

func TestSelectionEditStillDiscardedAfterTyping(t *testing.T) {
	m, ch1, _ := afterEditModel(t)
	_ = m.startLLM("Tightening", "llm.tighten", noopLLM)
	op := m.llmOperation
	gen := m.bufferGen
	m = typeIntoBuffer(m)
	m = update(m, llmcmd.ResponseMsg{ReqID: op.RequestID, Operation: op, File: ch1, BufferGen: gen,
		Result: command.Result{Type: command.ResultDiff, ProposedText: "tighter"}})
	if m.pendingAction != nil || m.results.Visible() {
		t.Fatalf("splice result survived an edit: pending=%v visible=%v", m.pendingAction, m.results.Visible())
	}
	if m.notice != staleNotice || m.llmLoading {
		t.Fatalf("notice=%q loading=%v", m.notice, m.llmLoading)
	}
}

func TestFileSwitchDiscardsEveryKind(t *testing.T) {
	kinds := []struct {
		kind   string
		stream bool
	}{
		{"llm.summarize", true},
		{"llm.continuity", true},
		{"llm.voice-guide", false},
		{"llm.extract-state", false},
		{"llm.tighten", false},
	}
	for _, k := range kinds {
		for _, roundTrip := range []bool{false, true} {
			name := k.kind + "/switch"
			if roundTrip {
				name = k.kind + "/round-trip"
			}
			t.Run(name, func(t *testing.T) {
				m, ch1, ch2 := afterEditModel(t)
				if err := m.state.Initialize(); err != nil {
					t.Fatal(err)
				}
				_ = m.startLLM("Working", k.kind, noopLLM)
				op := m.llmOperation
				gen := m.bufferGen
				if err := m.loadIntoEditor(ch2); err != nil {
					t.Fatal(err)
				}
				if roundTrip {
					if err := m.loadIntoEditor(ch1); err != nil {
						t.Fatal(err)
					}
				}
				if k.stream {
					m = update(m, llmcmd.StreamStartMsg{ReqID: op.RequestID, Operation: op, Ch: make(chan llm.StreamEvent)})
				} else {
					res := command.Result{Type: command.ResultVoiceGuide, ProposedText: "G"}
					switch k.kind {
					case "llm.extract-state":
						res = command.Result{Type: command.ResultStateProposals, StateProposals: []command.StateProposal{
							{Category: "characters", Name: "Mara", Summary: "x", Action: "create"}}}
					case "llm.tighten":
						res = command.Result{Type: command.ResultDiff, ProposedText: "tighter"}
					}
					m = update(m, llmcmd.ResponseMsg{ReqID: op.RequestID, Operation: op, File: ch1, BufferGen: gen, Result: res})
				}
				if m.results.Visible() || m.results.Streaming() || m.pendingAction != nil {
					t.Fatalf("result survived a file switch: visible=%v pending=%v", m.results.Visible(), m.pendingAction)
				}
				if m.notice != staleNotice || m.llmLoading {
					t.Fatalf("notice=%q loading=%v", m.notice, m.llmLoading)
				}
			})
		}
	}
}

func TestEditAfterProposalShownStillInvalidates(t *testing.T) {
	m, _, _ := afterEditModel(t)
	if err := m.state.Initialize(); err != nil {
		t.Fatal(err)
	}
	voice := filepath.Join(m.project.Root, "state", "style", "voice.md")
	_ = m.startLLM("Voice guide", "llm.voice-guide", noopLLM)
	op := m.llmOperation
	m = update(m, llmcmd.ResponseMsg{ReqID: op.RequestID, Operation: op,
		Result: command.Result{Type: command.ResultVoiceGuide, ProposedText: "GUIDE TEXT"}})
	if m.pendingAction == nil {
		t.Fatal("proposal did not arrive")
	}
	id := m.pendingAction.ID
	shown := m.pendingAction.Operation
	m.focus = FocusEditor
	m.editor.Focus()
	m = typeIntoBuffer(m)
	if m.pendingAction != nil {
		t.Fatal("edit after the proposal was shown did not clear it")
	}
	before, _ := os.ReadFile(voice)
	m = update(m, results.VoiceGuideAcceptedMsg{ActionID: id, Operation: shown, Content: "GUIDE TEXT"})
	after, _ := os.ReadFile(voice)
	if string(before) != string(after) || strings.Contains(string(after), "GUIDE TEXT") {
		t.Fatalf("stale accept wrote voice.md: %q", after)
	}
}

// A stream that replaces an earlier result must not inherit that result's operation, or an
// edit would stamp the earlier result's stale marker into the new report.
func TestStreamedReportDoesNotInheritEarlierResultState(t *testing.T) {
	m, _, _ := afterEditModel(t)
	m.results.ShowAction(command.Result{Type: command.ResultText, Content: "earlier report"}, 0,
		llmcmd.Operation{RequestID: 777, Kind: "llm.voice-guide", SourceFile: "earlier.md"})
	_ = m.startLLM("Working", "llm.summarize", noopLLM)
	op := m.llmOperation
	m = update(m, llmcmd.StreamStartMsg{ReqID: op.RequestID, Operation: op, Ch: make(chan llm.StreamEvent)})
	m = update(m, streamDeltaMsg{operation: op, text: "first delta\n"})
	m.focus = FocusEditor
	m.editor.Focus()
	m = typeIntoBuffer(m)
	m = update(m, streamDeltaMsg{operation: op, text: "second delta\n"})
	m = update(m, streamEndMsg{operation: op})

	view := m.View()
	for _, want := range []string{"first delta", "second delta", noteStart} {
		if !strings.Contains(view, want) {
			t.Fatalf("view lacks %q:\n%s", want, view)
		}
	}
	if strings.Contains(view, "Stale") || strings.Contains(view, "STALE") {
		t.Fatalf("streamed report shows a stale marker:\n%s", view)
	}
}

// The terminal stream event is held to the same source-file checks as the deltas.
func TestStreamEndAfterFileSwitchIsDiscarded(t *testing.T) {
	for _, kind := range []string{"llm.summarize", "llm.continuity"} {
		t.Run(kind, func(t *testing.T) {
			m, _, ch2 := afterEditModel(t)
			_ = m.startLLM("Working", kind, noopLLM)
			op := m.llmOperation
			m = update(m, llmcmd.StreamStartMsg{ReqID: op.RequestID, Operation: op, Ch: make(chan llm.StreamEvent)})
			m = update(m, streamDeltaMsg{operation: op, text: "first delta\n"})
			if err := m.loadIntoEditor(ch2); err != nil {
				t.Fatal(err)
			}
			m = update(m, streamEndMsg{operation: op, text: "LATE TAIL"})
			if strings.Contains(m.View(), "LATE TAIL") {
				t.Fatalf("terminal event appended a report beside another chapter:\n%s", m.View())
			}
			if m.notice != staleNotice || m.llmLoading {
				t.Fatalf("notice=%q loading=%v", m.notice, m.llmLoading)
			}
		})
	}
}
