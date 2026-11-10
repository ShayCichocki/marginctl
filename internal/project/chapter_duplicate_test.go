package project

import (
	"os"
	"path/filepath"
	"testing"
)

func TestDuplicateCopiesNotesPrivately(t *testing.T) {
	p := workflowProject(t)
	src := p.ListChapters()[0].Path
	covWrite(t, chapterNotesPath(src), `["note"]`, 0644)
	mvs, err := p.DuplicateChapter(src, "Echo")
	if err != nil {
		t.Fatal(err)
	}
	mv := covDupMove(t, mvs)
	covAssertNames(t, p, []string{"001_One.md", "002_Echo.md", "003_Two.md"})
	info, err := os.Stat(chapterNotesPath(mv.NewPath))
	if err != nil {
		t.Fatal("notes not copied:", err)
	}
	if info.Mode().Perm() != 0600 {
		t.Fatalf("copied notes mode = %v, want 0600", info.Mode().Perm())
	}
	if b, _ := os.ReadFile(chapterNotesPath(mv.NewPath)); string(b) != `["note"]` {
		t.Fatalf("copied notes = %q", b)
	}
	if b, _ := os.ReadFile(chapterNotesPath(src)); string(b) != `["note"]` {
		t.Fatalf("source notes disturbed: %q", b)
	}
	if b, _ := os.ReadFile(mv.NewPath); string(b) != "one disk\n" {
		t.Fatalf("copied body = %q", b)
	}
}

func TestDuplicateDefaultNameForBlank(t *testing.T) {
	p := workflowProject(t)
	mvs, err := p.DuplicateChapter(p.ListChapters()[1].Path, "  ")
	if err != nil {
		t.Fatal(err)
	}
	mv := covDupMove(t, mvs)
	if filepath.Base(mv.NewPath) != "003_Two copy.md" {
		t.Fatalf("default copy name = %s", mv.NewPath)
	}
}

func TestDuplicateDoesNotFollowSymlinkedSidecar(t *testing.T) {
	p := workflowProject(t)
	src := p.ListChapters()[0].Path
	outside := filepath.Join(t.TempDir(), "secret.json")
	covWrite(t, outside, "SECRET", 0644)
	if err := os.Symlink(outside, chapterNotesPath(src)); err != nil {
		t.Skip("symlinks unsupported:", err)
	}
	mvs, err := p.DuplicateChapter(src, "Echo")
	if err != nil {
		t.Fatal(err)
	}
	mv := covDupMove(t, mvs)
	if _, err := os.Lstat(chapterNotesPath(mv.NewPath)); err == nil {
		t.Fatal("symlinked sidecar was copied into the duplicate")
	}
	if b, _ := os.ReadFile(outside); string(b) != "SECRET" {
		t.Fatalf("outside file modified: %q", b)
	}
}

func TestDuplicateRefusesNameCollisionWithoutOverwrite(t *testing.T) {
	p := workflowProject(t)
	// An unprefixed chapter added by hand: a duplicate titled "Hand" resolves
	// to chapters/Hand.md and must not clobber it.
	covWrite(t, filepath.Join(p.Root, "chapters", "Hand.md"), "precious", 0644)
	if err := p.Refresh(); err != nil {
		t.Fatal(err)
	}
	before := covSnapshot(t, p.Root)
	names := covNames(p)
	if _, err := p.DuplicateChapter(p.ListChapters()[0].Path, "Hand"); err == nil {
		t.Fatal("duplicate onto an existing chapter name succeeded")
	}
	covAssertUnchanged(t, p.Root, before)
	covAssertNames(t, p, names)
}

func TestDuplicateOrderingFailureLeavesNothingBehind(t *testing.T) {
	p := workflowProject(t)
	src := p.ListChapters()[0].Path
	covWrite(t, chapterNotesPath(src), `["n"]`, 0600)
	covBlock(t, filepath.Join(p.Root, "chapters", "002_Echo.md"))
	before := covSnapshot(t, p.Root)
	names := covNames(p)
	if _, err := p.DuplicateChapter(src, "Echo"); err == nil {
		t.Fatal("expected ordering failure")
	}
	covAssertUnchanged(t, p.Root, before)
	covAssertNames(t, p, names)
}

func TestDuplicateSidecarWriteFailureRemovesCopiedChapter(t *testing.T) {
	p := workflowProject(t)
	src := p.ListChapters()[0].Path
	covWrite(t, chapterNotesPath(src), `["n"]`, 0600)
	// The duplicate's sidecar path is blocked, so writing it fails after the
	// chapter body was already copied (disproves the suspected temp leak).
	covBlock(t, chapterNotesPath(filepath.Join(p.Root, "chapters", "Echo.md")))
	before := covSnapshot(t, p.Root)
	if _, err := p.DuplicateChapter(src, "Echo"); err == nil {
		t.Fatal("expected sidecar failure")
	}
	covAssertUnchanged(t, p.Root, before)
}

// Duplicating a chapter renumbers unprefixed chapters, including the source;
// every rename must be reported so callers can rebind an open chapter.
func TestDuplicateChapterReportsSourceRenumber(t *testing.T) {
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, "chapters"), 0755); err != nil {
		t.Fatal(err)
	}
	for _, n := range []string{"alpha.md", "beta.md"} {
		covWrite(t, filepath.Join(root, "chapters", n), n, 0644)
	}
	p := New()
	if err := p.Open(root); err != nil {
		t.Fatal(err)
	}
	src := p.ListChapters()[0].Path
	moves, err := p.DuplicateChapter(src, "Echo")
	if err != nil {
		t.Fatal(err)
	}
	var srcNew string
	for _, mv := range moves {
		if samePath(mv.OldPath, src) {
			srcNew = mv.NewPath
		}
	}
	if filepath.Base(srcNew) != "001_alpha.md" {
		t.Fatalf("source renumbering not reported: %v", moves)
	}
}

// covDupMove picks the duplicate's own rename (its pre-ordering name carries no
// numeric prefix) out of the full move list DuplicateChapter returns.
func covDupMove(t *testing.T, moves []ChapterMove) ChapterMove {
	t.Helper()
	for _, mv := range moves {
		if !chapterPrefixRe.MatchString(filepath.Base(mv.OldPath)) {
			return mv
		}
	}
	t.Fatalf("no duplicate move in %v", moves)
	return ChapterMove{}
}
