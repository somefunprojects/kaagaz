package view

import (
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/buffer"
)

// SMALL: List.scrollTo's read-back carry (ed.innerY() <= from -> scrollTo(idx+1, 0))
// assumes any non-advancing setInner means the editor hit an end-of-item clamp.
// Because Editor.anchor.dy is a float32 (ULP = 2 Units = 1/32 px at 2^18 = 262,144 px),
// a 1-Unit downward wheel at 262,144 px inside a 270,000 px Box (or RowBlock)
// rounds back to from in float32; scrollTo misreads ed.innerY() == from as an
// end clamp and jumps ~7,856 px straight past the rest of the item into item 3.
// On editor, anchorID stays in item 2 (no jump).
func TestZZScrollLockFixR2NeonTallBoxOneUnitCarryJump(t *testing.T) {
	doc := newDoc(t, "line0\n")
	doc2 := newDoc(t, lines(20, "below"))
	src := &listSrc{snap: &listSnap{items: []Item{
		docTo(2, doc, "a.go", 0, -1),
		headItem(3, HeadFile, HeadCell{Role: CellPath, Text: "b.go"}),
		docTo(4, doc2, "b.go", 0, -1),
	}}}
	l := NewList(src, port.FontSpec{Family: "mono", Size: 12})
	l.Boxes = func(id ItemID, it *TextItem) func(snap *buffer.Snapshot, width float32) []Box {
		if id != 2 {
			return nil
		}
		return func(snap *buffer.Snapshot, width float32) []Box {
			return []Box{{Key: "tall", At: 0, Height: 270000}}
		}
	}
	t.Cleanup(l.Close)
	x := &listHarness{t: t, l: l, src: src, h: &nopHost{}, now: time.Unix(1000, 0), W: 600, H: 200}
	x.frame()

	at := ToUnits(262144)
	x.l.ScrollToItemAt(2, at)
	x.frame()
	if x.l.anchorID != 2 || x.l.inner(x.l.snap.Item(0)) != at {
		t.Fatalf("premise: anchor=%d inner=%v want item 2 at %v",
			x.l.anchorID, x.l.inner(x.l.snap.Item(x.l.place(x.l.anchorID))).Px(), at.Px())
	}

	// 1-Unit (1/64 px) downward wheel with ~7,856 px of item 2 still remaining below.
	x.wheel(1.0 / UnitsPerPx)
	if x.l.anchorID != 2 {
		t.Fatalf("1-Unit wheel at 262,144 px inside 270,000 px box jumped ~7,856 px to item %d (inner=%v px)",
			x.l.anchorID, x.l.inner(x.l.snap.Item(x.l.place(x.l.anchorID))).Px())
	}
}
