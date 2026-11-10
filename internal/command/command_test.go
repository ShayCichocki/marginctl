package command

import (
	"go/parser"
	"go/token"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func TestInitStateRegisteredAndSafeGuards(t *testing.T) {
	r := NewRegistry()
	r.RegisterDefaults()
	cmd := getCommand(r, "state.init")
	if cmd == nil {
		t.Fatal("state.init not registered")
	}
	if got := cmd.Execute(&Context{}); got.Type != ResultError {
		t.Fatalf("outside project result = %v", got.Type)
	}
	got := cmd.Execute(&Context{IsProject: true})
	if _, ok := got.Intent.(InitializeStateIntent); !ok {
		t.Fatalf("execute did not return initialize intent: %#v", got)
	}
}

// The command package is a leaf: every package that defines or consumes commands
// imports it, so it may depend on the standard library only.
func TestCommandImportsOnlyStandardLibrary(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil || len(files) == 0 {
		t.Fatalf("glob: %v (%d files)", err, len(files))
	}
	fset := token.NewFileSet()
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		f, err := parser.ParseFile(fset, name, nil, parser.ImportsOnly)
		if err != nil {
			t.Fatal(err)
		}
		for _, imp := range f.Imports {
			path, err := strconv.Unquote(imp.Path.Value)
			if err != nil {
				t.Fatal(err)
			}
			if first, _, _ := strings.Cut(path, "/"); strings.Contains(first, ".") {
				t.Errorf("%s imports %q: internal/command must import only the standard library", name, path)
			}
		}
	}
}
