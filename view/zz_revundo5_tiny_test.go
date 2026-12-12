package view

import (
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
)

// Reviewer (rev-undo5). R60a: "after a navigate-and-highlight press, the
// next press with no person event in between always undoes". A file view
// squeezed to less than one row high (a pane dragged nearly shut, a window
// made very small) paints no row whole, so no frame can ever count the
// change as seen, and the too-big rule (first byte painted whole) cannot
// be met either: every press only goes there.
func TestZZRevUndo5ViewShorterThanARowLoops(t *testing.T) {
	doc, ed, sf, _ := rev3View(t, "a\nb\n", false)
	sf.Type("XYZ")
	now := time.Now().Add(time.Hour)
	tiny := func() {
		now = now.Add(time.Second)
		ed.Frame(sf, port.FrameInfo{Now: now, Size: port.Point{X: 640, Y: 10}, Scale: 1}, &recCanvas{}, sf.Shaper())
	}
	tiny()
	for press := 1; press <= 3; press++ {
		sf.Send(cmdZ(false))
		tiny()
		if !strings.Contains(doc.Buf.Snapshot().Text().String(), "XYZ") {
			if press > 2 {
				t.Fatalf("undone only at press %d", press)
			}
			return
		}
	}
	t.Fatalf("three presses with only frames between never undid in a view 10px high (msg %q, pending %v)", ed.Message(), ed.UndoPending())
}

// Reviewer (rev-undo5). The same in a view narrower than the gutter (no
// wrap): the text area is 0 wide, no cluster is ever painted whole, and
// the group, wider than 0, is "too big" but its first byte can never be
// painted whole.
func TestZZRevUndo5ViewNarrowerThanTheGutterLoops(t *testing.T) {
	doc, ed, sf, _ := rev3View(t, "a\nb\n", false)
	sf.Type("XYZ")
	now := time.Now().Add(time.Hour)
	narrow := func() {
		now = now.Add(time.Second)
		ed.Frame(sf, port.FrameInfo{Now: now, Size: port.Point{X: 12, Y: 400}, Scale: 1}, &recCanvas{}, sf.Shaper())
	}
	narrow()
	for press := 1; press <= 3; press++ {
		sf.Send(cmdZ(false))
		narrow()
		if !strings.Contains(doc.Buf.Snapshot().Text().String(), "XYZ") {
			if press > 2 {
				t.Fatalf("undone only at press %d", press)
			}
			return
		}
	}
	t.Fatalf("three presses with only frames between never undid in a view 12px wide (msg %q, pending %v)", ed.Message(), ed.UndoPending())
}
