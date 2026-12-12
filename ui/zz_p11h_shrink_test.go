package ui

import (
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
)

// Reviewer (piece 11, 61335d9a0): remOpen now keeps the range as opened and
// prunes it once it sits inside no current hunk. A hunk the person opened
// that then shrinks or splits (an undo, or a removed line typed back) is
// inside none of the new hunks, so the block the person had open closes.
// The package comment still promises that open blocks "carry across
// adjacent edits and undos that grow or shrink the hunk around it".

func p11hSetup(t *testing.T) (*Workspace, *surface, *vtab) {
	t.Helper()
	ls := chgLines(40, "\n")
	now := append(append([]string{}, ls[:20]...), ls[30:]...) // base 20..29 removed
	l, s := chgLoop(t, map[string]string{"m.go": strings.Join(ls, "")}, map[string]string{"m.go": strings.Join(now, "")}, "m.go")
	w := l.W
	s.frame()
	return w, s, w.sides[paneLeft].cur
}

// Typing next to a closed hunk grows it; the person opens the grown block to
// see what was removed, then undoes the typing: the block must stay open.
func TestP11hOpenGrownHunkThenUndoStaysOpen(t *testing.T) {
	w, s, v := p11hSetup(t)
	ed := v.ed
	h := paneHost{s.h}
	snap := w.cur.doc.Buf.Snapshot()
	end := snap.Text().LineStart(21) - 1 // end of buffer line 20 ("line 30")
	ed.SelectRange(h, end, end)
	s.frame()
	s.driver().Type("x")
	s.settle()
	key := remHunkKey(t, w, w.cur, 20, 31)
	w.toggleRemoved(h, v, key)
	s.frame()
	if !paintedBlockText(ed, "line 25") {
		t.Fatal("setup: grown hunk [20,31) did not open")
	}
	s.driver().Press("cmd-Z")
	s.settle()
	s.frame()
	t.Logf("after undo: hunks %v open %v", w.cur.chg.baseLines, v.remOpen)
	if !paintedBlockText(ed, "line 25") {
		t.Errorf("opened the grown hunk, undid the typing: the block the person had open closed (open set %v, hunks %v)", v.remOpen, w.cur.chg.baseLines)
	}
}

// The person opens a hunk and types its last removed line back: the hunk
// shrinks to [20,29) and must stay open.
func TestP11hRestoreLastRemovedLineStaysOpen(t *testing.T) {
	w, s, v := p11hSetup(t)
	ed := v.ed
	h := paneHost{s.h}
	w.toggleRemoved(h, v, remHunkKey(t, w, w.cur, 20, 30))
	s.frame()
	if !paintedBlockText(ed, "line 25") {
		t.Fatal("setup: hunk [20,30) did not open")
	}
	snap := w.cur.doc.Buf.Snapshot()
	at := snap.Text().LineStart(20) // start of "line 30"
	ed.SelectRange(h, at, at)
	s.frame()
	s.driver().Type("line 29")
	s.driver().Key(port.KeyEnter, 0)
	s.settle()
	s.frame()
	t.Logf("after restoring line 29: hunks %v open %v", w.cur.chg.baseLines, v.remOpen)
	remHunkKey(t, w, w.cur, 20, 29) // premise: the hunk shrank
	if !paintedBlockText(ed, "line 25") {
		t.Errorf("typed one removed line back: the open block closed (open set %v, hunks %v)", v.remOpen, w.cur.chg.baseLines)
	}
}

// The person opens a hunk and types a middle removed line back: the hunk
// splits in two, and both halves (all the person had open) stay open.
func TestP11hRestoreMiddleRemovedLineSplitStaysOpen(t *testing.T) {
	w, s, v := p11hSetup(t)
	ed := v.ed
	h := paneHost{s.h}
	w.toggleRemoved(h, v, remHunkKey(t, w, w.cur, 20, 30))
	s.frame()
	snap := w.cur.doc.Buf.Snapshot()
	at := snap.Text().LineStart(20)
	ed.SelectRange(h, at, at)
	s.frame()
	s.driver().Type("line 25")
	s.driver().Key(port.KeyEnter, 0)
	s.settle()
	s.frame()
	t.Logf("after restoring line 25: hunks %v open %v", w.cur.chg.baseLines, v.remOpen)
	if len(w.cur.chg.baseLines) < 2 {
		t.Fatalf("premise: want the hunk split, hunks %v", w.cur.chg.baseLines)
	}
	if !paintedBlockText(ed, "line 22") || !paintedBlockText(ed, "line 27") {
		t.Errorf("typed a middle removed line back: the open block's halves closed (open set %v, hunks %v)", v.remOpen, w.cur.chg.baseLines)
	}
}

// Two closed hunks merge by an edit; the person opens the merged block, then
// undoes the edit: what they had open (both halves) must stay open.
func TestP11hOpenMergedThenUndoStaysOpen(t *testing.T) {
	ls := chgLines(40, "\n")
	now := append(append(append([]string{}, ls[:10]...), ls[14:20]...), ls[24:]...)
	l, s := chgLoop(t, map[string]string{"m.go": strings.Join(ls, "")}, map[string]string{"m.go": strings.Join(now, "")}, "m.go")
	w := l.W
	s.frame()
	v := w.sides[paneLeft].cur
	ed := v.ed
	h := paneHost{s.h}
	snap := w.cur.doc.Buf.Snapshot()
	ed.SelectRange(h, snap.Text().LineStart(10), snap.Text().LineStart(16))
	s.frame()
	s.driver().Key(port.KeyBackspace, 0)
	s.settle()
	merged := w.cur.chg.baseLines
	if len(merged) != 1 {
		t.Fatalf("premise: want one merged hunk, got %v", merged)
	}
	w.toggleRemoved(h, v, remKey(baseRange{merged[0][0], merged[0][1]}))
	s.frame()
	if !paintedBlockText(ed, "line 11") || !paintedBlockText(ed, "line 21") {
		t.Fatal("setup: merged hunk did not open")
	}
	s.driver().Press("cmd-Z")
	s.settle()
	s.frame()
	t.Logf("after undo: hunks %v open %v", w.cur.chg.baseLines, v.remOpen)
	if !paintedBlockText(ed, "line 11") || !paintedBlockText(ed, "line 21") {
		t.Errorf("opened the merged hunk, undid the merge: the halves closed (open set %v, hunks %v)", v.remOpen, w.cur.chg.baseLines)
	}
}
