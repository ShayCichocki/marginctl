package app

import (
	"go/ast"
	"go/token"
	"testing"
)

// A pending action is made only by offerPending and cleared only by
// clearPendingAction, and a decision's action ID is compared with it only in
// takePending (which applies stillCurrent). This test fails when other code
// builds a PendingAction, assigns m.pendingAction, compares an action ID, or
// holds the pending action under another name (an alias, or its address)
// where an ID comparison would escape this check. Outside its owners,
// pendingAction may only be read through (m.pendingAction.Operation, .batch())
// or compared with nil.
func TestPendingActionMadeAndMatchedInOnePlace(t *testing.T) {
	owners := map[string]bool{"offerPending": true, "clearPendingAction": true, "takePending": true, "pendingBatch": true}
	comparison := map[token.Token]bool{token.EQL: true, token.NEQ: true}
	isPending := func(e ast.Expr) bool {
		sel, ok := e.(*ast.SelectorExpr)
		return ok && sel.Sel.Name == "pendingAction"
	}
	isNil := func(e ast.Expr) bool {
		id, ok := e.(*ast.Ident)
		return ok && id.Name == "nil"
	}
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
		if isPending(sel.X) {
			return true
		}
		id, ok := sel.X.(*ast.Ident)
		return ok && id.Name == "pa"
	}
	readThrough := map[ast.Expr]bool{} // pendingAction uses that are allowed reads
	walkPackage(t, func(n astNode) {
		fn := n.fnName()
		switch x := n.node.(type) {
		case *ast.SelectorExpr:
			if isPending(x.X) {
				readThrough[x.X] = true
			}
			if isPending(x) && !readThrough[x] && !owners[fn] {
				t.Errorf("%s: %s uses pendingAction other than through a field or a nil check; use takePending or pendingBatch", n.pos, fn)
			}
		case *ast.CompositeLit:
			if id, ok := x.Type.(*ast.Ident); ok && id.Name == "PendingAction" && fn != "offerPending" {
				t.Errorf("%s: %s builds a PendingAction; use offerPending", n.pos, fn)
			}
		case *ast.AssignStmt:
			for _, lhs := range x.Lhs {
				if isPending(lhs) && fn != "offerPending" && fn != "clearPendingAction" {
					t.Errorf("%s: %s assigns pendingAction; use offerPending or clearPendingAction", n.pos, fn)
				}
			}
		case *ast.BinaryExpr:
			if comparison[x.Op] {
				if (isPending(x.X) && isNil(x.Y)) || (isPending(x.Y) && isNil(x.X)) {
					readThrough[x.X], readThrough[x.Y] = true, true
				}
				if (isActionID(x.X) || isActionID(x.Y)) && fn != "takePending" {
					t.Errorf("%s: %s compares an action ID; use takePending", n.pos, fn)
				}
			}
		}
	})
}
