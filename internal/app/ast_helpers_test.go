package app

import (
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"strings"
	"testing"
)

// astNode is one node of the package's non-test source, with where it sits.
type astNode struct {
	file string        // base file name
	fn   *ast.FuncDecl // enclosing function declaration; nil at package level
	node ast.Node
	pos  token.Position
	imps map[string]bool // last path element of each import of the file
}

// fnName is the enclosing function's name, "" at package level (for example
// inside a func literal of a package-level table).
func (n astNode) fnName() string {
	if n.fn == nil {
		return ""
	}
	return n.fn.Name.Name
}

// walkPackage visits every node of every non-test file of the package: every
// declaration, so func literals in package-level variables are seen too.
func walkPackage(t *testing.T, visit func(astNode)) {
	t.Helper()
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
		imps := map[string]bool{}
		for _, imp := range f.Imports {
			path := strings.Trim(imp.Path.Value, `"`)
			imps[path[strings.LastIndex(path, "/")+1:]] = true
		}
		for _, decl := range f.Decls {
			fn, _ := decl.(*ast.FuncDecl)
			ast.Inspect(decl, func(n ast.Node) bool {
				if n != nil {
					visit(astNode{file: name, fn: fn, node: n, pos: fset.Position(n.Pos()), imps: imps})
				}
				return true
			})
		}
	}
}

// writtenSelectors returns the selector expressions n writes: assignment
// targets, ++/-- operands, and operands of & (taking the address lets the
// field be written through a pointer). A *p = … through a pointer is the
// caller's to catch by rejecting the &.
func writtenSelectors(n ast.Node) []*ast.SelectorExpr {
	var exprs []ast.Expr
	switch n := n.(type) {
	case *ast.AssignStmt:
		exprs = n.Lhs
	case *ast.IncDecStmt:
		exprs = []ast.Expr{n.X}
	case *ast.UnaryExpr:
		if n.Op == token.AND {
			exprs = []ast.Expr{n.X}
		}
	}
	var sels []*ast.SelectorExpr
	for _, e := range exprs {
		for {
			// &m.field[i] or m.field.x reach the field too.
			if ix, ok := e.(*ast.IndexExpr); ok {
				e = ix.X
				continue
			}
			if p, ok := e.(*ast.ParenExpr); ok {
				e = p.X
				continue
			}
			break
		}
		if sel, ok := e.(*ast.SelectorExpr); ok {
			sels = append(sels, sel)
		}
	}
	return sels
}

// receiverType is the receiver type name of a method, "" for a function or at
// package level.
func receiverType(fn *ast.FuncDecl) string {
	if fn == nil || fn.Recv == nil || len(fn.Recv.List) != 1 {
		return ""
	}
	t := fn.Recv.List[0].Type
	if star, ok := t.(*ast.StarExpr); ok {
		t = star.X
	}
	if id, ok := t.(*ast.Ident); ok {
		return id.Name
	}
	return ""
}
