package view

import "testing"

// SMALL (promise 5: the decl crumb "never moves counters, directory
// crumbs, name or arrows"): the right arrow is placed after the decl
// crumb, so it slides right whenever the caret enters a declaration and
// back when it leaves; TestHeaderDeclGivesWayFirst checks Prev but not
// Next.
func TestRevOutlineDeclMovesTheRightArrow(t *testing.T) {
	th := Theme{}.Resolve()
	base := HeaderSpec{Help: true, Crumbs: []string{"root", "internal", "godecl"}, Name: "godecl.go"}
	with := base
	with.Decl = "func Width"
	for _, w := range []float32{800, 1200, 1600} {
		a, b := LayoutHeader(&th, w, base, mono), LayoutHeader(&th, w, with, mono)
		if b.Decl.W > 0 && a.Next != b.Next {
			t.Fatalf("at %v the right arrow moved: %+v to %+v", w, a.Next, b.Next)
		}
	}
}
