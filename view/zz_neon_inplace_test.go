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

// TestZZNeonReplacedBlockKeepsStaleScrollbarTicks:
// In a Blocked snapshot with a stable LaneKey, when a block is replaced
// (new block id, same ItemID and same buffer Rev) and its text item's ticks
// change (e.g. a diff focus moved or disappeared), laneTicks's marked-item
// refresh loop only checks `e.rev != rev || e.key != key` and omits
// `e.src != l.blockID(i)`. When the round-robin scan is more than listTickScan
// items away, the scrollbar continues showing stale ticks from the old block.
func TestZZNeonReplacedBlockKeepsStaleScrollbarTicks(t *testing.T) {
	doc := NewDocument(strings.Repeat("line\n", 40), buffer.Options{})
	t.Cleanup(doc.Close)

	const totalBlocks = 700 // > listTickScan (512)
	makeSnap := func(tickOnBlock0 bool) *blockedSnap {
		bs := make([]*blk, totalBlocks)
		var dec func(*buffer.Snapshot, int, int) []decor.Span
		if tickOnBlock0 {
			dec = func(_ *buffer.Snapshot, from, to int) []decor.Span {
				return []decor.Span{{From: 0, To: 4, Tick: decor.TickChange}}
			}
		}
		bs[0] = &blk{
			key: uint64(1) << 32,
			items: []Item{{
				ID:       1,
				Kind:     TextWindow,
				EstLines: 40,
				Text:     &TextItem{Doc: doc, Decor: dec},
			}},
		}
		for k := 1; k < totalBlocks; k++ {
			bs[k] = &blk{
				key: uint64(k+1) << 32,
				items: []Item{{
					ID:   ItemID(k + 1),
					Kind: Header,
					Head: &HeadRow{Kind: HeadItem, Cells: []HeadCell{{Role: CellPlace, Text: fmt.Sprintf("item %d", k)}}},
				}},
			}
		}
		return newBlockedSnap(bs)
	}

	src := &blockedSrc{snap: makeSnap(true)}
	l := NewList(src, port.FontSpec{Family: "mono", Size: 12})
	t.Cleanup(l.Close)
	l.LaneKey = func() any { return "stable" }
	h := &nopHost{}
	draw := func() {
		l.Frame(h, port.FrameInfo{Now: time.Unix(1000, 0), Size: port.Point{X: 300, Y: 200}, Scale: 1}, &recCanvas{}, fakeShaper{W: 8})
	}
	// Settle initial ticks (enough frames for full scan).
	for i := 0; i < 5; i++ {
		draw()
	}
	if len(l.lane.ticks) == 0 {
		t.Fatal("premise: block 0 should have a scrollbar tick initially")
	}

	// Position round-robin scan far from block 0 (> listTickScan away? Wait:
	// start at index 1 so 1..512 does not wrap around to 0 in a 700-item list).
	l.lane.next = 1

	// Replace block 0 with a new block (new *blk pointer, same ItemID=1,
	// same doc Rev, same LaneKey) that no longer has any TickChange decor.
	src.snap = makeSnap(false)
	draw()

	if len(l.lane.ticks) != 0 {
		t.Fatalf("after block 0 was replaced without ticks, scrollbar still showed %d stale tick(s) (laneTicks marked loop ignores e.src != blockID)", len(l.lane.ticks))
	}
}

// TestZZNeonEvictedEditorHeightStaleAfterUnrelatedBlockPatch:
// When an item's editor is evicted (heightChanged appends it to heights.dirty),
// and before the next frame an unrelated block is patched, rebuildHeights reuses
// the kept block's old heights (which still hold the evicted editor's laid-out
// height) while clearing heights.dirty = dirty[:0]. The kept block's height in
// the index then permanently differs from what a fresh List computes.
func TestZZNeonEvictedEditorHeightStaleAfterUnrelatedBlockPatch(t *testing.T) {
	// Long lines that wrap to many rows when laid out in an editor, whereas
	// EstLines=1 gives a much smaller un-edited height estimate.
	longText := strings.Repeat("word ", 80) + "\n"
	doc := NewDocument(longText, buffer.Options{})
	t.Cleanup(doc.Close)

	b0 := &blk{
		key: uint64(1) << 32,
		items: []Item{{
			ID:       1,
			Kind:     TextWindow,
			EstLines: 1, // deliberately smaller than wrapped editor height
			Text:     &TextItem{Doc: doc},
		}},
	}
	b1 := &blk{
		key: uint64(2) << 32,
		items: []Item{{
			ID:   2,
			Kind: Header,
			Head: &HeadRow{Kind: HeadItem, Cells: []HeadCell{{Role: CellPlace, Text: "block 1"}}},
		}},
	}
	snap1 := newBlockedSnap([]*blk{b0, b1})
	src := &blockedSrc{snap: snap1}
	l := NewList(src, port.FontSpec{Family: "mono", Size: 12})
	t.Cleanup(l.Close)
	l.Wrap = true
	h := &nopHost{}
	draw := func() {
		l.Frame(h, port.FrameInfo{Now: time.Unix(1000, 0), Size: port.Point{X: 200, Y: 200}, Scale: 1}, &recCanvas{}, fakeShaper{W: 8})
	}
	draw()
	draw()
	hWithEd := l.heights.prefix(1)

	// Simulate eviction of item 1's editor (as List.evict does when scrolling away).
	if le := l.eds[1]; le == nil {
		t.Fatal("premise: item 1 should have an editor")
	} else {
		le.ed.Close()
		delete(l.eds, 1)
		l.heightChanged(1)
	}
	// Scroll to block 1 so item 1 is off-screen and won't get a new editor.
	l.ScrollToItem(2)

	// Patch unrelated block 1 (new *blk pointer for b1, while b0 is kept).
	b1New := &blk{
		key: b1.key,
		items: []Item{{
			ID:   2,
			Kind: Header,
			Head: &HeadRow{Kind: HeadItem, Cells: []HeadCell{{Role: CellPlace, Text: "block 1 updated"}}},
		}},
	}
	snap2 := newBlockedSnap([]*blk{b0, b1New})
	src.snap = snap2
	draw()

	// Compare height of off-screen item 1 against a fresh List on snap2 scrolled to item 2.
	freshSrc := &blockedSrc{snap: snap2}
	fl := NewList(freshSrc, port.FontSpec{Family: "mono", Size: 12})
	t.Cleanup(fl.Close)
	fl.Wrap = true
	fl.ScrollToItem(2)
	fl.Frame(h, port.FrameInfo{Now: time.Unix(1000, 0), Size: port.Point{X: 200, Y: 200}, Scale: 1}, &recCanvas{}, fakeShaper{W: 8})

	got := l.heights.prefix(1)
	want := fl.heights.prefix(1)
	if got == hWithEd && got != want {
		t.Fatalf("after item 1's editor was evicted and unrelated block 1 was patched, item 1 kept stale editor height %v instead of fresh height %v (rebuildHeights wiped heights.dirty while reusing block 0)", got, want)
	}
	if got != want {
		t.Fatalf("item 1 height %v != fresh list height %v", got, want)
	}
}
