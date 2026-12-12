package app

import (
	"go/ast"
	"testing"
)

// The bottom bar's bookkeeping is written only by bottomBar's methods, so no
// handler can set (or forget) a per-message flag or a notice field directly.
// This test fails when other code writes one of those fields, takes its
// address, replaces the whole bottomBar, or builds a bottomBar outside New.
// m.err stays writable: it is how operations report a hard failure.
func TestBottomBarFieldsWrittenOnlyByItsMethods(t *testing.T) {
	owned := map[string]bool{"notice": true, "noticeIsErr": true, "noticeSeq": true, "deferredNotices": true,
		"promptMainView": true, "promptMainValid": true, "promptFrameRenders": true,
		"keyToPrompt": true, "promptEditOnly": true, "began": true, "bottomBar": true}
	walkPackage(t, func(n astNode) {
		if receiverType(n.fn) == "bottomBar" {
			return
		}
		for _, sel := range writtenSelectors(n.node) {
			if owned[sel.Sel.Name] {
				t.Errorf("%s: %s writes .%s (or takes its address); use a bottomBar method", n.pos, n.fnName(), sel.Sel.Name)
			}
		}
		if lit, ok := n.node.(*ast.CompositeLit); ok {
			if id, ok := lit.Type.(*ast.Ident); ok && id.Name == "bottomBar" && n.fnName() != "New" {
				t.Errorf("%s: %s builds a bottomBar; only New starts one", n.pos, n.fnName())
			}
		}
	})
}
