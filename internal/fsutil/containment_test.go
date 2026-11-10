package fsutil

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestUnderRootWriteReadAndMkdirRefuseOutsidePaths(t *testing.T) {
	root, err := CanonicalRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	// Write with backup, read back, mkdir nested.
	file := filepath.Join(root, "sub", "a.md")
	if err := MkdirAllUnderRoot(root, filepath.Dir(file), 0755); err != nil {
		t.Fatal(err)
	}
	if err := WriteFileUnderRoot(root, file, []byte("1"), 0644, true); err != nil {
		t.Fatal(err)
	}
	if err := WriteFileUnderRoot(root, file, []byte("2"), 0644, true); err != nil {
		t.Fatal(err)
	}
	if b, err := ReadFileUnderRoot(root, file); err != nil || string(b) != "2" {
		t.Fatalf("read = %q, %v", b, err)
	}
	if b, _ := os.ReadFile(file + ".bak"); string(b) != "1" {
		t.Fatalf("backup = %q", b)
	}

	outside := t.TempDir()
	if err := WriteFileUnderRoot(root, filepath.Join(outside, "x"), []byte("x"), 0644, false); !errors.Is(err, ErrUnsafePath) {
		t.Fatalf("write outside root err = %v", err)
	}
	if err := MkdirAllUnderRoot(root, filepath.Join(outside, "d"), 0755); !errors.Is(err, ErrUnsafePath) {
		t.Fatalf("mkdir outside root err = %v", err)
	}
	if _, err := ReadFileUnderRoot(root, filepath.Join(root, "..", "etc")); err == nil {
		t.Fatal("read via .. succeeded")
	}
	if _, err := CanonicalRoot(file); err == nil {
		t.Fatal("CanonicalRoot accepted a regular file")
	}
	if _, err := CanonicalRoot(filepath.Join(root, "missing")); err == nil {
		t.Fatal("CanonicalRoot accepted a missing dir")
	}
}

func TestUnderRootRejectsSymlinkedLeafAndMkdirThroughLink(t *testing.T) {
	root, err := CanonicalRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	outside := t.TempDir()
	covWrite(t, filepath.Join(outside, "t"), "orig", 0644)
	if err := os.Symlink(filepath.Join(outside, "t"), filepath.Join(root, "leaf")); err != nil {
		t.Skip("symlinks unsupported:", err)
	}
	if err := WriteFileUnderRoot(root, filepath.Join(root, "leaf"), []byte("evil"), 0644, true); !errors.Is(err, ErrUnsafePath) {
		t.Fatalf("write through symlinked leaf err = %v", err)
	}
	if b, _ := os.ReadFile(filepath.Join(outside, "t")); string(b) != "orig" {
		t.Fatalf("symlink target modified: %q", b)
	}
	if err := os.Symlink(outside, filepath.Join(root, "dirlink")); err != nil {
		t.Fatal(err)
	}
	if err := MkdirAllUnderRoot(root, filepath.Join(root, "dirlink", "new"), 0755); !errors.Is(err, ErrUnsafePath) {
		t.Fatalf("mkdir through symlinked dir err = %v", err)
	}
	if _, err := os.Stat(filepath.Join(outside, "new")); err == nil {
		t.Fatal("directory created outside root")
	}
}

func TestContainedPathMissingSemantics(t *testing.T) {
	root, _ := CanonicalRoot(t.TempDir())
	missing := filepath.Join(root, "a", "b", "c.md")
	if _, err := ContainedPath(root, missing, false); err == nil {
		t.Fatal("missing path should fail when allowMissing=false")
	}
	if got, err := ContainedPath(root, missing, true); err != nil || got != missing {
		t.Fatalf("allowMissing = %q, %v", got, err)
	}
	// A sibling directory sharing the root as a string prefix is outside.
	sibling := root + "-evil"
	if err := os.MkdirAll(sibling, 0755); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(sibling) })
	if _, err := ContainedPath(root, filepath.Join(sibling, "x"), true); !errors.Is(err, ErrUnsafePath) {
		t.Fatalf("prefix-sibling err = %v, want ErrUnsafePath", err)
	}
	if got, err := ContainedPath(root, root, false); err != nil || got != root {
		t.Fatalf("root itself = %q, %v", got, err)
	}
	// File used as a directory component.
	f := filepath.Join(root, "file")
	covWrite(t, f, "x", 0644)
	if _, err := ContainedPath(root, filepath.Join(f, "child"), true); err == nil {
		t.Fatal("path through a regular file should fail")
	}
}
