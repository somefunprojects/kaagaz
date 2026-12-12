package view

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/view/decor"
)

func xcDoc(t *testing.T, n int) *Document {
	t.Helper()
	var b strings.Builder
	for i := 1; i <= n; i++ {
		fmt.Fprintf(&b, "var line%02d = %d\n", i, i)
	}
	d := NewDocument(b.String(), buffer.Options{})
	t.Cleanup(d.Close)
	return d
}

func xcWindowItem(id ItemID, doc *Document, first, last *int) Item {
	win := func(snap *buffer.Snapshot) (Window, bool) {
		return Window{First: *first, Last: *last}, true
	}
	more := func(snap *buffer.Snapshot) (int, int) {
		return *first, max(0, snap.Text().LineCount()-1-*last)
	}
	return Item{
		ID:       id,
		Kind:     TextWindow,
		EstLines: *last - *first + 1,
		Text:     &TextItem{Doc: doc, Window: win, More: more},
	}
}

// 1. When the first row of an excerpt is partially scrolled past the top of the
// list (box.top(0) < 0, >80% of the row still visible), Editor.Frame gates
// paintExpand on box.top(0) >= bandH so ▲ disappears, while expandLeft still
// pushes + into the right half [commentW/2, commentW). Clicking the blank left
// half where ▲ vanished then hits inBtnCol and fires OnComment instead of
// expanding.
func TestZZXCTopPartialScrollDropsAboveAndOpensComment(t *testing.T) {
	doc := xcDoc(t, 40)
	first, last := 15, 25
	x := newListHarness(t, xcWindowItem(1, doc, &first, &last))
	expanded := 0
	commented := 0
	x.l.OnExpand = func(_ port.Host, _ ItemID, above bool) {
		expanded++
		if above {
			first = max(0, first-3)
		} else {
			last = min(39, last+3)
		}
		x.l.Rewindow()
	}
	x.l.OnComment = func(ItemID, *TextItem) CommentHandler {
		return func(port.Host, TextView, int, int) { commented++ }
	}
	x.l.hook(x.l.EditorOf(1), 1, x.src.snap.items[0].Text)
	x.frame()

	ed := x.l.EditorOf(1)
	cell := ed.commentW()
	if _, ok := x.l.ExpandControl(1, true); !ok {
		t.Fatal("premise: ▲ not painted before scroll")
	}

	// Scroll down by 2px so line 15 is 2px above top (~90% of the row still visible).
	x.l.Event(x.h, port.ScrollEvent{Pos: port.Point{X: 100, Y: 50}, Delta: port.Point{Y: 2}})
	x.frame()

	p := port.Point{X: cell / 4, Y: cell / 2} // clearly inside the visible part of row 0's left half
	if _, ok := x.l.ExpandControl(1, true); !ok {
		// Hover then click where ▲ belongs: confirm it even misfires OnComment.
		x.l.Event(x.h, port.PointerEvent{Kind: port.PointerMove, Pos: p})
		x.frame()
		x.l.Event(x.h, port.PointerEvent{Kind: port.PointerPress, Pos: p, Clicks: 1})
		x.l.Event(x.h, port.PointerEvent{Kind: port.PointerRelease, Pos: p})
		t.Fatalf("▲ vanished when first row scrolled 2px past top (expanded=%d, commented=%d on left-half click)", expanded, commented)
	}
}

// 2. When the last row of an excerpt is clipped at the bottom edge of the
// viewport so only 2px of the row is visible (the chevron center itself is
// wholly clipped offscreen), paintExpand stores an unclamped rect extending
// past H, List.ExpandControl returns a point outside the list viewport (> H),
// and hovering/clicking the blank 2px sliver triggers ExpandHot and OnExpand.
func TestZZXCBottomPartialClipExposesOffscreenDown(t *testing.T) {
	doc := xcDoc(t, 40)
	first, last := 15, 25 // 11 lines
	x := newListHarness(t, xcWindowItem(1, doc, &first, &last))
	expanded := 0
	x.l.OnExpand = func(_ port.Host, _ ItemID, _ bool) { expanded++ }
	x.l.hook(x.l.EditorOf(1), 1, x.src.snap.items[0].Text)
	x.frame()

	ed := x.l.EditorOf(1)
	rowH := ed.lineH
	// Size the viewport so 10 full lines + 2px of line 25 (the 11th line) fit:
	// the chevron center (at +rowH/2) is completely below H and invisible.
	x.H = 10*rowH + 2
	x.frame()

	if p, ok := x.l.ExpandControl(1, false); ok && p.Y >= x.H {
		t.Fatalf("List.ExpandControl(1, false) returned %v outside list viewport H=%v", p, x.H)
	}
	sliver := port.Point{X: ed.commentW() / 4, Y: x.H - 1}
	x.l.Event(x.h, port.PointerEvent{Kind: port.PointerMove, Pos: sliver})
	x.frame()
	if _, hot := x.l.ExpandHot(); hot {
		t.Fatalf("ExpandHot() = true on invisible 2px bottom sliver %v (H=%v)", sliver, x.H)
	}
	x.l.Event(x.h, port.PointerEvent{Kind: port.PointerPress, Pos: sliver, Clicks: 1})
	if expanded != 0 {
		t.Fatalf("clicking invisible 2px bottom sliver fired OnExpand (%d times)", expanded)
	}
}

// 3. On a wrapped last line (xd != xu, rows >= 2), ▼ is painted on row rows-1,
// NOT on row 0 where + and marks sit. Yet expandLeft returns commentW()/2 for
// line xd, squeezing + into [commentW/2, commentW) on row 0 and leaving
// [0, commentW/2) empty. Hovering that empty left half sets UnderAction and
// btn.shown.hot=true (and a click comments), while CommentButtonHot() is false.
func TestZZXCWrappedLastLineShiftsRow0PlusAndLeavesDeadLeftHalf(t *testing.T) {
	var b strings.Builder
	for i := 1; i <= 20; i++ {
		if i == 12 {
			b.WriteString("var longLastLine = \"aaaaaaaaaa bbbbbbbbbb cccccccccc dddddddddd eeeeeeeeee\"\n")
		} else {
			fmt.Fprintf(&b, "var v%d = %d\n", i, i)
		}
	}
	doc := NewDocument(b.String(), buffer.Options{})
	t.Cleanup(doc.Close)
	first, last := 9, 11 // lines 10..12 (0-based 9..11); line 11 is the wrapped last line
	x := newListHarness(t, xcWindowItem(1, doc, &first, &last))
	x.W = 200
	x.l.Wrap = true
	x.l.OnExpand = func(port.Host, ItemID, bool) {}
	x.l.OnComment = func(ItemID, *TextItem) CommentHandler {
		return func(port.Host, TextView, int, int) {}
	}
	ed := x.l.EditorOf(1)
	ed.Wrap = true
	x.l.hook(ed, 1, x.src.snap.items[0].Text)
	x.frame()

	_, painted := ed.PaintedRows()
	var lastPL PaintedLine
	for _, pl := range painted {
		if pl.Line == 11 {
			lastPL = pl
		}
	}
	if lastPL.Rows < 2 {
		t.Fatalf("premise: last line 11 wrapped to %d rows at W=%v, want >= 2", lastPL.Rows, x.W)
	}
	cell := ed.commentW()
	// Left half of row 0 of line 11: neither ▲ (line 9) nor ▼ (row rows-1) is here.
	row0Left := port.Point{X: cell / 4, Y: lastPL.Y + lastPL.RowH/2}
	x.l.Event(x.h, port.PointerEvent{Kind: port.PointerMove, Pos: row0Left})
	x.frame()

	if _, ok := ed.ExpandAt(row0Left); ok {
		t.Fatalf("premise: ExpandAt unexpectedly true on row 0 of wrapped last line")
	}
	u := x.l.UnderAt(row0Left)
	hot := x.l.CommentButtonHot()
	_, plusPt, _, plusOK := ed.CommentButton()
	if !plusOK {
		t.Fatal("premise: + not painted on wrapped last line")
	}
	if plusPt.X > cell/2 && u.Kind == UnderAction && !hot {
		t.Fatalf("row 0 left half %v of wrapped last line has UnderAction (hot=%v, btn.shown.hot=%v) while + was needlessly shifted to right half (%v) and CommentButtonHot()=false",
			row0Left, hot, ed.btn.shown.hot, plusPt)
	}
}

// 4. Editor.Frame evaluates btnWant() BEFORE clearing e.xc.r and painting the
// current frame's expand controls, causing two stale-rect hot-state bugs:
//   - clicking ▼ without moving the pointer holds the old last line under the
//     pointer while ▼ moves down, so btnWant() hits stale e.xc.r[1] and paints
//   - unhighlighted (btn.shown.hot=false) while CommentButtonHot() is true;
//   - shrinking the bottom edge so ▼ moves under a still pointer on + paints
//     both ▼ (xc.hot[1]=true) and + (btn.shown.hot=true) hot simultaneously.
func TestZZXCStaleExpandRectMismatchesPlusHot(t *testing.T) {
	t.Run("click_down_leaves_plus_unhot", func(t *testing.T) {
		doc := xcDoc(t, 40)
		first, last := 15, 20
		x := newListHarness(t, xcWindowItem(1, doc, &first, &last))
		x.l.OnExpand = func(_ port.Host, _ ItemID, above bool) {
			if above {
				first = max(0, first-3)
			} else {
				last = min(39, last+3)
			}
			x.l.Rewindow()
		}
		x.l.OnComment = func(ItemID, *TextItem) CommentHandler {
			return func(port.Host, TextView, int, int) {}
		}
		x.l.hook(x.l.EditorOf(1), 1, x.src.snap.items[0].Text)
		x.frame()

		down, ok := x.l.ExpandControl(1, false)
		if !ok {
			t.Fatal("premise: no ▼")
		}
		x.l.Event(x.h, port.PointerEvent{Kind: port.PointerMove, Pos: down})
		x.frame()
		x.l.Event(x.h, port.PointerEvent{Kind: port.PointerPress, Pos: down, Clicks: 1})
		x.l.Event(x.h, port.PointerEvent{Kind: port.PointerRelease, Pos: down})
		x.h.invalidations = 0
		x.l.Frame(x.h, port.FrameInfo{Now: x.now, Size: port.Point{X: x.W, Y: x.H}, Scale: 1}, &recCanvas{}, fakeShaper{W: 8})

		ed := x.l.EditorOf(1)
		if ed.CommentButtonHot() && !ed.btn.shown.hot {
			t.Fatalf("after clicking ▼ without moving pointer, + is directly under pointer (CommentButtonHot()=true) yet painted unhighlighted (btn.shown.hot=false, invalidations=%d)", x.h.invalidations)
		}
	})

	t.Run("shrink_under_pointer_paints_both_hot", func(t *testing.T) {
		doc := xcDoc(t, 40)
		first, last := 15, 25
		x := newListHarness(t, xcWindowItem(1, doc, &first, &last))
		x.l.OnExpand = func(port.Host, ItemID, bool) {}
		x.l.OnComment = func(ItemID, *TextItem) CommentHandler {
			return func(port.Host, TextView, int, int) {}
		}
		x.l.hook(x.l.EditorOf(1), 1, x.src.snap.items[0].Text)
		x.frame()

		ed := x.l.EditorOf(1)
		_, painted := ed.PaintedRows()
		var line18 PaintedLine
		for _, pl := range painted {
			if pl.Line == 18 {
				line18 = pl
			}
		}
		p := port.Point{X: ed.commentW() / 4, Y: line18.Y + line18.RowH/2}
		x.l.Event(x.h, port.PointerEvent{Kind: port.PointerMove, Pos: p})
		x.frame()
		if !ed.btn.shown.hot {
			t.Fatal("premise: + not hot on middle line before shrink")
		}

		last = 18
		x.l.Rewindow()
		x.h.invalidations = 0
		x.l.Frame(x.h, port.FrameInfo{Now: x.now, Size: port.Point{X: x.W, Y: x.H}, Scale: 1}, &recCanvas{}, fakeShaper{W: 8})

		if ed.xc.hot[1] && ed.btn.shown.hot {
			t.Fatalf("both ▼ (xc.hot[1]=true) and + (btn.shown.hot=true) painted hot simultaneously when ▼ moved under still pointer")
		}
	})
}

// 6. When commentW() is odd (e.g. default 14px font -> lineH=21 at scale 1),
// paintExpand snaps Max.X to snapPx(10.5)=11 while expandLeft returns unsnapped
// 10.5 for paintMarks. On the seam [10.5, 11), both ExpandAt and MarkAt match.
func TestZZXCOddCommentWMarkAndExpandOverlap(t *testing.T) {
	doc := xcDoc(t, 40)
	first, last := 15, 25
	src := &listSrc{snap: &listSnap{items: []Item{xcWindowItem(1, doc, &first, &last)}}}
	l := NewList(src, port.FontSpec{Family: "mono", Size: 14}) // lineH = 21 (odd)
	t.Cleanup(l.Close)
	h := &nopHost{}
	l.OnExpand = func(port.Host, ItemID, bool) {}
	l.Marks = func(ItemID, *TextItem) func(*buffer.Snapshot, int, int) []decor.Mark {
		return func(snap *buffer.Snapshot, _, _ int) []decor.Mark {
			off := snap.Text().LineStart(15)
			return []decor.Mark{{ID: "m1", From: off, To: off + 1}}
		}
	}
	l.Frame(h, port.FrameInfo{Now: time.Unix(1000, 0), Size: port.Point{X: 600, Y: 400}, Scale: 1}, &recCanvas{}, fakeShaper{W: 8})
	ed := l.EditorOf(1)
	if int(ed.commentW())%2 == 0 {
		t.Fatalf("premise: commentW()=%v is even; need odd lineH", ed.commentW())
	}
	_, painted := ed.PaintedRows()
	seam := port.Point{X: ed.commentW()/2 + 0.25, Y: painted[0].Y + painted[0].RowH/2}
	_, onExpand := ed.ExpandAt(seam)
	_, onMark := ed.MarkAt(seam)
	if onExpand && onMark {
		t.Fatalf("at seam %v (commentW=%v), both ExpandAt and MarkAt are true (xc=%+v)", seam, ed.commentW(), ed.xc.r[0])
	}
}

// 7. List.pointer triggers OnExpand on ▲/▼ without checking ev.Mods == 0 or
// ev.Button == ButtonPrimary (unlike commentbutton.btnPress which ignores
// modified clicks). Shift-click, Cmd-click, and middle/right clicks all expand.
func TestZZXCModifierOrNonPrimaryClickExpands(t *testing.T) {
	for _, tc := range []struct {
		name   string
		mods   port.Mods
		button port.PointerButton
	}{
		{"shift-click", port.ModShift, port.ButtonPrimary},
		{"cmd-click", port.ModCmd, port.ButtonPrimary},
		{"middle-click", 0, port.ButtonTertiary},
		{"right-click", 0, port.ButtonSecondary},
	} {
		t.Run(tc.name, func(t *testing.T) {
			doc := xcDoc(t, 40)
			first, last := 15, 25
			x := newListHarness(t, xcWindowItem(1, doc, &first, &last))
			expanded := 0
			x.l.OnExpand = func(port.Host, ItemID, bool) { expanded++ }
			x.l.hook(x.l.EditorOf(1), 1, x.src.snap.items[0].Text)
			x.frame()

			up, ok := x.l.ExpandControl(1, true)
			if !ok {
				t.Fatal("premise: no ▲")
			}
			x.l.Event(x.h, port.PointerEvent{Kind: port.PointerPress, Pos: up, Mods: tc.mods, Button: tc.button, Clicks: 1})
			if expanded != 0 {
				t.Fatalf("%s on ▲ fired OnExpand (%d times)", tc.name, expanded)
			}
		})
	}
}
