package project

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ShayCichocki/marginctl/internal/fsutil"
)

// A rename that happens but cannot be synced (fsutil.ErrNotDurable) still moved
// the file. The renumber must track it there, undo the whole transaction, and
// leave nothing under a staging name. The fault performs the rename itself and
// then reports the sync failure, which is what fsutil.RenameNoReplace does.
func TestRenumberTracksARenameThatHappenedButWasNotSynced(t *testing.T) {
	for _, phase := range []string{"stage", "commit"} {
		t.Run(phase, func(t *testing.T) {
			p := sameTitledProject(t)
			before := covSnapshot(t, p.Root)
			done := false
			p.renameFault = func(ph, from, to string) error {
				if ph != phase || done {
					return nil
				}
				done = true
				if err := os.Rename(from, to); err != nil {
					return err
				}
				return fmt.Errorf("%w: injected sync failure", fsutil.ErrNotDurable)
			}
			last := p.ListChapters()[3].Path
			_, err := p.ReorderChapter(last, 0)
			var re *RenumberError
			if !errors.As(err, &re) || len(re.Stranded) != 0 {
				t.Fatalf("err = %v, want a fully undone *RenumberError", err)
			}
			covAssertUnchanged(t, p.Root, before)
			covAssertNames(t, p, sameTitledNames)
			assertNoStagingNames(t, p.Root)
		})
	}
}

func failAllSyncs(t *testing.T) {
	t.Helper()
	t.Cleanup(fsutil.SetSyncDirForTesting(func(string) error { return errors.New("injected sync failure") }))
}

// Restoring a leftover whose directory sync fails has still put the chapter
// back: it is reported as restored (and as not synced), never as left over.
func TestRecoverCountsARestoreWithAFailedSyncAsRestored(t *testing.T) {
	root, dir := recoveryRoot(t)
	covWrite(t, filepath.Join(dir, ".marginctl-order-0-001_A.md"), "AAA\n", 0644)
	covWrite(t, filepath.Join(dir, "..marginctl-order-0-001_A.md.notes.json"), `["a"]`, 0600)
	p := openRecoveryProject(t, root)
	failAllSyncs(t)

	rec := p.RecoverInterruptedRenumber()
	if len(rec.Restored) != 1 || rec.Restored[0] != "001_A.md" || len(rec.Left) != 0 {
		t.Fatalf("Restored = %v, Left = %v", rec.Restored, rec.Left)
	}
	if len(rec.NotSynced) != 1 || !strings.Contains(rec.Details(), "could not be synced") || !strings.Contains(rec.Summary(), "not synced") {
		t.Fatalf("NotSynced = %v; summary %q; details %q", rec.NotSynced, rec.Summary(), rec.Details())
	}
	if readFile(t, filepath.Join(dir, "001_A.md")) != "AAA\n" {
		t.Fatal("chapter not back under its name")
	}
}

// Undoing a renumber because a directory could not be synced must say so.
func TestRenumberUndoneForAFailedSyncSaysTheDirectoryCouldNotBeSynced(t *testing.T) {
	p := sameTitledProject(t)
	failAllSyncs(t)
	_, err := p.ReorderChapter(p.ListChapters()[3].Path, 0)
	if err == nil || !strings.Contains(err.Error(), "could not be synced to disk") {
		t.Fatalf("err = %v", err)
	}
}
