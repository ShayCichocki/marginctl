package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/ShayCichocki/marginctl/internal/command"
)

// pressY answers the pending confirmation the way the user does: the key, then
// the message it emits.
func pressY(t *testing.T, m Model) Model {
	t.Helper()
	m, cmd := updateCmd(m, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'y'}})
	if cmd == nil {
		t.Fatal("y emitted no command")
	}
	return update(m, cmd())
}

// In a project that never ran :InitState the timeline and open threads do not
// exist. The review list says they will be created, applying creates them with
// their default heading, and no raw OS error reaches the user.
func TestProposalsAppendToMissingFixedFilesCreateThem(t *testing.T) {
	m, _, _ := pendingModel(t)
	m = update(m, tea.WindowSizeMsg{Width: 200, Height: 40})
	root := m.project.Root
	if _, err := os.Stat(filepath.Join(root, "state", "timeline.md")); err == nil {
		t.Fatal("fixture already has a timeline")
	}
	showTestProposals(t, &m,
		command.StateProposal{Category: "characters", Name: "Zed", Action: "create", Summary: "new"},
		command.StateProposal{Category: "timeline", Name: "t", Action: "append", Proposed: "Day 2"},
		command.StateProposal{Category: "threads", Name: "t", Action: "append", Proposed: "Who is Zed?"},
	)
	list := strings.Join(strings.Fields(m.results.View()), " ") // the pane wraps long lines
	if strings.Count(list, "created first") != 2 || !strings.Contains(list, "state/timeline.md (new file, created first)") {
		t.Fatalf("review list does not say the files are created:\n%s", list)
	}

	m = pressY(t, m)
	view := m.View()
	if strings.Contains(view, "no such file") || strings.Contains(m.notice, "no such file") || m.err != nil || m.noticeIsErr {
		t.Fatalf("raw OS error shown: err=%v notice=%q", m.err, m.notice)
	}
	if !strings.Contains(m.notice, "created state/timeline.md, state/open_threads.md") {
		t.Fatalf("notice = %q", m.notice)
	}
	for file, want := range map[string]string{
		"timeline.md":     "# Timeline\n\nDay 2\n",
		"open_threads.md": "# Open Threads\n\nWho is Zed?\n",
	} {
		if b, err := os.ReadFile(filepath.Join(root, "state", file)); err != nil || string(b) != want {
			t.Errorf("%s = %q, %v; want %q", file, b, err, want)
		}
	}
}

// A proposal whose explicit target names another category's file or the voice
// guide is skipped and counted, in the review list and when applied. Only the
// voice-guide command's own proposal may write the guide.
func TestProposalTargetOutsideItsCategoryIsSkipped(t *testing.T) {
	m, _, _ := pendingModel(t)
	m = update(m, tea.WindowSizeMsg{Width: 200, Height: 40})
	root := m.project.Root
	voice := secWriteState(t, root, "style/voice.md", "VOICE GUIDE\n")
	alice := secWriteState(t, root, "characters/alice.md", "# Alice\n")
	secWriteState(t, root, "locations/harbour.md", "# Harbour\n")
	if err := m.state.Refresh(); err != nil {
		t.Fatal(err)
	}
	props := []command.StateProposal{
		{Category: "characters", Name: "Nobody", Action: "update", Target: "style/voice.md", Proposed: "PWNED"},
		{Category: "locations", Name: "Harbour", Action: "update", Target: "characters/alice.md", Proposed: "PWNED"},
		{Category: "characters", Name: "Alice", Action: "update", Target: "style/voice.md", Proposed: "PWNED"},
		{Category: "style", Name: "voice", Action: "update", Proposed: "PWNED"},
		{Category: "timeline", Name: "t", Action: "append", Target: "style/voice.md", Proposed: "PWNED"},
	}

	// Listing drops them all and says why.
	m.showStateProposals(props, 0, pendingOp(&m, command.BindSource))
	if m.pendingAction != nil || !strings.Contains(m.notice, "5 skipped (") || !strings.Contains(m.notice, "target outside its category") {
		t.Fatalf("not skipped at review: pending=%v notice=%q", m.pendingAction, m.notice)
	}

	// Applying directly (a batch armed without the list) skips them too.
	m.applyStateProposals(armProposals(t, &m, props...))
	if !strings.Contains(m.notice, "5 skipped (") || !strings.Contains(m.notice, "target outside its category") {
		t.Fatalf("notice = %q", m.notice)
	}
	if b, _ := os.ReadFile(voice); string(b) != "VOICE GUIDE\n" {
		t.Fatalf("voice guide written: %q", b)
	}
	if b, _ := os.ReadFile(alice); string(b) != "# Alice\n" {
		t.Fatalf("alice written: %q", b)
	}
	if _, err := os.Stat(voice + ".bak"); err == nil {
		t.Fatal("voice guide backup created, so it was overwritten")
	}
}
