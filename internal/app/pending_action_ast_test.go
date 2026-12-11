package app

import (
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"strings"
	"testing"
)

// A pending action is made only by offerPending and cleared only by
// clearPendingAction, and a decision's action ID is compared with it only in
// takePending (which applies stillCurrent). This test fails when other code
// builds a PendingAction, assigns m.pendingAction, or compares an action ID.
func TestPendingActionMadeAndMatchedInOnePlace(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil || len(files) == 0 {
		t.Fatalf("glob: %v (%d files)", err, len(files))
	}
	assigners := map[string]bool{"offerPending": true, "clearPendingAction": true}
	comparison := map[token.Token]bool{token.EQL: true, token.NEQ: true}
	isActionID := func(e ast.Expr) bool {
		sel, ok := e.(*ast.SelectorExpr)
		if !ok {
			return false
		}
		if sel.Sel.Name == "ActionID" {
			return true
		}
		if sel.Sel.Name != "ID" {
			return false
		}
		switch x := sel.X.(type) {
		case *ast.SelectorExpr:
			return x.Sel.Name == "pendingAction"
		case *ast.Ident:
			return x.Name == "pa" || x.Name == "pendingAction"
		}
		return false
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
				case *ast.CompositeLit:
					if id, ok := n.Type.(*ast.Ident); ok && id.Name == "PendingAction" && fn.Name.Name != "offerPending" {
						t.Errorf("%s: %s builds a PendingAction; use offerPending", fset.Position(n.Pos()), fn.Name.Name)
					}
				case *ast.AssignStmt:
					for _, lhs := range n.Lhs {
						if sel, ok := lhs.(*ast.SelectorExpr); ok && sel.Sel.Name == "pendingAction" && !assigners[fn.Name.Name] {
							t.Errorf("%s: %s assigns pendingAction; use offerPending or clearPendingAction", fset.Position(n.Pos()), fn.Name.Name)
						}
					}
				case *ast.BinaryExpr:
					if comparison[n.Op] && (isActionID(n.X) || isActionID(n.Y)) && fn.Name.Name != "takePending" {
						t.Errorf("%s: %s compares an action ID; use takePending", fset.Position(n.Pos()), fn.Name.Name)
					}
				}
				return true
			})
		}
	}
}
