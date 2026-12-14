package ui

import (
	"testing"

	"github.com/somefunprojects/kaagaz/port"
)

// Entering the review over a header (claim line, file header, or item heading)
// leaves List.ptrEd == 0. Scrolling a code line under the still pointer then
// skips rehover, so no + appears on the code line under the mouse.
func TestZZNeonPlusScrollFromHeaderInReview(t *testing.T) {
	l, s := twoLaneSurface(t)
	w := l.W
	s.size = port.Point{X: 1100, Y: 420}
	s.frame()
	s.frame()

	rl := w.ReviewList()
	body := w.bodyOf(w.whereIs(w.reviewTab()))
	var headPt port.Point
	foundHead := false
	for _, pi := range rl.PaintedItems() {
		if pi.Head {
			// a head clear of the top: one there pins as the scroll begins (listpin.go).
			// Positions only (2026-12-13): the heads got shorter, so the first item's
			// head sits in the top third now; a quarter keeps it clear of the pins.
			if r, ok := rl.ItemRect(pi.ID); ok && r.Dy() > 2 && r.Min.Y >= body.Dy()/4 {
				headPt = port.Point{X: body.Min.X + body.Dx()*0.6, Y: body.Min.Y + (r.Min.Y+r.Max.Y)/2}
				foundHead = true
				break
			}
		}
	}
	if !foundHead {
		t.Fatal("premise: no header painted")
	}
	move(s, headPt)
	if _, _, _, ok := plusAt(w); ok {
		t.Fatal("premise: + shown on header")
	}

	for step := range 10 {
		w.Event(s.h, port.ScrollEvent{Pos: headPt, Delta: port.Point{Y: 24}})
		s.frame()
		s.frame()
		uid, ued, up, over := rl.TextAt(port.Point{X: headPt.X - body.Min.X, Y: headPt.Y - body.Min.Y})
		if over && ued != nil {
			_, lines := ued.PaintedRows()
			for _, q := range lines {
				if up.Y >= q.Y && up.Y < q.Y+float32(q.Rows)*q.RowH {
					if _, _, _, ok := plusAt(w); !ok {
						t.Fatalf("step %d: pointer over %d:%d after scroll from header, but no + shown", step, uid, q.Line)
					}
					return
				}
			}
		}
	}
	t.Fatal("premise: scroll never moved a text line under headPt")
}

// On a review line that already has a comment, hovering the comment mark (left
// half of the comment cell, where a click toggles the comment's box rather than
// running Comment on selection) falsely puts "<key> Comment on selection" first
// in the key strip because Editor.Frame clears e.drawn before btnWant().
func TestZZNeonPlusMarkHintInReview(t *testing.T) {
	l, s := twoLaneSurface(t)
	w := l.W
	id, line, p, _ := plusLine(t, w, 1)

	move(s, p)
	_, _, at, ok := plusAt(w)
	if !ok {
		t.Fatal("premise: no +")
	}
	click(s, at)
	if w.comp == nil {
		t.Fatalf("premise: composer did not open: %q", w.Message())
	}
	s.driver().Type("existing draft")
	press(t, w, s.h, "esc")
	s.frame()
	if w.comp != nil {
		t.Fatal("premise: esc left composer open")
	}

	move(s, p)
	bid, bline, plusPt, ok := plusAt(w)
	if !ok || bid != id || bline != line {
		t.Fatalf("premise: + not on %d:%d (got %d:%d %v)", id, line, bid, bline, ok)
	}
	body := w.bodyOf(w.whereIs(w.reviewTab()))
	markPt := port.Point{X: body.Min.X + 4, Y: plusPt.Y}
	move(s, markPt)

	want := w.keyHint(CmdComment) + " Comment on selection"
	if hs := w.Hints(); len(hs) > 0 && hs[0] == want {
		t.Fatalf("pointer on comment mark at %v (plus at %v): strip still leads with %q: %q", markPt, plusPt, want, hs)
	}
}

// While an overlay input surface (Quick Open) is open, buttonHint still
// prepends "<key> Comment on selection" ahead of the overlay's own hints if the
// pointer remained over the review's +.
func TestZZNeonPlusHintWhileQuickOpen(t *testing.T) {
	l, s := twoLaneSurface(t)
	w := l.W
	_, _, p, _ := plusLine(t, w, 1)
	move(s, p)
	_, _, at, ok := plusAt(w)
	if !ok {
		t.Fatal("premise: no +")
	}
	move(s, at)
	want := w.keyHint(CmdComment) + " Comment on selection"
	if hs := w.Hints(); len(hs) == 0 || hs[0] != want {
		t.Fatalf("premise: strip %q does not start with %q", hs, want)
	}

	w.Run(s.h, CmdQuickOpen)
	s.frame()
	if w.inp == nil || w.inp.kind != inputOpen {
		t.Fatal("premise: quick open did not open")
	}
	if hs := w.Hints(); len(hs) > 0 && hs[0] == want {
		t.Fatalf("Quick Open is open, yet strip still leads with %q: %q", want, hs)
	}
}

// Pressing the review's + and scrolling the item off-screen before releasing
// drops PointerRelease (the item is no longer in List.vis), leaving that item's
// editor stuck in Dragging() permanently.
func TestZZNeonPlusDragScrollsOffBeforeRelease(t *testing.T) {
	l, s := twoLaneSurface(t)
	w := l.W
	s.size = port.Point{X: 1100, Y: 420}
	s.frame()
	s.frame()

	id, line, p, _ := plusLine(t, w, 1)
	move(s, p)
	bid, bline, at, ok := plusAt(w)
	if !ok || bid != id || bline != line {
		t.Fatalf("premise: no + on %d:%d", id, line)
	}
	ed := w.ReviewList().EditorOf(id)
	w.Event(s.h, port.PointerEvent{Kind: port.PointerPress, Pos: at, Clicks: 1})
	s.frame()
	for range 20 {
		w.Event(s.h, port.ScrollEvent{Pos: at, Delta: port.Point{Y: 200}})
		s.frame()
	}
	if _, ok := w.ReviewList().TextOrigin(id); ok {
		t.Fatal("premise: item stayed in view after scroll")
	}
	w.Event(s.h, port.PointerEvent{Kind: port.PointerRelease, Pos: at})
	s.frame()

	if _, dragging := ed.Dragging(); dragging {
		t.Fatalf("editor %d stayed stuck in Dragging() after PointerRelease while scrolled off-screen", id)
	}
}
