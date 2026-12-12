package app

import (
	"go/ast"
	"go/token"
	"testing"
)

// Request identity is judged in one place. This test fails when code compares an
// operation's identity fields itself instead of calling stillCurrent, which is how the
// overlapping guards accumulated. Every declaration is walked, so a comparison in a
// func literal of a package-level table counts too.
func TestIdentityComparedOnlyInStillCurrent(t *testing.T) {
	allowed := map[string]bool{"stillCurrent": true, "admitArrival": true, "noteEarlierRevision": true}
	identity := map[string]bool{"RequestID": true, "ProjectRoot": true, "SourceFile": true, "BufferRevision": true}
	comparison := map[token.Token]bool{
		token.EQL: true, token.NEQ: true, token.LSS: true, token.LEQ: true, token.GTR: true, token.GEQ: true,
	}
	walkPackage(t, func(n astNode) {
		bin, ok := n.node.(*ast.BinaryExpr)
		if !ok || !comparison[bin.Op] || allowed[n.fnName()] {
			return
		}
		for _, side := range []ast.Expr{bin.X, bin.Y} {
			sel, ok := side.(*ast.SelectorExpr)
			if !ok || !identity[sel.Sel.Name] {
				continue
			}
			// A qualified name such as config.SourceFile is a package constant, not a field.
			if x, isIdent := sel.X.(*ast.Ident); isIdent && n.imps[x.Name] {
				continue
			}
			t.Errorf("%s: %s compares .%s; call stillCurrent instead", n.pos, n.fnName(), sel.Sel.Name)
		}
	})
}
