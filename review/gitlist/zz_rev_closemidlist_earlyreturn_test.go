package gitlist

import (
	"go/ast"
	"testing"
)

// Review finding (SMALL): TestCloseMidList's premise wait loop polls pidf for
// 60 s without checking `done`. If a product bug causes List to return early
// (an error before diff, or nil without invoking diff), the test now spins for
// 60 s and fails with the premise message "the fake git diff never started (no
// pidfile in 60 s)", discarding the error List actually returned.
func TestZZRevCloseMidListWaitChecksDone(t *testing.T) {
	fn := zzRevFindFunc(t, "fixround_test.go", "TestCloseMidList")
	goIdx, closeIdx := -1, -1
	for i, stmt := range fn.Body.List {
		if _, ok := stmt.(*ast.GoStmt); ok && goIdx < 0 {
			goIdx = i
		}
		if _, isDefer := stmt.(*ast.DeferStmt); isDefer {
			continue
		}
		if goIdx >= 0 && closeIdx < 0 && zzRevCallsMethod(stmt, "Close") {
			closeIdx = i
		}
	}
	if goIdx < 0 || closeIdx <= goIdx {
		t.Fatalf("could not locate go List and l.Close() in TestCloseMidList (go=%d close=%d)", goIdx, closeIdx)
	}
	checked := false
	for _, stmt := range fn.Body.List[goIdx+1 : closeIdx] {
		ast.Inspect(stmt, func(n ast.Node) bool {
			if id, ok := n.(*ast.Ident); ok && id.Name == "done" {
				checked = true
				return false
			}
			return true
		})
	}
	if !checked {
		t.Fatal("TestCloseMidList's premise wait before l.Close() never checks `done`; an early List error burns 60 s and is reported as a premise timeout")
	}
}

func zzRevCallsMethod(root ast.Node, name string) bool {
	found := false
	ast.Inspect(root, func(n ast.Node) bool {
		c, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		if s, ok := c.Fun.(*ast.SelectorExpr); ok && s.Sel.Name == name {
			found = true
			return false
		}
		return true
	})
	return found
}
