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

// TestZZRevMdTabBoxChangeAboveScrollTop tests that when the anchor item in
// view.List is scrolled past its Markdown table so the table box lies above
// the viewport, removing or adding that table box keeps the visible bottom
// lines of the anchor item and the top of the next item in place on that
// frame (List.Frame computes y = -l.inner(first) before ed.syncBoxes(W),
// leaving y stale by +-boxH; when total <= H after a fold above, invalidations
// is 0 so the clipped/blanked or gapped frame sticks).
func TestZZRevMdTabBoxChangeAboveScrollTop(t *testing.T) {
	var b strings.Builder
	b.WriteString("# Title\n\n| name | size |\n|---|---|\n| one | 1 |\n| two | 2 |\n| three | 3 |\n| four | 4 |\n\n")
	for k := range 20 {
		fmt.Fprintf(&b, "tail line %02d\n", k)
	}
	text := b.String() // table on lines 2..7, tail on lines 9..28 (29 lines)

	st0 := &mdRevItem{win: Window{First: 0, Last: 28}}
	d0 := NewDocument(text, buffer.Options{})
	d0.Path = "a.md"
	d1 := NewDocument("second item line 0\nsecond item line 1\n", buffer.Options{})
	d1.Path = "b.txt"
	dTop := NewDocument("top item\n", buffer.Options{})
	dTop.Path = "top.txt"

	topItem := Item{ID: 5, Kind: TextWindow, EstLines: 1, Text: &TextItem{Doc: dTop, Path: "top.txt"}}
	item10 := Item{ID: 10, Kind: TextWindow, EstLines: 29, Text: &TextItem{Doc: d0, Path: "a.md",
		Window:  func(*buffer.Snapshot) (Window, bool) { return st0.win, true },
		Decor:   func(_ *buffer.Snapshot, _, _ int) []decor.Span { return st0.decs },
		Loading: func(*buffer.Snapshot, int, int) bool { return st0.loading },
	}}
	item20 := Item{ID: 20, Kind: TextWindow, EstLines: 2, Text: &TextItem{Doc: d1, Path: "b.txt"}}

	src := &listSrc{snap: &listSnap{items: []Item{topItem, item10, item20}}}
	l := NewList(src, port.FontSpec{Family: "mono", Size: 12})
	l.Tables, l.Wrap = true, true
	t.Cleanup(l.Close)
	h := &nopHost{}
	H := float32(700) // taller than item10+item20 once topItem is folded (total <= H)
	frame := func() {
		h.invalidations = 0
		l.Frame(h, port.FrameInfo{Now: time.Unix(1000, 0), Size: port.Point{X: 600, Y: H}, Scale: 1}, &recCanvas{}, fakeShaper{W: 8})
	}
	settle := func() {
		for range 10 {
			frame()
			if h.invalidations == 0 {
				break
			}
		}
	}
	settle()
	ed0 := l.EditorOf(10)
	if len(ed0.boxes) != 1 || ed0.boxes[0].Key != "mdgrid:2" {
		t.Fatalf("premise: want mdgrid:2, got %+v", ed0.boxes)
	}
	bh := ed0.boxes[0].Height

	// Fold topItem (as ticking does) and scroll into item 10 so line 26 is at
	// the top of the viewport (54 px of item 10 visible, 103 px table box above).
	topFolded := topItem
	topFolded.Folded = true
	src.snap = &listSnap{items: []Item{topFolded, item10, item20}}
	settle()
	l.scrollTo(1, ed0.heights().RowTop(26, 0))
	settle()

	visOf := func(id ItemID) (visItem, bool) {
		for _, v := range l.vis {
			if v.id == id {
				return v, true
			}
		}
		return visItem{}, false
	}
	v10Before, ok1 := visOf(10)
	v20Before, ok2 := visOf(20)
	if !ok1 || !ok2 || !v10Before.text || v20Before.top <= 0 {
		t.Fatalf("premise: want item 10 visible above item 20, got v10=%+v v20=%+v", v10Before, v20Before)
	}

	t.Run("BoxDisappearsAboveScrollTop", func(t *testing.T) {
		st0.decs = []decor.Span{lineSpan(d0, 5, 5, decor.Span{LineBg: 0x10203040, Bar: 0x102030ff, Tick: decor.TickChange})}
		frame()
		v10After, _ := visOf(10)
		v20After, _ := visOf(20)
		if !v10After.text || v20After.top != v20Before.top {
			t.Fatalf("table box (h=%v) disappeared above scroll top: item 10 vis=%+v (text=%v), item 20 jumped from y=%v to y=%v, invalidations=%d",
				bh, v10After, v10After.text, v20Before.top, v20After.top, h.invalidations)
		}
	})

	t.Run("BoxAppearsAboveScrollTop", func(t *testing.T) {
		// Settle in the boxless state first (line 26 still at y=0, item 20 at v20Before.top).
		frame()
		v20Base, _ := visOf(20)
		st0.decs = nil
		frame()
		v20After, _ := visOf(20)
		if v20After.top != v20Base.top {
			t.Fatalf("table box (h=%v) appeared above scroll top: item 20 jumped from y=%v to y=%v (gap=%v), invalidations=%d",
				bh, v20Base.top, v20After.top, v20After.top-v20Base.top, h.invalidations)
		}
	})
}
