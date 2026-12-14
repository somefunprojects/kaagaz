package ui

import (
	"os"
	"testing"

	"github.com/somefunprojects/kaagaz/internal/work"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/ui/reviewcomp"
	"github.com/somefunprojects/kaagaz/view"
)

// The review's pinned file header (view/listpin.go): while a file's items
// are at the top and its header has scrolled off, the header is painted
// pinned there; the next file's header pushes it out; a press on it is its
// own.

// pinOf is the pinned header of the review's last frame, in its list's
// coordinates.
func pinOf(w *Workspace) (view.ItemID, port.Rect, bool) { return w.ReviewList().PinnedHead() }

// pinFoot is where the rows the latest frame painted below the pins begin
// (0: none pinned): "the top" a row is brought to.
func pinFoot(w *Workspace) float32 {
	y := float32(0)
	if _, r, ok := w.ReviewList().PinnedHead(); ok {
		y = r.Max.Y
	}
	if _, r, ok := w.ReviewList().PinnedCard(); ok {
		y = max(y, r.Max.Y)
	}
	return y
}

// screenOf is a point of the review list on the window.
func screenOf(w *Workspace, p port.Point) port.Point {
	r := w.reviewRect()
	return port.Point{X: r.Min.X + p.X, Y: r.Min.Y + p.Y}
}

func TestStickyFileHeadPinsAndReveals(t *testing.T) {
	l, s := fcSurface(t, 30)
	defer l.Close()
	w := l.W
	list := w.ReviewList()
	gh := fileHeadID(t, w, "gen/g.go")
	items := ffItemsOf(w, "gen/g.go")

	// the head at the top, whole: no pin
	list.ScrollToItem(gh)
	s.frame()
	s.frame()
	if _, _, ok := pinOf(w); ok {
		t.Fatal("the file's own head at the top, whole: a pin was painted")
	}
	head, ok := list.ItemRect(gh)
	if !ok || head.Min.Y != 0 {
		t.Fatalf("premise: the head at the top: %v %v", head, ok)
	}

	// an item of the file at the top: its head pinned, the head's height;
	// the item brought to the top is below the pin, not under it
	list.ScrollToItem(items[5])
	s.frame()
	s.frame()
	id, r, ok := pinOf(w)
	if !ok || id != gh || r.Min.Y != 0 || r.Dy() != head.Dy() {
		t.Fatalf("items of gen/g.go at the top: pin %v %v %v, want %v over %v", id, r, ok, gh, head)
	}
	if _, painted := list.ItemRect(gh); painted {
		t.Error("the real head is painted while it pins")
	}
	if ir, ok := list.ItemRect(items[5]); !ok || ir.Min.Y < r.Max.Y {
		t.Errorf("ScrollToItem put the item under the pin: item at %v, pin to %v", ir, r.Max.Y)
	}

	// nothing of the text under it is a point of the text
	if _, ed, _, ok := list.TextAt(port.Point{X: 200, Y: r.Max.Y - 2}); ok || ed != nil {
		t.Error("TextAt found text under the pin")
	}

	// a reveal (the jump rule: find's) of a line lands it below the pin
	snap := w.ReviewComposite()
	for _, c := range []int{12, 20} {
		it := snap.ItemOf(items[c])
		texts := snap.Texts(it.Content)
		if len(texts) == 0 {
			t.Fatalf("item %d has no text", c)
		}
		ed := list.EditorOf(texts[0])
		if ed == nil {
			list.ScrollToItem(items[c])
			s.frame()
			ed = list.EditorOf(texts[0])
		}
		if ed == nil {
			t.Fatalf("item %d: no editor", c)
		}
		list.ScrollToItem(items[c])
		s.frame()
		s.frame()
		// scroll so the text's first row is just under where the pin will be, then reveal it
		tr, _ := list.ItemRect(texts[0])
		list.Event(paneHost{s.h}, port.ScrollEvent{Delta: port.Point{Y: tr.Min.Y - 2}})
		s.frame()
		sn := ed.Doc.Buf.Snapshot()
		off := 0 // the first line it shows: the whole text's, or its window's
		if ti, _ := snap.Index(texts[0]); snap.Item(ti).Text.Window != nil {
			win, _ := snap.Item(ti).Text.Window(sn)
			off = sn.Text().LineStart(win.First)
		}
		list.RevealOffset(texts[0], off)
		s.frame()
		s.frame()
		_, pr, ok := pinOf(w)
		tr2, ok2 := list.ItemRect(texts[0])
		if !ok || !ok2 || tr2.Min.Y < pr.Max.Y-0.5 {
			t.Errorf("item %d: a revealed row under the pin: text at %v, pin %v %v", c, tr2, pr, ok)
		}
	}
}

func TestStickyFileHeadPushUp(t *testing.T) {
	l, s := fcSurface(t, 30)
	defer l.Close()
	w := l.W
	list := w.ReviewList()
	bh := fileHeadID(t, w, "b/b.go")
	ah := fileHeadID(t, w, "a/a.go")
	list.ScrollToItem(bh)
	s.frame()
	s.frame()
	if id, _, ok := pinOf(w); ok {
		t.Fatalf("b/b.go's head at the top: pinned %v", id)
	}
	// a little above b/b.go's head: a/a.go's last rows at the top, its head pinned and pushed up
	for _, up := range []float32{4, 10} {
		list.ScrollToItem(bh)
		s.frame()
		list.Event(paneHost{s.h}, port.ScrollEvent{Delta: port.Point{Y: -up}})
		s.frame()
		s.frame()
		id, r, ok := pinOf(w)
		br, ok2 := list.ItemRect(bh)
		if !ok || id != ah || !ok2 {
			t.Fatalf("%v above b's head: pin %v %v, want a/a.go's %v", up, id, ok, ah)
		}
		if r.Max.Y != br.Min.Y || br.Min.Y <= 0 || r.Max.Y >= br.Dy() { // (a wheel's step lands on a row's top)
			t.Errorf("%v above b's head: the pin ends at %v, b's head at %v", up, r.Max.Y, br.Min.Y)
		}
	}
}

func TestStickyFileHeadPresses(t *testing.T) {
	l, s := fcSurface(t, 30)
	defer l.Close()
	w := l.W
	list := w.ReviewList()
	gh := fileHeadID(t, w, "gen/g.go")
	items := ffItemsOf(w, "gen/g.go")
	pinAt := func() port.Rect {
		t.Helper()
		list.ScrollToItem(items[8])
		s.frame()
		s.frame()
		id, r, ok := pinOf(w)
		if !ok || id != gh {
			t.Fatalf("premise: gen/g.go's head pinned: %v %v", id, ok)
		}
		return r
	}

	// a press on the pin outside its cells (rest of row): does nothing (piece 12 replaces piece 8's scroll-to-top)
	r := pinAt()
	if u := list.UnderAt(port.Point{X: r.Dx() / 2, Y: r.Max.Y / 2}); u.Kind != view.UnderHead || u.Item != gh {
		t.Errorf("off its cells the pin is under %+v, want gen/g.go's head (no text under it)", u)
	}
	s.click(screenOf(w, port.Point{X: r.Dx() / 2, Y: r.Max.Y / 2}), 1)
	s.frame()
	s.frame()
	if n, _ := folded(t, w, "gen/g.go"); n != 0 {
		t.Errorf("a press on the pin folded %d items", n)
	}
	if pid, _, ok := pinOf(w); !ok || pid != gh {
		t.Errorf("a press off the pin's cells unpinned it: %v %v", pid, ok)
	}

	// the chevron: the file folds, and the list ends with its real head at the top
	r = pinAt()
	p, ok := list.ActionPoint(gh, reviewcomp.ActFoldFile)
	if !ok || p.Y >= r.Max.Y {
		t.Fatalf("the pin's chevron: %v %v (pin %v)", p, ok, r)
	}
	s.click(screenOf(w, p), 1)
	s.frame()
	s.frame()
	if !w.fileFoldedNow("gen/g.go") { // piece 10: the chevron folds the file to its head
		t.Error("the pin's chevron did not fold the file")
	}
	if hr, ok := list.ItemRect(gh); !ok || hr.Min.Y != 0 {
		t.Errorf("after the pin's chevron the head is at %v %v, want the top", hr, ok)
	}
	if id, _ := list.Focused(); id != 0 {
		if it := w.ReviewComposite().ItemOf(id); it != nil && it.Header.Title == "gen/g.go" {
			t.Error("a press on the pin put the caret in the file")
		}
	}
}

// The pin's tick box (file-tick) is the file's: a press on it ticks every
// item of the file, as the real head's does, and puts the real head at the top.
func TestStickyFileHeadTickBox(t *testing.T) {
	l, s := fcSurface(t, 30)
	defer l.Close()
	w := l.W
	list := w.ReviewList()
	gh := fileHeadID(t, w, "gen/g.go")
	items := ffItemsOf(w, "gen/g.go")
	list.ScrollToItem(items[8])
	s.frame()
	s.frame()
	id, r, ok := pinOf(w)
	if !ok || id != gh {
		t.Fatalf("premise: gen/g.go's head pinned: %v %v", id, ok)
	}
	s.until("review and tabs settled", func() bool {
		if w.Busy() || w.rv.loading || w.codeBuilding() || w.rv.shown == nil || w.ReviewComposite().Doc != w.rv.shown {
			return false
		}
		for name, tb := range w.tabs {
			if tb == nil || tb.doc == nil {
				continue
			}
			text, _, mod, _, sure := tb.doc.StampSure()
			if !sure || mod {
				return false
			}
			if disk, err := os.ReadFile(w.storePath(name)); err != nil || text.Text().String() != string(disk) {
				return false
			}
		}
		if len(w.changedFoldedList()) != 0 {
			return false
		}
		snap := w.ReviewComposite()
		for _, it := range w.rv.shown.Items {
			if it.Header.Title == "gen/g.go" && snap.Drifted(it.Content) {
				return false
			}
		}
		return true
	})
	gh = fileHeadID(t, w, "gen/g.go")
	id, r, ok = pinOf(w)
	if !ok || id != gh {
		t.Fatalf("premise: gen/g.go's head pinned: %v %v", id, ok)
	}
	p, ok := list.ActionPoint(gh, reviewcomp.ActMarkFile)
	if !ok || p.Y < r.Min.Y || p.Y >= r.Max.Y {
		t.Fatalf("the pin's tick box: %v %v (pin %v)", p, ok, r)
	}
	s.click(screenOf(w, p), 1)
	for range 20 {
		s.frame()
	}
	n, of := 0, 0
	for _, it := range w.rv.shown.Items {
		if it.Header.Title == "gen/g.go" {
			of++
			if it.State == reviewdoc.Reviewed {
				n++
			}
		}
	}
	if of == 0 || n != of {
		t.Errorf("the pin's tick box ticked %d of %d items (%q)", n, of, w.Message())
	}
	if hr, ok := list.ItemRect(gh); !ok || hr.Min.Y != 0 {
		t.Errorf("after the pin's tick box the head is at %v %v, want the top", hr, ok)
	}
}

// A section's row never pins: the generated section's row at the top.
func TestStickyFileHeadNotForSections(t *testing.T) {
	l, s := fcSurface(t, 6)
	defer l.Close()
	w := l.W
	list := w.ReviewList()
	snap := w.ReviewComposite()
	gh := fileHeadID(t, w, "gen/g.go")
	gi, _ := snap.Index(gh)
	if gi == 0 || snap.Item(gi-1).Head == nil || snap.Item(gi-1).Head.Kind != view.HeadLane {
		t.Fatalf("premise: the generated section's row just above gen/g.go's head")
	}
	if _, ok := snap.PinHead(gi - 1); ok {
		t.Error("a section's row is under a file's head")
	}
	list.ScrollToItem(snap.Item(gi - 1).ID)
	s.frame()
	list.Event(paneHost{s.h}, port.ScrollEvent{Delta: port.Point{Y: 3}})
	s.frame()
	s.frame()
	if id, _, ok := pinOf(w); ok {
		t.Errorf("the section's row at the top, cut: pinned %v", id)
	}
}

// R102: the pin costs a frame the same at 2,500 items as at 25.
func TestStickyFileHeadWorkFlat(t *testing.T) {
	var got []work.Counts
	sizes := []int{25, 2500}
	for _, n := range sizes {
		l, s := fcSurface(t, n)
		w := l.W
		items := ffItemsOf(w, "gen/g.go")
		w.ReviewList().ScrollToItem(items[len(items)/2])
		for range 30 { // the heights' index measures a slice a frame: done first
			s.frame()
		}
		if _, _, ok := pinOf(w); !ok {
			t.Fatalf("%d: no pin", n)
		}
		work.Start()
		for range 3 {
			s.frame()
		}
		got = append(got, work.Stop())
		l.Close()
	}
	for k, name := range work.Names {
		lo, hi := got[0][k], got[1][k]
		t.Logf("%-12s %6d at %d items, %6d at %d", name, lo, sizes[0], hi, sizes[1])
		if hi > lo+lo/4+64 {
			t.Errorf("%s of a frame grow with the items: %d at %d, %d at %d", name, lo, sizes[0], hi, sizes[1])
		}
	}
}

// The item's heading pins under the file's: from the row at the file pin's
// foot, pushed out by the next item's heading; a press on it is its own.
func TestStickyItemHeadPins(t *testing.T) {
	l, s := fcSurface(t, 30)
	defer l.Close()
	// premise: fcSurface's writes reach the tabs before the folds below; mid-merge an
	// unsure stamp counts gen/g.go changed and its fold is dropped (dropDriftedFolds)
	fcTabsCaughtUp(t, l, s, 30)
	w := l.W
	list := w.ReviewList()
	gh := fileHeadID(t, w, "gen/g.go")
	items := ffItemsOf(w, "gen/g.go")

	// items[5]'s heading just under the file pin: whole, nothing pinned under the file's
	list.ScrollToItem(items[5])
	s.frame()
	s.frame()
	_, fr, ok := pinOf(w)
	hr, ok2 := list.ItemRect(items[5])
	if !ok || !ok2 || hr.Min.Y != fr.Max.Y {
		t.Fatalf("premise: items[5]'s heading under the file pin: %v %v, pin %v", hr, ok2, fr)
	}
	if id, _, ok := list.PinnedCard(); ok {
		t.Fatalf("the heading itself under the file pin: a card pinned (%v)", id)
	}

	// a little further: the heading's top under the file pin: it pins whole below it
	list.Event(paneHost{s.h}, port.ScrollEvent{Delta: port.Point{Y: 5}})
	s.frame()
	s.frame()
	fid, fr, _ := pinOf(w)
	cid, cr, ok := list.PinnedCard()
	if fid != gh || !ok || cid != items[5] || cr.Min.Y != fr.Max.Y || cr.Dy() != hr.Dy() {
		t.Fatalf("items[5]'s rows at the file pin's foot: card %v %v %v (want %v of %v under %v)", cid, cr, ok, items[5], hr.Dy(), fr)
	}
	if _, ed, _, ok := list.TextAt(port.Point{X: 200, Y: cr.Max.Y - 2}); ok || ed != nil {
		t.Error("TextAt found text under the card pin")
	}

	// the next heading pushes it: items[6]'s heading inside the card pin's height
	nr, _ := list.ItemRect(items[6])
	list.Event(paneHost{s.h}, port.ScrollEvent{Delta: port.Point{Y: nr.Min.Y - fr.Max.Y - hr.Dy()/2}})
	s.frame()
	s.frame()
	_, fr, _ = pinOf(w)
	cid, cr, ok = list.PinnedCard()
	nr, _ = list.ItemRect(items[6])
	if !ok || cid != items[5] || cr.Max.Y != nr.Min.Y || cr.Max.Y >= fr.Max.Y+hr.Dy() || nr.Min.Y <= fr.Max.Y {
		t.Errorf("the push: card %v %v %v, items[6]'s heading at %v, file pin %v", cid, cr, ok, nr, fr)
	}

	// a reveal (find's) lands below both pins
	snap := w.ReviewComposite()
	texts := snap.Texts(snap.ItemOf(items[12]).Content)
	list.ScrollToItem(items[12])
	s.frame()
	s.frame()
	tr, _ := list.ItemRect(texts[0])
	list.Event(paneHost{s.h}, port.ScrollEvent{Delta: port.Point{Y: tr.Min.Y - 2}})
	s.frame()
	list.RevealOffset(texts[0], 0)
	s.frame()
	s.frame()
	_, cr, ok = list.PinnedCard()
	tr, _ = list.ItemRect(texts[0])
	if ok && tr.Min.Y < cr.Max.Y-0.5 {
		t.Errorf("a revealed row under the card pin: text at %v, card pin %v", tr, cr)
	}
	_, fr, _ = pinOf(w)
	hr, _ = list.ItemRect(items[12])
	if hr.Min.Y < fr.Max.Y-0.5 && !ok {
		t.Errorf("the revealed text's heading under the file pin and no card pin: heading %v", hr)
	}

	// a press on the card pin outside its cells: does nothing (piece 12 replaces piece 8's scroll-to-top)
	pinCard := func() port.Rect {
		t.Helper()
		list.ScrollToItem(items[8])
		s.frame()
		list.Event(paneHost{s.h}, port.ScrollEvent{Delta: port.Point{Y: 5}})
		s.frame()
		s.frame()
		id, r, ok := list.PinnedCard()
		if !ok || id != items[8] {
			t.Fatalf("premise: items[8]'s heading pinned: %v %v", id, ok)
		}
		return r
	}
	r := pinCard()
	s.click(screenOf(w, port.Point{X: r.Dx() / 2, Y: (r.Min.Y + r.Max.Y) / 2}), 1)
	s.frame()
	s.frame()
	if cid, _, ok := list.PinnedCard(); !ok || cid != items[8] {
		t.Errorf("after a press off the card pin's cells it unpinned: %v %v", cid, ok)
	}

	// its chevron folds that item, the heading under the file header
	r = pinCard()
	p, ok := list.ActionPoint(items[8], reviewcomp.ActFold)
	if !ok || p.Y < r.Min.Y || p.Y >= r.Max.Y {
		t.Fatalf("the card pin's chevron: %v %v (pin %v)", p, ok, r)
	}
	s.click(screenOf(w, p), 1)
	s.frame()
	s.frame()
	if !w.rv.code.fold[snap.ItemOf(items[8]).Content] {
		t.Error("the card pin's chevron did not fold its item")
	}
	if n, _ := folded(t, w, "gen/g.go"); n != 1 {
		t.Errorf("the card pin's chevron folded %d items", n)
	}
	_, fr, _ = pinOf(w)
	if hr, ok := list.ItemRect(items[8]); !ok || hr.Min.Y != fr.Max.Y {
		t.Errorf("after the card pin's chevron its heading is at %v %v, want under the file pin %v", hr, ok, fr)
	}
}
