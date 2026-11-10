package project

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestReorderAndInsertNormalizeOrdering(t *testing.T) {
	p := workflowProject(t)
	if _, err := p.ReorderChapter(p.ListChapters()[1].Path, 0); err != nil {
		t.Fatal(err)
	}
	if got := p.ListChapters()[0].Name; got != "001_Two.md" {
		t.Fatalf("first=%s", got)
	}
	if _, err := p.InsertChapter(1, "Middle"); err != nil {
		t.Fatal(err)
	}
	want := []string{"001_Two.md", "002_Middle.md", "003_One.md"}
	for i, ch := range p.ListChapters() {
		if ch.Name != want[i] {
			t.Fatalf("chapter %d=%s want %s", i, ch.Name, want[i])
		}
	}
}

func TestReorderStagingFailureRollsBackEverything(t *testing.T) {
	p := workflowProject(t)
	ch := p.ListChapters()
	covWrite(t, chapterNotesPath(ch[0].Path), `["a"]`, 0600)
	covWrite(t, chapterNotesPath(ch[1].Path), `["b"]`, 0600)
	// Staging chapter #1 moves its body, then fails on the sidecar: renamePair
	// must put the body back and normalizeOrder must unwind chapter #0.
	covBlock(t, chapterNotesPath(filepath.Join(p.Root, "chapters", ".marginctl-order-1-001_One.md")))
	before := covSnapshot(t, p.Root)
	names := covNames(p)
	if _, err := p.ReorderChapter(ch[1].Path, 0); err == nil {
		t.Fatal("expected failure")
	}
	covAssertUnchanged(t, p.Root, before)
	covAssertNames(t, p, names)
}

func TestReorderCommitFailureRollsBackEverything(t *testing.T) {
	p := workflowProject(t)
	ch := p.ListChapters()
	covWrite(t, chapterNotesPath(ch[0].Path), `["a"]`, 0600)
	covWrite(t, chapterNotesPath(ch[1].Path), `["b"]`, 0600)
	// After the swap, One becomes 002_One.md; block its sidecar destination.
	covBlock(t, chapterNotesPath(filepath.Join(p.Root, "chapters", "002_One.md")))
	before := covSnapshot(t, p.Root)
	names := covNames(p)
	if _, err := p.ReorderChapter(ch[1].Path, 0); err == nil {
		t.Fatal("expected failure")
	}
	covAssertUnchanged(t, p.Root, before)
	covAssertNames(t, p, names)
}

func TestInsertWithPreexistingTargetAtEachPosition(t *testing.T) {
	for k := 0; k < 3; k++ {
		t.Run(fmt.Sprint(k), func(t *testing.T) {
			p := workflowProject(t)
			if _, err := p.InsertChapter(2, "Three"); err != nil {
				t.Fatal(err)
			}
			// Inserting "Zed" at k gives it slot k+1; block exactly that name.
			covBlock(t, filepath.Join(p.Root, "chapters", fmt.Sprintf("%03d_Zed.md", k+1)))
			before := covSnapshot(t, p.Root)
			names := covNames(p)
			if _, err := p.InsertChapter(k, "Zed"); !errors.Is(err, os.ErrExist) {
				t.Fatalf("err = %v, want ErrExist", err)
			}
			covAssertUnchanged(t, p.Root, before)
			covAssertNames(t, p, names)
		})
	}
}

func TestNormalizeOrderReadOnlyDirChangesNothing(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root ignores directory permissions")
	}
	p := workflowProject(t)
	ch := p.ListChapters()
	covWrite(t, chapterNotesPath(ch[0].Path), `["a"]`, 0600)
	dir := filepath.Join(p.Root, "chapters")
	if err := os.Chmod(dir, 0555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0755) })
	if _, err := p.ReorderChapter(ch[1].Path, 0); err == nil {
		t.Fatal("expected failure in read-only dir")
	}
	if err := os.Chmod(dir, 0755); err != nil {
		t.Fatal(err)
	}
	for k := range covSnapshot(t, p.Root) {
		if strings.Contains(k, "marginctl-order") || strings.Contains(k, ".tmp-") {
			t.Fatalf("leftover temp: %s", k)
		}
	}
	covAssertNames(t, p, []string{"001_One.md", "002_Two.md"})
}
