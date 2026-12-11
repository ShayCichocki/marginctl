package app

import (
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"strings"
	"testing"
)

// The LLM request's lifecycle fields change only through llmRequest's methods
// (start, streamOpened, finish, cancel), so the "request finished" reset is
// written once and a finished request cannot keep a stream channel or cancel
// function. This test fails when other code writes one of those fields of an
// llmReq or builds an llmRequest literal outside llm_request.go.
func TestLLMRequestFieldsWrittenOnlyByItsMethods(t *testing.T) {
	lifecycle := map[string]bool{"phase": true, "status": true, "started": true, "streamCh": true,
		"cancelFn": true, "id": true, "operation": true, "targetFingerprint": true}
	files, err := filepath.Glob("*.go")
	if err != nil || len(files) == 0 {
		t.Fatalf("glob: %v (%d files)", err, len(files))
	}
	fset := token.NewFileSet()
	onLLMReq := func(e ast.Expr) (string, bool) {
		sel, ok := e.(*ast.SelectorExpr)
		if !ok || !lifecycle[sel.Sel.Name] {
			return "", false
		}
		owner, ok := sel.X.(*ast.SelectorExpr)
		return sel.Sel.Name, ok && owner.Sel.Name == "llmReq"
	}
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		f, err := parser.ParseFile(fset, name, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		ast.Inspect(f, func(n ast.Node) bool {
			var targets []ast.Expr
			switch n := n.(type) {
			case *ast.AssignStmt:
				targets = n.Lhs
			case *ast.IncDecStmt:
				targets = []ast.Expr{n.X}
			case *ast.CompositeLit:
				if id, ok := n.Type.(*ast.Ident); ok && id.Name == "llmRequest" && name != "llm_request.go" {
					t.Errorf("%s: llmRequest literal; use its methods", fset.Position(n.Pos()))
				}
			}
			for _, lhs := range targets {
				if field, ok := onLLMReq(lhs); ok {
					t.Errorf("%s: writes llmReq.%s; use llmRequest's methods", fset.Position(lhs.Pos()), field)
				}
			}
			return true
		})
	}
}
