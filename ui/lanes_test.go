package ui

import (
	"testing"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/view"
)

// Note 14 §7.2: the lane strip's segments are equal, Space.Gap apart,
// Space.Side in from the pane's sides, whatever the lanes hold.
func TestLaneSegmentsAreEqual(t *testing.T) {
	sp := view.Space{Side: 20, Gap: 8, Divider: 1}
	r := port.R(100, 40, 1100, 80)
	got := laneRects(r, 5, sp)
	if len(got) != 5 {
		t.Fatalf("%d segments", len(got))
	}
	w := got[0].Dx()
	for i, s := range got {
		if d := s.Dx() - w; d > 0.01 || d < -0.01 {
			t.Errorf("segment %d is %.2f wide, the first %.2f", i, s.Dx(), w)
		}
		if i > 0 && s.Min.X-got[i-1].Max.X != sp.Gap {
			t.Errorf("segment %d is %.2f from the one before", i, s.Min.X-got[i-1].Max.X)
		}
		if s.Min.Y != r.Min.Y || s.Max.Y != r.Max.Y-sp.Divider {
			t.Errorf("segment %d runs %.0f..%.0f", i, s.Min.Y, s.Max.Y)
		}
	}
	if got[0].Min.X != r.Min.X+sp.Side || got[4].Max.X < r.Max.X-sp.Side-0.01 || got[4].Max.X > r.Max.X-sp.Side+0.01 {
		t.Errorf("segments run %.2f..%.2f in %.0f..%.0f", got[0].Min.X, got[4].Max.X, r.Min.X, r.Max.X)
	}
	if laneRects(r, 0, sp) != nil {
		t.Error("segments with no lane")
	}
}

// The strip goes to a lane on a press, takes its height from the pane
// (the list starts below it), and is painted only with the code view.
func TestLaneStripPressGoesToTheLane(t *testing.T) {
	l, s, _ := codeSurface(t)
	defer l.Close()
	w := l.W
	segs := w.laneSegs()
	if len(segs) == 0 || !segs[0].cur {
		t.Fatalf("lanes %+v: the first is not current", segs)
	}
	if w.lay.lanes.Dy() != w.th.Space.LaneStrip || w.reviewRect().Min.Y != w.lay.lanes.Max.Y {
		t.Fatalf("strip %v, list %v", w.lay.lanes, w.reviewRect())
	}
	w.ReviewList().ScrollToItem(w.ReviewComposite().Item(w.ReviewComposite().Len() - 1).ID)
	s.frame()
	if vis := w.ReviewList().Visible(); len(vis) > 0 && vis[0] == segs[0].id {
		t.Fatal("premise: the list did not move off the lane's head")
	}
	sr := laneRects(w.lay.lanes, len(segs), w.th.Space)[0]
	w.Event(s.h, port.PointerEvent{Kind: port.PointerPress, Pos: port.Point{X: sr.Min.X + 2, Y: sr.Min.Y + 4}, Clicks: 1})
	w.Event(s.h, port.PointerEvent{Kind: port.PointerRelease, Pos: port.Point{X: sr.Min.X + 2, Y: sr.Min.Y + 4}})
	s.frame()
	if vis := w.ReviewList().Visible(); len(vis) == 0 || vis[0] != segs[0].id {
		t.Fatalf("after a press on the lane's segment the list starts at %v, the lane's head is %d", vis, segs[0].id)
	}
}
