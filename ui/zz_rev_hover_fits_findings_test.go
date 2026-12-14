package ui

// Reviewer findings for hover fits (86fc43657 over origin/editor).
// Every test in this file fails on the branch and names what a person meets.

import (
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
)

// SMALL: on a Scale-3 display in a short zoomed two-tab window whose file body
// starts at a fractional y, a hover whose row leaves exact room for one line
// (row height plus two border lines) is dropped and paints nothing, because
// paintHover computes by := body.Min.Y + top - bh left-to-right (losing 1 ULP
// across 128) and the leftover by < body.Min.Y check then rejects it even
// though n == 1 fit.
func TestZZRevHoverFitsExactFitDroppedByLeftoverBodyMinYCheck(t *testing.T) {
	r := newHovRig(t, hpFiles())
	r.showTab("b.go")
	r.showTab("a.go") // two tabs: tab strip + pane header
	th := r.w.th
	th.Code.Size = 26 // standard zoom level (default Space scales TabStrip/PaneHeader to 64, lh=39)
	r.w.SetTheme(th)
	// Scale 3 with 709 physical px tall -> Size.Y = float32(709)/3 (as backend/giosurface passes).
	// doLayout clamps TabStrip to (bottom-64)/2 = 60.166664, giving body.Min.Y = 124.166664 (< 128).
	const scale = float32(3)
	r.size = port.Point{X: 900, Y: float32(709) / scale}
	paintBoxAt(r, scale, "")

	ed := r.w.cur.ed
	if _, _, on := ed.StickyBand(); on {
		t.Fatal("premise: expected no sticky band")
	}
	lh := r.w.th.RowHeight(r.w.th.Code)
	line := max(1, r.w.th.Space.Divider)
	bh1 := lh + 2*line // exact room for a 1-line box
	off := strings.Index(hpSrc, "A()")
	top0, _, _, ok := ed.RowInView(off)
	if !ok {
		t.Fatal("premise: A() not in view")
	}
	// Scroll so A()'s row top is exactly bh1 below body.Min.Y (exact 1-line fit).
	ed.Event(r.h, port.ScrollEvent{Pos: port.Point{X: 100, Y: 10}, Delta: port.Point{Y: top0 - bh1}, Precise: true})
	paintBoxAt(r, scale, "")

	x, top, ok := ed.CharInView(off)
	body := r.w.fileRect()
	if !ok || top != bh1 {
		t.Fatalf("premise: CharInView top=%v ok=%v, want exact %v (body=%v)", top, ok, bh1, body)
	}
	p := port.Point{X: body.Min.X + x + 2, Y: body.Min.Y + top + 4}
	if !in(body, p) {
		t.Fatalf("premise: pointer %v not in body %v", p, body)
	}
	r.shownAt(p, hlText)
	b, _ := paintBoxAt(r, scale, "HV")
	if !b.ok || len(b.lines) != 1 || b.lines[0] != "func Helper() HVSIG" {
		t.Fatalf("exact 1-line fit (top=%v == bh=%v, body.Min.Y=%v) dropped: box=%+v (drawn=%v)",
			top, bh1, body.Min.Y, b, r.w.hov.drawn)
	}
}
