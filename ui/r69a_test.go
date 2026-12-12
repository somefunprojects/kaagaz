package ui

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/ui/reviewcomp"
	"github.com/somefunprojects/kaagaz/view"
)

// R69a: a fully reviewed item folds by itself. R70a: its head says "N lines".

type foldRig struct {
	t *testing.T
	l *Loop
	o LoopOptions
	w *Workspace
	s *surface
}

// threeItems is a review of three items in the page's order (a new func,
// then two items of comment lines), item long having 80 lines (none if
// -1), every row of them painted whole.
func threeItems(t *testing.T, long int) *foldRig {
	t.Helper()
	l, o := newLoop(t)
	r := &foldRig{t: t, l: l, o: o, w: l.W, s: newSurface(t, l.W)}
	t.Cleanup(func() { r.l.Close() })
	inRank(r.w) // its users read items by their rank index
	r.s.settle()
	body := func(i int) string {
		if i == long {
			return strings.Repeat("// a line of a long item\n", 80)
		}
		return "// a line\n"
	}
	d := r.s.driver()
	for _, e := range []struct{ at, text string }{
		{"// Empty reports", body(0) + "func Zero() Point { return Point{} }\n\n"},
		{"// Point is", body(1)},
		{"func Dist", body(2)},
	} {
		if err := d.GoTo(e.at); err != nil {
			t.Fatal(err)
		}
		d.Type(e.text)
	}
	d.Chord('S', 0)
	r.s.until("the review of the three edits", func() bool {
		return !r.w.Document().Modified() && !r.w.Busy() && len(r.w.ReviewItems()) == 3
	})
	r.w.setFocus(r.s.h, paneRight)
	full := r.s.size
	r.s.size.Y = 9000
	r.frames()
	r.s.size = full
	r.frames()
	return r
}

func (r *foldRig) frames() {
	for range 3 {
		r.s.frame()
	}
}

func (r *foldRig) content(i int) reviewdoc.ContentID {
	return r.w.ReviewComposite().Doc.Items[i].Content
}

func (r *foldRig) head(i int) view.ItemID {
	r.t.Helper()
	id, ok := r.w.ReviewComposite().Head(r.content(i))
	if !ok {
		r.t.Fatalf("no head of item %d", i)
	}
	return id
}

func (r *foldRig) want(i int, st reviewdoc.State, folded bool) {
	r.t.Helper()
	snap := r.w.ReviewComposite()
	it := snap.Doc.Items[i]
	h := snap.Item(headIndex(snap, r.head(i))).Head
	if it.State != st || h.Folded != folded {
		r.t.Fatalf("item %d: %v, folded %v; want %v, folded %v (%q)", i, it.State, h.Folded, st, folded, r.w.Message())
	}
	if snap.Doc.Covered() != nil {
		r.t.Fatalf("not proved: %v", snap.Doc.Covered())
	}
}

func (r *foldRig) mark(is ...int) {
	for _, i := range is {
		r.w.codeAction(r.s.h, r.head(i), reviewcomp.ActMark)
		r.frames()
	}
}

// caret puts the caret on item i's first or last shown line, in view.
func (r *foldRig) caret(i int, last bool) {
	r.t.Helper()
	l, snap := r.w.ReviewList(), r.w.ReviewComposite()
	ids := snap.Texts(r.content(i))
	id := ids[0]
	if last {
		id = ids[len(ids)-1]
	}
	it := snap.Item(headIndex(snap, id))
	if it.Text == nil || it.Text.Window == nil {
		r.t.Fatalf("premise: item %d is not shown as the file", i)
	}
	bs := it.Text.Doc.Buf.Snapshot()
	win, ok := it.Text.Window(bs)
	if !ok {
		r.t.Fatal("premise: no window")
	}
	line := win.First
	if last {
		line = win.Last
	}
	r.w.setFocus(r.s.h, paneRight)
	l.FocusItem(paneHost{r.s.h}, id)
	ed := l.EditorOf(id)
	at := bs.Text().LineStart(line)
	ed.SelectRange(paneHost{r.s.h}, at, at)
	r.frames()
	if c := r.w.caretItem(); c == nil || c.Content != r.content(i) {
		r.t.Fatalf("premise: the caret is not in item %d", i)
	}
}

// caretY is where the caret's line was painted.
func (r *foldRig) caretY() float32 {
	r.t.Helper()
	g, ok := r.w.ReviewList().TextInput().CaretGeom()
	if !ok {
		r.t.Fatal("premise: the caret's item is not painted")
	}
	return g.Baseline
}

func (r *foldRig) tops() map[view.ItemID]float32 {
	out := map[view.ItemID]float32{}
	l := r.w.ReviewList()
	for _, id := range l.Visible() {
		if rc, ok := l.ItemRect(id); ok {
			out[id] = rc.Min.Y
		}
	}
	return out
}

func (r *foldRig) reload() {
	r.t.Helper()
	n := r.w.rv.loads
	r.w.Run(r.s.h, CmdReviewReload)
	r.s.until("cmd-R's load", func() bool { return r.w.rv.loads > n && !r.w.Busy() })
	r.frames()
}

func (r *foldRig) openItem(i int) {
	r.t.Helper()
	r.s.settle()
	r.w.ReviewList().ScrollToItem(r.head(i))
	r.frames()
	r.s.driver().Click(headPoint(r.t, r.w, r.head(i)), 1)
	r.frames()
	r.want(i, reviewdoc.Reviewed, false)
}

func (r *foldRig) restart(height float32) {
	r.t.Helper()
	r.l.Close()
	l, err := OpenLoop(r.o)
	if err != nil {
		r.t.Fatal(err)
	}
	r.l, r.w, r.s = l, l.W, newSurface(r.t, l.W)
	if height > 0 {
		r.s.size.Y = height
	}
	r.s.settle()
}

func TestR69aEveryMarkRouteFolds(t *testing.T) {
	t.Run("key", func(t *testing.T) {
		r := threeItems(t, -1)
		r.caret(0, false)
		r.s.driver().Press("ctrl-alt-E")
		r.frames()
		r.want(0, reviewdoc.Reviewed, true)
		r.want(1, reviewdoc.Unreviewed, false)
	})
	t.Run("click", func(t *testing.T) {
		r := threeItems(t, -1)
		r.w.ReviewList().ScrollToItem(r.head(1))
		r.frames()
		p, ok := r.w.ReviewList().ActionPoint(r.head(1), reviewcomp.ActMark)
		if !ok {
			t.Fatal("premise: no mark control")
		}
		r.s.driver().Click(reviewPoint(r.w, p), 1)
		r.frames()
		r.want(1, reviewdoc.Reviewed, true)
		r.want(0, reviewdoc.Unreviewed, false)
	})
	t.Run("bulk", func(t *testing.T) {
		r := threeItems(t, -1)
		r.mark(0)
		r.openItem(0)
		r.w.markMany(slices.Clone(r.w.rv.shown.Items), "all")
		r.frames()
		// marked before and opened by hand: not this mark's, it stays open
		r.want(0, reviewdoc.Reviewed, false)
		r.want(1, reviewdoc.Reviewed, true)
		r.want(2, reviewdoc.Reviewed, true)
	})
}

// R115 restated (was RISK row 9: marked, not read, never folds by itself):
// every tick folds at a load and at cmd-R, however it was made; an item
// with no tick stays open.
func TestR69aLoadFoldsOnlyReviewedAndReadsNothing(t *testing.T) {
	r := threeItems(t, -1)
	if err := r.w.rv.sess.Mark(r.content(1)); err != nil {
		t.Fatal(err)
	}
	r.w.refreshReview()
	r.frames()
	r.mark(0)
	full := r.s.size
	r.restart(40) // loaded with no room for the pane
	r.want(0, reviewdoc.Reviewed, true)
	r.want(1, reviewdoc.Reviewed, true)
	r.want(2, reviewdoc.Unreviewed, false)
	r.s.size = full
	r.w.ReviewList().ScrollToItem(r.head(0))
	r.frames()
	r.reload()
	r.want(0, reviewdoc.Reviewed, true)
	r.want(1, reviewdoc.Reviewed, true)
}

// Opened by hand it stays open: over a scroll, an edit elsewhere and its
// automatic load, its undo, until cmd-R.
func TestR69aOpenedByHandStaysOpenUntilReload(t *testing.T) {
	r := threeItems(t, -1)
	r.mark(0)
	r.want(0, reviewdoc.Reviewed, true)
	r.openItem(0)

	r.w.Event(r.s.h, port.ScrollEvent{Pos: reviewPoint(r.w, port.Point{X: 40, Y: 20}), Delta: port.Point{Y: 120}})
	r.frames()
	r.want(0, reviewdoc.Reviewed, false)

	d, w := r.s.driver(), r.w
	w.setFocus(r.s.h, paneLeft)
	if err := d.GoTo("// Union returns"); err != nil {
		t.Fatal(err)
	}
	for _, step := range []func(){
		func() { d.Type("// elsewhere\n") },
		func() { d.Chord('Z', 0) },
	} {
		n := w.rv.loads
		step()
		d.Chord('S', 0)
		r.s.until("the automatic load", func() bool { return w.rv.loads > n && !w.Busy() && !w.Document().Modified() })
		r.frames()
		r.want(0, reviewdoc.Reviewed, false)
	}
	r.reload()
	r.want(0, reviewdoc.Reviewed, true)
}

// An agent's change to a folded item opens it; taken back, it is reviewed
// again and stays open, until cmd-R.
func TestR69aAgentChangeOpensAndDoesNotFoldAgain(t *testing.T) {
	r := threeItems(t, -1)
	a := r.content(0)
	r.mark(0)
	r.want(0, reviewdoc.Reviewed, true)
	p := filepath.Join(r.w.cfg.Root, Sample)
	data, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	write := func(text string, done func() bool) {
		t.Helper()
		if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
		r.s.until("the write's load", func() bool { return !r.w.Busy() && r.w.Text() == text && done() })
		r.frames()
		if n := len(foldedItems(r.w.ReviewComposite())); n != 0 {
			t.Fatalf("after an agent's write %d rows are folded", n)
		}
	}
	changed := strings.Replace(string(data), "func Zero()", "// a row nobody reviewed\nfunc Zero()", 1)
	write(changed, func() bool {
		it, ok := r.w.rv.shown.Item(a)
		return !ok || it.State != reviewdoc.Reviewed
	})
	write(string(data), func() bool {
		it, ok := r.w.rv.shown.Item(a)
		return ok && it.State == reviewdoc.Reviewed
	})
	r.reload()
	r.want(0, reviewdoc.Reviewed, true)
}

// cmd-R while a load is under way: that load is not the one asked for and
// folds nothing; the one after it does.
func TestR69aReloadAskedDuringALoadFoldsThatLoadOnly(t *testing.T) {
	r := threeItems(t, -1)
	r.mark(0)
	r.openItem(0)
	in, gate := make(chan struct{}, 8), make(chan struct{})
	was := testHookTreeRead
	testHookTreeRead = func() { in <- struct{}{}; <-gate }
	open := false
	defer func() {
		testHookTreeRead = was
		if !open {
			close(gate)
		}
	}()
	w, s := r.w, r.s
	n := w.rv.loads
	w.reviewDirty.Store(true) // an automatic load
	s.frame()
	<-in
	w.Run(s.h, CmdReviewReload)
	s.frame()
	gate <- struct{}{}
	s.until("the automatic load", func() bool { return w.rv.loads > n })
	r.want(0, reviewdoc.Reviewed, false)
	<-in
	close(gate)
	open = true
	s.until("cmd-R's load", func() bool { return w.rv.loads > n+1 && !w.Busy() })
	r.frames()
	r.want(0, reviewdoc.Reviewed, true)
}

// cmd-R folds neither the item being typed in nor takes its caret.
func TestR69aReloadLeavesAnItemBeingEditedOpen(t *testing.T) {
	r := threeItems(t, -1)
	r.mark(0)
	r.openItem(0)
	if err := r.w.CodeGoTo(r.s.h, "func Zero()"); err != nil {
		t.Fatal(err)
	}
	r.frames()
	r.s.driver().Type("X")
	r.frames()
	a := r.content(0)
	if !r.w.ReviewComposite().Drifted(a) {
		t.Fatal("premise: not changed")
	}
	r.reload()
	r.want(0, reviewdoc.Reviewed, false)
	if it := r.w.caretItem(); it == nil || it.Content != a {
		t.Fatal("cmd-R took the caret from the item being typed in")
	}
}

// The caret of the item that folds is on its head, and no key there acts
// on the item below.
func TestR69aKeysAtTheHeadTheCaretLandedOn(t *testing.T) {
	for _, off := range []bool{false, true} {
		long, name := -1, "head in view"
		if off {
			long, name = 0, "head was above the view"
		}
		t.Run(name, func(t *testing.T) {
			r := threeItems(t, long)
			w, s, d := r.w, r.s, r.s.driver()
			// the next item, ticked and open (R115 restated: it was marked,
			// not read): a key that reached it would take its mark back
			if err := w.rv.sess.Mark(r.content(1)); err != nil {
				t.Fatal(err)
			}
			w.refreshReview()
			r.frames()
			r.caret(0, off)
			d.Press("ctrl-alt-E")
			r.frames()
			landed := func() {
				t.Helper()
				r.want(0, reviewdoc.Reviewed, true)
				r.want(1, reviewdoc.Reviewed, false)
				if w.caretItem() != nil {
					t.Fatal("the caret went into an item")
				}
				if it := w.aimed(); it == nil || it.Content != r.content(0) {
					t.Fatal("the folded head is not the aim")
				}
			}
			landed()
			hs := strings.Join(w.Hints(), " | ")
			for _, h := range []string{w.keyName(CmdMarkReviewed) + " mark", w.keyName(CmdFoldOpen) + " open"} {
				if !strings.Contains(hs, h) {
					t.Fatalf("at the head the key line lacks %q: %s", h, hs)
				}
			}
			rev := w.Document().Buf.Snapshot().Rev()
			d.Type("zz")
			r.frames()
			if w.Document().Buf.Snapshot().Rev() != rev {
				t.Fatal("typing at the head changed the file")
			}

			d.Press("ctrl-alt-E") // takes that mark back
			r.frames()
			r.want(0, reviewdoc.Unreviewed, false)
			r.want(1, reviewdoc.Reviewed, false)

			r.caret(0, false)
			d.Press("ctrl-alt-E")
			r.frames()
			landed()
			w.Run(s.h, CmdFoldItem) // R115: was "read the rest" (CmdShowUnread), which opened it
			r.frames()
			r.want(0, reviewdoc.Reviewed, false)
			r.want(1, reviewdoc.Reviewed, false)

			r.caret(0, false)
			w.Run(s.h, CmdFoldItem)
			r.frames()
			landed()
			w.Run(s.h, CmdFoldItem)
			r.frames()
			r.want(0, reviewdoc.Reviewed, false)

			r.caret(0, false)
			w.Run(s.h, CmdFoldItem)
			r.frames()
			w.Run(s.h, CmdItemNext)
			r.frames()
			if it := w.caretItem(); it == nil || it.Content != r.content(1) {
				t.Fatal("the step from the head does not go on to the next item")
			}
		})
	}
}

// The caret's item folds: the rows above that remain keep their y and the
// rows below move up. With the head above the view, it comes to the top.
func TestR69aFoldOfTheCaretsItemMovesNothingAbove(t *testing.T) {
	for _, c := range []struct {
		name          string
		long, item    int
		last, headOff bool
		// pointerBelow: the pointer rests on the last row in view
		pointerBelow bool
	}{
		{"head on screen", -1, 1, false, false, false},
		{"head on screen, the pointer below", -1, 1, false, false, true},
		{"head above the view", 1, 1, true, true, false},
		{"head above the view, the pointer below", 1, 1, true, true, true},
		{"last item, head on screen", -1, 2, false, false, false},
		{"last item, the pointer below", -1, 2, false, false, true},
		{"last item, head above the view", 2, 2, true, true, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := threeItems(t, c.long)
			l := r.w.ReviewList()
			if !c.headOff {
				r.caret(c.item, false)
				// something of the item before above it, its head mid pane
				ids := r.w.ReviewComposite().Texts(r.content(c.item - 1))
				l.ScrollToItem(ids[len(ids)-1])
				r.frames()
			} else {
				r.caret(c.item, c.last)
			}
			if c.pointerBelow {
				// on the next item's head if that is in view, else the last row
				at := r.w.reviewRect().Dy() - 4
				if c.item < 2 {
					if rc, ok := l.ItemRect(r.head(c.item + 1)); ok && rc.Min.Y < at {
						at = rc.Min.Y + 2
					}
				}
				r.w.Event(r.s.h, port.PointerEvent{Kind: port.PointerMove, Pos: reviewPoint(r.w, port.Point{X: 60, Y: at})})
				r.frames()
			}
			head, before := r.head(c.item), r.tops()
			y, on := before[head]
			if on == c.headOff {
				t.Fatalf("premise: the head on screen %v", on)
			}
			snap := r.w.ReviewComposite()
			hi := headIndex(snap, head)
			r.s.driver().Press("ctrl-alt-E")
			r.frames()
			r.want(c.item, reviewdoc.Reviewed, true)
			after := r.tops()
			got, ok := after[head]
			switch {
			case !ok:
				t.Fatal("the head the caret landed on is not on screen")
			case c.headOff && got != pinFoot(r.w): // the top: below the pinned file header
				t.Fatalf("the head was above the view and is at %v, not the top (%v)", got, pinFoot(r.w))
			case c.headOff:
				return
			case got != y:
				t.Fatalf("the head moved from %v to %v", y, got)
			}
			above := 0
			for id, was := range before {
				if headIndex(snap, id) < hi {
					above++
					if now, ok := after[id]; !ok || now != was {
						t.Fatalf("row %d, above the caret, moved from %v to %v (on screen %v)", id, was, now, ok)
					}
				}
			}
			if above == 0 {
				t.Fatal("premise: nothing above the head on screen")
			}
			if c.item < 2 {
				next := r.head(c.item + 1)
				now, ok := after[next]
				if was, had := before[next]; !ok || (had && now >= was) {
					t.Fatal("the rows below did not move up")
				}
			}
		})
	}
}

// Another item folds: the caret, and its row on the screen, stay.
func TestR69aFoldOfAnotherItemKeepsTheCaretsRow(t *testing.T) {
	for _, route := range []string{"click", "bulk"} {
		t.Run(route, func(t *testing.T) {
			r := threeItems(t, 0) // much above, so that the scroll can make up for the fold
			r.caret(2, false)
			l := r.w.ReviewList()
			l.ScrollToItem(r.head(1))
			r.frames()
			id, ed := l.Focused()
			at, y := ed.Selections().Main().Head, r.caretY()
			if y <= 0 || y >= r.w.reviewRect().Dy() {
				t.Fatalf("premise: the caret's row is not in view (%v)", y)
			}
			if route == "click" {
				p, ok := l.ActionPoint(r.head(1), reviewcomp.ActMark)
				if !ok {
					t.Fatal("premise: no mark control")
				}
				r.s.driver().Click(reviewPoint(r.w, p), 1)
			} else {
				r.w.markMany([]*reviewdoc.Item{r.w.rv.shown.Items[1]}, "bulk")
			}
			r.frames()
			r.want(1, reviewdoc.Reviewed, true)
			now, ed2 := l.Focused()
			if now != id || ed2 == nil || ed2.Selections().Main().Head != at {
				t.Fatal("the caret moved")
			}
			if got := r.caretY(); got-y > 0.5 || y-got > 0.5 {
				t.Fatalf("the caret's row moved from %v to %v", y, got)
			}
		})
	}
}

// cmd-R is a fold too: the caret inside lands on the head, where it was.
func TestR69aReloadLandsTheCaretOnTheHead(t *testing.T) {
	r := threeItems(t, -1)
	r.mark(1)
	r.openItem(1)
	r.caret(1, false)
	head := r.head(1)
	y, ok := r.tops()[head]
	if !ok {
		t.Fatal("premise: the head is not in view")
	}
	r.reload()
	r.want(1, reviewdoc.Reviewed, true)
	if r.w.caretItem() != nil {
		t.Fatal("the caret went into an item")
	}
	if it := r.w.aimed(); it == nil || it.Content != r.content(1) {
		t.Fatal("the head is not the aim")
	}
	if got := r.tops()[head]; got != y {
		t.Fatalf("the head moved from %v to %v", y, got)
	}
}

// A press on a mark from the file pane, the review's caret out of view:
// the head pressed stays under the pointer, and the next press before a
// frame marks nothing.
func TestR69aPressFromTheFilePaneKeepsTheRowPressed(t *testing.T) {
	r := threeItems(t, 0)
	r.caret(0, false)
	r.w.setFocus(r.s.h, paneLeft)
	l := r.w.ReviewList()
	l.ScrollToItem(r.head(1))
	r.frames()
	head, next := r.head(1), r.content(2)
	y := r.tops()[head]
	p, ok := l.ActionPoint(head, reviewcomp.ActMark)
	if !ok {
		t.Fatal("premise: no mark control")
	}
	r.s.driver().Click(reviewPoint(r.w, p), 1)
	r.s.driver().Press("ctrl-alt-E") // before a frame
	r.frames()
	r.want(1, reviewdoc.Reviewed, true)
	if it, _ := r.w.rv.shown.Item(next); it.State != reviewdoc.Unreviewed {
		t.Fatalf("a key before the frame marked the next item: %v", it.State)
	}
	if got, ok := r.tops()[head]; !ok || got != y {
		t.Fatalf("the head pressed moved from %v to %v", y, got)
	}
}

// The limit (ui/DECISIONS.md): with less above the caret's row than the
// fold takes away, the pane goes to its top and the row comes up; holding
// it would take blank rows over the first.
func TestR69aFoldAboveAtTheTopStopsAtTheTop(t *testing.T) {
	r := threeItems(t, -1)
	r.s.size.Y = 2000
	r.frames()
	r.caret(2, false)
	r.w.ReviewList().ScrollToItem(r.w.ReviewComposite().Item(0).ID)
	r.frames()
	y := r.caretY()
	r.w.markMany([]*reviewdoc.Item{r.w.rv.shown.Items[0]}, "bulk")
	r.frames()
	r.want(0, reviewdoc.Reviewed, true)
	first := r.w.ReviewComposite().Item(0).ID
	if top, ok := r.tops()[first]; !ok || top != 0 || r.caretY() >= y {
		t.Fatalf("the pane is not at its top (%v, %v), or the row did not come up (%v, was %v)", top, ok, r.caretY(), y)
	}
}
