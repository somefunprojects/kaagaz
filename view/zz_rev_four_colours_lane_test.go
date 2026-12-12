package view

import (
	"testing"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/view/decor"
)

// paintLane must deduplicate ticks by their painted colour (after tickColor),
// not by the stale colour cached before SetTheme: two TickFind items on the
// same lane pixel row — one kept from the old look, one re-asked under the
// new look — must paint one tick, not two stacked on top of each other.
func TestZZRevFourColoursMixedCacheTickDedup(t *testing.T) {
	const (
		nItems = 300
		colA   = port.Color(0x00AA00FF)
		colB   = port.Color(0x0055AA80)
	)
	docs := make([]*Document, nItems)
	items := make([]Item, nItems)
	for i := range nItems {
		d := NewDocument("alpha\n", buffer.Options{})
		t.Cleanup(d.Close)
		docs[i] = d
		items[i] = Item{
			ID:   ItemID(i + 1),
			Kind: TextWindow,
			Text: &TextItem{
				Doc: d,
				Decor: func(snap *buffer.Snapshot, _, _ int) []decor.Span {
					return []decor.Span{{From: 0, To: 5, Tick: decor.TickFind}}
				},
			},
		}
	}
	x := newListHarness(t, items...)
	x.H = 100
	x.l.LaneKey = func() any { return 1 }

	settle := func() *recCanvas {
		var c *recCanvas
		for range 40 {
			x.h.invalidations = 0
			c = &recCanvas{}
			x.l.Frame(x.h, port.FrameInfo{Now: x.now, Size: port.Point{X: x.W, Y: x.H}, Scale: 1}, c, fakeShaper{W: 8})
			if x.h.invalidations == 0 {
				break
			}
		}
		return c
	}
	topTickFills := func(c *recCanvas, col port.Color) int {
		n := 0
		for _, f := range c.fills {
			if f.c == col && f.r.Min.X >= x.W-x.l.Theme.Space.Lane && f.r.Min.Y == 0 && f.r.Dx() <= x.l.Theme.Space.Lane/2 {
				n++
			}
		}
		return n
	}

	x.l.SetTheme(Theme{Tints: Tints{FindTick: colA}, Code: x.l.Font})
	c := settle()
	if got := topTickFills(c, colA); got != 1 {
		t.Fatalf("premise: before SetTheme want 1 FindTick at y=0, got %d", got)
	}

	// Switch FindTick and re-ask only item 1 (item 0 stays cached with colA).
	x.l.SetTheme(Theme{Tints: Tints{FindTick: colB}, Code: x.l.Font})
	s := docs[1].Buf.Snapshot()
	cs, err := change.New(s.Text().Len(), change.Replace{Start: 0, End: 5, Text: "alphab"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := docs[1].Buf.Apply(buffer.Tx{Actor: Agent, Base: s.Rev(), Changes: cs}); err != nil {
		t.Fatal(err)
	}
	c = settle()
	if got := topTickFills(c, colA); got != 0 {
		t.Fatalf("after SetTheme: stale colA tick still painted (%d)", got)
	}
	if got := topTickFills(c, colB); got != 1 {
		t.Fatalf("after SetTheme with mixed cached/fresh ticks at y=0: painted %d ticks, want 1", got)
	}
}
