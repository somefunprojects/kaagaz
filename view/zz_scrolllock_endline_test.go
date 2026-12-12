package view

import (
	"fmt"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/buffer"
)

// Scroll-lock hunt (owner, 2026-12-11: "There is some case where a scroll
// can lock me from scrolling down during review even when there are items
// below"). Property: wheeling down reaches the last item's last row.
//
// The case: a text item whose window runs to its document's last line (a
// review excerpt of a change near the end of a file: the empty line after
// the final newline is in the window) and is taller than the view, with
// items below it. Wheel down in steps shorter than a row (a trackpad's).
// The List lets the view's top rest anywhere in an item, up to its height
// less one Unit (scrollTo, Editor.setInner: bot-top-1), and crosses into
// the next item only when the step takes dy past the item's height. But
// Editor.setScrollU clamps to maxScroll, the top of the document's last row
// (viewport.go MaxScroll): when that row is the window's last, the view
// cannot go further into the item than its height less that row. There a
// wheel of less than a row asks for dy < height, stays in the item, and is
// clamped back to where it was: every small wheel moves nothing, and the
// items below are never reached.
func TestZZScrollLockWindowToDocEndSmallWheel(t *testing.T) {
	text := lines(40, "line") // 40 lines and the empty line 40 after the final newline
	doc := NewDocument(text, buffer.Options{})
	t.Cleanup(doc.Close)
	last := doc.Buf.Snapshot().Text().LineCount() - 1 // 40: the empty last line
	below := NewDocument(lines(30, "below"), buffer.Options{})
	t.Cleanup(below.Close)
	x := newListHarness(t,
		headItem(1, HeadFile, HeadCell{Role: CellPath, Text: "a.go"}),
		Item{ID: 2, Kind: TextWindow, EstLines: last + 1, Text: &TextItem{Doc: doc, Path: "a.go",
			Window: func(*buffer.Snapshot) (Window, bool) { return Window{First: 0, Last: last}, true }}},
		headItem(3, HeadFile, HeadCell{Role: CellPath, Text: "b.go"}),
		Item{ID: 4, Kind: TextWindow, EstLines: 30, Text: &TextItem{Doc: below, Path: "b.go",
			Window: func(*buffer.Snapshot) (Window, bool) { return Window{First: 0, Last: 29}, true }}},
	)
	x.H = 200
	x.frame()
	// item 4 (30 rows) is taller than the view: its last row is the end
	shown := func(id ItemID) bool {
		for _, v := range x.l.vis {
			if v.id == id && v.top+v.h <= x.H+0.5 {
				return true
			}
		}
		return false
	}
	const step = 7 // px: less than a row (lineH), as a trackpad sends
	still := 0
	for i := range 2000 {
		if shown(4) {
			return
		}
		aid, ady := x.l.anchorID, x.l.inner(x.l.snap.Item(x.l.place(x.l.anchorID)))
		x.l.Event(x.h, port.ScrollEvent{Pos: port.Point{X: 50, Y: 50}, Delta: port.Point{Y: step}})
		x.frame()
		nid, ndy := x.l.anchorID, x.l.inner(x.l.snap.Item(x.l.place(x.l.anchorID)))
		if nid == aid && ndy == ady {
			if still++; still >= 3 {
				it := x.l.snap.Item(x.l.place(aid))
				t.Fatalf("wheel %d of %dpx moves nothing with item 4 below unseen: the top stays in item %d at %v of its %v (lineH %v); painted:\n%s",
					i, step, aid, ady.Px(), x.l.height(it).Px(), x.l.lineH, strings.Join(x.l.Dump(), "\n"))
			}
		} else {
			still = 0
		}
	}
	t.Fatal(fmt.Sprintf("item 4 never shown after 2000 wheels of %dpx", step))
}
