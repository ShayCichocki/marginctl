package state

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/ShayCichocki/marginctl/internal/fsutil"
)

func TestVoiceGuideReadWriteBackupAndMode(t *testing.T) {
	m := covManager(t)
	def, err := m.ReadVoiceGuide()
	if err != nil {
		t.Fatal(err)
	}
	if def != DefaultVoiceGuideContent() {
		t.Fatalf("initialized voice guide differs from default content")
	}
	path := filepath.Join(m.root, "state", "style", "voice.md")
	if runtime.GOOS != "windows" {
		if err := os.Chmod(path, 0640); err != nil {
			t.Fatal(err)
		}
	}
	if err := m.WriteVoiceGuide("# Voice v2\n"); err != nil {
		t.Fatal(err)
	}
	if got, _ := m.ReadVoiceGuide(); got != "# Voice v2\n" {
		t.Fatalf("voice = %q", got)
	}
	bak, err := os.ReadFile(path + ".bak")
	if err != nil {
		t.Fatalf("no .bak created: %v", err)
	}
	if string(bak) != def {
		t.Fatal(".bak does not hold the prior voice guide")
	}
	if runtime.GOOS != "windows" {
		for _, p := range []string{path, path + ".bak"} {
			info, err := os.Stat(p)
			if err != nil {
				t.Fatal(err)
			}
			if info.Mode().Perm() != 0640 {
				t.Errorf("%s mode = %v, want preserved 0640", filepath.Base(p), info.Mode().Perm())
			}
		}
	}
	// A second write rotates the backup to the previous content.
	if err := m.WriteVoiceGuide("# Voice v3\n"); err != nil {
		t.Fatal(err)
	}
	if bak, _ := os.ReadFile(path + ".bak"); string(bak) != "# Voice v2\n" {
		t.Fatalf(".bak after second write = %q", bak)
	}
	// .bak files are not surfaced as state entries.
	for _, f := range m.All() {
		if strings.HasSuffix(f.Path, ".bak") {
			t.Fatalf("backup listed as state file: %s", f.Path)
		}
	}
}

func TestWriteVoiceGuideCreatesMissingStyleDir(t *testing.T) {
	m := New(t.TempDir())
	if err := m.WriteVoiceGuide("fresh"); err != nil {
		t.Fatal(err)
	}
	if got, err := m.ReadVoiceGuide(); err != nil || got != "fresh" {
		t.Fatalf("voice = %q, %v", got, err)
	}
	if _, err := os.Stat(filepath.Join(m.root, "state", "style", "voice.md.bak")); !os.IsNotExist(err) {
		t.Fatal("a .bak was created for a brand-new guide")
	}
}

func TestReadVoiceGuideMissing(t *testing.T) {
	m := New(t.TempDir())
	if _, err := m.ReadVoiceGuide(); err == nil {
		t.Fatal("expected error with no voice guide")
	}
}

func TestWriteVoiceGuideRejectsSymlinkedStyleDir(t *testing.T) {
	m := covManager(t)
	styleDir := filepath.Join(m.root, "state", "style")
	if err := os.RemoveAll(styleDir); err != nil {
		t.Fatal(err)
	}
	outside := t.TempDir()
	if err := os.Symlink(outside, styleDir); err != nil {
		t.Skip("symlinks unsupported:", err)
	}
	if err := m.WriteVoiceGuide("pwned"); !errors.Is(err, fsutil.ErrUnsafePath) {
		t.Fatalf("WriteVoiceGuide err = %v, want ErrUnsafePath", err)
	}
	if entries, _ := os.ReadDir(outside); len(entries) != 0 {
		t.Fatalf("wrote through symlink: %v", entries)
	}
	if _, err := m.ReadVoiceGuide(); !errors.Is(err, fsutil.ErrUnsafePath) {
		t.Fatalf("ReadVoiceGuide err = %v, want ErrUnsafePath", err)
	}
}

func TestWriteVoiceGuideRejectsSymlinkedVoiceFile(t *testing.T) {
	m := covManager(t)
	voice := filepath.Join(m.root, "state", "style", "voice.md")
	if err := os.Remove(voice); err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(t.TempDir(), "victim.md")
	if err := os.WriteFile(outside, []byte("victim"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, voice); err != nil {
		t.Skip("symlinks unsupported:", err)
	}
	if err := m.WriteVoiceGuide("pwned"); !errors.Is(err, fsutil.ErrUnsafePath) {
		t.Fatalf("err = %v, want ErrUnsafePath", err)
	}
	if b, _ := os.ReadFile(outside); string(b) != "victim" {
		t.Fatalf("victim modified: %q", b)
	}
}

func TestWriteVoiceGuideRejectsSymlinkedStateDir(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()
	if err := os.Symlink(outside, filepath.Join(root, "state")); err != nil {
		t.Skip("symlinks unsupported:", err)
	}
	m := New(root)
	if err := m.WriteVoiceGuide("pwned"); err == nil {
		t.Fatal("write through symlinked state/ succeeded")
	}
	if entries, _ := os.ReadDir(outside); len(entries) != 0 {
		t.Fatalf("wrote through symlink: %v", entries)
	}
}
