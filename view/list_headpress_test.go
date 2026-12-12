package view

import (
	"testing"

	"github.com/somefunprojects/kaagaz/port"
)

// A press on a header row outside its action cells is OnHeadPress's (the
// review pane opens a folded item by it, R69); a press on an action cell
// stays the action's alone, and a press on text is neither.
func TestListHeadPressOutsideItsActions(t *testing.T) {
	x, _, _ := twoFileList(t)
	var heads, acts []ItemID
	x.l.OnHeadPress = func(_ port.Host, id ItemID) bool { heads = append(heads, id); return true }
	x.l.OnAction = func(_ port.Host, id ItemID, _ string) { acts = append(acts, id) }
	press := func(p port.Point) {
		x.l.Event(x.h, port.PointerEvent{Kind: port.PointerPress, Pos: p, Clicks: 1})
		x.l.Event(x.h, port.PointerEvent{Kind: port.PointerRelease, Pos: p})
		x.frame()
	}
	r, ok := x.l.ItemRect(12)
	if !ok {
		t.Fatal("premise: head 12 is not painted")
	}
	press(port.Point{X: r.Max.X - 24, Y: (r.Min.Y + r.Max.Y) / 2}) // left of the scrollbar's zone (16 px), which is the lane's
	if len(heads) != 1 || heads[0] != 12 || len(acts) != 0 {
		t.Fatalf("a press on the head: heads %v, actions %v", heads, acts)
	}
	p, ok := x.l.ActionPoint(12, "mark")
	if !ok {
		t.Fatal("premise: no mark control")
	}
	press(p)
	if len(heads) != 1 || len(acts) != 1 {
		t.Fatalf("a press on the mark control: heads %v, actions %v", heads, acts)
	}
	oy, ok := x.l.TextOrigin(21)
	if !ok {
		t.Fatal("premise: item 21 is not in view")
	}
	press(port.Point{X: x.l.EditorOf(21).textLeft() + 8, Y: oy + 2})
	if len(heads) != 1 || len(acts) != 1 {
		t.Fatalf("a press on text: heads %v, actions %v", heads, acts)
	}
}
