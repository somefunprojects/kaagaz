package view

import (
	"testing"

	"github.com/somefunprojects/kaagaz/port"
)

// SMALL: in Prose Mode with soft wrap toggled off (view.toggleWrap) and the
// pane scrolled horizontally right over a wide diagram line, textEnd moves
// left of the card/gutter while paintProseBlockDecor only checks
// bx > textEnd+pad && bx+bw <= cardR (not bx >= cardL+pad). On a narrow pane
// (e.g. 160 px, where "mermaid" fit whole before) the wider "mermaid: not
// drawn" pill is painted past the left clip (gw) instead of skipped whole, so
// its left side is cut off.
func TestZZMermaidBadgeUnwrappedScrollXNotCut(t *testing.T) {
	src := "```mermaid\ngraph TD; A[\"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa\"] --> B\n```\n"
	r := newProse1bRig(t, src, 160, 400)
	r.runCmd("view.toggleWrap", Args{})
	r.settle()
	r.ed.Event(r.host, port.ScrollEvent{
		Pos:   port.Point{X: 80, Y: 40},
		Delta: port.Point{X: 200},
	})
	c := r.settle()
	if r.ed.scrollX <= 0 {
		t.Fatalf("setup: expected horizontal scroll > 0, got %v", r.ed.scrollX)
	}
	y0 := r.ed.lineTop(0)
	y1 := y0 + r.ed.lineMetrics(0).rowH
	gw := r.ed.gutterW()
	cardL, cardR := r.ed.proseCardBounds(gw, r.size.X)
	for _, f := range c.fills {
		if f.col != r.ed.Theme.Tints.Pill || f.r.Min.Y < y0-0.5 || f.r.Max.Y > y1+0.5 {
			continue
		}
		if f.r.Min.X < cardL || f.r.Min.X < gw || f.r.Max.X > cardR {
			t.Fatalf("narrow unwrapped scrolled pane painted cut mermaid badge pill [%v, %v] outside card [%v, %v] (gw=%v, scrollX=%v); want badge skipped whole",
				f.r.Min.X, f.r.Max.X, cardL, cardR, gw, r.ed.scrollX)
		}
	}
}
