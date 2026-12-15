package ui

import (
	"fmt"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
)

// A file opened from a result (enter on the excerpt, a double-click on its
// head) shows the hit by the one rule of a jump (view/DECISIONS.md): out of
// view, in the middle of the pane; never on its last row with nothing below.
func TestResultOpenLandsByTheJumpRule(t *testing.T) {
	fs := resultFiles()
	var b strings.Builder
	b.WriteString("package p\n\n")
	for i := 3; i <= 400; i++ {
		fmt.Fprintf(&b, "var v%d = %d\n", i, i)
	}
	fs["long.go"] = b.String()
	for _, how := range []string{"double-click on the head", "enter"} {
		t.Run(how, func(t *testing.T) {
			r := newDefRigOf(t, fs)
			r.showHits(refLine("a.go", 3), refLine("long.go", 250))
			id := mbID(t, r, "file|long.go")
			if how == "enter" {
				if !r.w.mbEnter(r.h, r.w.listResults(), id) {
					t.Fatal("no excerpt to enter")
				}
			} else {
				p := mbHeadPoint(t, r, id)
				for _, n := range []int{1, 2} {
					r.w.Event(r.h, port.PointerEvent{Kind: port.PointerPress, Pos: p, Clicks: n})
					r.w.Event(r.h, port.PointerEvent{Kind: port.PointerRelease, Pos: p})
				}
			}
			r.settle()
			for range 3 {
				r.frame()
			}
			if r.w.Focus() != "file" || r.w.cur.path != "long.go" {
				t.Fatalf("focus %q, file %q, want the file tab of long.go", r.w.Focus(), r.w.cur.path)
			}
			_, rows := r.w.cur.ed.PaintedRows()
			first, n := rows[0].Line, len(rows)
			at := 249 - first // the hit's row in the pane, from 0
			if at < n/3 || at > 2*n/3 {
				t.Fatalf("the hit (line 250) is on row %d of %d painted (lines %d..%d): want it in the middle third, as every jump", at+1, n, first+1, rows[n-1].Line+1)
			}
		})
	}
}
