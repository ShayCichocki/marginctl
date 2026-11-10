package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
)

// runColon executes a ":" command, then feeds the resulting asynchronous
// message back through Update as the program loop would.
func runCompileCommand(t *testing.T, m Model, cmd string) Model {
	t.Helper()
	teaCmd := m.executeCommand(cmd)
	if teaCmd == nil {
		t.Fatalf(":%s returned no command (notice %q)", cmd, m.notice)
	}
	return update(m, teaCmd())
}

func compileTestModel(t *testing.T) (Model, string) {
	t.Helper()
	m, _, _ := openTestModel(t)
	m = update(m, tea.WindowSizeMsg{Width: 80, Height: 40})
	// The startup onboarding notice would outrank the error; a real keystroke
	// clears it before the user types a command.
	m.clearNotice()
	return m, filepath.Join(m.project.Root, "manuscript.md")
}

func TestColonCompileRefusesAuthorManuscript(t *testing.T) {
	m, path := compileTestModel(t)
	if err := os.WriteFile(path, []byte("MINE"), 0o644); err != nil {
		t.Fatal(err)
	}
	m = runCompileCommand(t, m, "Compile")
	if b, _ := os.ReadFile(path); string(b) != "MINE" {
		t.Fatalf("manuscript.md = %q, want MINE", b)
	}
	if _, err := os.Stat(path + ".bak"); !os.IsNotExist(err) {
		t.Fatalf("refusal wrote a .bak: %v", err)
	}
	row := lastViewRow(m)
	if !strings.Contains(row, "no record for manuscript.md") || !strings.Contains(row, "rename it") || !strings.Contains(row, ":Compile!") {
		t.Fatalf("last row = %q, want the whole refusal and the :Compile! remedy at width 80", row)
	}
}

func TestHiddenLowercaseCompileAlsoRefuses(t *testing.T) {
	m, path := compileTestModel(t)
	if err := os.WriteFile(path, []byte("MINE"), 0o644); err != nil {
		t.Fatal(err)
	}
	m = runCompileCommand(t, m, "compile")
	if b, _ := os.ReadFile(path); string(b) != "MINE" {
		t.Fatalf("manuscript.md = %q, want MINE", b)
	}
	if row := lastViewRow(m); !strings.Contains(row, ":Compile!") {
		t.Fatalf("last row = %q, want the refusal", row)
	}
}

func TestColonCompileRecompilesWithoutBang(t *testing.T) {
	m, path := compileTestModel(t)
	m = runCompileCommand(t, m, "Compile")
	if out := stripANSI(m.View()); !strings.Contains(out, "Compiled manuscript") {
		t.Fatalf("first compile not reported:\n%s", out)
	}
	m = runCompileCommand(t, m, "Compile")
	if m.err != nil {
		t.Fatalf("recompile of unmodified output failed: %v", m.err)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatal(err)
	}
}

func TestColonCompileBangReplacesAndKeepsBak(t *testing.T) {
	m, path := compileTestModel(t)
	if err := os.WriteFile(path, []byte("MINE"), 0o644); err != nil {
		t.Fatal(err)
	}
	m = runCompileCommand(t, m, "Compile!")
	b, _ := os.ReadFile(path)
	if string(b) == "MINE" || !strings.Contains(string(b), "Chapter 1") {
		t.Fatalf("manuscript.md = %q, want the compiled chapters", b)
	}
	if bak, _ := os.ReadFile(path + ".bak"); string(bak) != "MINE" {
		t.Fatalf(".bak = %q, want MINE", bak)
	}
	if out := stripANSI(m.View()); !strings.Contains(out, "Compiled manuscript") {
		t.Fatalf("view does not report the compile:\n%s", out)
	}
}

func TestColonCompileBangOutsideProjectIsRefused(t *testing.T) {
	m := New()
	m = update(m, tea.WindowSizeMsg{Width: 200, Height: 40})
	if cmd := m.executeCommand("Compile!"); cmd != nil {
		t.Fatalf(":Compile! outside a project returned a command")
	}
}

func TestCompileBangCompletesAndIsInHelp(t *testing.T) {
	if got := matchColonPrefix("Compile"); len(got) != 2 || got[0] != "Compile" || got[1] != "Compile!" {
		t.Fatalf(`matchColonPrefix("Compile") = %v, want [Compile Compile!]`, got)
	}
	m, _, _ := openTestModel(t)
	m = update(m, tea.WindowSizeMsg{Width: 140, Height: 40})
	m = enterCommand(m, "Compile")
	m = tab(m)
	first := m.prompt.input.Value()
	m = tab(m)
	second := m.prompt.input.Value()
	if first != "Compile" || second != "Compile!" {
		t.Fatalf("Tab cycle = %q then %q, want Compile then Compile!", first, second)
	}
	if help := m.helpText(); !strings.Contains(help, ":Compile!") {
		t.Fatalf(":help does not list :Compile!")
	}
	// What the user sees: the command bar shows the candidate, and the help pane lists it.
	if row := lastViewRow(m); !strings.Contains(row, ":Compile!") {
		t.Fatalf("command bar = %q, want it to show :Compile!", row)
	}
	m.executeCommand("help")
	found := strings.Contains(stripANSI(m.View()), ":Compile!")
	for i := 0; i < 200 && !found; i++ {
		m = key(m, "j")
		found = strings.Contains(stripANSI(m.View()), ":Compile!")
	}
	if !found {
		t.Fatalf(":help screen never shows :Compile!:\n%s", stripANSI(m.View()))
	}
}
