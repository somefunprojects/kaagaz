package ui

import (
	"fmt"
	"strings"

	"testing"

	"github.com/somefunprojects/kaagaz/port"

	"github.com/somefunprojects/kaagaz/ui/reviewcomp"
)

// The person edits a line of item 0 (unsaved: it is "changed since
// loaded", Snapshot.Drifted). The all key's hint and the key must agree:
// while the hint says "fold all", the key folds; it must not open every
// item instead. And promise 2: the all key folds every item when any is
// open.
func TestRevTabsBFoldAllWithAChangedItem(t *testing.T) {
	r := threeItems(t, -1)
	r.w.setFocus(r.s.h, paneLeft)
	if err := r.s.driver().GoTo("func Zero"); err != nil {
		t.Fatal(err)
	}
	r.s.driver().Type("X")
	r.frames()
	if !r.w.ReviewComposite().Drifted(r.content(0)) {
		t.Fatal("premise: item 0 is not changed since loaded")
	}
	r.caret(2, false)
	for press := range 2 {
		hs := strings.Join(r.w.Hints(), " | ")
		r.w.Run(r.s.h, CmdFoldReviewed)
		r.frames()
		snap := r.w.ReviewComposite()
		folded := 0
		for i := range snap.Doc.Items {
			if h := snap.Item(headIndex(snap, r.head(i))).Head; h.Folded {
				folded++
			}
		}
		if strings.Contains(hs, "fold all") && folded == 0 {
			t.Fatalf("press %d: the hint said %q and the key opened every item", press+1, hs)
		}
		if press == 0 && folded != len(snap.Doc.Items) {
			t.Errorf("promise 2: the all key with items open folded %d of %d (%q)", folded, len(snap.Doc.Items), r.w.Message())
		}
	}
}

// Promise 1, any review item folds: one the person has edited (unsaved,
// "changed since loaded") folds by the item key and by its fold cell like
// any other; its head then says "unsaved" (promise 6).
func TestRevTabsBFoldAnEditedItem(t *testing.T) {
	r := threeItems(t, -1)
	r.w.setFocus(r.s.h, paneLeft)
	if err := r.s.driver().GoTo("func Zero"); err != nil {
		t.Fatal(err)
	}
	r.s.driver().Type("X")
	r.frames()
	r.caret(0, false)
	r.w.Run(r.s.h, CmdFoldItem)
	r.frames()
	snap := r.w.ReviewComposite()
	h := snap.Item(headIndex(snap, r.head(0))).Head
	if !h.Folded {
		t.Fatalf("the item key did not fold an edited item: %q", r.w.Message())
	}
	var ws []string
	for _, c := range h.Cells {
		ws = append(ws, c.Text)
	}
	if !strings.Contains(strings.Join(ws, " "), "unsaved") {
		t.Fatalf("the folded edited item's head does not say unsaved: %q", ws)
	}
}

// The front's ruling for the fold cell (fix round): at least 20 px wide
// and the head's full height. Found by its action, so it survives the
// cell's move: a press 9 px either side of its middle, and one at the
// head's top and bottom pixel rows under its middle, each folds the open
// item. At normal and narrow widths, normal and large text.
func TestRevTabsBReviewFoldCellHitArea(t *testing.T) {
	for _, c := range []struct {
		width float32
		zoom  int
	}{{1200, 0}, {360, 0}, {360, 6}} {
		t.Run(fmt.Sprintf("w%v_z%d", c.width, c.zoom), func(t *testing.T) {
			r := threeItems(t, -1)
			r.s.size.X = c.width
			for range c.zoom {
				s, _ := ParseKey("cmd-=")
				r.w.Event(r.s.h, s)
			}
			r.frames()
			r.caret(0, false)
			l := r.w.ReviewList()
			l.ScrollToItem(r.head(1))
			r.frames()
			fp, ok := l.ActionPoint(r.head(1), reviewcomp.ActFold)
			if !ok {
				t.Fatalf("no fold cell:\n%s", dump(r.w))
			}
			rc, _ := l.ItemRect(r.head(1))
			for _, p := range []struct {
				name string
				dx   float32
				y    float32
			}{
				{"left of middle", -9, fp.Y},
				{"right of middle", 9, fp.Y},
				{"top row", 0, rc.Min.Y + 1},
				{"bottom row", 0, rc.Max.Y - 1},
			} {
				r.s.driver().Click(reviewPoint(r.w, port.Point{X: fp.X + p.dx, Y: p.y}), 1)
				r.frames()
				snap := r.w.ReviewComposite()
				if !snap.Item(headIndex(snap, r.head(1))).Head.Folded {
					t.Errorf("a press %s of the fold cell (%v, head %v) did not fold the item", p.name, fp, rc)
					continue
				}
				r.s.driver().Click(headPoint(t, r.w, r.head(1)), 1) // open again
				r.frames()
				l.ScrollToItem(r.head(1))
				r.frames()
				fp, _ = l.ActionPoint(r.head(1), reviewcomp.ActFold)
				rc, _ = l.ItemRect(r.head(1))
			}
		})
	}
}
