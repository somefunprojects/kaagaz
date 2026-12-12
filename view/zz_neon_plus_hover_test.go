package view

import (
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/backend/textsurface"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/buffer"
)

// On a line that already has a comment mark, the comment cell is split: the
// mark owns the left half [0, commentW/2) and the + owns the right half
// [commentW/2, commentW). Because Editor.Frame clears e.drawn in frameMarks
// before calling btnWant(), inBtnCol's MarkAt check always sees an empty
// e.drawn during painting, so hovering the mark itself falsely sets
// CommentButtonHot() == true (making the pane advertise "Comment on selection"
// while the pointer is on the mark, where a click toggles that comment's box).
func TestZZNeonPlusMarkHoverReportsButtonHot(t *testing.T) {
	x := newBtnRig(t, "one\ntwo\nthree\nfour\n", true) // line 1 has mark "c1"
	markPt := port.Point{X: 4, Y: 1*21 + 10}           // left half [0, 10.5): on the mark, not the +
	x.send(port.PointerMove, markPt, 0)
	x.frame()

	if id, ok := x.ed.MarkAt(markPt); !ok || id != "c1" {
		t.Fatalf("premise: MarkAt(%v) = %q, %v; want c1", markPt, id, ok)
	}
	if _, ok := x.ed.CommentButtonAt(markPt); ok {
		t.Fatalf("premise: CommentButtonAt(%v) should be false on the mark", markPt)
	}
	if x.ed.CommentButtonHot() {
		t.Fatalf("CommentButtonHot() = true while pointer is on comment mark at %v (outside + rect %+v)", markPt, x.ed.btn.rect)
	}
}

// On a wrapped line (2+ visual rows), the + is painted only beside the first
// visual row (row 0). Hovering the blank gutter cell beside continuation row 1
// is not on the +, yet btnWant only checks lineAt + inBtnCol and sets hot=true,
// so CommentButtonHot() is true while the pointer is over blank gutter below +.
func TestZZNeonPlusWrappedContinuationGutterReportsButtonHot(t *testing.T) {
	doc := NewDocument("one\n"+"aaaaaaaaaa bbbbbbbbbb cccccccccc dddddddddd\n"+"three\n", buffer.Options{})
	t.Cleanup(doc.Close)
	ed := NewEditor(doc, port.FontSpec{Family: "Go Mono", Weight: 400, Size: 14})
	ed.NoStats, ed.NoStatus, ed.Wrap = true, true, true
	ed.OnComment = func(port.Host, TextView, int, int) {}
	sf := textsurface.New(ed, textsurface.Options{Cols: 24, Rows: 8})
	now := time.Unix(1000, 0)
	sf.Frame(now)

	_, lines := ed.PaintedRows()
	var pl PaintedLine
	for _, l := range lines {
		if l.Line == 1 {
			pl = l
		}
	}
	if pl.Rows < 2 {
		t.Fatalf("premise: line 1 wrapped to %d rows, want >= 2", pl.Rows)
	}
	// Point in the comment cell beside row 1 (second visual row), where no + is painted.
	row1Gutter := port.Point{X: 10, Y: pl.Y + pl.RowH + pl.RowH/2}
	sf.Send(port.PointerEvent{Kind: port.PointerMove, Pos: row1Gutter})
	now = now.Add(time.Second)
	sf.Frame(now)

	_, at, _, ok := ed.CommentButton()
	if !ok {
		t.Fatal("premise: + not painted on wrapped line 1")
	}
	if at.Y >= pl.Y+pl.RowH {
		t.Fatalf("premise: + painted at y=%v, not on row 0 [%v, %v)", at.Y, pl.Y, pl.Y+pl.RowH)
	}
	if ed.CommentButtonHot() {
		t.Fatalf("CommentButtonHot() = true while pointer is on blank gutter of wrapped row 1 at %v (+ is on row 0 at %v)", row1Gutter, at)
	}
}

// Moving the pointer onto a header in a List (when ptrEd is 0 — fresh list, or
// after PointerGone cleared ptrEd) and then scrolling a text item under the
// still pointer leaves no + shown, because List.Frame gates rehover on ptrEd != 0.
func TestZZNeonPlusScrollFromHeaderShowsButton(t *testing.T) {
	doc := NewDocument("line0\nline1\nline2\nline3\nline4\nline5\nline6\nline7\nline8\nline9\nline10\nline11\n", buffer.Options{})
	t.Cleanup(doc.Close)
	src := &staticSrc{snap: &staticSnap{items: []Item{
		{ID: 1, Kind: Header, Head: &HeadRow{Kind: HeadFile, Cells: []HeadCell{{Text: "a.go"}}}},
		{ID: 2, Kind: Header, Head: &HeadRow{Kind: HeadItem, Cells: []HeadCell{{Text: "item 1"}}}},
		{ID: 3, Kind: TextWindow, EstLines: 12, Text: &TextItem{Doc: doc, Path: "a.go"}},
	}}}
	l := NewList(src, port.FontSpec{Family: "Go Mono", Weight: 400, Size: 14})
	t.Cleanup(l.Close)
	l.OnComment = func(ItemID, *TextItem) CommentHandler {
		return func(port.Host, TextView, int, int) {}
	}
	sf := textsurface.New(l, textsurface.Options{Cols: 40, Rows: 6})
	now := time.Unix(1000, 0)
	sf.Frame(now)

	// Hover over the first header (never hovering a text item first).
	hr, ok := l.ItemRect(1)
	if !ok {
		t.Fatal("premise: header 1 not painted")
	}
	p := port.Point{X: 120, Y: (hr.Min.Y + hr.Max.Y) / 2}
	sf.Send(port.PointerEvent{Kind: port.PointerMove, Pos: p})
	now = now.Add(time.Second)
	sf.Frame(now)
	if _, _, _, _, shown := l.CommentButton(); shown {
		t.Fatal("premise: + shown on header")
	}

	// Scroll down so text item 3 moves under the still pointer p.
	sf.Send(port.ScrollEvent{Pos: p, Delta: port.Point{Y: 120}})
	now = now.Add(time.Second)
	sf.Frame(now)
	sf.Frame(now.Add(time.Second))

	uid, _, _, over := l.TextAt(p)
	if !over || uid != 3 {
		t.Fatalf("premise: pointer %v not over text item 3 after scroll (over=%v id=%d)", p, over, uid)
	}
	if _, _, _, _, shown := l.CommentButton(); !shown {
		t.Fatalf("after scrolling text item 3 under pointer that entered on a header, no + is shown")
	}
}

type staticSrc struct{ snap *staticSnap }

func (s *staticSrc) Snapshot() SourceSnapshot { return s.snap }

type staticSnap struct{ items []Item }

func (s *staticSnap) Rev() uint64     { return 1 }
func (s *staticSnap) Len() int        { return len(s.items) }
func (s *staticSnap) Item(i int) Item { return s.items[i] }
