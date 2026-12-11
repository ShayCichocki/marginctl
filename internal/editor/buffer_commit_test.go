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

// TestEditsOwnUndoAndNotes fails when production code records an undo point
// anywhere but beginEdit (buffer.go) and the history code itself (history.go).
// An edit asks beginEdit for its undo point instead, so the same path that
// records it also relocates notes when the edit ends. The other half of the
// guard is dynamic: TestMain sets panicOnEditOutsideEdit, so a text change
// outside beginEdit/endEdit panics in every test that makes one.
func TestEditsOwnUndoAndNotes(t *testing.T) {
	allowed := map[string]map[string]bool{
		"pushUndoState":    {"buffer.go": true},
		"commitInsertUndo": {"buffer.go": true},
		"pushUndoSnapshot": {"history.go": true},
	}
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	fset := token.NewFileSet()
	seen := map[string]bool{}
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
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			sel, ok := call.Fun.(*ast.SelectorExpr)
			if !ok {
				return true
			}
			files, tracked := allowed[sel.Sel.Name]
			if !tracked {
				return true
			}
			seen[sel.Sel.Name] = true
			if !files[name] {
				t.Errorf("%s: calls %s; open the edit with beginEdit(undoPush) or beginEdit(undoInsertSession) so the edit also relocates notes",
					fset.Position(call.Pos()), sel.Sel.Name)
			}
			return true
		})
	}
	for fn := range allowed {
		if !seen[fn] {
			t.Errorf("found no call to %s; the guard needs updating after a rename", fn)
		}
	}
}

// TestTextChangeOutsideAnEditPanicsUnderTest pins the dynamic half of the
// guard, and that a change inside an edit relocates notes when it ends.
func TestTextChangeOutsideAnEditPanicsUnderTest(t *testing.T) {
	m := New()
	m.SetContent("alpha\ngamma")
	m.SetNotes([]Note{{Anchor: "gamma", Body: "n", Row: 1}})
	func() {
		defer func() {
			if recover() == nil {
				t.Fatal("spliceLines outside beginEdit/endEdit did not panic")
			}
		}()
		m.spliceLines(0, 0, "new")
	}()

	m.SetContent("alpha\ngamma")
	m.beginEdit(undoPush)
	m.spliceLines(0, 0, "new")
	if m.notes[0].Row != 1 {
		t.Fatalf("note moved before the edit ended: %+v", m.notes[0])
	}
	m.endEdit()
	if m.notes[0].Row != 2 || len(m.undoStack) != 1 {
		t.Fatalf("after endEdit: note %+v, %d undo entries; want row 2 and one entry", m.notes[0], len(m.undoStack))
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
