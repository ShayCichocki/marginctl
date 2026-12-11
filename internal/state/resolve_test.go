package state

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/ShayCichocki/marginctl/internal/fsutil"
)

func TestResolvePathAcceptsStateFilesAndRefusesTheDirectoryItself(t *testing.T) {
	m, root := appendFixture(t)
	root, err := fsutil.CanonicalRoot(root)
	if err != nil {
		t.Fatal(err)
	}
	want := filepath.Join(root, "state", "characters", "mara.md")
	if got, err := m.ResolvePath(want, true); err != nil || got != want {
		t.Fatalf("ResolvePath = %q, %v", got, err)
	}
	for _, p := range []string{
		filepath.Join(root, "state"),
		filepath.Join(root, "chapters", "001.md"),
		filepath.Join(root, "state", "..", "manuscript.md"),
	} {
		if _, err := ResolvePath(root, p, true); !errors.Is(err, fsutil.ErrUnsafePath) {
			t.Fatalf("ResolvePath(%s) err = %v, want ErrUnsafePath", p, err)
		}
	}
}

func TestResolvePathRefusesASymlinkedStateDirectory(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlinks")
	}
	m, root := appendFixture(t)
	outside := t.TempDir()
	if err := os.RemoveAll(filepath.Join(root, "state")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(root, "state")); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{"timeline.md", "characters/new.md"} {
		path := filepath.Join(root, "state", filepath.FromSlash(p))
		if _, err := m.ResolvePath(path, true); !errors.Is(err, fsutil.ErrUnsafePath) {
			t.Fatalf("ResolvePath(%s) through symlinked state/ err = %v", p, err)
		}
	}
}

// Creating an entry after state/ was swapped for a symlink must write nothing
// through the link.
func TestCreateEntryRefusesASymlinkedStateDirectory(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlinks")
	}
	m, root := appendFixture(t)
	outside := t.TempDir()
	if err := os.RemoveAll(filepath.Join(root, "state")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(root, "state")); err != nil {
		t.Fatal(err)
	}
	if _, err := m.CreateStateFileFromScan("Mara", StateCharacter, "", ""); err == nil {
		t.Fatal("create through a symlinked state/ succeeded")
	}
	entries, _ := os.ReadDir(outside)
	if len(entries) != 0 {
		t.Fatalf("wrote through the link: %v", entries)
	}
}

// A manager whose project root could not be resolved must create nothing: its
// paths would otherwise be relative to the process's working directory.
func TestCreateEntryWithAnUnresolvableRootWritesNothing(t *testing.T) {
	cwd := t.TempDir()
	t.Chdir(cwd)
	m := New(filepath.Join(t.TempDir(), "gone"))
	if _, err := m.CreateStateFileWithBody("Mara", StateCharacter, "", ""); err == nil {
		t.Fatal("CreateStateFileWithBody succeeded without a project root")
	}
	if _, err := m.CreateStateFileFromScan("Mara", StateCharacter, "", ""); err == nil {
		t.Fatal("CreateStateFileFromScan succeeded without a project root")
	}
	if entries, _ := os.ReadDir(cwd); len(entries) != 0 {
		t.Fatalf("wrote into the working directory: %v", entries)
	}
}
