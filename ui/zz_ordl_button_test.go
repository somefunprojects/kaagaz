package ui

import "testing"

// Open question 5: the Order button is a plain HeaderSpec.Button, laid out
// only when the header shows everything else without it (view/header.go:118).
// In the rig's 1100-wide window (the review's pane 549 wide) the Review
// header has no room left after its counters and base label, so the button
// never shows, with or without a message; the command has no key in either
// preset, so with an order set nothing on screen opens the list. At 1280 it
// shows.
func TestZZOrdlOrderButtonShownInA1100Window(t *testing.T) {
	r := newOrderRig(t)
	if _, err := r.order("A.\nnotes.txt:5-6\n\nB.\nnotes.txt:21-26\n"); err != nil {
		t.Fatal(err)
	}
	r.w.say("")
	r.frames()
	rv := r.w.whereIs(r.w.reviewTab())
	if r.s.size.X != 1100 || r.w.orderButton() != "Order" {
		t.Fatalf("premise: window %v, button asked %q", r.s.size, r.w.orderButton())
	}
	if b := r.w.lay.orderBtn[rv]; b.Dx() <= 0 {
		t.Fatalf("no Order button in the Review header (pane %v wide)", r.w.lay.head[rv].Dx())
	}
}
