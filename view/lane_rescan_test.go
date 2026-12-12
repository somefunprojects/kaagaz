package view

// A scan the lane begins again (a document changed, the key, a snapshot
// it cannot follow by blocks) goes over every item before it says all are
// fresh: an item with no tick until the change gets its tick. The run of
// fresh items counted before the change says nothing of after it
// (testrig mb-undo-walk and loop-demo lost ticks at rest this way,
// 2026-11-27: an edit's rescan ended after one item).

import (
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/view/decor"
)

func TestLaneRescanReachesEveryItem(t *testing.T) {
	const n = 12
	line := strings.Repeat("word ", 12) + "\n"
	snap := &listSnap{}
	var docs []*Document
	for i := 0; i < n; i++ {
		doc := NewDocument(strings.Repeat(line, 6), buffer.Options{})
		t.Cleanup(doc.Close)
		docs = append(docs, doc)
		snap.items = append(snap.items, Item{ID: ItemID(i + 1), Kind: TextWindow, EstLines: 6, Text: &TextItem{Doc: doc}})
	}
	l := NewList(&listSrc{snap: snap}, port.FontSpec{Family: "mono", Size: 12})
	t.Cleanup(l.Close)
	// a tick on each line that holds "X"
	l.Marks = func(id ItemID, _ *TextItem) func(*buffer.Snapshot, int, int) []decor.Mark {
		return func(s *buffer.Snapshot, from, _ int) []decor.Mark {
			if strings.Contains(s.Text().String(), "X") {
				return []decor.Mark{{From: from, To: from, Color: port.Color(id)}}
			}
			return nil
		}
	}
	h := &nopHost{}
	frame := func() {
		h.invalidations = 0
		l.Frame(h, port.FrameInfo{Now: time.Unix(1000, 0), Size: port.Point{X: 600, Y: 200}, Scale: 1}, &recCanvas{}, fakeShaper{W: 8})
	}
	rest := func(when string) {
		for i := 0; i < 400; i++ {
			frame()
			if h.invalidations == 0 {
				return
			}
		}
		t.Fatalf("%s: the list never came to rest", when)
	}
	edit := func(d *Document) {
		cs, _ := change.New(d.Buf.Snapshot().Text().Len(), change.Replace{Start: 0, End: 0, Text: "X"})
		if _, err := d.Buf.Apply(buffer.Tx{Actor: Agent, Base: d.Buf.Snapshot().Rev(), Changes: cs}); err != nil {
			t.Fatal(err)
		}
	}
	ticked := func() map[ItemID]bool {
		got := map[ItemID]bool{}
		for _, tk := range l.lane.ticks {
			got[ItemID(tk.Color)] = true
		}
		return got
	}
	edit(docs[1])
	rest("first")
	if got := ticked(); len(got) != 1 || !got[2] {
		t.Fatalf("premise: ticks of items %v, want item 2's", got)
	}
	// rescans after a run of fresh items longer than the list: each edit
	// gives an item that had none a tick
	for k, i := range []int{5, 9, 11, 7} {
		for j := 0; j < 3; j++ {
			frame() // the scan's run grows past n while nothing changes
		}
		edit(docs[i])
		rest("edit")
		if got := ticked(); !got[ItemID(i+1)] || len(got) != k+2 {
			t.Fatalf("after editing item %d: ticks of items %v (%d), want it among %d", i+1, got, len(got), k+2)
		}
	}
}

// An edit of an item's document off the screen, with no other change, is
// seen within ceil(L/listEditLook) frames and its tick shown within the
// scan's frames after (ceil(L/listTickScan), placed at once), however
// long the list: the bound itemsEdited states.
func TestLaneEditOffScreenTickWithinBound(t *testing.T) {
	const n = 2000
	line := strings.Repeat("word ", 12) + "\n"
	snap := &listSnap{}
	var docs []*Document
	for i := 0; i < n; i++ {
		doc := NewDocument(strings.Repeat(line, 2), buffer.Options{})
		t.Cleanup(doc.Close)
		docs = append(docs, doc)
		snap.items = append(snap.items, Item{ID: ItemID(i + 1), Kind: TextWindow, EstLines: 2, Text: &TextItem{Doc: doc}})
	}
	l := NewList(&listSrc{snap: snap}, port.FontSpec{Family: "mono", Size: 12})
	t.Cleanup(l.Close)
	l.Marks = func(id ItemID, _ *TextItem) func(*buffer.Snapshot, int, int) []decor.Mark {
		return func(s *buffer.Snapshot, from, _ int) []decor.Mark {
			if strings.Contains(s.Text().String(), "X") {
				return []decor.Mark{{From: from, To: from, Color: port.Color(id)}}
			}
			return nil
		}
	}
	h := &nopHost{}
	frame := func() {
		h.invalidations = 0
		l.Frame(h, port.FrameInfo{Now: time.Unix(1000, 0), Size: port.Point{X: 600, Y: 200}, Scale: 1}, &recCanvas{}, fakeShaper{W: 8})
	}
	for i := 0; ; i++ {
		frame()
		if h.invalidations == 0 {
			break
		}
		if i > 400 {
			t.Fatal("the list never came to rest")
		}
	}
	if len(l.lane.ticks) != 0 {
		t.Fatalf("premise: %d ticks", len(l.lane.ticks))
	}
	bound := (n+listEditLook-1)/listEditLook + (n+listTickScan-1)/listTickScan + 2
	for k, i := range []int{1500, 1501, 700, 1999} {
		cs, _ := change.New(docs[i].Buf.Snapshot().Text().Len(), change.Replace{Start: 0, End: 0, Text: "X"})
		if _, err := docs[i].Buf.Apply(buffer.Tx{Actor: Agent, Base: docs[i].Buf.Snapshot().Rev(), Changes: cs}); err != nil {
			t.Fatal(err)
		}
		got := -1
		for f := 1; f <= bound; f++ {
			frame()
			if len(l.lane.ticks) == k+1 {
				got = f
				break
			}
		}
		if got < 0 {
			t.Fatalf("edit %d (item %d): its tick not shown within %d frames (%d ticks)", k, i+1, bound, len(l.lane.ticks))
		}
	}
}
