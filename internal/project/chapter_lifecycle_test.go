package project

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ShayCichocki/marginctl/internal/fsutil"
)

func TestChapterLifecycleMovesNotesAndUsesTrash(t *testing.T) {
	p := workflowProject(t)
	old := p.ListChapters()[0].Path
	if err := os.WriteFile(chapterNotesPath(old), []byte(`[]`), 0600); err != nil {
		t.Fatal(err)
	}
	mv, err := p.RenameChapter(old, "Opening")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = os.Stat(chapterNotesPath(mv.NewPath)); err != nil {
		t.Fatal("notes not migrated:", err)
	}
	mv, err = p.TrashChapter(mv.NewPath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(mv.NewPath, filepath.Join(".trash", "chapters")) {
		t.Fatalf("not project trash: %s", mv.NewPath)
	}
	restored, err := p.RestoreChapter(mv.NewPath)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = os.Stat(restored.NewPath); err != nil {
		t.Fatal(err)
	}
}

func TestArchiveMovesChapterAndNotes(t *testing.T) {
	p := workflowProject(t)
	one := p.ListChapters()[0].Path
	covWrite(t, chapterNotesPath(one), `["n"]`, 0600)
	mv, err := p.ArchiveChapter(one)
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Dir(mv.NewPath) != filepath.Join(p.Root, "archive") {
		t.Fatalf("archived to %s", mv.NewPath)
	}
	if _, err := os.Stat(one); !os.IsNotExist(err) {
		t.Fatal("source still present")
	}
	if _, err := os.Stat(chapterNotesPath(one)); !os.IsNotExist(err) {
		t.Fatal("source sidecar still present")
	}
	if b, _ := os.ReadFile(chapterNotesPath(mv.NewPath)); string(b) != `["n"]` {
		t.Fatalf("archived sidecar = %q", b)
	}
	covAssertNames(t, p, []string{"002_Two.md"})
}

func TestArchiveCollisionChangesNothing(t *testing.T) {
	p := workflowProject(t)
	one := p.ListChapters()[0].Path
	if err := os.MkdirAll(filepath.Join(p.Root, "archive"), 0755); err != nil {
		t.Fatal(err)
	}
	covWrite(t, filepath.Join(p.Root, "archive", "001_One.md"), "older", 0644)
	before := covSnapshot(t, p.Root)
	if _, err := p.ArchiveChapter(one); !errors.Is(err, os.ErrExist) {
		t.Fatalf("err = %v, want ErrExist", err)
	}
	covAssertUnchanged(t, p.Root, before)
}

func TestRetrashSameNameFailsCleanly(t *testing.T) {
	p := workflowProject(t)
	one := p.ListChapters()[0].Path
	if _, err := p.TrashChapter(one); err != nil {
		t.Fatal(err)
	}
	// A new chapter with the same file name appears, then is trashed too.
	covWrite(t, one, "second life", 0644)
	if err := p.Refresh(); err != nil {
		t.Fatal(err)
	}
	before := covSnapshot(t, p.Root)
	if _, err := p.TrashChapter(one); !errors.Is(err, os.ErrExist) {
		t.Fatalf("err = %v, want ErrExist", err)
	}
	covAssertUnchanged(t, p.Root, before)
}

func TestTrashAndArchiveRejectUnknownPath(t *testing.T) {
	p := workflowProject(t)
	if _, err := p.TrashChapter(filepath.Join(p.Root, "chapters", "nope.md")); err == nil {
		t.Fatal("trash of missing chapter succeeded")
	}
	if _, err := p.ArchiveChapter(filepath.Join(p.Root, "..", "x.md")); err == nil {
		t.Fatal("archive of outside path succeeded")
	}
}

func TestRestoreRejectsPathsOutsideArchiveAndTrash(t *testing.T) {
	p := workflowProject(t)
	evil := filepath.Join(p.Root, "archive-evil")
	trashLike := filepath.Join(p.Root, ".trash", "chapters-evil")
	for _, d := range []string{evil, trashLike} {
		if err := os.MkdirAll(d, 0755); err != nil {
			t.Fatal(err)
		}
	}
	covWrite(t, filepath.Join(evil, "x.md"), "x", 0644)
	covWrite(t, filepath.Join(trashLike, "y.md"), "y", 0644)
	covWrite(t, filepath.Join(p.Root, "loose.md"), "z", 0644)
	candidates := []string{
		filepath.Join(evil, "x.md"),
		filepath.Join(trashLike, "y.md"),
		filepath.Join(p.Root, "loose.md"),
		p.ListChapters()[0].Path,
		filepath.Join(p.Root, "..", "escape.md"),
	}
	before := covSnapshot(t, p.Root)
	for _, c := range candidates {
		if _, err := p.RestoreChapter(c); err == nil {
			t.Errorf("RestoreChapter(%s) succeeded", c)
		}
	}
	covAssertUnchanged(t, p.Root, before)
}

func TestRestoreRejectsSymlinkedCandidate(t *testing.T) {
	p := workflowProject(t)
	if err := os.MkdirAll(filepath.Join(p.Root, "archive"), 0755); err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(t.TempDir(), "o.md")
	covWrite(t, outside, "outside", 0644)
	link := filepath.Join(p.Root, "archive", "linked.md")
	if err := os.Symlink(outside, link); err != nil {
		t.Skip("symlinks unsupported:", err)
	}
	if _, err := p.RestoreChapter(link); !errors.Is(err, fsutil.ErrUnsafePath) {
		t.Fatalf("err = %v, want ErrUnsafePath", err)
	}
	if _, err := os.Lstat(filepath.Join(p.Root, "chapters", "linked.md")); err == nil {
		t.Fatal("symlink was restored into chapters")
	}
}

func TestRestoreFromArchiveRoundTrip(t *testing.T) {
	p := workflowProject(t)
	one := p.ListChapters()[0].Path
	covWrite(t, chapterNotesPath(one), `["n"]`, 0600)
	arch, err := p.ArchiveChapter(one)
	if err != nil {
		t.Fatal(err)
	}
	back, err := p.RestoreChapter(arch.NewPath)
	if err != nil {
		t.Fatal(err)
	}
	if back.NewPath != one {
		t.Fatalf("restored to %s, want %s", back.NewPath, one)
	}
	if b, _ := os.ReadFile(chapterNotesPath(one)); string(b) != `["n"]` {
		t.Fatalf("sidecar lost: %q", b)
	}
	covAssertNames(t, p, []string{"001_One.md", "002_Two.md"})
}

func TestRestoreCollisionChangesNothing(t *testing.T) {
	p := workflowProject(t)
	one := p.ListChapters()[0].Path
	arch, err := p.ArchiveChapter(one)
	if err != nil {
		t.Fatal(err)
	}
	covWrite(t, one, "new occupant", 0644)
	before := covSnapshot(t, p.Root)
	if _, err := p.RestoreChapter(arch.NewPath); !errors.Is(err, os.ErrExist) {
		t.Fatalf("err = %v, want ErrExist", err)
	}
	covAssertUnchanged(t, p.Root, before)
}

func TestRenameChapterKeepsSlotAndRefusesCollision(t *testing.T) {
	p := workflowProject(t)
	one := p.ListChapters()[0].Path
	mv, err := p.RenameChapter(one, "Renamed.md")
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Base(mv.NewPath) != "001_Renamed.md" {
		t.Fatalf("renamed to %s", mv.NewPath)
	}
	covWrite(t, filepath.Join(p.Root, "chapters", "001_Taken.md"), "t", 0644)
	if err := p.Refresh(); err != nil {
		t.Fatal(err)
	}
	snap := covSnapshot(t, p.Root)
	if _, err := p.RenameChapter(mv.NewPath, "Taken"); !errors.Is(err, os.ErrExist) {
		t.Fatalf("err = %v, want ErrExist", err)
	}
	covAssertUnchanged(t, p.Root, snap)
}
