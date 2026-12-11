package app

import (
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"strings"
	"testing"
)

// Focus moves only through the transitions in focus.go. This test fails when
// code assigns the focus field anywhere but setFocus (including a composite
// literal), or calls setFocus from outside focus.go, which is how the per-caller
// focus rules drifted apart.
func TestFocusAssignedOnlyInSetFocus(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil || len(files) == 0 {
		t.Fatalf("glob: %v (%d files)", err, len(files))
	}
	fset := token.NewFileSet()
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		f, err := parser.ParseFile(fset, name, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, decl := range f.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || fn.Body == nil {
				continue
			}
			ast.Inspect(fn.Body, func(n ast.Node) bool {
				switch n := n.(type) {
				case *ast.AssignStmt:
					for _, lhs := range n.Lhs {
						if sel, ok := lhs.(*ast.SelectorExpr); ok && sel.Sel.Name == "focus" && fn.Name.Name != "setFocus" {
							t.Errorf("%s: %s assigns .focus; use focusEditor, focusResults, or focusLeftPane", fset.Position(n.Pos()), fn.Name.Name)
						}
					}
				case *ast.KeyValueExpr:
					if key, ok := n.Key.(*ast.Ident); ok && key.Name == "focus" {
						t.Errorf("%s: %s sets focus in a literal; use the focus transitions", fset.Position(n.Pos()), fn.Name.Name)
					}
				case *ast.CallExpr:
					if sel, ok := n.Fun.(*ast.SelectorExpr); ok && sel.Sel.Name == "setFocus" && name != "focus.go" {
						t.Errorf("%s: %s calls setFocus; use the focus transitions", fset.Position(n.Pos()), fn.Name.Name)
					}
				}
				return true
			})
		}
	}
}
