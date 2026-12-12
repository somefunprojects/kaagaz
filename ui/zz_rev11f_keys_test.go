package ui

import (
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/review/reviewdoc"
)

// BIG. R69a: "the caret lands on the header"; no key there hits another
// item. An arrow puts the caret in the first text in view, whichever side
// of the head that is, and cmd-E then marks that item.
func TestZZRev11fArrowAtTheLandedHeadGoesTheWrongWay(t *testing.T) {
	for _, c := range []struct {
		name       string
		item, hurt int
		key        port.Key
	}{
		{"up from the first head goes into the item below", 0, 1, port.KeyUp},
		{"down from the second head goes into the item above", 1, 0, port.KeyDown},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := threeItems(t, -1)
			r.caret(c.item, false)
			r.w.ReviewList().ScrollToItem(r.w.ReviewComposite().Item(0).ID) // all in view from the top
			r.frames()
			r.s.driver().Press("ctrl-alt-E")
			r.frames()
			r.want(c.item, reviewdoc.Reviewed, true)
			r.s.driver().Key(c.key, 0)
			r.frames()
			if it := r.w.caretItem(); it != nil && it.Content == r.content(c.hurt) {
				r.s.driver().Press("ctrl-alt-E")
				r.frames()
				t.Fatalf("the arrow put the caret in item %d; cmd-E then made it %v", c.hurt, r.w.rv.shown.Items[c.hurt].State)
			}
		})
	}
}

// BIG. An input that comes before the frame that paints the fold is aimed
// at the rows painted last, the folded item's. It must not end in the next
// item, where typing edits code nobody aimed at.
func TestZZRev11fInputBeforeTheFoldsFrameLandsInTheNextItem(t *testing.T) {
	for _, input := range []string{"press on its line", "arrow"} {
		t.Run(input, func(t *testing.T) {
			r := threeItems(t, 0)
			r.caret(0, true) // low in the long item: its head is above the view
			l, d := r.w.ReviewList(), r.s.driver()
			id, _ := l.Focused()
			rc, ok := l.ItemRect(id)
			if !ok {
				t.Fatal("premise: the caret's item is not painted")
			}
			at := reviewPoint(r.w, port.Point{X: rc.Min.X + 90, Y: max(rc.Min.Y, 0) + 30})
			d.Press("ctrl-alt-E")
			if input == "arrow" {
				d.Key(port.KeyDown, 0)
			} else {
				d.Click(at, 1)
			}
			r.frames()
			r.want(0, reviewdoc.Reviewed, true)
			if it := r.w.caretItem(); it != nil && it.Content != r.content(0) {
				rev := r.w.Document().Buf.Snapshot().Rev()
				d.Type("zz")
				r.frames()
				t.Fatalf("the caret went from the folded item into the next one; typing then changed the file: %v", r.w.Document().Buf.Snapshot().Rev() != rev)
			}
		})
	}
}

// SMALL. At the landed head the key line offers cmd-S "save this file";
// the key saves nothing and says nothing, the file left modified.
func TestZZRev11fSaveOfferedAtTheLandedHeadDoesNothing(t *testing.T) {
	r := threeItems(t, -1)
	w, d := r.w, r.s.driver()
	w.setFocus(r.s.h, paneLeft)
	if err := d.GoTo("// Union returns"); err != nil {
		t.Fatal(err)
	}
	d.Type("// not saved yet\n")
	r.frames()
	r.caret(0, false)
	d.Press("ctrl-alt-E")
	r.frames()
	r.want(0, reviewdoc.Reviewed, true)
	if hs := strings.Join(w.Hints(), " | "); !strings.Contains(hs, "save this file") {
		return // not offered
	}
	was := w.Message()
	d.Chord('S', 0)
	for range 10 {
		r.s.frame()
	}
	if w.Document().Modified() && !w.Busy() && w.Message() == was {
		t.Fatal("the key line offers cmd-S at the head: it saved nothing and said nothing")
	}
}
