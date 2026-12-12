package view

import (
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/view/decor"
)

// The lane never shows a mark for a comment the same frame does not have
// (loop-demo 11-draft, an extra comment tick under load). The List asks
// its items a few a frame; here one item a frame, with no clock in it, so
// a change of the comment set is worked out over many frames: each of
// them may lack a tick still to come, never keep one that went.
func TestListLaneNeverShowsAGoneComment(t *testing.T) {
	x, docs := bigList(t, 30)
	x.l.lane.budget = time.Nanosecond // one item a frame
	marked := map[*Document]bool{docs[5]: true, docs[20]: true}
	ver := 1
	x.l.LaneKey = func() any { return ver }
	x.l.Marks = func(id ItemID, it *TextItem) func(*buffer.Snapshot, int, int) []decor.Mark {
		return func(snap *buffer.Snapshot, from, to int) []decor.Mark {
			if !marked[it.Doc] {
				return nil
			}
			return []decor.Mark{{From: from, To: from + 1, Shape: decor.MarkRing, Color: x.l.Theme.NeedsYou, ID: "c"}}
		}
	}
	comments := func() int {
		n := 0
		for _, tk := range x.l.lane.ticks {
			if tk.Role == TickComment {
				n++
			}
		}
		return n
	}
	frame := func() {
		x.now = x.now.Add(16 * time.Millisecond)
		x.l.Frame(x.h, port.FrameInfo{Now: x.now, Size: port.Point{X: x.W, Y: x.H}, Scale: 1}, &recCanvas{}, fakeShaper{W: 8})
	}
	for range 80 { // the whole set, asked one item a frame
		frame()
	}
	if got := comments(); got != 2 {
		t.Fatalf("premise: %d comment ticks for 2 comments", got)
	}
	// the comment on docs[20] is removed: from the next frame on, never 2
	marked[docs[20]] = false
	ver++
	for i := range 80 {
		frame()
		if got := comments(); got > 1 {
			t.Fatalf("frame %d after the comment went: %d comment ticks, the comment set has 1", i, got)
		}
	}
	if got := comments(); got != 1 {
		t.Errorf("at rest: %d comment ticks, want 1", got)
	}
	// a draft added: never more ticks than comments, and it arrives
	marked[docs[25]] = true
	ver++
	for i := range 80 {
		frame()
		if got := comments(); got > 2 {
			t.Fatalf("frame %d after a draft came: %d comment ticks for 2 comments", i, got)
		}
	}
	if got := comments(); got != 2 {
		t.Errorf("at rest after the draft: %d comment ticks, want 2", got)
	}
}

// The file view's lane asks its comments' marks every frame (only the
// spans with a tick role are kept between frames): a comment gone is gone
// from the lane in the same frame, a draft come is there.
func TestFileLaneCommentsInStepWithTheFrame(t *testing.T) {
	r := newGripRig(t, 1000)
	lines := map[int]bool{100: true, 700: true}
	r.ed.LaneKey = func() any { return 1 } // the key does not name the comments
	r.ed.Marks = func(snap *buffer.Snapshot, from, to int) []decor.Mark {
		var out []decor.Mark
		for ln := range lines {
			o := snap.Text().LineStart(ln)
			out = append(out, decor.Mark{From: o, To: o + 1, Shape: decor.MarkRing, Color: r.ed.Theme.NeedsYou, ID: "c"})
		}
		return out
	}
	count := func() int {
		n := 0
		for _, f := range r.c.fills {
			if f.c == r.ed.Theme.NeedsYou && f.r.Min.X >= testW-r.ed.Theme.Space.Lane {
				n++
			}
		}
		return n
	}
	r.frame()
	if count() != 2 {
		t.Fatalf("premise: %d comment ticks", count())
	}
	delete(lines, 700)
	r.frame()
	if count() != 1 {
		t.Errorf("the frame after a comment went: %d comment ticks, want 1", count())
	}
	lines[400] = true
	r.frame()
	if count() != 2 {
		t.Errorf("the frame after a draft came: %d comment ticks, want 2", count())
	}
}
