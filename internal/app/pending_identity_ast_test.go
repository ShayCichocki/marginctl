package app

import (
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// Request identity is judged in one place. This test fails when a handler compares an
// operation's identity fields itself instead of calling stillCurrent, which is how the
// overlapping guards accumulated.
func TestIdentityComparedOnlyInStillCurrent(t *testing.T) {
	allowed := map[string]bool{"stillCurrent": true, "admitArrival": true, "noteEarlierRevision": true}
	identity := map[string]bool{"RequestID": true, "ProjectRoot": true, "SourceFile": true, "BufferRevision": true}
	comparison := map[token.Token]bool{
		token.EQL: true, token.NEQ: true, token.LSS: true, token.LEQ: true, token.GTR: true, token.GEQ: true,
	}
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
		// A qualified name such as config.SourceFile is a package constant, not a field.
		pkgs := map[string]bool{}
		for _, imp := range f.Imports {
			path, _ := strconv.Unquote(imp.Path.Value)
			pkgs[path[strings.LastIndex(path, "/")+1:]] = true
		}
		for _, decl := range f.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || fn.Body == nil || allowed[fn.Name.Name] {
				continue
			}
			ast.Inspect(fn.Body, func(n ast.Node) bool {
				bin, ok := n.(*ast.BinaryExpr)
				if !ok || !comparison[bin.Op] {
					return true
				}
				for _, side := range []ast.Expr{bin.X, bin.Y} {
					sel, ok := side.(*ast.SelectorExpr)
					if !ok || !identity[sel.Sel.Name] {
						continue
					}
					if x, isIdent := sel.X.(*ast.Ident); isIdent && pkgs[x.Name] {
						continue
					}
					t.Errorf("%s: %s compares .%s; call stillCurrent instead", fset.Position(bin.Pos()), fn.Name.Name, sel.Sel.Name)
				}
				return true
			})
		}
	}
}
