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
)

// ---- New project scaffolding ----------------------------------------------

func createProjectViaPrompt(m Model, path string) Model {
	m = openPathPrompt(m, pathPrompt{purpose: pathNewProject})
	m = typeText(m, path)
	return pressEnter(m)
}

func TestNewProjectPromptScaffoldsEmptyDirAndRefusesTheRest(t *testing.T) {
	t.Run("empty directory", func(t *testing.T) {
		m, _ := promptModel(t)
		target := filepath.Join(t.TempDir(), "novel")
		if err := os.Mkdir(target, 0o755); err != nil {
			t.Fatal(err)
		}
		m = update(m, tea.WindowSizeMsg{Width: 120, Height: 30})
		m = createProjectViaPrompt(m, target)
		if m.err != nil || !m.project.IsProject {
			t.Fatalf("err=%v project=%+v", m.err, m.project)
		}
		for _, f := range []string{"chapters/001_chapter_1.md", "state/timeline.md", "state/open_threads.md", "state/style/voice.md", "state/characters", "state/locations"} {
			if _, err := os.Stat(filepath.Join(target, filepath.FromSlash(f))); err != nil {
				t.Errorf("missing %s: %v", f, err)
			}
		}
		if !strings.Contains(m.View(), "Chapter 1") {
			t.Errorf("new project's first chapter is not on screen:\n%s", m.View())
		}
	})
	t.Run("non-empty directory", func(t *testing.T) {
		m, ch1 := promptModel(t)
		m = update(m, tea.WindowSizeMsg{Width: 400, Height: 30})
		occupied := t.TempDir()
		keep := filepath.Join(occupied, "keep.txt")
		if err := os.WriteFile(keep, []byte("keep"), 0o644); err != nil {
			t.Fatal(err)
		}
		m = createProjectViaPrompt(m, occupied)
		if !strings.Contains(m.View(), "not empty") {
			t.Errorf("refusal is not on screen:\n%s", m.View())
		}
		if m.project.CurrentFile != ch1 || fileExists(filepath.Join(occupied, "chapters")) {
			t.Fatal("project switched or directory modified")
		}
	})
	t.Run("symlink", func(t *testing.T) {
		if runtime.GOOS == "windows" {
			t.Skip("symlinks")
		}
		m, ch1 := promptModel(t)
		m = update(m, tea.WindowSizeMsg{Width: 400, Height: 30})
		real := t.TempDir()
		link := filepath.Join(t.TempDir(), "link")
		if err := os.Symlink(real, link); err != nil {
			t.Skip("symlinks unavailable:", err)
		}
		m = createProjectViaPrompt(m, link)
		if m.err == nil || !strings.Contains(m.View(), "symlink") {
			t.Errorf("symlink refusal is not on screen (err=%v):\n%s", m.err, m.View())
		}
		if entries, _ := os.ReadDir(real); len(entries) != 0 || m.project.CurrentFile != ch1 {
			t.Fatalf("scaffolded through a symlink: %v", entries)
		}
	})
}

// ---- :AddTimeline goes through the save coordinator -------------------------

func timelineModel(t *testing.T) (Model, string) {
	t.Helper()
	m, _, _ := pendingModel(t)
	m = update(m, tea.WindowSizeMsg{Width: 120, Height: 30})
	tl := secWriteState(t, m.project.Root, "timeline.md", "# Timeline\n")
	if err := m.state.Refresh(); err != nil {
		t.Fatal(err)
	}
	return m, tl
}

func TestAddTimelineWhenTimelineIsNotOpen(t *testing.T) {
	m, tl := timelineModel(t)
	earlier := errors.New("earlier problem")
	m.err = earlier
	next, _ := m.handleCommandIntent(command.AppendStateIntent{Path: "timeline.md", Text: "Day 2"})
	m = *next.(*Model)
	if got := readFileString(t, tl); got != "# Timeline\n\nDay 2\n" {
		t.Fatalf("timeline = %q", got)
	}
	if m.err != earlier {
		t.Fatalf("a successful append replaced the earlier error: %v", m.err)
	}
}

func TestAddTimelineWhenTimelineIsOpenAndClean(t *testing.T) {
	m, tl := timelineModel(t)
	if err := m.loadIntoEditor(tl); err != nil {
		t.Fatal(err)
	}
	next, _ := m.handleCommandIntent(command.AppendStateIntent{Path: "timeline.md", Text: "Day 2"})
	m = *next.(*Model)
	if got := readFileString(t, tl); got != "# Timeline\n\nDay 2\n" {
		t.Fatalf("timeline = %q", got)
	}
	if !strings.Contains(m.editor.Content(), "Day 2") || !strings.Contains(m.View(), "Day 2") {
		t.Fatalf("open buffer does not show the new line:\n%s", m.View())
	}
	// The buffer carries the new fingerprint: :w is not an external change.
	m.executeCommand("w")
	if m.err != nil || strings.Contains(m.View(), "changed on disk") {
		t.Fatalf(":w after the append: err=%v\n%s", m.err, m.View())
	}
	if got := readFileString(t, tl); got != "# Timeline\n\nDay 2\n" {
		t.Fatalf("timeline after :w = %q", got)
	}
}

func TestAddTimelineRefusesWhenTimelineIsOpenAndDirty(t *testing.T) {
	m, tl := timelineModel(t)
	if err := m.loadIntoEditor(tl); err != nil {
		t.Fatal(err)
	}
	m = dirtyEditor(t, m)
	m = pressEsc(m)
	next, _ := m.handleCommandIntent(command.AppendStateIntent{Path: "timeline.md", Text: "Day 2"})
	m = *next.(*Model)
	if got := readFileString(t, tl); got != "# Timeline\n" {
		t.Fatalf("a dirty open timeline was overwritten on disk: %q", got)
	}
	if !m.editor.Dirty || !strings.Contains(m.View(), "unsaved changes") {
		t.Fatalf("no clear refusal on screen (dirty=%v):\n%s", m.editor.Dirty, m.View())
	}
}

// ---- Every registered command's intent has a handler ------------------------

type unknownIntent struct{ command.Intent }

func TestUnhandledIntentIsReported(t *testing.T) {
	m, _, _ := pendingModel(t)
	m = update(m, tea.WindowSizeMsg{Width: 120, Height: 30})
	next, _ := m.handleCommandIntent(unknownIntent{})
	m = *next.(*Model)
	if !strings.Contains(m.View(), "unhandled command intent") || !strings.Contains(m.View(), "unknownIntent") {
		t.Fatalf("no visible notice:\n%s", m.View())
	}
}

func TestEveryRegisteredCommandIntentIsHandled(t *testing.T) {
	reg := command.NewRegistry()
	reg.RegisterDefaults()
	for _, c := range reg.All() {
		t.Run(c.ID, func(t *testing.T) {
			m, tl := timelineModel(t)
			_ = tl
			ctx, _ := m.commandContext()
			ctx.HasSelection, ctx.SelectedText = true, "Ada"
			ctx.HasState, ctx.IsProject = true, true
			res := c.Execute(ctx)
			if res.Intent == nil {
				return
			}
			m.notice = ""
			next, _ := m.handleCommandIntent(res.Intent)
			m = *next.(*Model)
			if strings.Contains(m.notice, "unhandled command intent") {
				t.Fatalf("%s returns %T, which handleCommandIntent does not handle", c.ID, res.Intent)
			}
		})
	}
}

// ---- Shift+Tab in path prompts ----------------------------------------------

func TestPathPromptShiftTabCyclesBackwards(t *testing.T) {
	m, _ := promptModel(t)
	dir := t.TempDir()
	for _, n := range []string{"alpha", "beta", "gamma"} {
		if err := os.Mkdir(filepath.Join(dir, n), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	m = openPathPrompt(m, pathPrompt{purpose: pathOpen})
	m = typeText(m, dir+string(filepath.Separator))
	value := func() string { return m.prompt.input.Value() }

	m = update(m, tea.KeyMsg{Type: tea.KeyTab})
	first := value()
	m = update(m, tea.KeyMsg{Type: tea.KeyTab})
	second := value()
	if first == second || !strings.HasSuffix(first, "alpha"+string(filepath.Separator)) && !strings.HasSuffix(first, "alpha") {
		t.Fatalf("tab did not cycle forward: %q then %q", first, second)
	}
	m = update(m, tea.KeyMsg{Type: tea.KeyShiftTab})
	if value() != first {
		t.Fatalf("shift+tab did not cycle back: %q, want %q", value(), first)
	}
	if !m.promptEditOnly {
		t.Fatal("shift+tab must keep the prompt-edit bookkeeping of tab")
	}
}

// ---- Quit with a swap that cannot be removed --------------------------------

func TestQuitRefusesWhenTheLiveSwapCannotBeRemoved(t *testing.T) {
	root, ch1, _ := recoveryProject(t)
	m := startRecoverySession(t, root)
	m = update(m, tea.WindowSizeMsg{Width: 300, Height: 30}) // the status bar clips to one row
	m = typeInto(m, "DRAFT")
	m = update(m, autosaveTickMsg{})
	live := swapPath(ch1)
	if !fileExists(live) {
		t.Fatal("precondition: no live swap")
	}
	m = pressEsc(m)
	m.editor.MarkClean() // a clean buffer whose swap is still on disk
	failRemoving(t, filepath.Base(live))

	cmd := m.executeCommand("q")
	if cmd != nil {
		if _, quit := cmd().(tea.QuitMsg); quit {
			t.Fatal(":q quit although the swap could not be removed")
		}
	}
	if view := m.View(); !strings.Contains(view, ":q! quits anyway") {
		t.Fatalf("refusal does not say :q! quits anyway:\n%s", view)
	}
	if n, ok := m.notifications.Current(); !ok || !strings.Contains(n.Summary, filepath.Base(live)) {
		t.Fatalf("the swap file is not named in a notification: %+v", n)
	}

	cmd = m.executeCommand("q!")
	if cmd == nil {
		t.Fatal(":q! must quit anyway")
	}
	if _, quit := cmd().(tea.QuitMsg); !quit {
		t.Fatal(":q! did not quit")
	}
}
