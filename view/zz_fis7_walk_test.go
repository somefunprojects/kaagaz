package view

// Reviewer tests, round 7 (frame-is). Not run: no Go toolchain on the
// reviewer's machine; the manager runs them.

import (
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
)

// fis7InPlace rewrites the first byte of each of lines (no line is added
// or removed), as one transaction.
func fis7InPlace(t *testing.T, doc *Document, lines []int, with string) {
	t.Helper()
	s := doc.Buf.Snapshot()
	tx := s.Text()
	var reps []change.Replace
	for _, i := range lines {
		off := tx.LineStart(i)
		reps = append(reps, change.Replace{Start: off, End: off + 1, Text: with})
	}
	cs, err := change.New(tx.Len(), reps...)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := doc.Buf.Apply(buffer.Tx{Actor: Agent, Base: s.Rev(), Changes: cs}); err != nil {
		t.Fatal(err)
	}
}

// TestZZFis7WalkRangeCapLivelock: keep forgets the shortest ranges past
// listWrapRanges. The range the walk is building this frame (at most
// listWrapLines lines) is then the shortest when the walk holds 64 longer
// ranges elsewhere (lines laid out under an earlier window, split by
// scattered edits): it is forgotten at the end of every frame and laid out
// again the next, so the walk never gets past the new window's first 64
// lines, SettleLeft stays at 1000-ish and the lane settles forever. No
// edit is needed after the first frame: it is a livelock, not a writer
// outrunning the walk.
//
// not run: no Go toolchain
func TestZZFis7WalkRangeCapLivelock(t *testing.T) {
	r := newWalkRig(t, 10000, Window{First: 0, Last: 6599}, true)
	r.settle("first window") // the walk holds lines 0..6599, one range
	// 64 scattered edits outside the next window split that range into 65
	// of ~100 lines each; the window moves to lines no walk has laid out
	var at []int
	for k := 1; k <= 64; k++ {
		at = append(at, 100*k)
	}
	fis7InPlace(t, r.doc, at, "W")
	r.win = Window{First: 9000, Last: 9999}
	r.l.Rewindow()
	r.frame()
	left0 := r.l.SettleLeft()
	for range 40 { // 1000 lines at 64 a frame is 16 frames
		r.frame()
	}
	if left := r.l.SettleLeft(); left != 0 {
		t.Fatalf("40 frames after the window moved to lines 9000-9999: SettleLeft %d (was %d after the first frame), want 0: the walk does not advance", left, left0)
	}
	r.settle("second window")
}

// TestZZFis7FollowManyEditsBytes: one transaction of E edits on E separate
// lines (a rename across a file, a multi-caret insert) inside a measured
// range. follow takes each edit's lines out of the ranges with rangesSub,
// which copies every range into a new slice per edit, and the ranges grow
// by one per edit: O(E^2) bytes and time in one frame (E=4000: ~200 MB),
// then keep forgets down to listWrapRanges one range at a time, each a
// scan and a shift of all of them: O(E^2) again. The walk this replaced was
// O(E). A frame's work must not grow faster than the edit it follows (R102).
//
// not run: no Go toolchain
func TestZZFis7FollowManyEditsBytes(t *testing.T) {
	const E = 4000
	n := 2*E + 10
	doc := NewDocument(strings.Repeat("ab\n", n), buffer.Options{})
	t.Cleanup(doc.Close)
	e := NewEditor(doc, port.FontSpec{Size: 13})
	t.Cleanup(e.Close)
	wk := wrapWalk{got: [][2]int{{0, n - 1}}}
	wk.keep(e)
	var at []int
	for k := range E {
		at = append(at, 2*k)
	}
	fis7InPlace(t, doc, at, "A")
	e.sync()
	if e.rev == wk.rev {
		t.Fatal("setup: the editor did not advance")
	}
	runtime.GC()
	var m0, m1 runtime.MemStats
	runtime.ReadMemStats(&m0)
	start := time.Now()
	if !wk.follow(e) {
		t.Fatal("follow refused the edits")
	}
	wk.keep(e)
	took := time.Since(start)
	runtime.ReadMemStats(&m1)
	if len(wk.got) > listWrapRanges {
		t.Errorf("after keep: %d ranges, want at most %d", len(wk.got), listWrapRanges)
	}
	if per := (m1.TotalAlloc - m0.TotalAlloc) / E; per > 4096 {
		t.Errorf("follow+keep through %d edits allocated %d bytes per edit (%v in all), want O(1) per edit", E, per, took)
	}
}
