package app

import (
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"strings"
	"testing"
)

// The bottom bar's bookkeeping is written only by bottomBar's methods, so no
// handler can set (or forget) a per-message flag or a notice field directly.
// m.err stays writable: it is how operations report a hard failure.
func TestBottomBarFieldsWrittenOnlyByItsMethods(t *testing.T) {
	owned := map[string]bool{"notice": true, "noticeIsErr": true, "noticeSeq": true, "deferredNotices": true,
		"promptMainView": true, "promptMainValid": true, "promptFrameRenders": true,
		"keyToPrompt": true, "promptEditOnly": true, "began": true}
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
			if !ok || fn.Body == nil || isBottomBarMethod(fn) {
				continue
			}
			ast.Inspect(fn.Body, func(n ast.Node) bool {
				var targets []ast.Expr
				switch n := n.(type) {
				case *ast.AssignStmt:
					targets = n.Lhs
				case *ast.IncDecStmt:
					targets = []ast.Expr{n.X}
				}
				for _, lhs := range targets {
					if sel, ok := lhs.(*ast.SelectorExpr); ok && owned[sel.Sel.Name] {
						t.Errorf("%s: %s writes .%s; use a bottomBar method", fset.Position(lhs.Pos()), fn.Name.Name, sel.Sel.Name)
					}
				}
				return true
			})
		}
	}
}

func isBottomBarMethod(fn *ast.FuncDecl) bool {
	if fn.Recv == nil || len(fn.Recv.List) != 1 {
		return false
	}
	star, ok := fn.Recv.List[0].Type.(*ast.StarExpr)
	if !ok {
		return false
	}
	id, ok := star.X.(*ast.Ident)
	return ok && id.Name == "bottomBar"
}
