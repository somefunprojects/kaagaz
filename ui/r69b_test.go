package ui

import (
	"testing"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/review/reviewdoc"
)

// R69b: cmd-alt-shift-F that folds the caret's item leaves the caret on
// that item's head, held on screen as after cmd-E, never in another item.
func TestR69bFoldReviewedLandsTheCaretOnItsHead(t *testing.T) {
	for _, c := range []struct {
		name         string
		item         int
		off          bool // the head above the view
		pointerBelow bool
		beforeFrame  bool // typing comes before the fold's frame
	}{
		{name: "head in view", item: 1},
		{name: "head in view, typing before the frame", item: 1, beforeFrame: true},
		{name: "head in view, the pointer below", item: 1, pointerBelow: true},
		{name: "first item", item: 0, beforeFrame: true},
		{name: "last item", item: 2, beforeFrame: true},
		{name: "head above the view", item: 1, off: true},
		{name: "head above the view, typing before the frame", item: 1, off: true, beforeFrame: true},
	} {
		t.Run(c.name, func(t *testing.T) {
			long := -1
			if c.off {
				long = c.item
			}
			r := threeItems(t, long)
			r.mark(c.item)
			unfoldByKey(t, r.w, r.s)
			// Changed (job B: the all key folds every item, not only the
			// reviewed ones): the others are folded first, so the key folds
			// the caret's item alone, as it did when only that one was
			// reviewed (folding items above the caret moves its head up
			// when the list is at its top: nothing to scroll)
			for i := range 3 {
				if i != c.item {
					r.w.setFolds(true, r.content(i))
				}
			}
			r.frames()
			r.caret(c.item, c.off)
			l, w := r.w.ReviewList(), r.w
			if !c.off {
				l.ScrollToItem(r.w.ReviewComposite().Item(0).ID)
				r.frames()
				if _, ok := r.tops()[r.head(c.item)]; !ok {
					l.ScrollToItem(r.head(c.item))
					r.frames()
				}
			}
			if c.pointerBelow {
				r.s.size.Y = 1600 // the next head in view
				r.frames()
				rc, ok := l.ItemRect(r.head(c.item + 1))
				if !ok {
					t.Fatal("premise: the next head is not in view")
				}
				w.Event(r.s.h, port.PointerEvent{Kind: port.PointerMove, Pos: reviewPoint(w, port.Point{X: 60, Y: rc.Min.Y + 2})})
				r.frames()
			}
			head := r.head(c.item)
			y, on := r.tops()[head]
			if on == c.off {
				t.Fatalf("premise: the head on screen %v", on)
			}

			w.Run(r.s.h, CmdFoldReviewed)
			if !c.beforeFrame {
				r.frames()
			}
			rev := w.Document().Buf.Snapshot().Rev()
			r.s.driver().Type("zz\b")
			r.frames()
			r.want(c.item, reviewdoc.Reviewed, true)
			if it := w.caretItem(); it != nil {
				t.Fatalf("the caret is in item %q", it.Decls)
			}
			if w.Document().Buf.Snapshot().Rev() != rev || w.Document().Modified() {
				t.Fatal("typing after the fold edited the file")
			}
			if c.off {
				y = pinFoot(w) // the top, below the pinned file header, if it was above
			}
			if got, ok := r.tops()[head]; !ok || got != y {
				t.Fatalf("the head is at %v (on screen %v), want %v", got, ok, y)
			}
			if it := w.targetItem(); it == nil || it.Content != r.content(c.item) {
				t.Fatal("the header is not the keys' target")
			}
			r.s.driver().Press("ctrl-alt-E")
			r.frames()
			for i := range 3 {
				r.want(i, reviewdoc.Unreviewed, i != c.item) // that mark taken back, no other made
			}
		})
	}
}
