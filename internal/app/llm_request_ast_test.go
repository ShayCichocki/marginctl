package app

import (
	"go/ast"
	"go/token"
	"testing"
)

// The LLM request's lifecycle fields change only through llmRequest's methods
// (start, streamOpened, finish, cancel), so the "request finished" reset is
// written once and a finished request cannot keep a stream channel or cancel
// function. This test fails when other code writes one of those fields of an
// llmReq, takes the address of llmReq or one of its fields (a pointer alias
// could write them), replaces llmReq with anything but retired(), or builds an
// llmRequest literal outside llm_request.go.
func TestLLMRequestFieldsWrittenOnlyByItsMethods(t *testing.T) {
	lifecycle := map[string]bool{"phase": true, "status": true, "started": true, "streamCh": true,
		"cancelFn": true, "id": true, "operation": true, "targetFingerprint": true}
	isLLMReq := func(e ast.Expr) bool {
		sel, ok := e.(*ast.SelectorExpr)
		return ok && sel.Sel.Name == "llmReq"
	}
	walkPackage(t, func(n astNode) {
		if receiverType(n.fn) == "llmRequest" {
			return
		}
		for _, sel := range writtenSelectors(n.node) {
			if lifecycle[sel.Sel.Name] && isLLMReq(sel.X) {
				t.Errorf("%s: writes llmReq.%s; use llmRequest's methods", n.pos, sel.Sel.Name)
			}
		}
		switch x := n.node.(type) {
		case *ast.UnaryExpr:
			if x.Op == token.AND && isLLMReq(x.X) {
				t.Errorf("%s: takes the address of llmReq; use llmRequest's methods", n.pos)
			}
		case *ast.AssignStmt:
			for i, lhs := range x.Lhs {
				if isLLMReq(lhs) && (len(x.Rhs) != len(x.Lhs) || !isRetiredCall(x.Rhs[i])) {
					t.Errorf("%s: replaces llmReq; only a retired() successor may replace it", n.pos)
				}
			}
		case *ast.KeyValueExpr:
			if key, ok := x.Key.(*ast.Ident); ok && key.Name == "llmReq" {
				t.Errorf("%s: sets llmReq in a literal; use llmRequest's methods", n.pos)
			}
		case *ast.CompositeLit:
			if id, ok := x.Type.(*ast.Ident); ok && id.Name == "llmRequest" && n.file != "llm_request.go" {
				t.Errorf("%s: llmRequest literal; use its methods", n.pos)
			}
		}
	})
}

// isRetiredCall reports whether e is a call of a retired method.
func isRetiredCall(e ast.Expr) bool {
	call, ok := e.(*ast.CallExpr)
	if !ok {
		return false
	}
	sel, ok := call.Fun.(*ast.SelectorExpr)
	return ok && sel.Sel.Name == "retired"
}
