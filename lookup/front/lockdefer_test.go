package front

import (
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// R100: a panic inside one of the lookups service's locked sections must
// leave the lock free, or the shutdown that follows the death (and an
// editor's Release) waits on it for good (rename-panic review test: a
// panic in dropFolder left f.mu held, Shutdown ran out its 20 s). Every
// Lock here is followed at once by the deferred Unlock of the same lock
// (withLock, or a section of its own); the one other shape allowed is a
// Lock that ends an if-branch (Lock or TryLock) followed by that deferred
// Unlock after the if.
func TestLookupLocksUnlockByDefer(t *testing.T) {
	files, _ := filepath.Glob("*.go")
	var bad []string
	locks := 0
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		fset := token.NewFileSet()
		af, err := parser.ParseFile(fset, f, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		ok := map[token.Pos]bool{} // Locks ending an if-branch whose if is followed by the deferred Unlock
		check := func(list []ast.Stmt) {
			for i, st := range list {
				if ifs, isIf := st.(*ast.IfStmt); isIf && i+1 < len(list) {
					if d, isDefer := list[i+1].(*ast.DeferStmt); isDefer {
						if r, isUnlock := lookCall(d.Call, "Unlock"); isUnlock {
							for _, b := range branches(ifs) {
								if n := len(b.List); n > 0 {
									if lr, isLock := lookStmt(b.List[n-1], "Lock"); isLock && lr == r {
										ok[b.List[n-1].Pos()] = true
									}
								}
							}
						}
					}
				}
			}
		}
		ast.Inspect(af, func(n ast.Node) bool {
			switch b := n.(type) {
			case *ast.BlockStmt:
				check(b.List)
			case *ast.CaseClause:
				check(b.Body)
			}
			return true
		})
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
				recv, isLock := lookStmt(st, "Lock")
				if !isLock {
					continue
				}
				locks++
				if ok[st.Pos()] {
					continue
				}
				good := false
				if i+1 < len(list) {
					if d, isDefer := list[i+1].(*ast.DeferStmt); isDefer {
						if r, isUnlock := lookCall(d.Call, "Unlock"); isUnlock && r == recv {
							good = true
						}
					}
				}
				if !good {
					bad = append(bad, f+":"+strconv.Itoa(fset.Position(st.Pos()).Line)+": "+recv+".Lock() not followed by defer "+recv+".Unlock()")
				}
			}
			return true
		})
	}
	if locks < 20 {
		t.Fatalf("only %d Lock calls found", locks)
	}
	if len(bad) > 0 {
		t.Errorf("%d locked sections a panic would leave locked:\n%s", len(bad), strings.Join(bad, "\n"))
	}
}

// branches is an if's bodies, else-ifs included.
func branches(s *ast.IfStmt) []*ast.BlockStmt {
	out := []*ast.BlockStmt{s.Body}
	switch e := s.Else.(type) {
	case *ast.BlockStmt:
		out = append(out, e)
	case *ast.IfStmt:
		out = append(out, branches(e)...)
	}
	return out
}

func lookStmt(st ast.Stmt, method string) (string, bool) {
	es, ok := st.(*ast.ExprStmt)
	if !ok {
		return "", false
	}
	c, ok := es.X.(*ast.CallExpr)
	if !ok {
		return "", false
	}
	return lookCall(c, method)
}

func lookCall(c *ast.CallExpr, method string) (string, bool) {
	sel, ok := c.Fun.(*ast.SelectorExpr)
	if !ok || sel.Sel.Name != method || len(c.Args) != 0 {
		return "", false
	}
	return lookExpr(sel.X), true
}

func lookExpr(e ast.Expr) string {
	switch x := e.(type) {
	case *ast.Ident:
		return x.Name
	case *ast.SelectorExpr:
		return lookExpr(x.X) + "." + x.Sel.Name
	}
	return "?"
}
