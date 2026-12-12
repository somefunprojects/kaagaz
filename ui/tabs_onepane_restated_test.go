package ui

import (
	"testing"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/view"
)

// Restated from TestZZOpsOnePaneThemeAndScaleChange (manager, 2026-12-04): the strip now
// follows Space.ItemHead, one row rule with the review headings. Theme, scale and code size changes keep the one-pane strip valid and pressable.
func TestOnePaneStripThemeAndScaleRestated(t *testing.T) {
	w, s := onePaneTabs(t, "a.go", "b.go")
	s.open("b.go")
	w.Run(s.h, CmdReviewPane)
	s.settle()

	r := newSizeRig(t, w)
	for _, th := range []view.Theme{view.DefaultTheme(false), view.DefaultTheme(true)} {
		w.SetTheme(th)
		for _, sc := range []float32{1, 2, 1.5} {
			r.scale = sc
			r.settle()
			sl := &w.lay.strips[w.kside]
			if sl.tabs.Dy() != w.th.Space.ItemHead {
				t.Fatalf("scale %v: strip height %v != ItemHead %v", sc, sl.tabs.Dy(), w.th.Space.ItemHead)
			}
			// Click a.go in the strip via r.driver() or surface coordinates.
			var pA, pR port.Point
			for _, tp := range sl.tabStrip.Tabs {
				p := port.Point{X: sl.tabs.Min.X + tp.Name.X + tp.Name.W/2, Y: sl.tabs.Min.Y + sl.tabs.Dy()/2}
				switch sl.tabSpecs[tp.Of].Name {
				case "a.go":
					pA = p
				case "Review":
					pR = p
				}
			}
			r.driver().Click(pA, 1)
			r.settle()
			if w.cur.path != "a.go" {
				t.Fatalf("scale %v: press a.go failed", sc)
			}
			r.driver().Click(pR, 1)
			r.settle()
			if !w.reviewShown() {
				t.Fatalf("scale %v: press Review failed", sc)
			}
		}
	}
	// Code size change.
	r.zoomTo(24)
	if got := w.lay.strips[w.kside].tabs.Dy(); got != w.th.Space.ItemHead {
		t.Fatalf("after zoom 24: strip height %v != ItemHead %v", got, w.th.Space.ItemHead)
	}
}
