package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
)

func swapGen(file string, n int) string { return swapGeneration(swapPath(file), n) }

// startRecoverySession opens root the way a fresh launch does and sizes the
// window so View() can be asserted on.
func startRecoverySession(t *testing.T, root string) Model {
	t.Helper()
	m := New()
	if err := m.OpenPath(root); err != nil {
		t.Fatalf("OpenPath: %v", err)
	}
	return update(m, tea.WindowSizeMsg{Width: 120, Height: 30})
}

// typeInto types text through real key events, entering insert mode first.
func typeInto(m Model, text string) Model {
	m = update(m, tea.KeyMsg{Type: tea.KeyEscape})
	m = update(m, keyRunes("i"))
	for _, r := range text {
		m = update(m, keyRunes(string(r)))
	}
	return m
}

func headerLine(m *Model) string { return strings.SplitN(m.View(), "\n", 2)[0] }

func readFileString(t *testing.T, p string) string {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatalf("read %s: %v", p, err)
	}
	return string(b)
}

func TestEditsDuringUnresolvedOfferReachDiskOnAutosaveTick(t *testing.T) {
	root, ch1, _ := recoveryProject(t)
	gen1 := plantSwap(t, ch1, "OLD CRASH")
	before, err := os.Stat(gen1)
	if err != nil {
		t.Fatal(err)
	}

	m := startRecoverySession(t, root)
	if !m.recovery.present {
		t.Fatalf("expected an offer: %+v", m.recovery)
	}
	m = typeInto(m, "NEWWRITING")
	m = update(m, autosaveTickMsg{})

	gen2 := swapGen(ch1, 2)
	info, err := os.Stat(gen2)
	if err != nil {
		t.Fatalf("edits during an unresolved offer never reached disk: %v", err)
	}
	if info.Mode().Perm() != 0600 {
		t.Fatalf("generation 2 mode = %o, want 0600", info.Mode().Perm())
	}
	if got := readFileString(t, gen2); got != m.editor.Content() || !strings.Contains(got, "NEWWRITING") {
		t.Fatalf("generation 2 = %q, want the live buffer %q", got, m.editor.Content())
	}
	after, err := os.Stat(gen1)
	if err != nil {
		t.Fatal(err)
	}
	if readFileString(t, gen1) != "OLD CRASH" || !after.ModTime().Equal(before.ModTime()) {
		t.Fatalf("the original crash artifact was modified")
	}
}

func TestRecoveryIndicatorPersistsAcrossKeystrokes(t *testing.T) {
	t.Run("pending", func(t *testing.T) {
		root, ch1, _ := recoveryProject(t)
		plantSwap(t, ch1, "OLD CRASH")
		m := startRecoverySession(t, root)
		for i := 0; i < 5; i++ {
			m = update(m, keyRunes("j"))
		}
		if h := headerLine(&m); !strings.Contains(h, "RECOVERY PENDING") {
			t.Fatalf("header after keystrokes = %q", h)
		}
		m = typeInto(m, "abc")
		if h := headerLine(&m); !strings.Contains(h, "RECOVERY PENDING") {
			t.Fatalf("header after typing = %q", h)
		}
	})
	t.Run("discard", func(t *testing.T) {
		root, ch1, _ := recoveryProject(t)
		plantSwap(t, ch1, "OLD CRASH")
		m := startRecoverySession(t, root)
		m.executeCommand("discard")
		if h := headerLine(&m); strings.Contains(h, "RECOVERY PENDING") {
			t.Fatalf("header still shows the offer after :discard: %q", h)
		}
	})
	t.Run("recover", func(t *testing.T) {
		root, ch1, _ := recoveryProject(t)
		plantSwap(t, ch1, "OLD CRASH")
		m := startRecoverySession(t, root)
		m.executeCommand("recover")
		if h := headerLine(&m); strings.Contains(h, "RECOVERY PENDING") {
			t.Fatalf("header still shows the offer after :recover: %q", h)
		}
	})
}

func TestSecondCrashKeepsBothGenerations(t *testing.T) {
	root, ch1, _ := recoveryProject(t)
	gen1 := plantSwap(t, ch1, "OLD CRASH")

	// Session A types during the unresolved offer, then "crashes": the model is
	// dropped without any quit path running.
	a := startRecoverySession(t, root)
	a = typeInto(a, "NEWWRITING")
	_ = update(a, autosaveTickMsg{})
	gen2 := swapGen(ch1, 2)
	gen2Text := readFileString(t, gen2)

	b := startRecoverySession(t, root)
	if !b.recovery.present || b.recovery.swapPath != gen1 || b.recovery.content != "OLD CRASH" || b.recovery.others != 1 {
		t.Fatalf("session B offer = %+v, want generation 1 with one more", b.recovery)
	}
	if h := headerLine(&b); !strings.Contains(h, "RECOVERY PENDING") || !strings.Contains(h, "(1 more)") {
		t.Fatalf("header = %q", h)
	}

	b = typeInto(b, "SECONDCRASH")
	b = update(b, autosaveTickMsg{})
	gen3 := swapGen(ch1, 3)
	if got := readFileString(t, gen3); got != b.editor.Content() {
		t.Fatalf("generation 3 = %q, want %q", got, b.editor.Content())
	}
	if readFileString(t, gen1) != "OLD CRASH" || readFileString(t, gen2) != gen2Text {
		t.Fatal("an earlier generation was overwritten by session B")
	}

	b.executeCommand("discard")
	if fileExists(gen1) {
		t.Fatal(":discard left generation 1 on disk")
	}
	if !b.recovery.present || b.recovery.swapPath != gen2 || !strings.Contains(b.recovery.content, "NEWWRITING") {
		t.Fatalf("after :discard the offer = %+v, want generation 2", b.recovery)
	}
	if h := headerLine(&b); !strings.Contains(h, "RECOVERY PENDING") {
		t.Fatalf("header after :discard = %q", h)
	}

	b.executeCommand("recover")
	if b.editor.Content() != gen2Text {
		t.Fatalf("buffer = %q, want generation 2 text %q", b.editor.Content(), gen2Text)
	}
	if b.recovery.others != 1 {
		t.Fatalf("others = %d, want 1 (session B's own edits kept)", b.recovery.others)
	}
	if !strings.Contains(readFileString(t, gen3), "SECONDCRASH") {
		t.Fatal("session B's edits were lost by :recover")
	}
}

func TestRecoverThenSaveResolvesOnlyTheOfferedGeneration(t *testing.T) {
	root, ch1, _ := recoveryProject(t)
	gen1 := plantSwap(t, ch1, "RECOVERED ONE")
	gen2 := swapGen(ch1, 2)
	if err := os.WriteFile(gen2, []byte("SECOND VERSION"), 0600); err != nil {
		t.Fatal(err)
	}

	m := startRecoverySession(t, root)
	if m.recovery.swapPath != gen1 || m.recovery.others != 1 {
		t.Fatalf("offer = %+v", m.recovery)
	}
	m.executeCommand("recover")
	if m.editor.Content() != "RECOVERED ONE" {
		t.Fatalf("buffer = %q", m.editor.Content())
	}
	m.executeCommand("w")

	if got := readFileString(t, ch1); got != "RECOVERED ONE" {
		t.Fatalf("chapter on disk = %q", got)
	}
	if fileExists(gen1) {
		t.Fatal("saving left the recovered generation on disk")
	}
	if !fileExists(gen2) || readFileString(t, gen2) != "SECOND VERSION" {
		t.Fatal("saving removed a generation that was never offered")
	}
	if !m.recovery.present || m.recovery.swapPath != gen2 {
		t.Fatalf("offer after save = %+v, want generation 2", m.recovery)
	}
	if h := headerLine(&m); !strings.Contains(h, "RECOVERY PENDING") {
		t.Fatalf("header after save = %q", h)
	}
}

func TestRecoverWithDirtyBufferKeepsTypedEdits(t *testing.T) {
	root, ch1, _ := recoveryProject(t)
	plantSwap(t, ch1, "RECOVERED ONE")

	m := startRecoverySession(t, root)
	m = typeInto(m, "TYPED")
	m = update(m, autosaveTickMsg{})
	gen2, gen3 := swapGen(ch1, 2), swapGen(ch1, 3)
	typed := m.editor.Content()
	if readFileString(t, gen2) != typed {
		t.Fatalf("generation 2 = %q, want %q", readFileString(t, gen2), typed)
	}

	m.executeCommand("recover")
	if m.editor.Content() != "RECOVERED ONE" {
		t.Fatalf("buffer = %q", m.editor.Content())
	}
	if readFileString(t, gen2) != typed {
		t.Fatal("recover overwrote the retained edits")
	}
	if !strings.Contains(m.notice, "kept as another recovery version") {
		t.Fatalf("notice = %q", m.notice)
	}

	m = typeInto(m, "MORE")
	m = update(m, autosaveTickMsg{})
	if got := readFileString(t, gen3); got != m.editor.Content() {
		t.Fatalf("generation 3 = %q, want %q", got, m.editor.Content())
	}
	if readFileString(t, gen2) != typed {
		t.Fatal("autosave after :recover overwrote generation 2")
	}

	next := startRecoverySession(t, root)
	if !next.recovery.present || next.recovery.content != "RECOVERED ONE" || next.recovery.others != 2 {
		t.Fatalf("restart offer = %+v, want generation 1 with two more", next.recovery)
	}
}

func TestRecoverRefusedWhenEditsCannotBeKept(t *testing.T) {
	root, ch1, _ := recoveryProject(t)
	plantSwap(t, ch1, "RECOVERED ONE")
	for n := 2; n <= maxSwapGenerations; n++ {
		if err := os.WriteFile(swapGen(ch1, n), []byte("v"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	m := startRecoverySession(t, root)
	m = typeInto(m, "UNSAVED")
	typed := m.editor.Content()
	m.executeCommand("recover")
	if m.editor.Content() != typed || m.recovery.applied {
		t.Fatalf("recover replaced edits that could not be kept: %q", m.editor.Content())
	}
	if !m.noticeIsErr || !strings.Contains(m.notice, "Recovery refused") {
		t.Fatalf("notice = %q", m.notice)
	}
}

func TestDiscardKeepsLiveSwapAndBuffer(t *testing.T) {
	root, ch1, _ := recoveryProject(t)
	gen1 := plantSwap(t, ch1, "OLD CRASH")
	m := startRecoverySession(t, root)
	m = typeInto(m, "KEEPME")
	m = update(m, autosaveTickMsg{})
	typed := m.editor.Content()

	m.executeCommand("discard")
	if fileExists(gen1) {
		t.Fatal("generation 1 survived :discard")
	}
	if readFileString(t, swapGen(ch1, 2)) != typed {
		t.Fatal(":discard touched the live swap")
	}
	if m.editor.Content() != typed {
		t.Fatal(":discard changed the buffer")
	}
	if m.recovery.present {
		t.Fatalf("offer still present: %+v", m.recovery)
	}
	// Autosave keeps going into the same live file.
	m = typeInto(m, "X")
	m = update(m, autosaveTickMsg{})
	if readFileString(t, swapGen(ch1, 2)) != m.editor.Content() {
		t.Fatal("autosave stopped after :discard")
	}
}

func TestSaveWithoutRecoverResolvesOffer(t *testing.T) {
	root, ch1, _ := recoveryProject(t)
	gen1 := plantSwap(t, ch1, "OLD CRASH")
	m := startRecoverySession(t, root)
	m = typeInto(m, "SAVED")
	m = update(m, autosaveTickMsg{})
	typed := m.editor.Content()

	m.executeCommand("w")
	if fileExists(gen1) || fileExists(swapGen(ch1, 2)) {
		t.Fatal(":w left swap generations on disk")
	}
	if m.recovery.present {
		t.Fatalf("offer survived the save: %+v", m.recovery)
	}
	if got := readFileString(t, ch1); got != typed {
		t.Fatalf("file = %q, want %q", got, typed)
	}
	if h := headerLine(&m); strings.Contains(h, "RECOVERY PENDING") {
		t.Fatalf("header after save = %q", h)
	}
}

func TestQuitsKeepUnresolvedArtifact(t *testing.T) {
	t.Run("force quit", func(t *testing.T) {
		root, ch1, _ := recoveryProject(t)
		gen1 := plantSwap(t, ch1, "OLD CRASH")
		m := startRecoverySession(t, root)
		m = typeInto(m, "DISCARDED")
		m = update(m, autosaveTickMsg{})
		m.executeCommand("q!")
		if !fileExists(gen1) || readFileString(t, gen1) != "OLD CRASH" {
			t.Fatal(":q! deleted the unresolved crash artifact")
		}
		if fileExists(swapGen(ch1, 2)) {
			t.Fatal(":q! left this session's own swap behind")
		}
	})
	t.Run("clean quit", func(t *testing.T) {
		root, ch1, _ := recoveryProject(t)
		gen1 := plantSwap(t, ch1, "OLD CRASH")
		m := startRecoverySession(t, root)
		m.executeCommand("q")
		if !fileExists(gen1) {
			t.Fatal(":q deleted the unresolved crash artifact")
		}
	})
}

func TestSymlinkAtGenerationSlotIsSkipped(t *testing.T) {
	root, ch1, _ := recoveryProject(t)
	plantSwap(t, ch1, "OLD CRASH")
	secret := filepath.Join(t.TempDir(), "secret.txt")
	if err := os.WriteFile(secret, []byte("SECRET"), 0600); err != nil {
		t.Fatal(err)
	}
	gen2 := swapGen(ch1, 2)
	if err := os.Symlink(secret, gen2); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}

	m := startRecoverySession(t, root)
	m = typeInto(m, "WRITING")
	m = update(m, autosaveTickMsg{})
	if got := readFileString(t, secret); got != "SECRET" {
		t.Fatalf("autosave wrote through a symlink: %q", got)
	}
	if info, err := os.Lstat(gen2); err != nil || info.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("symlink slot was replaced: %v", err)
	}
	if got := readFileString(t, swapGen(ch1, 3)); got != m.editor.Content() {
		t.Fatalf("generation 3 = %q", got)
	}

	next := startRecoverySession(t, root)
	if next.recovery.content != "OLD CRASH" || next.recovery.others != 1 {
		t.Fatalf("restart offer = %+v, want generation 1 with one more (the symlink is never offered)", next.recovery)
	}
}

func TestUnnamedBufferGenerations(t *testing.T) {
	isolateAppEnv(t)
	m := New()
	m.editor.SetRecoveredContent("unnamed draft", "")
	m.writeSwap()
	gen1 := unnamedSwapPath(m.unnamedBufferID)

	next := New()
	next = update(next, tea.WindowSizeMsg{Width: 120, Height: 30})
	if !next.recovery.present || next.recovery.content != "unnamed draft" {
		t.Fatalf("offer = %+v", next.recovery)
	}
	next = typeInto(next, "MORE")
	next = update(next, autosaveTickMsg{})
	if got := readFileString(t, swapGeneration(gen1, 2)); got != next.editor.Content() {
		t.Fatalf("unnamed generation 2 = %q, want %q", got, next.editor.Content())
	}
	if readFileString(t, gen1) != "unnamed draft" {
		t.Fatal("unnamed generation 1 was overwritten")
	}
	if h := headerLine(&next); !strings.Contains(h, "RECOVERY PENDING") {
		t.Fatalf("header = %q", h)
	}
}

func TestNoFreeGenerationSurfacesError(t *testing.T) {
	root, ch1, _ := recoveryProject(t)
	plantSwap(t, ch1, "v1")
	for n := 2; n <= maxSwapGenerations; n++ {
		if err := os.WriteFile(swapGen(ch1, n), []byte("v"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	m := startRecoverySession(t, root)
	m = typeInto(m, "NOWHERE")
	m = update(m, autosaveTickMsg{})
	if m.err != errSwapSlotsFull {
		t.Fatalf("err = %v, want errSwapSlotsFull", m.err)
	}
	m.err = nil
	m = update(m, autosaveTickMsg{})
	if m.err != nil {
		t.Fatalf("the full-slot error was raised twice: %v", m.err)
	}
	for n := 1; n <= maxSwapGenerations; n++ {
		want := "v"
		if n == 1 {
			want = "v1"
		}
		if got := readFileString(t, swapGen(ch1, n)); got != want {
			t.Fatalf("generation %d changed to %q", n, got)
		}
	}
}

// A slot freed by :discard is reused by the next session, so the version that
// is offered first is the lowest-numbered one, which is not always the oldest.
func TestOfferedVersionIsLowestSlotAfterDiscardFreesOne(t *testing.T) {
	root, ch1, _ := recoveryProject(t)
	slot2, slot3, slot4 := swapGen(ch1, 2), swapGen(ch1, 3), swapGen(ch1, 4)
	for p, text := range map[string]string{slot2: "CRASH-A", slot3: "CRASH-B"} {
		if err := os.WriteFile(p, []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
	}

	// Session A is offered CRASH-A, discards it, types, saves a swap, and crashes.
	a := startRecoverySession(t, root)
	if a.recovery.swapPath != slot2 || a.recovery.content != "CRASH-A" {
		t.Fatalf("session A offer = %+v, want CRASH-A in slot 2", a.recovery)
	}
	a.executeCommand("discard")
	a = typeInto(a, "EDITS-A")
	_ = update(a, autosaveTickMsg{})
	if !strings.Contains(readFileString(t, slot4), "EDITS-A") {
		t.Fatalf("session A's edits are not in slot 4")
	}

	// Session B is offered CRASH-B, its live swap reuses the freed slot 2, and it crashes.
	b := startRecoverySession(t, root)
	if b.recovery.swapPath != slot3 || b.recovery.content != "CRASH-B" || b.recovery.others != 1 {
		t.Fatalf("session B offer = %+v, want CRASH-B in slot 3 with one more", b.recovery)
	}
	b = typeInto(b, "NEWEST-B")
	_ = update(b, autosaveTickMsg{})
	if !strings.Contains(readFileString(t, slot2), "NEWEST-B") {
		t.Fatalf("session B's edits did not reuse the freed slot 2")
	}

	// Session C is offered the lowest slot, which holds the newest edits, and
	// nothing is lost: the older versions are still waiting behind it.
	c := startRecoverySession(t, root)
	if c.recovery.swapPath != slot2 || !strings.Contains(c.recovery.content, "NEWEST-B") || c.recovery.others != 2 {
		t.Fatalf("session C offer = %+v, want the lowest slot (newest edits) with two more", c.recovery)
	}
	if h := headerLine(&c); !strings.Contains(h, "RECOVERY PENDING") || !strings.Contains(h, "(2 more)") {
		t.Fatalf("header = %q", h)
	}
	if readFileString(t, slot3) != "CRASH-B" || !strings.Contains(readFileString(t, slot4), "EDITS-A") {
		t.Fatal("an older version was lost")
	}
	c.executeCommand("discard")
	if c.recovery.swapPath != slot3 || c.recovery.content != "CRASH-B" || c.recovery.others != 1 {
		t.Fatalf("after :discard the offer = %+v, want CRASH-B in slot 3", c.recovery)
	}
}

func TestSaveAsElsewhereKeepsOfferedArtifact(t *testing.T) {
	root, ch1, _ := recoveryProject(t)
	gen1 := plantSwap(t, ch1, "OLD CRASH")
	m := startRecoverySession(t, root)
	m = typeInto(m, "SAVED")
	m = update(m, autosaveTickMsg{})
	typed := m.editor.Content()
	copyPath := filepath.Join(root, "chapters", "003_copy.md")

	m.executeCommand("w " + copyPath)
	if got := readFileString(t, copyPath); got != typed {
		t.Fatalf("copy = %q, want %q", got, typed)
	}
	if !fileExists(gen1) || readFileString(t, gen1) != "OLD CRASH" {
		t.Fatal("save-as to another path deleted the other file's crash artifact")
	}
	// Reopening the original chapter still offers it.
	m2 := startRecoverySession(t, root)
	if !m2.recovery.present || m2.recovery.content != "OLD CRASH" {
		t.Fatalf("reopened chapter lost its offer: %+v", m2.recovery)
	}
}
