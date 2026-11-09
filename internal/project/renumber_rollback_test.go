package project

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// sameTitledProject builds chapters whose titles collide once they are shifted
// by one position: one chapter's old name is another chapter's final name.
func sameTitledProject(t *testing.T) *Project {
	t.Helper()
	root := t.TempDir()
	dir := filepath.Join(root, "chapters")
	if err := os.Mkdir(dir, 0755); err != nil {
		t.Fatal(err)
	}
	covWrite(t, filepath.Join(dir, "001_Interlude.md"), "AAA\n", 0644)
	covWrite(t, chapterNotesPath(filepath.Join(dir, "001_Interlude.md")), `["a"]`, 0600)
	covWrite(t, filepath.Join(dir, "002_Interlude.md"), "BBB\n", 0644)
	covWrite(t, chapterNotesPath(filepath.Join(dir, "002_Interlude.md")), `["b"]`, 0600)
	covWrite(t, filepath.Join(dir, "003_X.md"), "CCC\n", 0644)
	covWrite(t, chapterNotesPath(filepath.Join(dir, "003_X.md")), `["x"]`, 0600)
	covWrite(t, filepath.Join(dir, "004_Y.md"), "DDD\n", 0644)
	p := New()
	if err := p.Open(root); err != nil {
		t.Fatal(err)
	}
	return p
}

var sameTitledNames = []string{"001_Interlude.md", "002_Interlude.md", "003_X.md", "004_Y.md"}

// failNth fails the n-th (zero-based) rename of the given phase and reports
// whether it was reached.
func failNth(p *Project, phase string, n int) *bool {
	seen := 0
	hit := false
	p.renameFault = func(ph, from, to string) error {
		if ph != phase {
			return nil
		}
		if seen == n {
			hit = true
			seen++
			return fmt.Errorf("injected %s failure %d (%s -> %s)", phase, n, filepath.Base(from), filepath.Base(to))
		}
		seen++
		return nil
	}
	return &hit
}

func assertNoStagingNames(t *testing.T, root string) {
	t.Helper()
	left, err := stagingLeftovers(filepath.Join(root, "chapters"))
	if err != nil {
		t.Fatal(err)
	}
	if len(left) > 0 {
		t.Fatalf("staging files left on disk: %v", left)
	}
}

// runRenumberFaultMatrix runs op with a failure injected at every stage and
// commit position until the position is never reached, and asserts that every
// file is back under its original name with its original bytes.
func runRenumberFaultMatrix(t *testing.T, minCommit int, op func(p *Project) error) {
	t.Helper()
	for _, phase := range []string{"stage", "commit"} {
		reached := 0
		for k := 0; ; k++ {
			p := sameTitledProject(t)
			before := covSnapshot(t, p.Root)
			hit := failNth(p, phase, k)
			err := op(p)
			if !*hit {
				if err != nil {
					t.Fatalf("%s %d: operation failed without a fault: %v", phase, k, err)
				}
				break
			}
			reached++
			var re *RenumberError
			if !errors.As(err, &re) {
				t.Fatalf("%s %d: err = %v, want *RenumberError", phase, k, err)
			}
			if len(re.Stranded) != 0 {
				t.Fatalf("%s %d: stranded = %v, want none", phase, k, re.Stranded)
			}
			covAssertUnchanged(t, p.Root, before)
			covAssertNames(t, p, sameTitledNames)
			assertNoStagingNames(t, p.Root)
		}
		if phase == "commit" && reached < minCommit {
			t.Fatalf("only %d commit positions were exercised, want at least %d", reached, minCommit)
		}
		if reached == 0 {
			t.Fatalf("no %s position was exercised", phase)
		}
	}
}

func TestInsertSameTitledFailureAtEachStepRestoresEverything(t *testing.T) {
	runRenumberFaultMatrix(t, 7, func(p *Project) error {
		_, err := p.InsertChapter(0, "Prologue")
		return err
	})
}

func TestReorderSameTitledFailureAtEachStepRestoresEverything(t *testing.T) {
	runRenumberFaultMatrix(t, 7, func(p *Project) error {
		last := p.ListChapters()[3].Path
		_, err := p.ReorderChapter(last, 0)
		return err
	})
}

func TestDuplicateFailureAtEachStepRestoresEverything(t *testing.T) {
	runRenumberFaultMatrix(t, 7, func(p *Project) error {
		first := p.ListChapters()[0].Path
		_, err := p.DuplicateChapter(first, "Interlude")
		return err
	})
}

func TestRenumberIncompleteRollbackNamesStrandedFilesAndLosesNothing(t *testing.T) {
	p := sameTitledProject(t)
	before := covSnapshot(t, p.Root)
	commitSeen, rollbackSeen := 0, 0
	p.renameFault = func(phase, from, to string) error {
		switch phase {
		case "commit":
			commitSeen++
			if commitSeen == 5 {
				return errors.New("injected commit failure")
			}
		case "rollback":
			rollbackSeen++
			if rollbackSeen == 2 {
				return errors.New("injected rollback failure")
			}
		}
		return nil
	}
	_, err := p.InsertChapter(0, "Prologue")
	var re *RenumberError
	if !errors.As(err, &re) || len(re.Stranded) == 0 {
		t.Fatalf("err = %v, want *RenumberError with stranded files", err)
	}
	msg := err.Error()
	if strings.Contains(msg, "\n") {
		t.Fatalf("error spans lines: %q", msg)
	}
	if !strings.Contains(msg, "move back") || !strings.Contains(msg, "injected rollback failure") {
		t.Fatalf("error does not explain the incomplete rollback: %q", msg)
	}
	for _, s := range re.Stranded {
		if !strings.Contains(msg, filepath.Base(s.Current)) {
			t.Fatalf("error %q does not name stranded file %s", msg, filepath.Base(s.Current))
		}
		if _, statErr := os.Lstat(s.Current); statErr != nil {
			t.Fatalf("stranded file %s is not on disk: %v", s.Current, statErr)
		}
	}
	// Every original byte string is still present in some file.
	after := covSnapshot(t, p.Root)
	for rel, v := range before {
		if strings.HasPrefix(v, "dir") {
			continue
		}
		found := false
		for _, w := range after {
			if w == v {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("content of %s is gone: %s", rel, v)
		}
	}
	// The new chapter must not have been deleted while files were stranded.
	if _, statErr := os.Stat(filepath.Join(p.Root, "chapters", "Prologue.md")); statErr != nil {
		t.Fatalf("Prologue.md was removed after an incomplete rollback: %v", statErr)
	}
}

func TestRenumberRefusesOrphanSidecarAtTarget(t *testing.T) {
	p := sameTitledProject(t)
	orphan := filepath.Join(p.Root, "chapters", ".004_X.md.notes.json")
	covWrite(t, orphan, "orphan", 0600)
	// Inserting at 0 gives 003_X.md the final name 004_X.md; nothing owns its sidecar.
	before := covSnapshot(t, p.Root)
	_, err := p.InsertChapter(0, "Prologue")
	if !errors.Is(err, os.ErrExist) {
		t.Fatalf("err = %v, want ErrExist", err)
	}
	covAssertUnchanged(t, p.Root, before)
	if data, _ := os.ReadFile(orphan); string(data) != "orphan" {
		t.Fatalf("orphan sidecar = %q", data)
	}
	covAssertNames(t, p, sameTitledNames)
}

func TestRenumberRefusesWhileStagingLeftoversExist(t *testing.T) {
	p := sameTitledProject(t)
	leftover := filepath.Join(p.Root, "chapters", ".marginctl-order-9-old.md")
	covWrite(t, leftover, "LEFT", 0644)
	before := covSnapshot(t, p.Root)
	_, err := p.ReorderChapter(p.ListChapters()[3].Path, 0)
	if err == nil || !strings.Contains(err.Error(), ".marginctl-order-9-old.md") {
		t.Fatalf("err = %v, want it to name the leftover file", err)
	}
	covAssertUnchanged(t, p.Root, before)
	if data, _ := os.ReadFile(leftover); string(data) != "LEFT" {
		t.Fatalf("leftover = %q", data)
	}
}

func TestMoveChapterRefusesStraySidecarAtDestination(t *testing.T) {
	p := workflowProject(t)
	src := p.ListChapters()[0].Path
	dest := filepath.Join(p.Root, "archive", filepath.Base(src))
	if err := os.MkdirAll(filepath.Dir(dest), 0755); err != nil {
		t.Fatal(err)
	}
	covWrite(t, chapterNotesPath(src), `["mine"]`, 0600)
	covWrite(t, chapterNotesPath(dest), `["stray"]`, 0600)
	before := covSnapshot(t, p.Root)
	_, err := p.ArchiveChapter(src)
	if err == nil {
		t.Fatal("expected archive to refuse a stray sidecar at the destination")
	}
	want := "hidden notes file " + filepath.Base(chapterNotesPath(dest))
	if !strings.Contains(err.Error(), want) || strings.Contains(err.Error(), p.Root) {
		t.Fatalf("error %q, want it to say %q without full paths", err, want)
	}
	covAssertUnchanged(t, p.Root, before)
}

func TestDuplicateIncompleteRollbackDeletesNothing(t *testing.T) {
	p := sameTitledProject(t)
	before := covSnapshot(t, p.Root)
	commitSeen, rollbackSeen := 0, 0
	p.renameFault = func(phase, from, to string) error {
		switch phase {
		case "commit":
			commitSeen++
			if commitSeen == 3 {
				return errors.New("injected commit failure")
			}
		case "rollback":
			rollbackSeen++
			if rollbackSeen == 3 {
				return errors.New("injected rollback failure")
			}
		}
		return nil
	}
	_, err := p.DuplicateChapter(p.ListChapters()[0].Path, "Interlude")
	var re *RenumberError
	if !errors.As(err, &re) || len(re.Stranded) == 0 {
		t.Fatalf("err = %v, want *RenumberError with stranded files", err)
	}
	for _, s := range re.Stranded {
		if _, statErr := os.Lstat(s.Current); statErr != nil {
			t.Fatalf("stranded file %s is not on disk: %v", s.Current, statErr)
		}
	}
	// Every original byte string is still present in some file.
	after := covSnapshot(t, p.Root)
	for rel, v := range before {
		if strings.HasPrefix(v, "dir") {
			continue
		}
		found := false
		for _, w := range after {
			if w == v {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("content of %s is gone: %s", rel, v)
		}
	}
	// The duplicate and its notes copy must not have been deleted while files
	// were stranded.
	dup := filepath.Join(p.Root, "chapters", "Interlude.md")
	if data, readErr := os.ReadFile(dup); readErr != nil || string(data) != "AAA\n" {
		t.Fatalf("duplicate body was removed or changed after an incomplete rollback: %q, %v", data, readErr)
	}
	if data, readErr := os.ReadFile(chapterNotesPath(dup)); readErr != nil || string(data) != `["a"]` {
		t.Fatalf("duplicate notes were removed or changed after an incomplete rollback: %q, %v", data, readErr)
	}
}

// An orphan notes sidecar (its body is gone) belongs to the author. Creating a
// chapter under that name must refuse before writing anything, whether or not a
// later step would fail, and whether or not the source has notes of its own.
func TestNewChapterRefusesOrphanNotesSidecar(t *testing.T) {
	const orphan = "ORPHAN"
	for _, create := range []struct {
		name string
		src  int // index of the duplicated chapter; -1 means InsertChapter
	}{
		{"duplicate with source notes", 0},
		{"duplicate without source notes", 3},
		{"insert", -1},
	} {
		for _, fault := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/fault=%v", create.name, fault), func(t *testing.T) {
				p := sameTitledProject(t)
				orphanPath := filepath.Join(p.Root, "chapters", ".Keep.md.notes.json")
				covWrite(t, orphanPath, orphan, 0600)
				before := covSnapshot(t, p.Root)
				if fault {
					p.renameFault = func(phase, from, to string) error {
						if phase == "commit" {
							return errors.New("boom")
						}
						return nil
					}
				}
				var err error
				if create.src < 0 {
					_, err = p.InsertChapter(0, "Keep")
				} else {
					_, err = p.DuplicateChapter(p.ListChapters()[create.src].Path, "Keep")
				}
				if !errors.Is(err, os.ErrExist) {
					t.Fatalf("err = %v, want os.ErrExist", err)
				}
				covAssertUnchanged(t, p.Root, before)
				if data, readErr := os.ReadFile(orphanPath); readErr != nil || string(data) != orphan {
					t.Fatalf("orphan sidecar = %q, %v; want it untouched", data, readErr)
				}
				covAssertNames(t, p, sameTitledNames)
			})
		}
	}
}

func TestRenumberErrorAdviceMatchesWhereFilesSit(t *testing.T) {
	// A rollback that fails in its first phase leaves a file on its final name,
	// which reopening the project does not restore.
	p := sameTitledProject(t)
	commitSeen, rollbackSeen := 0, 0
	p.renameFault = func(phase, from, to string) error {
		switch phase {
		case "commit":
			commitSeen++
			if commitSeen == 5 {
				return errors.New("injected commit failure")
			}
		case "rollback":
			rollbackSeen++
			if rollbackSeen == 1 {
				return errors.New("injected rollback failure")
			}
		}
		return nil
	}
	_, err := p.InsertChapter(0, "Prologue")
	var re *RenumberError
	if !errors.As(err, &re) || len(re.Stranded) == 0 {
		t.Fatalf("err = %v, want *RenumberError with stranded files", err)
	}
	if msg := err.Error(); strings.Contains(msg, "reopen") || !strings.Contains(msg, "rename them by hand") {
		t.Fatalf("advice for files on final names = %q, want rename by hand and no reopen", msg)
	}

	// When one stranded file sits on the original name of a staged one,
	// reopening cannot restore the staged file until that name is freed.
	p = sameTitledProject(t)
	commitSeen, rollbackSeen = 0, 0
	p.renameFault = func(phase, from, to string) error {
		switch phase {
		case "commit":
			commitSeen++
			if commitSeen == 3 {
				return errors.New("injected commit failure")
			}
		case "rollback":
			rollbackSeen++
			if rollbackSeen == 1 {
				return errors.New("injected rollback failure")
			}
		}
		return nil
	}
	_, err = p.InsertChapter(0, "Prologue")
	if !errors.As(err, &re) || len(re.Stranded) < 2 {
		t.Fatalf("err = %v, want *RenumberError with a mixed set of stranded files", err)
	}
	want := "rename 002_Interlude.md by hand first, then reopen the project to restore .marginctl-order-2-002_Interlude.md"
	if msg := err.Error(); !strings.Contains(msg, want) {
		t.Fatalf("advice for mixed files = %q, want %q", msg, want)
	}

	// Files left under a staging name are restored by reopening.
	p = sameTitledProject(t)
	p.renameFault = func(phase, from, to string) error {
		if phase == "commit" {
			return errors.New("injected commit failure")
		}
		if phase == "rollback" {
			return errors.New("injected rollback failure")
		}
		return nil
	}
	_, err = p.InsertChapter(0, "Prologue")
	if !errors.As(err, &re) || len(re.Stranded) == 0 {
		t.Fatalf("err = %v, want *RenumberError with stranded files", err)
	}
	if msg := err.Error(); !strings.Contains(msg, "reopen the project") {
		t.Fatalf("advice for staged files = %q, want reopen advice", msg)
	}
}
