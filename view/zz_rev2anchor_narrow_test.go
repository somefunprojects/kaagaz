package view

import "testing"

// Reviewer (rev2-undo-anchor). R60a(2) at the cannotShow edge: the view
// made 1..8 columns wide or 1..2 rows tall while the undo is pending,
// wrapped and not. With frames between presses, some press within five
// must undo (cannotShow excuses only a view that cannot show the change;
// any other must show it).
func TestZZRev2AnchorNarrowNoLoop(t *testing.T) {
	for _, wrap := range []bool{false, true} {
		for _, sz := range [][2]int{{1, 20}, {2, 20}, {3, 20}, {4, 20}, {5, 20}, {6, 20}, {7, 20}, {8, 20}, {80, 1}, {80, 2}, {6, 2}} {
			doc, ed, sf, frame, _ := holdView(t, wrap)
			sf.Resize(sz[0], sz[1])
			frame()
			for p := 0; p < 5 && hasXYZ(doc); p++ {
				sf.Send(cmdZ(false))
				frame()
				frame()
			}
			if hasXYZ(doc) {
				t.Errorf("wrap %v, %dx%d: five presses with frames between never undid (%q)", wrap, sz[0], sz[1], ed.Message())
			}
		}
	}
}
