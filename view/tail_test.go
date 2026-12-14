package view

import (
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/view/decor"
)

func TestTailPaintOrderClickCopyAndWrap(t *testing.T) {
	x := newSticky(t, stickySrc())
	blameText := "A. Author, 3 days ago · fix gate retry"
	x.ed.Decor = func(snap *buffer.Snapshot, from, to int) []decor.Span {
		ls := snap.Text().LineStart(lnF)
		le := snap.Text().LineEnd(lnF)
		if le < from || ls > to {
			return nil
		}
		return []decor.Span{{From: le, To: le, Tail: blameText}}
	}
	x.ed.OnComment = func(port.Host, TextView, int, int) {}
	x.goTo(x.ed.text.LineStart(lnF))
	x.frame()

	// Fold F so both fold pill and blame Tail share the line (plus gutter comment button).
	if !x.ed.Fold() {
		t.Fatal("Fold did nothing")
	}
	// Hover line lnF so the comment "+" button also paints in the gutter.
	y := x.ed.lineTop(lnF) + 5
	x.ed.Event(x.host, port.PointerEvent{Kind: port.PointerMove, Pos: port.Point{X: x.ed.contentLeft() + 10, Y: y}})
	c := x.frame()

	var foldX, blameX float32 = -1, -1
	wantFold := foldTail(endF - lnF)
	for _, g := range c.glyphs {
		txt := g.text[g.from:g.to]
		switch txt {
		case wantFold:
			foldX = g.origin.X
		case blameText:
			blameX = g.origin.X
		}
	}
	if foldX < 0 || blameX < 0 {
		t.Fatalf("expected both fold pill (%v) and blame tail (%v) painted", foldX, blameX)
	}
	if !(foldX < blameX) {
		t.Fatalf("expected fold pill (x=%.1f) before blame tail (x=%.1f)", foldX, blameX)
	}
	// Comment "+" button is in the left gutter, well left of the text and tails.
	if btnLine, btnAt, _, ok := x.ed.CommentButton(); !ok || btnLine != lnF || btnAt.X >= x.ed.contentLeft() {
		t.Fatalf("comment button: line=%d at=%v ok=%v contentLeft=%.1f", btnLine, btnAt, ok, x.ed.contentLeft())
	}

	// Clicking directly on the blame Tail lands the caret at line end.
	x.goTo(x.ed.text.LineStart(lnF))
	x.frame()
	x.ed.Event(x.host, port.PointerEvent{Kind: port.PointerPress, Pos: port.Point{X: blameX + 10, Y: y}, Clicks: 1})
	x.release()
	if got, want := x.ed.Selections().Main().Head, x.ed.text.LineEnd(lnF); got != want {
		t.Fatalf("click on tail landed at %d, want line end %d", got, want)
	}
	if _, _, ok := x.ed.CharAt(port.Point{X: blameX + 10, Y: y}); ok {
		t.Fatal("CharAt should find no character on Tail")
	}

	// Select line and copy: Tail text is never in buffer or copied text.
	x.ed.SetSelection(x.ed.text.LineStart(lnF), x.ed.text.LineEnd(lnF))
	if _, err := x.ed.Exec(x.host, "clipboard.copy", Args{}); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(x.host.clip, blameText) || strings.Contains(x.ed.Text(), blameText) {
		t.Fatalf("tail leaked into clipboard %q or buffer", x.host.clip)
	}
	if strings.Contains(x.ed.Text(), wantFold) {
		t.Fatal("fold pill leaked into buffer")
	}

	// Soft wrap: Tail paints on last visual row and adds no extra row.
	if !x.ed.Unfold() {
		t.Fatal("Unfold failed")
	}
	longLine := "package main\n" + strings.Repeat("word ", 40) + "\nnext\n"
	x2 := newHarness(t, longLine)
	x2.ed.Wrap = true
	x2.frame()
	rowsBefore := x2.ed.heights().Total()
	x2.ed.Decor = func(snap *buffer.Snapshot, from, to int) []decor.Span {
		le := snap.Text().LineEnd(1)
		return []decor.Span{{From: le, To: le, Tail: blameText}}
	}
	c2 := x2.frame()
	if got := x2.ed.heights().Total(); got != rowsBefore {
		t.Fatalf("tail changed wrapped height: before=%v after=%v", rowsBefore, got)
	}
	foundWrapTail := false
	for _, g := range c2.glyphs {
		if g.text[g.from:g.to] == blameText {
			foundWrapTail = true
			break
		}
	}
	if !foundWrapTail {
		t.Fatal("tail not painted on wrapped line's last row")
	}
}
