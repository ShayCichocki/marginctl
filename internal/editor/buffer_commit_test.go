package editor

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"strings"
	"testing"
)

// TestBufferWritesGoThroughCommitPoint fails when production code outside
// buffer.go assigns, increments or takes the address of a selector named lines
// or revision (through index and parenthesis expressions). Those writes would
// change buffer text without the revision bump and dirty tracking that
// commitText performs, leaving every revision-keyed cache stale.
//
// Limits: this is a syntactic check. It does not see a write made through a
// call such as copy(m.lines, ...) or through an alias of the slice; none exists
// today. It also asserts that buffer.go does contain such writes, so a rename
// of the fields cannot make the test pass vacuously.
func TestBufferWritesGoThroughCommitPoint(t *testing.T) {
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	fset := token.NewFileSet()
	inBuffer := 0
	for _, e := range entries {
		name := e.Name()
		if !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		file, err := parser.ParseFile(fset, name, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		ast.Inspect(file, func(n ast.Node) bool {
			var targets []ast.Expr
			switch s := n.(type) {
			case *ast.AssignStmt:
				targets = s.Lhs
			case *ast.IncDecStmt:
				targets = []ast.Expr{s.X}
			case *ast.UnaryExpr:
				if s.Op == token.AND {
					targets = []ast.Expr{s.X}
				}
			}
			for _, x := range targets {
				field := writtenField(x)
				if field != "lines" && field != "revision" {
					continue
				}
				if name == "buffer.go" {
					inBuffer++
					continue
				}
				t.Errorf("%s: writes %s outside buffer.go; change buffer text through setLine, spliceLines or replaceLines in buffer.go so the revision and dirty state are committed",
					fset.Position(x.Pos()), field)
			}
			return true
		})
	}
	if inBuffer == 0 {
		t.Fatal("found no write to lines or revision in buffer.go; the guard needs updating after a rename")
	}
}

// writtenField returns the name of the struct field an assignment target
// ultimately writes (m.lines, m.lines[i], (m.lines)[i]), or "".
func writtenField(x ast.Expr) string {
	for {
		switch v := x.(type) {
		case *ast.IndexExpr:
			x = v.X
		case *ast.ParenExpr:
			x = v.X
		case *ast.SelectorExpr:
			return v.Sel.Name
		default:
			return ""
		}
	}
}
