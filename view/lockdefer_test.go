package view

import (
	"go/ast"
	"go/parser"
	"go/token"
	"strconv"
	"strings"
	"testing"
)

// R100: a panic inside a document's locked section must leave the lock
// free, or the document can never be saved again (its saves, Status and
// close state all wait on it). In the document's own files every Lock is
// followed at once by the deferred Unlock of the same lock: a section that
// must not last the whole function is a closure of its own (or a method).
// TryLock (flightPanicked's bounded wait) unlocks by hand on purpose.
func TestDocumentLocksUnlockByDefer(t *testing.T) {
	var bad []string
	locks := 0
	for _, f := range []string{"document.go", "external.go", "closestate.go"} {
		fset := token.NewFileSet()
		af, err := parser.ParseFile(fset, f, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		ast.Inspect(af, func(n ast.Node) bool {
			var list []ast.Stmt
			switch b := n.(type) {
			case *ast.BlockStmt:
				list = b.List
			case *ast.CaseClause:
				list = b.Body
			case *ast.CommClause:
				list = b.Body
			default:
				return true
			}
			for i, st := range list {
				recv, ok := lockCall(st, "Lock")
				if !ok {
					continue
				}
				locks++
				ok = false
				if i+1 < len(list) {
					if d, isDefer := list[i+1].(*ast.DeferStmt); isDefer {
						if r, isUnlock := callOn(d.Call, "Unlock"); isUnlock && r == recv {
							ok = true
						}
					}
				}
				if !ok {
					bad = append(bad, f+":"+strconv.Itoa(fset.Position(st.Pos()).Line)+": "+recv+".Lock() not followed by defer "+recv+".Unlock()")
				}
			}
			return true
		})
	}
	if locks < 30 {
		t.Fatalf("only %d Lock calls found: the test is not looking at the document's files", locks)
	}
	if len(bad) > 0 {
		t.Errorf("%d locked sections a panic would leave locked:\n%s", len(bad), strings.Join(bad, "\n"))
	}
}

// lockCall: st is `X.Lock()` (or the method named), and X as written.
func lockCall(st ast.Stmt, method string) (string, bool) {
	es, ok := st.(*ast.ExprStmt)
	if !ok {
		return "", false
	}
	c, ok := es.X.(*ast.CallExpr)
	if !ok {
		return "", false
	}
	return callOn(c, method)
}

func callOn(c *ast.CallExpr, method string) (string, bool) {
	sel, ok := c.Fun.(*ast.SelectorExpr)
	if !ok || sel.Sel.Name != method || len(c.Args) != 0 {
		return "", false
	}
	var b strings.Builder
	var walk func(e ast.Expr) bool
	walk = func(e ast.Expr) bool {
		switch e := e.(type) {
		case *ast.Ident:
			b.WriteString(e.Name)
			return true
		case *ast.SelectorExpr:
			if !walk(e.X) {
				return false
			}
			b.WriteString("." + e.Sel.Name)
			return true
		}
		return false
	}
	if !walk(sel.X) {
		return "", false
	}
	return b.String(), true
}
