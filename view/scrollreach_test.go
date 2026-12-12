package view

import (
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
)

// The scroll lock of 2026-12-11 (owner: "a scroll can lock me from
// scrolling down during review even when there are items below"): a step
// that asked for a place the item's editor would not take was clamped back
// every time. Promise: wheeling in steps of any size, sub-row ones
// included, reaches the end and comes back, every step moving the view by
// exactly the step short of either end (no jump, no row skipped).

// docTo is a text item showing lines first..last of doc; last < 0 is the
// document's last line, as it is now.
func docTo(id ItemID, doc *Document, path string, first, last int) Item {
	return Item{ID: id, Kind: TextWindow, EstLines: 10, Text: &TextItem{Doc: doc, Path: path,
		Window: func(s *buffer.Snapshot) (Window, bool) {
			l := last
			if l < 0 {
				l = s.Text().LineCount() - 1
			}
			return Window{First: first, Last: l}, true
		}}}
}

func newDoc(t *testing.T, text string) *Document {
	d := NewDocument(text, buffer.Options{})
	t.Cleanup(d.Close)
	return d
}

func folded(it Item) Item { it.Folded = true; return it }

func foldedHead(id ItemID, path string) Item {
	h := headItem(id, HeadFile, HeadCell{Role: CellPath, Text: path})
	h.Head.Folded = true
	return h
}

// pos is the view's top in the list, Units.
func (x *listHarness) pos() Units {
	ai := x.l.place(x.l.anchorID)
	return x.l.syncHeights().prefix(ai) + x.l.inner(x.l.snap.Item(ai))
}

func (x *listHarness) wheel(px float32) {
	x.l.Event(x.h, port.ScrollEvent{Pos: port.Point{X: 50, Y: 50}, Delta: port.Point{Y: px}})
	x.frame()
}

// atEnd: the anchor is in the last item with rows, its last row at the top
// or above (the List's end clamp).
func (x *listHarness) atEnd() bool {
	last := x.l.snap.Len() - 1
	for last > 0 && x.l.snap.Item(last).Folded {
		last--
	}
	it := x.l.snap.Item(last)
	return x.l.anchorID == it.ID && x.l.inner(it) >= max(0, x.l.height(it)-ToUnits(float64(x.l.lineH)))
}

// walk wheels by step to the end, then by -step back to the top: every
// wheel short of an end moves the view by exactly the step.
func (x *listHarness) walk(what string, step float32) {
	x.t.Helper()
	u := ToUnits(float64(step))
	for i := 0; ; i++ {
		if i > 20000 {
			x.t.Fatalf("%s, %vpx down: not at the end after %d wheels", what, step, i)
		}
		before, bid := x.pos(), x.l.anchorID
		x.wheel(step)
		after := x.pos()
		if after-before == u {
			continue
		}
		if x.atEnd() && after-before <= u && after >= before {
			break
		}
		x.t.Fatalf("%s, %vpx down, wheel %d: moved %v px (item %d at %v -> item %d at %v), not %v; painted:\n%s",
			what, step, i, (after - before).Px(), bid, before.Px(), x.l.anchorID, after.Px(), step, strings.Join(x.l.Dump(), "\n"))
	}
	for i := 0; ; i++ {
		if i > 20000 {
			x.t.Fatalf("%s, %vpx up: not at the top after %d wheels", what, step, i)
		}
		before, bid := x.pos(), x.l.anchorID
		if before == 0 {
			break
		}
		x.wheel(-step)
		after := x.pos()
		if before-after == u || after == 0 && before < u {
			continue
		}
		x.t.Fatalf("%s, %vpx up, wheel %d: moved %v px (item %d at %v -> item %d at %v), not -%v; painted:\n%s",
			what, step, i, (after - before).Px(), bid, before.Px(), x.l.anchorID, after.Px(), step, strings.Join(x.l.Dump(), "\n"))
	}
}

func (x *listHarness) steps() []float32 {
	return []float32{1, 7, x.l.lineH - 1, x.l.lineH + 3}
}

func reachCases(t *testing.T) map[string][]Item {
	t.Helper()
	tail := func(id ItemID) []Item {
		return []Item{
			headItem(id, HeadFile, HeadCell{Role: CellPath, Text: "z.go"}),
			docTo(id+1, newDoc(t, lines(12, "below")), "z.go", 0, 11),
		}
	}
	callOrder := newDoc(t, lines(40, "fn"))
	return map[string][]Item{
		"to doc end": append([]Item{
			headItem(1, HeadFile, HeadCell{Role: CellPath, Text: "a.go"}),
			docTo(2, newDoc(t, lines(14, "line")), "a.go", 0, -1),
		}, tail(10)...),
		"doc's last line not empty": append([]Item{
			docTo(2, newDoc(t, strings.TrimSuffix(lines(14, "line"), "\n")), "a.go", 0, -1),
		}, tail(10)...),
		"folded item below": append([]Item{
			docTo(2, newDoc(t, lines(14, "line")), "a.go", 0, -1),
			folded(docTo(3, newDoc(t, lines(9, "hid")), "a.go", 0, -1)),
		}, tail(10)...),
		"folded section below": append([]Item{
			docTo(2, newDoc(t, lines(14, "line")), "a.go", 0, -1),
			foldedHead(3, "b.go"),
			folded(docTo(4, newDoc(t, lines(9, "hid")), "b.go", 0, -1)),
			folded(docTo(5, newDoc(t, lines(9, "hid")), "b.go", 0, -1)),
		}, tail(10)...),
		"not at doc end, folded head follows": append([]Item{
			docTo(2, newDoc(t, lines(40, "line")), "a.go", 0, 13),
			foldedHead(3, "b.go"),
			folded(docTo(4, newDoc(t, lines(9, "hid")), "b.go", 0, -1)),
		}, tail(10)...),
		"folded section is the end": {
			headItem(1, HeadFile, HeadCell{Role: CellPath, Text: "a.go"}),
			docTo(2, newDoc(t, lines(14, "line")), "a.go", 0, -1),
			foldedHead(3, "b.go"),
			folded(docTo(4, newDoc(t, lines(9, "hid")), "b.go", 0, -1)),
		},
		"call order, one file in pieces": append([]Item{
			headItem(1, HeadFile, HeadCell{Role: CellPath, Text: "c.go"}),
			docTo(2, callOrder, "c.go", 30, -1),
			headItem(3, HeadFile, HeadCell{Role: CellPath, Text: "c.go"}),
			docTo(4, callOrder, "c.go", 0, 7),
			headItem(5, HeadFile, HeadCell{Role: CellPath, Text: "c.go"}),
			docTo(6, callOrder, "c.go", 15, 21),
			docTo(7, callOrder, "c.go", 35, -1),
		}, tail(10)...),
		"one-row and empty windows at doc end": append([]Item{
			docTo(2, newDoc(t, "x"), "a.go", 0, -1),
			docTo(3, newDoc(t, ""), "b.go", 0, -1),
			docTo(4, newDoc(t, "y\n"), "c.go", 1, -1), // the empty line after the final newline alone
			docTo(5, newDoc(t, "x"), "d.go", 0, -1),
		}, tail(10)...),
	}
}

func TestScrollReachWalks(t *testing.T) {
	for name, items := range reachCases(t) {
		t.Run(name, func(t *testing.T) {
			x := newListHarness(t, items...)
			x.H = 120
			x.frame()
			for _, step := range x.steps() {
				x.walk(name, step)
			}
		})
	}
}

// a doc whose last line is a long wrapped one: a row is a visual row
func TestScrollReachWrappedLastLine(t *testing.T) {
	doc := newDoc(t, "a\nb\n"+strings.Repeat("word ", 120))
	src := &listSrc{snap: &listSnap{items: append([]Item{
		docTo(2, doc, "a.go", 0, -1),
	}, headItem(10, HeadFile, HeadCell{Role: CellPath, Text: "z.go"}),
		docTo(11, newDoc(t, lines(12, "below")), "z.go", 0, 11))}}
	l := NewList(src, port.FontSpec{Family: "mono", Size: 12})
	l.Wrap = true
	t.Cleanup(l.Close)
	x := &listHarness{t: t, l: l, src: src, h: &nopHost{}, now: time.Unix(1000, 0), W: 300, H: 120}
	x.frame()
	if h := x.l.height(x.l.snap.Item(0)); h < 6*ToUnits(float64(x.l.lineH)) {
		t.Fatalf("the long line is not wrapped: item height %v, lineH %v", h.Px(), x.l.lineH)
	}
	for _, step := range x.steps() {
		x.walk("wrapped last line", step)
	}
}

// at an item's reach (its last Unit, the doc's last row at the top):
// ScrollToItemAt lands there, and a reload, a pane resize or the item
// folding leaves a List that wheels on to the end and back.
func TestScrollReachAtTheReach(t *testing.T) {
	mk := func(t *testing.T) (*listHarness, *Document) {
		doc := newDoc(t, lines(14, "line"))
		x := newListHarness(t,
			headItem(1, HeadFile, HeadCell{Role: CellPath, Text: "a.go"}),
			docTo(2, doc, "a.go", 0, -1),
			headItem(3, HeadFile, HeadCell{Role: CellPath, Text: "z.go"}),
			docTo(4, newDoc(t, lines(12, "below")), "z.go", 0, 11),
		)
		x.H = 120
		x.frame()
		h := x.l.height(x.l.snap.Item(1))
		for _, back := range []Units{1, 3 * UnitsPerPx} {
			x.l.ScrollToItemAt(2, h-back)
			x.frame()
			if x.l.anchorID != 2 || x.l.inner(x.l.snap.Item(1)) != h-back {
				t.Fatalf("ScrollToItemAt(2, %v): item %d at %v", (h - back).Px(), x.l.anchorID, x.l.inner(x.l.snap.Item(x.l.place(x.l.anchorID))).Px())
			}
		}
		return x, doc
	}
	t.Run("reload", func(t *testing.T) {
		x, doc := mk(t)
		snap := doc.Buf.Snapshot()
		cs, err := change.New(snap.Text().Len(), change.Replace{Start: 0, End: snap.Text().Len(), Text: lines(16, "reloaded")})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := doc.Buf.Apply(buffer.Tx{Actor: Agent, Base: snap.Rev(), Changes: cs}); err != nil {
			t.Fatal(err)
		}
		x.frame()
		for _, step := range x.steps() {
			x.walk("reload at the reach", step)
		}
	})
	t.Run("resize", func(t *testing.T) {
		x, _ := mk(t)
		x.H = 70
		x.frame()
		for _, step := range x.steps() {
			x.walk("resize at the reach", step)
		}
	})
	t.Run("fold", func(t *testing.T) {
		x, _ := mk(t)
		items := append([]Item(nil), x.src.snap.items...)
		items[1] = folded(items[1])
		items[0].Head = &HeadRow{Kind: HeadFile, Folded: true, Cells: items[0].Head.Cells}
		x.src.snap = &listSnap{items: items}
		x.frame()
		for _, step := range x.steps() {
			x.walk("fold at the reach", step)
		}
	})
}
