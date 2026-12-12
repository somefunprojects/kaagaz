package agentport_test

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"strings"
	"testing"
)

// Every goroutine agentport (and its subpackages) starts goes through
// internal/safego, which recovers a panic instead of ending the process with
// the user's unsaved text. A bare `go` statement anywhere else under
// agentport/ fails this test. Test files may start goroutines of their own,
// and so may acptest, the scripted ACP peer that only tests run, where a
// panic should end the test.
func TestNoBareGoStatements(t *testing.T) {
	allowed := map[string]bool{filepath.Join("internal", "safego", "safego.go"): true}
	fset := token.NewFileSet()
	n := 0
	err := filepath.WalkDir(".", func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() && p != "." && (d.Name() == "testdata" || d.Name() == "acptest" || strings.HasPrefix(d.Name(), ".")) {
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
			if g, ok := x.(*ast.GoStmt); ok && !allowed[p] {
				t.Errorf("%s: a bare go statement: start it with safego.Go", fset.Position(g.Pos()))
			}
			return true
		})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if n < 8 {
		t.Fatalf("only %d files looked at: is the test running in agentport/?", n)
	}
}
