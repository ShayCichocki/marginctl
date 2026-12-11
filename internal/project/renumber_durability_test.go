package project

import (
	"errors"
	"fmt"
	"os"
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
