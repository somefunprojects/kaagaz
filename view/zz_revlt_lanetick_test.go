package view

import (
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/view/decor"
)

func revltFrame(x *listHarness) {
	x.now = x.now.Add(16 * time.Millisecond)
	x.l.Frame(x.h, port.FrameInfo{Now: x.now, Size: port.Point{X: x.W, Y: x.H}, Scale: 1}, &recCanvas{}, fakeShaper{W: 8})
}

func revltCount(x *listHarness, role string) int {
	n := 0
	for _, tk := range x.l.lane.ticks {
		if tk.Role == role {
			n++
		}
	}
	return n
}

// A review change reverted by typing (or undo) in its excerpt: the text's
// revision moves and the change is gone; the review snapshot (the key) is
// the same, since Changed is worked out from the buffer as it is. The lane
// must not keep the gone change's tick (promise 1). The "text edit alone
// moves marks only" premise does not hold: an edit removes change ticks.
func TestRevltTextEditRemovingAChangeDropsItsTick(t *testing.T) {
	x, docs := bigList(t, 30)
	x.l.lane.budget = time.Nanosecond // one item a frame
	x.l.LaneKey = func() any { return 1 }
	changed := map[*Document]bool{docs[20]: true}
	x.l.Decor = func(it *TextItem) func(*buffer.Snapshot, int, int) []decor.Span {
		return func(snap *buffer.Snapshot, from, to int) []decor.Span {
			if !changed[it.Doc] {
				return nil
			}
			s := snap.Text().LineStart(11)
			return []decor.Span{{From: s, To: s + 2, Tick: decor.TickChange}}
		}
	}
	for range 80 {
		revltFrame(x)
	}
	if got := revltCount(x, decor.TickChange); got != 1 {
		t.Fatalf("premise: %d change ticks, want 1", got)
	}
	// the change on docs[20] is typed back to the base: an edit, same key
	d := docs[20]
	snap := d.Buf.Snapshot()
	cs, err := change.New(snap.Text().Len(), change.Replace{Start: 0, End: 1, Text: "g"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.Buf.Apply(buffer.Tx{Actor: Agent, Base: snap.Rev(), Changes: cs}); err != nil {
		t.Fatal(err)
	}
	changed[d] = false
	for i := range 80 {
		revltFrame(x)
		if got := revltCount(x, decor.TickChange); got != 0 {
			t.Fatalf("frame %d after the change was reverted: %d change ticks, the frame has none", i, got)
		}
	}
}

// Typing in a draft bumps the comment book's version (the key) at each
// keystroke while the set of comments is the same. Each bump throws the
// whole tick set away and refills it a few items a frame; in a review
// whose ticks take longer than the frames between keys, the ticks past the
// first items blink out and stay out while he types (attack: flicker).
func TestRevltTypingADraftKeepsUnchangedCommentTicks(t *testing.T) {
	x, docs := bigList(t, 30)
	x.l.lane.budget = time.Nanosecond // one item a frame: a big review's case
	ver := 1
	x.l.LaneKey = func() any { return ver }
	marked := map[*Document]bool{docs[5]: true, docs[20]: true}
	x.l.Marks = func(id ItemID, it *TextItem) func(*buffer.Snapshot, int, int) []decor.Mark {
		return func(snap *buffer.Snapshot, from, to int) []decor.Mark {
			if !marked[it.Doc] {
				return nil
			}
			return []decor.Mark{{From: from, To: from + 1, Shape: decor.MarkRing, Color: x.l.Theme.NeedsYou, ID: "c"}}
		}
	}
	for range 80 {
		revltFrame(x)
	}
	if got := revltCount(x, TickComment); got != 2 {
		t.Fatalf("premise: %d comment ticks", got)
	}
	least := 2
	for i := range 120 {
		if i%6 == 0 {
			ver++ // a keystroke in the draft, ~10/s at 60 fps
		}
		revltFrame(x)
		least = min(least, revltCount(x, TickComment))
	}
	if least < 2 {
		t.Errorf("while typing a draft (comment set unchanged) the lane fell to %d of 2 comment ticks", least)
	}
}
