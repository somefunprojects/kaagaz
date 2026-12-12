package view

import (
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/view/decor"
)

func hydEditDoc(t *testing.T, d *Document, text string) {
	t.Helper()
	snap := d.Buf.Snapshot()
	cs, err := change.New(snap.Text().Len(), change.Replace{Start: 0, End: 0, Text: text})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.Buf.Apply(buffer.Tx{Actor: Agent, Base: snap.Rev(), Changes: cs}); err != nil {
		t.Fatal(err)
	}
}

func hydTickedIDs(l *List) map[ItemID]bool {
	got := map[ItemID]bool{}
	for _, tk := range l.lane.ticks {
		got[ItemID(tk.Color)] = true
	}
	return got
}

// BIG: When a Blocked list is at rest (allFresh) and a new Blocked snapshot
// replaces an offscreen block (block 3, same height) in the same frame that a
// document in an unchanged block (block 1) is edited, laneTicks takes
// `case newSnap:` and skips the `default:` docRev check. Because allFresh is
// true and no heights moved, more is false and the list comes to rest
// without ever asking the edited document's item for its new tick.
func TestZZHydBlockedSnapWithDocEditAtRestDropsTick(t *testing.T) {
	r := newSettleRig(t, 5)
	r.l.Marks = func(id ItemID, _ *TextItem) func(*buffer.Snapshot, int, int) []decor.Mark {
		return func(s *buffer.Snapshot, from, _ int) []decor.Mark {
			if strings.Contains(s.Text().String(), "X") {
				return []decor.Mark{{From: from, To: from, Color: port.Color(id)}}
			}
			return nil
		}
	}
	r.rest()
	if hydTickedIDs(r.l)[5] {
		t.Fatal("premise: item 5 should have no tick yet")
	}

	// Edit a document in block 1 (index 4, ID 5) to gain a mark, and in the
	// same frame replace offscreen block 3 with a same-height snapshot.
	docB1 := r.blocks[1].items[0].Text.Doc
	hydEditDoc(t, docB1, "X")
	r.replace(3, func(int) bool { return false })

	r.rest()
	if !hydTickedIDs(r.l)[5] {
		t.Fatalf("item 5 in unchanged block 1 lost its tick when block 3 got a new snapshot in the same frame; ticked=%v", hydTickedIDs(r.l))
	}
}

// BIG: Same root cause under continuous snapshots: if block 0 receives a new
// Blocked snapshot every frame while a document in block 1 is edited to gain
// a tick, `default:` never runs, so the edited document in block 1 never gets
// its ticks asked.
func TestZZHydContinuousBlockedSnapsStarveDocEditInOtherBlock(t *testing.T) {
	r := newSettleRig(t, 4)
	r.l.Marks = func(id ItemID, _ *TextItem) func(*buffer.Snapshot, int, int) []decor.Mark {
		return func(s *buffer.Snapshot, from, _ int) []decor.Mark {
			if strings.Contains(s.Text().String(), "X") {
				return []decor.Mark{{From: from, To: from, Color: port.Color(id)}}
			}
			return nil
		}
	}
	r.rest()
	if hydTickedIDs(r.l)[5] {
		t.Fatal("premise: item 5 should have no tick yet")
	}

	docB1 := r.blocks[1].items[0].Text.Doc
	hydEditDoc(t, docB1, "X")
	for i := 0; i < 40; i++ {
		r.replace(0, func(int) bool { return false })
		r.frame()
	}
	if !hydTickedIDs(r.l)[5] {
		t.Fatalf("item 5 in unchanged block 1 never got its tick over 40 frames while block 0 updated every frame; ticked=%v", hydTickedIDs(r.l))
	}
}

// Probe: changes arriving every frame for many frames on doc 0 while doc 10
// also gained a tick; verify doc 10's tick appears and asked items per frame
// stay bounded.
func TestZZHydChangesEveryFrameBoundedAndReachesOtherItem(t *testing.T) {
	const n = 20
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
	l.lane.budget = time.Nanosecond // 1 unmarked item per frame

	asksThisFrame := 0
	maxAsks := 0
	l.Marks = func(id ItemID, _ *TextItem) func(*buffer.Snapshot, int, int) []decor.Mark {
		return func(s *buffer.Snapshot, from, _ int) []decor.Mark {
			asksThisFrame++
			if strings.Contains(s.Text().String(), "X") {
				return []decor.Mark{{From: from, To: from, Color: port.Color(id)}}
			}
			return nil
		}
	}
	h := &nopHost{}
	frame := func() {
		asksThisFrame = 0
		h.invalidations = 0
		l.Frame(h, port.FrameInfo{Now: time.Unix(1000, 0), Size: port.Point{X: 600, Y: 200}, Scale: 1}, &recCanvas{}, fakeShaper{W: 8})
		if asksThisFrame > maxAsks {
			maxAsks = asksThisFrame
		}
	}
	for i := 0; i < 40; i++ {
		frame()
	}

	hydEditDoc(t, docs[10], "X")
	for i := 0; i < 30; i++ {
		hydEditDoc(t, docs[0], "a")
		frame()
	}
	if !hydTickedIDs(l)[11] {
		t.Fatalf("item 11 did not get its tick while doc 0 changed every frame; ticked=%v", hydTickedIDs(l))
	}
	if maxAsks > 3 {
		t.Fatalf("asked %d items in one frame with budget=1ns, want <= 3", maxAsks)
	}
}

// Probe: change arriving exactly when the scan finishes (ln.fresh == n-1 -> allFresh).
func TestZZHydChangeWhenScanFinishes(t *testing.T) {
	const n = 8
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
	l.lane.budget = time.Nanosecond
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
	for i := 0; i < 40 && !l.lane.allFresh; i++ {
		frame()
	}
	if !l.lane.allFresh {
		t.Fatal("premise: scan never finished")
	}
	hydEditDoc(t, docs[3], "X")
	for i := 0; i < 40; i++ {
		frame()
		if h.invalidations == 0 {
			break
		}
	}
	if !hydTickedIDs(l)[4] {
		t.Fatalf("item 4 tick missing after edit when scan finished; ticked=%v", hydTickedIDs(l))
	}
}

// Probe: snapshot change mid-scan followed by a revert to the previous snapshot.
func TestZZHydSnapshotMidScanThenRevert(t *testing.T) {
	r := newSettleRig(t, 5)
	r.l.lane.budget = time.Nanosecond
	key := 1
	r.l.LaneKey = func() any { return key }
	r.l.Marks = func(id ItemID, _ *TextItem) func(*buffer.Snapshot, int, int) []decor.Mark {
		return func(s *buffer.Snapshot, from, _ int) []decor.Mark {
			if strings.Contains(s.Text().String(), "X") {
				return []decor.Mark{{From: from, To: from, Color: port.Color(id)}}
			}
			return nil
		}
	}
	r.rest()
	// Start a fresh scan via key bump, then advance 5 frames mid-scan.
	key = 2
	for i := 0; i < 5; i++ {
		r.frame()
	}
	if r.l.lane.allFresh {
		t.Fatal("premise: expected scan to be in progress")
	}
	s0 := r.src.snap
	// Change snapshot (fold block 1) mid-scan, run 2 frames, then revert to s0.
	r.replace(1, func(int) bool { return true })
	r.frame()
	r.frame()
	r.src.snap = s0
	r.frame()
	hydEditDoc(t, r.blocks[3].items[2].Text.Doc, "X")
	r.rest()
	if !hydTickedIDs(r.l)[r.blocks[3].items[2].ID] {
		t.Fatalf("item %d tick missing after mid-scan snap + revert; ticked=%v", r.blocks[3].items[2].ID, hydTickedIDs(r.l))
	}
}

// Probe: items inserted before and after scan position, and folds during scan.
func TestZZHydInsertBeforeAfterAndFoldDuringScan(t *testing.T) {
	const n = 10
	line := strings.Repeat("word ", 12) + "\n"
	snap := &listSnap{}
	var docs []*Document
	for i := 0; i < n; i++ {
		doc := NewDocument(strings.Repeat(line, 6), buffer.Options{})
		t.Cleanup(doc.Close)
		docs = append(docs, doc)
		snap.items = append(snap.items, Item{ID: ItemID(i + 1), Kind: TextWindow, EstLines: 6, Text: &TextItem{Doc: doc}})
	}
	src := &listSrc{snap: snap}
	l := NewList(src, port.FontSpec{Family: "mono", Size: 12})
	t.Cleanup(l.Close)
	l.lane.budget = time.Nanosecond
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
	for i := 0; i < 5; i++ {
		frame()
	}
	docBefore := NewDocument("X\n"+strings.Repeat(line, 5), buffer.Options{})
	t.Cleanup(docBefore.Close)
	docAfter := NewDocument("X\n"+strings.Repeat(line, 5), buffer.Options{})
	t.Cleanup(docAfter.Close)

	snap2 := &listSnap{}
	snap2.items = append(snap2.items, Item{ID: 100, Kind: TextWindow, EstLines: 6, Text: &TextItem{Doc: docBefore}})
	for i, it := range snap.items {
		if i == 2 {
			it.Folded = true
		}
		snap2.items = append(snap2.items, it)
	}
	snap2.items = append(snap2.items, Item{ID: 101, Kind: TextWindow, EstLines: 6, Text: &TextItem{Doc: docAfter}})
	src.snap = snap2

	for i := 0; i < 60; i++ {
		frame()
		if h.invalidations == 0 {
			break
		}
	}
	got := hydTickedIDs(l)
	if !got[100] || !got[101] {
		t.Fatalf("inserted items missing ticks: got=%v, want 100 and 101", got)
	}
}
