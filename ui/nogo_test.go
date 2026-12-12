package ui

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"strings"
	"testing"
)

// Every goroutine ui (and its subpackages) starts goes through safego.Go,
// which recovers a panic instead of ending the process with the user's
// unsaved text (safety.go). A bare `go` statement anywhere else under ui/
// fails this test. Test files may start goroutines of their own.
func TestNoBareGoStatements(t *testing.T) {
	allowed := "" // safego lives at the module root (internal/safego), outside ui/
	fset := token.NewFileSet()
	n := 0
	err := filepath.WalkDir(".", func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() && (d.Name() == "testdata" || strings.HasPrefix(d.Name(), ".")) && p != "." {
			return filepath.SkipDir
		}
		if d.IsDir() || !strings.HasSuffix(p, ".go") || strings.HasSuffix(p, "_test.go") {
			return nil
		}
		n++
		f, err := parser.ParseFile(fset, p, nil, 0)
		if err != nil {
			return err
		}
		ast.Inspect(f, func(x ast.Node) bool {
			if g, ok := x.(*ast.GoStmt); ok && p != allowed {
				t.Errorf("%s: a bare go statement: start it with spawn (ui) or safego.Go (internal/safego)", fset.Position(g.Pos()))
			}
			return true
		})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if n < 10 {
		t.Fatalf("only %d files looked at: is the test running in ui/?", n)
	}
}
