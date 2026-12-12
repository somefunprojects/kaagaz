package view

import (
	"testing"

	"github.com/somefunprojects/kaagaz/port"
)

// view/painted.go preserves aimSnap/aimLines across SetTheme -> reshape() so a
// press between a font-size/theme change and the next frame still targets what
// the screen shows. Yet reshape() zeroes e.lineH without clearing e.xc.r, so
// between SetTheme and the next frame:
//  1. ExpandHot() still returns true (from stale xc.r) while ExpandCount()
//     returns 0 (because lineH <= 0), so the hint says "· 0 more".
//  2. Pressing ▲ where it was painted fails ExpandAt (lineH <= 0) and does
//     not expand.
func TestZZXC2SetThemeBeforeFrameBreaksExpandControl(t *testing.T) {
	setup := func(t *testing.T) (*listHarness, port.Point, *int) {
		t.Helper()
		doc := xcDoc(t, 40)
		first, last := 15, 25
		x := newListHarness(t, xcWindowItem(1, doc, &first, &last))
		expanded := 0
		x.l.OnExpand = func(_ port.Host, _ ItemID, above bool) {
			expanded++
			if above {
				first = max(0, first-3)
			}
			x.l.Rewindow()
		}
		x.l.hook(x.l.EditorOf(1), 1, x.src.snap.items[0].Text)
		x.frame()

		up, ok := x.l.ExpandControl(1, true)
		if !ok {
			t.Fatal("premise: no ▲")
		}
		x.l.Event(x.h, port.PointerEvent{Kind: port.PointerMove, Pos: up})
		x.frame()

		th := DefaultTheme(true)
		th.Code = port.FontSpec{Family: "mono", Size: 18}
		x.l.SetTheme(th) // zeroes ed.lineH before the next frame
		return x, up, &expanded
	}

	t.Run("hot_with_zero_count", func(t *testing.T) {
		x, _, _ := setup(t)
		if _, count, hot := x.l.ExpandHotCount(); hot && count == 0 {
			t.Fatalf("after SetTheme before frame, ExpandHotCount() returned hot=true with count=0")
		}
	})

	t.Run("press_misses_expand", func(t *testing.T) {
		x, up, expanded := setup(t)
		x.l.Event(x.h, port.PointerEvent{Kind: port.PointerPress, Pos: up, Mods: 0, Button: port.ButtonPrimary, Clicks: 1})
		if *expanded == 0 {
			t.Fatalf("after SetTheme before frame, press on painted ▲ at %v did not fire OnExpand", up)
		}
	})
}
