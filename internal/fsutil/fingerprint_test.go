package fsutil

import (
	"os"
	"path/filepath"
	"testing"
)

func TestFingerprintSameFileHardlink(t *testing.T) {
	dir := t.TempDir()
	a, b := filepath.Join(dir, "a"), filepath.Join(dir, "b")
	covWrite(t, a, "data", 0644)
	if err := os.Link(a, b); err != nil {
		t.Skip("hard links unsupported:", err)
	}
	fa, err := FileFingerprint(a)
	if err != nil {
		t.Fatal(err)
	}
	fb, err := FileFingerprint(b)
	if err != nil {
		t.Fatal(err)
	}
	if !fa.SameFile(fb) {
		t.Fatal("hard links should be the same file")
	}
	if fa.CanonicalPath == fb.CanonicalPath {
		t.Fatal("hard links must keep distinct canonical paths")
	}
	other := filepath.Join(dir, "c")
	covWrite(t, other, "data", 0644)
	fc, _ := FileFingerprint(other)
	if fa.SameFile(fc) {
		t.Fatal("identical content in a different inode must not be the same file")
	}
}

func TestFingerprintSameFileSymlinkAndMissing(t *testing.T) {
	dir := t.TempDir()
	real, link := filepath.Join(dir, "real"), filepath.Join(dir, "link")
	covWrite(t, real, "data", 0644)
	if err := os.Symlink(real, link); err != nil {
		t.Skip("symlinks unsupported:", err)
	}
	fr, _ := FileFingerprint(real)
	fl, err := FileFingerprint(link)
	if err != nil {
		t.Fatal(err)
	}
	if !fr.SameFile(fl) || fr.CanonicalPath != fl.CanonicalPath {
		t.Fatalf("symlink should resolve to the same file: %q vs %q", fr.CanonicalPath, fl.CanonicalPath)
	}

	m1, err := FileFingerprint(filepath.Join(dir, "missing1"))
	if err != nil {
		t.Fatal(err)
	}
	m2, _ := FileFingerprint(filepath.Join(dir, "missing1"))
	if m1.Exists || m1.SameFile(m2) || m1.SameFile(fr) || fr.SameFile(m1) {
		t.Fatal("a nonexistent target is never the same file")
	}
	if !m1.Equal(m2) {
		t.Fatal("two views of the same missing path should be Equal")
	}
	m3, _ := FileFingerprint(filepath.Join(dir, "missing2"))
	if m1.Equal(m3) {
		t.Fatal("different missing paths must not be Equal")
	}
	if m1.Equal(fr) {
		t.Fatal("missing vs existing must not be Equal")
	}
}

func TestFingerprintEqualDetectsReplacementWithSameContent(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "f")
	covWrite(t, p, "same", 0644)
	before, _ := FileFingerprint(p)
	if !before.Equal(before) {
		t.Fatal("fingerprint should equal itself")
	}
	// Replace the file atomically with identical content and mtime.
	if err := WriteFile(p, []byte("same"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(p, before.ModTime, before.ModTime); err != nil {
		t.Fatal(err)
	}
	after, _ := FileFingerprint(p)
	if after.Identity.Valid && before.Identity == after.Identity {
		t.Skip("inode reused; replacement not distinguishable here")
	}
	if after.Identity.Valid && before.Equal(after) {
		t.Fatal("replacement of the inode went undetected")
	}
	// A content change with preserved size and mtime is caught by the hash.
	covWrite(t, p, "diff", 0644)
	if err := os.Chtimes(p, after.ModTime, after.ModTime); err != nil {
		t.Fatal(err)
	}
	changed, _ := FileFingerprint(p)
	if after.Equal(changed) {
		t.Fatal("same-size same-mtime content change went undetected")
	}
}

func TestFingerprintRejectsDirectory(t *testing.T) {
	if _, err := FileFingerprint(t.TempDir()); err == nil {
		t.Fatal("fingerprinting a directory should fail")
	}
}
