package view

import (
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
)

func hasGridBox(ed *Editor) bool {
	for _, b := range ed.boxes {
		if strings.HasPrefix(b.Key, "mdgrid:") {
			return true
		}
	}
	return false
}

// Promise: changing font family or display scale re-shapes and re-snaps grids.
// Editor.reshape does not clear grid.boxes, and the wrapW == -1 frame returns
// early before sweeping grid.used.
func TestZZHydTableStaleCacheOnThemeAndScale(t *testing.T) {
	t.Run("interface-family", func(t *testing.T) {
		r := newProse1bRig(t, gridSrc, 900, 800)
		r.settle()
		th := r.ed.Theme
		th.Interface.Family = "Inter"
		r.ed.SetTheme(th)
		r.settle()
		for text, fonts := range r.shaper.seen {
			if strings.Contains(text, "Toolkit") {
				for _, f := range fonts {
					if f.Family == "Inter" {
						return
					}
				}
			}
		}
		t.Fatal("grid kept stale Go layout after Theme.Interface.Family changed to Inter")
	})

	t.Run("display-scale", func(t *testing.T) {
		r := newProse1bRig(t, gridSrc, 900, 800)
		r.settle()
		for range 2 {
			r.ed.Frame(r.host, port.FrameInfo{Size: r.size, Scale: 2, Now: time.Unix(2, 0)}, &colorCanvas{}, r.shaper)
		}
		var gb *gridBox
		for _, b := range r.ed.grid.boxes {
			if b != nil {
				gb = b
			}
		}
		wantH := r.ed.snapPx(r.ed.lineH/2) + max(1, r.ed.Theme.Space.Unit)
		for _, n := range gb.rowN {
			wantH += float32(n) * r.ed.lineH
		}
		if gb.h != wantH {
			t.Fatalf("after Scale 1->2, grid height = %v, want %v", gb.h, wantH)
		}
	})
}
