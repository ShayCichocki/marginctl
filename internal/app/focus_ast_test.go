package app

import (
	"go/ast"
	"testing"
)

// Focus moves only through the transitions in focus.go. This test fails when
// code writes the focus field anywhere but setFocus (an assignment, a composite
// literal, or taking its address), calls setFocus from outside focus.go, or
// writes a pending-focus flag outside focus.go or sets one anywhere but
// reconcileFocus — which is how the per-caller focus rules drifted apart, and
// how a lingering flag handed focus back to a pane the user had left.
func TestFocusAssignedOnlyInSetFocus(t *testing.T) {
	pending := map[string]bool{"pendingPaneFocus": true, "pendingResultsFocus": true}
	walkPackage(t, func(n astNode) {
		for _, sel := range writtenSelectors(n.node) {
			switch {
			case sel.Sel.Name == "focus" && n.fnName() != "setFocus":
				t.Errorf("%s: %s writes .focus; use focusEditor, focusResults, or focusLeftPane", n.pos, n.fnName())
			case pending[sel.Sel.Name] && n.file != "focus.go":
				t.Errorf("%s: %s writes .%s; only focus.go keeps the pending-focus flags", n.pos, n.fnName(), sel.Sel.Name)
			case pending[sel.Sel.Name] && n.fnName() != "reconcileFocus" && n.fnName() != "dropPendingFocus":
				t.Errorf("%s: %s writes .%s; only reconcileFocus sets it (dropPendingFocus clears it)", n.pos, n.fnName(), sel.Sel.Name)
			}
		}
		switch x := n.node.(type) {
		case *ast.KeyValueExpr:
			if key, ok := x.Key.(*ast.Ident); ok && (key.Name == "focus" || pending[key.Name]) {
				t.Errorf("%s: %s sets %s in a literal; use the focus transitions", n.pos, n.fnName(), key.Name)
			}
		case *ast.CallExpr:
			if sel, ok := x.Fun.(*ast.SelectorExpr); ok && sel.Sel.Name == "setFocus" && n.file != "focus.go" {
				t.Errorf("%s: %s calls setFocus; use the focus transitions", n.pos, n.fnName())
			}
		}
	})
}
