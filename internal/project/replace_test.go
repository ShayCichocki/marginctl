package project

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// An edit made outside marginctl between reading a chapter and committing the
// replacement must survive: the transaction stops, rolls back what it already
// committed, and leaves no staged file behind. The edit keeps the size and
// modification time, so only the content hash can notice it.
func TestReplaceInChaptersNeverOverwritesAChapterEditedAfterItWasRead(t *testing.T) {
	p, a, b := newReplaceProject(t)
	info, err := os.Stat(b)
	if err != nil {
		t.Fatal(err)
	}
	const outside = "dragon TWO"
	p.replaceFault = func(phase, path string) error {
		if phase == "commit" && filepath.Base(path) == filepath.Base(b) {
			if err := os.WriteFile(b, []byte(outside), 0640); err != nil {
				return err
			}
			return os.Chtimes(b, info.ModTime(), info.ModTime())
		}
		return nil
	}
	res, err := p.ReplaceInChapters("dragon", "griffin")
	var re *ReplaceError
	if !errors.As(err, &re) || !errors.Is(err, errChangedOnDisk) {
		t.Fatalf("err = %v, want a *ReplaceError for a changed chapter", err)
	}
	if !strings.Contains(err.Error(), "002_b.md [read=ok stage=ok commit=failed: changed on disk") ||
		!strings.Contains(err.Error(), "001_a.md [read=ok stage=ok commit=committed rollback=restored]") {
		t.Fatalf("ledger = %v", err)
	}
	if res.Chapters != 0 {
		t.Fatalf("result = %+v", res)
	}
	assertFileContent(t, b, outside)
	assertFileContent(t, a, "dragon one")
	matches, globErr := filepath.Glob(filepath.Join(filepath.Dir(a), ".*.tmp-*"))
	if globErr != nil || len(matches) != 0 {
		t.Fatalf("staging files left behind: %v, %v", matches, globErr)
	}
}
