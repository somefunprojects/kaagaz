package gitlist

import (
	"go/ast"
	"go/token"
	"testing"
)

// Review finding (SMALL, round 2): TestZZRevCloseMidListFixedSelectTimeout
// (zz_rev_closemidlist_fixedselect_test.go) skips every select statement in
// TestCloseMidList that does not directly contain a loadbudget.Budget(...)
// call. Round 2 hoisted `budget := loadbudget.Budget(3 * time.Second)` above
// the select, so zzRevCallsSelector(sel, "loadbudget", "Budget") is now false
// for every select in TestCloseMidList and the guard passes vacuously without
// inspecting any time.After case (putting `case <-time.After(5 * time.Second):`
// back still passes TestZZRevCloseMidListFixedSelectTimeout).
func TestZZRev2CloseMidListFixedSelectNotVacuous(t *testing.T) {
	fn := zzRevFindFunc(t, "fixround_test.go", "TestCloseMidList")
	afterCount := 0
	selectHasBudget := false
	ast.Inspect(fn.Body, func(n ast.Node) bool {
		sel, ok := n.(*ast.SelectStmt)
		if !ok {
			return true
		}
		hasAfter := false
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
			hasAfter = true
			afterCount++
			if zzRevIsConstDuration(call.Args[0]) {
				t.Fatalf("TestCloseMidList select still uses a fixed time.After timeout")
			}
		}
		if hasAfter && zzRevCallsSelector(sel, "loadbudget", "Budget") {
			selectHasBudget = true
		}
		return true
	})
	if afterCount == 0 {
		t.Fatal("premise: TestCloseMidList has no select with time.After")
	}

	guard := zzRevFindFunc(t, "zz_rev_closemidlist_fixedselect_test.go", "TestZZRevCloseMidListFixedSelectTimeout")
	if zzRev2GatesSelectOnBudget(guard) && !selectHasBudget {
		t.Fatal("TestZZRevCloseMidListFixedSelectTimeout passes vacuously: it skips every select without an inline loadbudget.Budget(...) call, but TestCloseMidList hoisted budget := loadbudget.Budget(...) above the select, so 0 time.After cases are checked")
	}
}

func zzRev2GatesSelectOnBudget(fn *ast.FuncDecl) bool {
	selNames := map[string]bool{}
	ast.Inspect(fn.Body, func(n ast.Node) bool {
		as, ok := n.(*ast.AssignStmt)
		if !ok || len(as.Lhs) == 0 || len(as.Rhs) != 1 {
			return true
		}
		ta, ok := as.Rhs[0].(*ast.TypeAssertExpr)
		if !ok {
			return true
		}
		star, ok := ta.Type.(*ast.StarExpr)
		if !ok || !zzRevIsSelector(star.X, "ast", "SelectStmt") {
			return true
		}
		if id, ok := as.Lhs[0].(*ast.Ident); ok {
			selNames[id.Name] = true
		}
		return true
	})
	gated := false
	ast.Inspect(fn.Body, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok || len(call.Args) != 3 {
			return true
		}
		fnID, ok := call.Fun.(*ast.Ident)
		if !ok || fnID.Name != "zzRevCallsSelector" {
			return true
		}
		arg0, ok := call.Args[0].(*ast.Ident)
		if !ok || !selNames[arg0.Name] {
			return true
		}
		lit1, ok1 := call.Args[1].(*ast.BasicLit)
		lit2, ok2 := call.Args[2].(*ast.BasicLit)
		if ok1 && ok2 && lit1.Value == `"loadbudget"` && lit2.Value == `"Budget"` {
			gated = true
			return false
		}
		return true
	})
	return gated
}
