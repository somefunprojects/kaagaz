package view

import (
	"fmt"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
)

// Front's ruling (fix round 1 of tf-cols): a host's or jump's selection
// taller than the screen stays not his however he scrolls through it; only
// one frame painting all of it makes it his. Replaces the reviewer's
// TestZZRevColsScrollThroughTallHostSel, which asserted the opposite.
func TestTFColsScrollThroughTallHostSelStillRefuses(t *testing.T) {
	var b strings.Builder
	for i := range 120 {
		fmt.Fprintf(&b, "line %d\n", i)
	}
	x := newHarness(t, b.String())
	e := x.ed
	x.frame()
	from := 0
	to := strings.Index(b.String(), "line 60\n") // 60 lines, the view shows 20
	e.Jump(x.host, from, to)
	x.frame()
	if e.SelectionFits(from, to) {
		t.Fatal("setup: 60 lines fit a 20-line view")
	}
	for range 60 { // scroll down through it a line at a time, painting each step
		e.Event(x.host, port.ScrollEvent{Delta: port.Point{Y: 21}})
		x.frame()
	}
	if e.SeenAsIs(from, to, true) || !e.HostSel() {
		t.Error("scrolled through over 60 frames, the host's 60-line selection counts as his: the front ruled it does not")
	}
}
