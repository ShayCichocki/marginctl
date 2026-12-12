package app

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/ShayCichocki/marginctl/internal/command"
	"github.com/ShayCichocki/marginctl/internal/state"
)

// ---- appends to missing fixed files when state/ itself is missing -----------

func TestAppendOnlyBatchCreatesStateDirAndFiles(t *testing.T) {
	appends := []command.StateProposal{
		{Category: "timeline", Name: "t", Action: "append", Proposed: "Day 2"},
		{Category: "threads", Name: "t", Action: "append", Proposed: "Who?"},
	}
	check := func(t *testing.T, m Model, files ...string) {
		t.Helper()
		if m.err != nil || m.noticeIsErr || strings.Contains(m.notice, "no such file") {
			t.Fatalf("err=%v notice=%q", m.err, m.notice)
		}
		want := map[string]string{"timeline.md": "# Timeline\n\nDay 2\n", "open_threads.md": "# Open Threads\n\nWho?\n"}
		for _, f := range files {
			if got := readFileString(t, filepath.Join(m.project.Root, "state", f)); got != want[f] {
				t.Errorf("%s = %q, want %q", f, got, want[f])
			}
		}
	}
	fresh := func(t *testing.T) Model {
		m, _, _ := pendingModel(t)
		m = update(m, tea.WindowSizeMsg{Width: 200, Height: 40})
		if fileExists(filepath.Join(m.project.Root, "state")) {
			t.Fatal("fixture has a state directory")
		}
		showTestProposals(t, &m, appends...)
		return m
	}
	t.Run("y applies all", func(t *testing.T) {
		m := pressY(t, fresh(t))
		check(t, m, "timeline.md", "open_threads.md")
	})
	t.Run("proposal-accept", func(t *testing.T) {
		m := runColon(fresh(t), "proposal-accept 1")
		check(t, m, "timeline.md")
	})
	t.Run("proposal-merge", func(t *testing.T) {
		m := runColon(fresh(t), "proposal-merge 2")
		if m.err != nil || strings.Contains(m.notice, "no such file") {
			t.Fatalf("err=%v notice=%q", m.err, m.notice)
		}
		if got := readFileString(t, filepath.Join(m.project.Root, "state", "open_threads.md")); !strings.Contains(got, "Who?") {
			t.Errorf("open_threads.md = %q", got)
		}
	})
	t.Run("review then y", func(t *testing.T) {
		m := runColon(fresh(t), "proposal-review 1")
		m = update(m, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'y'}}) // accepts the reviewed one
		check(t, m, "timeline.md")
	})
}

// ---- :q refusal ------------------------------------------------------------

func TestQuitRefusalShowsItsWayOutAtWidth80WithARealPathError(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("needs a read-only directory that root would ignore")
	}
	root, ch1, _ := recoveryProject(t)
	m := startRecoverySession(t, root)
	m = update(m, tea.WindowSizeMsg{Width: 80, Height: 30})
	m = typeInto(m, "DRAFT")
	m = update(m, autosaveTickMsg{})
	m = pressEsc(m)
	m.editor.MarkClean()
	live := swapPath(ch1)
	if !fileExists(live) {
		t.Fatal("precondition: no live swap")
	}
	dir := filepath.Dir(live)
	if err := os.Chmod(dir, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o755) })

	for _, verb := range []string{"q", "CloseFile"} {
		cmd := m.executeCommand(verb)
		if cmd != nil {
			if _, quit := cmd().(tea.QuitMsg); quit {
				t.Fatalf(":%s quit although the swap cannot be removed", verb)
			}
		}
		if view := m.View(); !strings.Contains(view, ":q!") {
			t.Fatalf(":%s: the way out is not visible at width 80:\n%s", verb, view)
		}
	}
	cmd := m.executeCommand("q!")
	if cmd == nil {
		t.Fatal(":q! must quit")
	}
	if _, quit := cmd().(tea.QuitMsg); !quit {
		t.Fatal(":q! did not quit")
	}
}

// ---- :AddTimeline keeps backups and the cursor ------------------------------

func TestAddTimelineWritesNoBackupAndKeepsTheCursor(t *testing.T) {
	m, tl := timelineModel(t)
	if err := os.WriteFile(tl, []byte("# Timeline\n\nA\n\nB\n\nC\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	bak := tl + ".bak"
	if err := os.WriteFile(bak, []byte("PRECIOUS"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := m.loadIntoEditor(tl); err != nil {
		t.Fatal(err)
	}
	m.editor.SetCursorPosition(4, 0)
	next, _ := m.handleCommandIntent(command.AppendStateIntent{Path: "timeline.md", Text: "Day 9"})
	m = *next.(*Model)
	if got := readFileString(t, bak); got != "PRECIOUS" {
		t.Fatalf(".bak was replaced: %q", got)
	}
	if row, _ := m.editor.CursorPosition(); row != 4 {
		t.Fatalf("cursor row = %d, want 4", row)
	}
	if !strings.Contains(readFileString(t, tl), "Day 9") {
		t.Fatal("nothing appended")
	}
	// And with no .bak to begin with, none appears.
	if err := os.Remove(bak); err != nil {
		t.Fatal(err)
	}
	next, _ = m.handleCommandIntent(command.AppendStateIntent{Path: "timeline.md", Text: "Day 10"})
	m = *next.(*Model)
	if fileExists(bak) {
		t.Fatal(":AddTimeline created a .bak")
	}
}

// ---- style is never a proposal target ---------------------------------------

func TestStyleCategoryProposalsAreRefusedForEveryAction(t *testing.T) {
	m, _, _ := pendingModel(t)
	m = update(m, tea.WindowSizeMsg{Width: 200, Height: 40})
	voice := secWriteState(t, m.project.Root, "style/voice.md", "VOICE\n")
	if err := m.state.Refresh(); err != nil {
		t.Fatal(err)
	}
	var props []command.StateProposal
	for _, a := range []string{"", "create", "update", "append"} {
		props = append(props, command.StateProposal{Category: "style", Name: "newguide", Action: a, Summary: "s", Proposed: "PWNED"})
	}
	m.applyStateProposals(armProposals(t, &m, props...))
	if fileExists(filepath.Join(filepath.Dir(voice), "newguide.md")) {
		t.Fatal("a style entry was created")
	}
	if readFileString(t, voice) != "VOICE\n" || !strings.Contains(m.notice, "4 skipped") {
		t.Fatalf("notice = %q", m.notice)
	}
	// The single-proposal command refuses a create too.
	armProposals(t, &m, props[0])
	m.err = nil
	m.proposalCommand("proposal-accept", "1")
	if m.err == nil || fileExists(filepath.Join(filepath.Dir(voice), "newguide.md")) {
		t.Fatalf("proposal-accept created a style entry (err=%v)", m.err)
	}
}

// ---- a consistent explicit target still applies -----------------------------

func TestConsistentExplicitTargetStillApplies(t *testing.T) {
	root, _, _ := newTestProject(t)
	alice := secWriteState(t, root, "characters/alice.md", "# Alice\n")
	tl := secWriteState(t, root, "timeline.md", "# Timeline\n")
	m := New()
	if err := m.OpenPath(root); err != nil {
		t.Fatal(err)
	}
	m.applyStateProposals(armProposals(t, &m,
		command.StateProposal{Category: "characters", Name: "Alice", Action: "update", Target: "characters/alice.md", Proposed: "# Alice\nnew\n"},
		command.StateProposal{Category: "timeline", Name: "t", Action: "append", Target: "timeline.md", Proposed: "Day 2"},
	))
	if readFileString(t, alice) != "# Alice\nnew\n" || readFileString(t, tl) != "# Timeline\n\nDay 2\n" {
		t.Fatalf("alice=%q timeline=%q notice=%q", readFileString(t, alice), readFileString(t, tl), m.notice)
	}
	if !strings.Contains(m.notice, "Applied 2 state proposals") {
		t.Fatalf("notice = %q", m.notice)
	}
}

// ---- written, but the rescan failed -----------------------------------------

func rescanFails(m *Model) {
	m.state.SetRescanFault(func() error { return errors.New("injected rescan failure") })
}

func TestCreatedEntryWithFailedRescanIsReportedAsCreated(t *testing.T) {
	setup := func(t *testing.T) Model {
		m, _, _ := pendingModel(t)
		m = update(m, tea.WindowSizeMsg{Width: 400, Height: 30})
		if err := os.MkdirAll(filepath.Join(m.project.Root, "state", "characters"), 0o755); err != nil {
			t.Fatal(err)
		}
		rescanFails(&m)
		return m
	}
	entry := func(m Model) string { return filepath.Join(m.project.Root, "state", "characters", "zed.md") }
	assertWarned := func(t *testing.T, m Model) {
		t.Helper()
		if !fileExists(entry(m)) {
			t.Fatal("entry not written")
		}
		view := m.View()
		if !strings.Contains(view, "injected rescan failure") || !strings.Contains(view, "zed.md") {
			t.Fatalf("no warning naming the entry:\n%s", view)
		}
		if m.err != nil {
			t.Fatalf("reported as a failure: %v", m.err)
		}
		found := false
		for _, f := range m.state.All() {
			found = found || filepath.Base(f.Path) == "zed.md"
		}
		if !found {
			t.Fatal("navigator list not refreshed")
		}
	}
	t.Run("create-state intent", func(t *testing.T) {
		m := setup(t)
		next, _ := m.handleCommandIntent(command.CreateStateIntent{Category: "characters", Name: "Zed"})
		assertWarned(t, *next.(*Model))
	})
	t.Run("new entry prompt", func(t *testing.T) {
		m := setup(t)
		next, _ := m.submitNewStateEntry("Zed", promptContext{stateType: state.StateCharacter})
		assertWarned(t, *next.(*Model))
	})
	t.Run("proposal-accept", func(t *testing.T) {
		m := setup(t)
		showTestProposals(t, &m, command.StateProposal{Category: "characters", Name: "Zed", Action: "create", Summary: "s"})
		m = runColon(m, "proposal-accept 1")
		assertWarned(t, m)
		if !strings.Contains(m.View(), "Proposal applied") {
			t.Fatalf("not reported as applied:\n%s", m.View())
		}
	})
}
