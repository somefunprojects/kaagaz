package gitlist

import (
	"go/ast"
	"go/token"
	"testing"
)

// Review finding (SMALL): TestCloseMidList checks List's return latency against
// loadbudget.Budget(3*time.Second), but the enclosing select has a fixed
// `case <-time.After(5 * time.Second):`. Whenever machine load exceeds 1.67x
// (slowest calibration > 10.8 ms, routine under check load),
// loadbudget.Budget(3*time.Second) is > 5 s and the fixed 5 s select fails the
// test with "List did not return after Close" before the scaled budget expires.
func TestZZRevCloseMidListFixedSelectTimeout(t *testing.T) {
	fn := zzRevFindFunc(t, "fixround_test.go", "TestCloseMidList")
	ast.Inspect(fn.Body, func(n ast.Node) bool {
		sel, ok := n.(*ast.SelectStmt)
		if !ok {
			return true
		}
		if !zzRevCallsSelector(sel, "loadbudget", "Budget") {
			return true
		}
		for _, stmt := range sel.Body.List {
			cc, ok := stmt.(*ast.CommClause)
			if !ok {
				continue
			}
			expr, ok := cc.Comm.(*ast.ExprStmt)
			if !ok {
				continue
			}
			recv, ok := expr.X.(*ast.UnaryExpr)
			if !ok || recv.Op != token.ARROW {
				continue
			}
			call, ok := recv.X.(*ast.CallExpr)
			if !ok || len(call.Args) != 1 || !zzRevIsSelector(call.Fun, "time", "After") {
				continue
			}
			if zzRevIsConstDuration(call.Args[0]) {
				t.Fatalf("TestCloseMidList select uses a fixed time.After timeout beside loadbudget.Budget(...); under load > 1.67x the fixed select fires before the scaled budget")
			}
		}
		return true
	})
}

func zzRevCallsSelector(root ast.Node, pkg, fn string) bool {
	found := false
	ast.Inspect(root, func(n ast.Node) bool {
		if c, ok := n.(*ast.CallExpr); ok && zzRevIsSelector(c.Fun, pkg, fn) {
			found = true
			return false
		}
		return true
	})
	return found
}

func zzRevIsSelector(e ast.Expr, pkg, name string) bool {
	s, ok := e.(*ast.SelectorExpr)
	if !ok || s.Sel.Name != name {
		return false
	}
	id, ok := s.X.(*ast.Ident)
	return ok && id.Name == pkg
}

func zzRevIsConstDuration(e ast.Expr) bool {
	switch x := e.(type) {
	case *ast.BasicLit:
		return true
	case *ast.ParenExpr:
		return zzRevIsConstDuration(x.X)
	case *ast.BinaryExpr:
		return zzRevIsConstDuration(x.X) && zzRevIsConstDuration(x.Y)
	case *ast.SelectorExpr:
		id, ok := x.X.(*ast.Ident)
		return ok && id.Name == "time"
	}
	return false
}
