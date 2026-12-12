//go:build scrolllockprobe

package view

// Probes of the scroll-lock hunt (run with -tags scrolllockprobe): static
// review-shaped lists (removed rows, comment boxes, tables, folds) and 300
// random sequences of box, block, window, fold, reload and jump changes all
// reached the end on editor aa97a4201. None had a window running to its
// document's last line: TestZZScrollLockWindowToDocEndSmallWheel.

import (
	"fmt"
	"math/rand"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/buffer"
)

// scroll-lock hunt (owner: "some case where a scroll can lock me from
// scrolling down during review even when there are items below").
// Property: after any setup, wheeling down reaches the last item's last row.

type slCard struct {
	text    string
	first   int // window
	last    int
	blocks  []RowBlock
	boxes   []slBox
	folded  bool
	tables  bool
	itemNum ItemID
}

type slBox struct {
	key   string
	line  int
	h     float32
	above bool
}

type slRig struct {
	t     *testing.T
	l     *List
	src   *listSrc
	h     *nopHost
	W, H  float32
	cards []*slCard
}

func newSLRig(t *testing.T, W, H float32, cards ...*slCard) *slRig {
	var items []Item
	byID := map[ItemID]*slCard{}
	for i, c := range cards {
		id := ItemID(100 * (i + 1))
		c.itemNum = id + 2
		byID[c.itemNum] = c
		items = append(items,
			Item{ID: id, Kind: Header, Card: id, Head: &HeadRow{Kind: HeadFile, Cells: []HeadCell{{Role: CellPath, Text: fmt.Sprintf("f%d.go", i)}}}},
			Item{ID: id + 1, Kind: Header, Card: id + 1, Head: &HeadRow{Kind: HeadItem, Cells: []HeadCell{{Role: CellMark, Mark: MarkOpen, Action: "mark"}, {Role: CellPlace, Text: fmt.Sprintf("func F%d", i)}}}},
		)
		d := NewDocument(c.text, buffer.Options{})
		d.Path = fmt.Sprintf("f%d.go", i)
		if c.tables {
			d.Path = fmt.Sprintf("f%d.md", i)
		}
		t.Cleanup(d.Close)
		cc := c
		items = append(items, Item{ID: c.itemNum, Kind: TextWindow, Card: id + 1, Folded: c.folded, EstLines: c.last - c.first + 1, Text: &TextItem{Doc: d, Path: d.Path,
			Window: func(*buffer.Snapshot) (Window, bool) {
				return Window{First: cc.first, Last: cc.last, Blocks: cc.blocks}, true
			}}})
	}
	src := &listSrc{snap: &listSnap{items: items}}
	l := NewList(src, port.FontSpec{Family: "mono", Size: 12})
	l.Tables, l.Wrap = true, true
	l.Boxes = func(id ItemID, it *TextItem) func(*buffer.Snapshot, float32) []Box {
		c := byID[id]
		if c == nil {
			return nil
		}
		return func(snap *buffer.Snapshot, _ float32) []Box {
			var out []Box
			for _, b := range c.boxes {
				out = append(out, Box{Key: b.key, At: snap.Text().LineStart(b.line), Height: b.h, Above: b.above,
					Paint: func(port.Canvas, port.Shaper, port.Rect, port.Rect) {}})
			}
			return out
		}
	}
	t.Cleanup(l.Close)
	r := &slRig{t: t, l: l, src: src, h: &nopHost{}, W: W, H: H, cards: cards}
	r.frame()
	return r
}

func (r *slRig) frame() {
	for range 6 {
		r.h.invalidations = 0
		r.l.Frame(r.h, port.FrameInfo{Now: time.Unix(1000, 0), Size: port.Point{X: r.W, Y: r.H}, Scale: 1}, &recCanvas{}, fakeShaper{W: 8})
		if r.h.invalidations == 0 {
			return
		}
	}
}

// pos is the view's top, in Units from the list's top, by the heights now.
func (r *slRig) pos() Units {
	var y Units
	for i := 0; i < r.l.snap.Len(); i++ {
		it := r.l.snap.Item(i)
		if it.ID == r.l.anchorID {
			return y + r.l.inner(it)
		}
		y += r.l.height(it)
	}
	return y
}

// atEnd: the last unfolded item is painted whole, its bottom in view.
func (r *slRig) atEnd() bool {
	n := r.l.snap.Len()
	last := n - 1
	for last > 0 && r.l.snap.Item(last).Folded {
		last--
	}
	id := r.l.snap.Item(last).ID
	for _, v := range r.l.vis {
		if v.id == id && v.top+v.h <= r.H+0.5 {
			return true
		}
	}
	return false
}

// wheelDown wheels by step px up to n times; it reports where it stuck
// (no progress while not at the end), or "" when it reached the end.
func (r *slRig) wheelDown(step float32, n int) string {
	stuck := 0
	for i := range n {
		if r.atEnd() {
			return ""
		}
		before, aid, ain := r.pos(), r.l.anchorID, r.l.anchorDy
		r.l.Event(r.h, port.ScrollEvent{Pos: port.Point{X: 50, Y: 50}, Delta: port.Point{Y: step}})
		r.frame()
		if r.pos() <= before {
			stuck++
			if stuck >= 5 {
				it, _, _ := r.l.item(r.l.anchorID)
				return fmt.Sprintf("stuck after %d wheels of %vpx: pos %v -> %v, anchor %d (was %d dy %v) inner %v height %v\n%s",
					i, step, before, r.pos(), r.l.anchorID, aid, ain, r.l.inner(it), r.l.height(it), strings.Join(r.l.Dump(), "\n"))
			}
		} else {
			stuck = 0
		}
	}
	if r.atEnd() {
		return ""
	}
	return fmt.Sprintf("not at the end after %d wheels of %vpx (pos %v)", n, step, r.pos())
}

func slLines(n int, w string) string {
	var b strings.Builder
	for i := range n {
		fmt.Fprintf(&b, "%s line %02d of the excerpt\n", w, i)
	}
	return b.String()
}

func TestZZScrollLockProbe(t *testing.T) {
	removed := func(line int, below bool, k int) RowBlock {
		var ls []string
		for i := range k {
			ls = append(ls, fmt.Sprintf("old %d", i))
		}
		return RowBlock{Key: uint64(1000 + line), Line: line, Below: below, Lines: ls, BaseLine: line}
	}
	type tc struct {
		name  string
		cards func() []*slCard
	}
	cases := []tc{
		{"plain", func() []*slCard {
			return []*slCard{{text: slLines(30, "a"), first: 5, last: 15}, {text: slLines(30, "b"), first: 0, last: 29}}
		}},
		{"removed-above-first", func() []*slCard {
			return []*slCard{{text: slLines(30, "a"), first: 5, last: 15, blocks: []RowBlock{removed(5, false, 4)}}, {text: slLines(30, "b"), first: 0, last: 10, blocks: []RowBlock{removed(0, false, 3)}}}
		}},
		{"removed-mid", func() []*slCard {
			return []*slCard{{text: slLines(30, "a"), first: 5, last: 15, blocks: []RowBlock{removed(9, false, 6)}}, {text: slLines(30, "b"), first: 0, last: 10, blocks: []RowBlock{removed(4, false, 3)}}}
		}},
		{"removed-below-last", func() []*slCard {
			return []*slCard{{text: slLines(30, "a"), first: 5, last: 15, blocks: []RowBlock{removed(15, true, 6)}}, {text: slLines(30, "b"), first: 0, last: 29, blocks: []RowBlock{removed(29, true, 8)}}}
		}},
		{"removed-past-window", func() []*slCard {
			// a block attached to a line after the window's last
			return []*slCard{{text: slLines(30, "a"), first: 5, last: 15, blocks: []RowBlock{removed(16, false, 6)}}, {text: slLines(30, "b"), first: 0, last: 20, blocks: []RowBlock{removed(21, false, 8)}}}
		}},
		{"box-mid", func() []*slCard {
			return []*slCard{{text: slLines(30, "a"), first: 5, last: 15, boxes: []slBox{{"c1", 9, 120, false}}}, {text: slLines(30, "b"), first: 0, last: 10, boxes: []slBox{{"c2", 4, 90, false}}}}
		}},
		{"box-last-line", func() []*slCard {
			return []*slCard{{text: slLines(30, "a"), first: 5, last: 15, boxes: []slBox{{"c1", 15, 120, false}}}, {text: slLines(30, "b"), first: 0, last: 29, boxes: []slBox{{"c2", 29, 300, false}}}}
		}},
		{"box-last-line-window-not-doc-end", func() []*slCard {
			return []*slCard{{text: slLines(30, "a"), first: 5, last: 15, boxes: []slBox{{"c1", 15, 120, false}}}, {text: slLines(30, "b"), first: 0, last: 10, boxes: []slBox{{"c2", 10, 300, false}}}}
		}},
		{"box-tall", func() []*slCard {
			return []*slCard{{text: slLines(30, "a"), first: 5, last: 15, boxes: []slBox{{"c1", 9, 900, false}}}, {text: slLines(30, "b"), first: 0, last: 10, boxes: []slBox{{"c2", 10, 900, false}}}}
		}},
		{"box-above-removed", func() []*slCard {
			return []*slCard{{text: slLines(30, "a"), first: 5, last: 15, blocks: []RowBlock{removed(9, false, 5)}, boxes: []slBox{{"c1", 9, 120, true}}}, {text: slLines(30, "b"), first: 0, last: 10, blocks: []RowBlock{removed(10, false, 4)}, boxes: []slBox{{"c2", 10, 120, true}}}}
		}},
		{"box-and-removed-after", func() []*slCard {
			return []*slCard{{text: slLines(30, "a"), first: 5, last: 15, blocks: []RowBlock{removed(10, false, 5)}, boxes: []slBox{{"c1", 9, 120, false}}}, {text: slLines(30, "b"), first: 0, last: 10, blocks: []RowBlock{removed(10, true, 4)}, boxes: []slBox{{"c2", 10, 120, false}}}}
		}},
		{"box-on-removed-below-last", func() []*slCard {
			return []*slCard{{text: slLines(30, "a"), first: 5, last: 15}, {text: slLines(30, "b"), first: 0, last: 10, blocks: []RowBlock{removed(10, true, 4)}, boxes: []slBox{{"c2", 10, 200, false}}}}
		}},
		{"table", func() []*slCard {
			var b strings.Builder
			b.WriteString("# T\n\n| a | b |\n|---|---|\n")
			for i := range 12 {
				fmt.Fprintf(&b, "| r%d | %d |\n", i, i)
			}
			b.WriteString("\n")
			b.WriteString(slLines(6, "tail"))
			return []*slCard{{text: slLines(30, "a"), first: 5, last: 15}, {text: b.String(), first: 0, last: 22, tables: true}}
		}},
		{"table-at-end", func() []*slCard {
			var b strings.Builder
			b.WriteString("# T\n\n| a | b |\n|---|---|\n")
			for i := range 12 {
				fmt.Fprintf(&b, "| r%d | %d |\n", i, i)
			}
			return []*slCard{{text: slLines(30, "a"), first: 5, last: 15}, {text: b.String(), first: 0, last: 15, tables: true}}
		}},
		{"last-folded", func() []*slCard {
			return []*slCard{{text: slLines(30, "a"), first: 5, last: 15}, {text: slLines(30, "b"), first: 0, last: 29}, {text: slLines(30, "c"), first: 0, last: 10, folded: true}}
		}},
	}
	for _, c := range cases {
		for _, step := range []float32{2, 7, 16, 48} {
			for _, H := range []float32{120, 400} {
				t.Run(fmt.Sprintf("%s/step%v/H%v", c.name, step, H), func(t *testing.T) {
					r := newSLRig(t, 600, H, c.cards()...)
					if r.atEnd() {
						t.Fatal("premise: at the end before any wheel")
					}
					if msg := r.wheelDown(step, 4000); msg != "" {
						t.Fatal(msg)
					}
				})
			}
		}
	}
}

// reSnap hands the List a new snapshot of the same items, the cards'
// fold state as it is now (a reload, a tick that folds).
func (r *slRig) reSnap() {
	old := r.src.snap.items
	items := make([]Item, len(old))
	copy(items, old)
	for i := range items {
		for _, c := range r.cards {
			if items[i].ID == c.itemNum {
				items[i].Folded = c.folded
			}
		}
	}
	r.src.snap = &listSnap{items: items}
}

func TestZZScrollLockRandom(t *testing.T) {
	removed := func(line int, below bool, k int) RowBlock {
		var ls []string
		for i := range k {
			ls = append(ls, fmt.Sprintf("old %d", i))
		}
		return RowBlock{Key: uint64(1000 + line*2), Line: line, Below: below, Lines: ls, BaseLine: line}
	}
	for seed := int64(1); seed <= 300; seed++ {
		rng := rand.New(rand.NewSource(seed))
		var log []string
		nc := 2 + rng.Intn(4)
		var cards []*slCard
		for i := range nc {
			n := 10 + rng.Intn(40)
			f := rng.Intn(n / 2)
			cards = append(cards, &slCard{text: slLines(n, fmt.Sprintf("c%d", i)), first: f, last: f + rng.Intn(n-f)})
		}
		H := []float32{90, 200, 400}[rng.Intn(3)]
		W := []float32{120, 600}[rng.Intn(2)]
		r := newSLRig(t, W, H, cards...)
		lineIn := func(c *slCard) int { return c.first + rng.Intn(c.last-c.first+1) }
		for range 40 {
			c := cards[rng.Intn(nc)]
			switch op := rng.Intn(9); op {
			case 0, 1:
				d := float32(rng.Intn(200) + 1)
				r.l.Event(r.h, port.ScrollEvent{Delta: port.Point{Y: d}})
				log = append(log, fmt.Sprintf("wheel %v", d))
			case 2:
				d := -float32(rng.Intn(200) + 1)
				r.l.Event(r.h, port.ScrollEvent{Delta: port.Point{Y: d}})
				log = append(log, fmt.Sprintf("wheel %v", d))
			case 3:
				if len(c.boxes) > 0 && rng.Intn(2) == 0 {
					c.boxes = c.boxes[:len(c.boxes)-1]
					log = append(log, fmt.Sprintf("box off %d", c.itemNum))
				} else {
					b := slBox{fmt.Sprintf("b%d", rng.Intn(1000)), lineIn(c), float32(20 + rng.Intn(600)), rng.Intn(3) == 0}
					c.boxes = append(c.boxes, b)
					log = append(log, fmt.Sprintf("box on %d %+v", c.itemNum, b))
				}
				if rng.Intn(2) == 0 {
					r.l.Hold()
				}
			case 4:
				if len(c.blocks) > 0 && rng.Intn(2) == 0 {
					c.blocks = c.blocks[:len(c.blocks)-1]
					log = append(log, fmt.Sprintf("block off %d", c.itemNum))
				} else {
					b := removed(lineIn(c), rng.Intn(3) == 0, 1+rng.Intn(8))
					c.blocks = append(c.blocks, b)
					log = append(log, fmt.Sprintf("block on %d line %d below %v rows %d", c.itemNum, b.Line, b.Below, len(b.Lines)))
				}
				r.l.Rewindow()
			case 5:
				n := strings.Count(c.text, "\n")
				if rng.Intn(2) == 0 {
					c.first = max(0, c.first-rng.Intn(5))
					c.last = min(n-1, c.last+rng.Intn(8))
				} else {
					c.last = max(c.first, c.last-rng.Intn(8))
				}
				var bs []RowBlock
				for _, b := range c.blocks {
					if b.Line >= c.first && b.Line <= c.last {
						bs = append(bs, b)
					}
				}
				c.blocks = bs
				log = append(log, fmt.Sprintf("window %d %d..%d", c.itemNum, c.first, c.last))
				r.l.Rewindow()
			case 6:
				c.folded = !c.folded
				r.l.HoldFold()
				r.reSnap()
				log = append(log, fmt.Sprintf("fold %d %v", c.itemNum, c.folded))
			case 7:
				r.reSnap()
				log = append(log, "reload")
			case 8:
				r.l.ScrollToItemAt(c.itemNum, ToUnits(float64(rng.Intn(300))))
				log = append(log, fmt.Sprintf("totop %d", c.itemNum))
			}
			r.frame()
		}
		allFolded := true
		for _, c := range cards {
			allFolded = allFolded && c.folded
		}
		if allFolded {
			continue
		}
		for _, step := range []float32{3, 40} {
			if msg := r.wheelDown(step, 6000); msg != "" {
				t.Fatalf("seed %d H %v W %v:\n%s\n%s", seed, H, W, strings.Join(log, "\n"), msg)
			}
			r.l.Event(r.h, port.ScrollEvent{Delta: port.Point{Y: -100000}})
			r.frame()
		}
	}
}
