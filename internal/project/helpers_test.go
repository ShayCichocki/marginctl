package project

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

// covSnapshot records every entry (relative path -> kind/mode/content) under
// root so a test can assert a failed operation changed nothing at all.
func covSnapshot(t *testing.T, root string) map[string]string {
	t.Helper()
	out := map[string]string{}
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(root, path)
		info, err := os.Lstat(path)
		if err != nil {
			return err
		}
		switch {
		case info.Mode()&os.ModeSymlink != 0:
			target, _ := os.Readlink(path)
			out[rel] = "link->" + target
		case info.IsDir():
			out[rel] = fmt.Sprintf("dir %v", info.Mode().Perm())
		default:
			data, _ := os.ReadFile(path)
			out[rel] = fmt.Sprintf("file %v %q", info.Mode().Perm(), data)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func covDiff(a, b map[string]string) string {
	var diffs []string
	for k, v := range a {
		if b[k] != v {
			diffs = append(diffs, fmt.Sprintf("%s: %q -> %q", k, v, b[k]))
		}
	}
	for k, v := range b {
		if _, ok := a[k]; !ok {
			diffs = append(diffs, fmt.Sprintf("%s: (absent) -> %q", k, v))
		}
	}
	sort.Strings(diffs)
	return strings.Join(diffs, "\n")
}

func covAssertUnchanged(t *testing.T, root string, before map[string]string) {
	t.Helper()
	if d := covDiff(before, covSnapshot(t, root)); d != "" {
		t.Fatalf("filesystem changed after failed operation:\n%s", d)
	}
}

func covNames(p *Project) []string {
	var n []string
	for _, c := range p.ListChapters() {
		n = append(n, c.Name)
	}
	return n
}

func covAssertNames(t *testing.T, p *Project, want []string) {
	t.Helper()
	if got := covNames(p); strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("in-memory chapters = %v, want %v", got, want)
	}
}

func covWrite(t *testing.T, path, body string, mode os.FileMode) {
	t.Helper()
	if err := os.WriteFile(path, []byte(body), mode); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, mode); err != nil {
		t.Fatal(err)
	}
}

// covBlock plants a non-empty directory at path so any rename of a file onto
// it fails, giving deterministic fault injection at an exact position.
func covBlock(t *testing.T, path string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(path, "keep"), 0755); err != nil {
		t.Fatal(err)
	}
}

func workflowProject(t *testing.T) *Project {
	t.Helper()
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, "chapters"), 0755); err != nil {
		t.Fatal(err)
	}
	for name, body := range map[string]string{"001_One.md": "one disk\n", "002_Two.md": "two words\n"} {
		if err := os.WriteFile(filepath.Join(root, "chapters", name), []byte(body), 0644); err != nil {
			t.Fatal(err)
		}
	}
	p := New()
	if err := p.Open(root); err != nil {
		t.Fatal(err)
	}
	return p
}
