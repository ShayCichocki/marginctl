package app

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// failRemoving makes removeFile fail for the named base names for one test.
func failRemoving(t *testing.T, bases ...string) {
	t.Helper()
	prev := removeFile
	removeFile = func(path string) error {
		for _, b := range bases {
			if filepath.Base(path) == b {
				return &os.PathError{Op: "remove", Path: path, Err: errors.New("injected failure")}
			}
		}
		return prev(path)
	}
	t.Cleanup(func() { removeFile = prev })
}

// A save that cannot remove the generation it resolved must say so: the file
// will be offered for recovery again.
func TestSaveReportsASwapItCouldNotRemove(t *testing.T) {
	root, ch1, _ := recoveryProject(t)
	gen1 := plantSwap(t, ch1, "OLD CRASH")
	m := startRecoverySession(t, root)
	m = typeInto(m, "SAVED")
	m = update(m, autosaveTickMsg{})
	failRemoving(t, filepath.Base(gen1))

	m.executeCommand("w")
	if got := readFileString(t, ch1); !strings.Contains(got, "SAVED") {
		t.Fatalf("file = %q", got)
	}
	if !fileExists(gen1) {
		t.Fatal("precondition: the injected failure left the swap")
	}
	view := m.View()
	if !strings.Contains(view, "Could not remove "+filepath.Base(gen1)) {
		t.Fatalf("view does not report the leftover swap:\n%s", view)
	}
	// The leftover is offered again, as the message warns.
	if !m.recovery.present || m.recovery.swapPath != gen1 {
		t.Fatalf("offer = %+v", m.recovery)
	}
}

func TestQuitReportsALiveSwapItCouldNotRemove(t *testing.T) {
	root, ch1, _ := recoveryProject(t)
	m := startRecoverySession(t, root)
	m = typeInto(m, "DISCARDED")
	m = update(m, autosaveTickMsg{})
	live := swapPath(ch1)
	if !fileExists(live) {
		t.Fatal("precondition: no live swap")
	}
	failRemoving(t, filepath.Base(live))
	m.executeCommand("q!")
	n, ok := m.notifications.Current()
	if !ok || !strings.Contains(n.Summary, "Could not remove "+filepath.Base(live)) {
		t.Fatalf("notification = %+v, %v", n, ok)
	}
}

// Deleting the last note removes the sidecar; if that fails, the old notes
// would silently come back on reopen.
func TestDeletingTheLastNoteReportsASidecarItCouldNotRemove(t *testing.T) {
	root, ch1, _ := recoveryProject(t)
	sidecar := notesPath(ch1)
	if err := os.WriteFile(sidecar, []byte(`[{"anchor":"# Chapter 1","body":"fix this","row":0,"col":0}]`), 0600); err != nil {
		t.Fatal(err)
	}
	m := startRecoverySession(t, root)
	if len(m.editor.Notes()) != 1 {
		t.Fatalf("notes = %+v", m.editor.Notes())
	}
	failRemoving(t, filepath.Base(sidecar))
	m.executeCommand("note-delete 1")
	if !strings.Contains(m.View(), "Could not remove "+filepath.Base(sidecar)) {
		t.Fatalf("view does not report the leftover notes:\n%s", m.View())
	}
}

// :recover compares the recovered text with the file on disk. A file that
// cannot be read must refuse the recovery, not be treated as empty.
func TestRecoverRefusesWhenTheFileCannotBeRead(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root reads unreadable files")
	}
	root, ch1, _ := recoveryProject(t)
	plantSwap(t, ch1, "RECOVERED ONE")
	m := startRecoverySession(t, root)
	if !m.recovery.present {
		t.Fatalf("expected an offer: %+v", m.recovery)
	}
	if err := os.Chmod(ch1, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(ch1, 0644) })
	before := m.editor.Content()

	m.executeCommand("recover")
	if m.recovery.applied || m.editor.Content() != before {
		t.Fatalf("recovery applied against an unreadable file: %q", m.editor.Content())
	}
	if !m.noticeIsErr || !strings.Contains(m.View(), "Recovery refused: could not read") {
		t.Fatalf("view:\n%s", m.View())
	}
	if !fileExists(swapPath(ch1)) {
		t.Fatal("a refused recovery removed the swap")
	}
}

// A loose buffer may be saved anywhere. After a save-as outside its first
// directory, a crash draft beside the new file is offered, and :recover must
// apply it: the baseline is read from the buffer's own path, not contained in
// the old root.
func TestRecoverAppliesForALooseBufferSavedOutsideItsRoot(t *testing.T) {
	isolateAppEnv(t)
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	one, two := filepath.Join(base, "one"), filepath.Join(base, "two")
	for _, d := range []string{one, two} {
		if err := os.Mkdir(d, 0755); err != nil {
			t.Fatal(err)
		}
	}
	a, b := filepath.Join(one, "a.md"), filepath.Join(two, "b.md")
	if err := os.WriteFile(a, []byte("loose a"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(b, []byte("old b"), 0644); err != nil {
		t.Fatal(err)
	}
	draft := swapGen(b, 2)
	if err := os.WriteFile(draft, []byte("CRASH DRAFT"), 0600); err != nil {
		t.Fatal(err)
	}
	m := startRecoverySession(t, a)
	m.executeCommand("w! " + b)
	if m.project.CurrentFile != b || !m.recovery.present || m.recovery.swapPath != draft {
		t.Fatalf("after save-as: file %q, offer %+v, err %v", m.project.CurrentFile, m.recovery, m.err)
	}
	m.executeCommand("recover")
	if !m.recovery.applied || m.editor.Content() != "CRASH DRAFT" {
		t.Fatalf("recover not applied: buffer %q, view:\n%s", m.editor.Content(), m.View())
	}
	if readFileString(t, draft) != "CRASH DRAFT" {
		t.Fatal(":recover removed the draft before it was saved")
	}
}
