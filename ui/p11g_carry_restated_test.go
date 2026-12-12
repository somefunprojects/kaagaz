package ui

import (
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
)

// Restated by the manager (2026-12-04) from TestP11gCarryMergeUndoKeepsClosedHunkClosed
// (ui/zz_p11g_carry_test.go). The carry was dropped after two BIGs, so the
// original's last check (the opened hunk [10,14) is open again after merge and
// undo) no longer holds: the merge prunes it, the known limit. The promise kept:
// a hunk the person never opened stays closed after merge and undo.
func TestP11gCarryMergeUndoKeepsClosedHunkClosedRestated(t *testing.T) {
	ls := chgLines(40, "\n")
	// base lines 10..13 and 20..23 removed: hunks [10,14) and [20,24)
	now := append(append(append([]string{}, ls[:10]...), ls[14:20]...), ls[24:]...)
	l, s := chgLoop(t, map[string]string{"m.go": strings.Join(ls, "")}, map[string]string{"m.go": strings.Join(now, "")}, "m.go")
	w := l.W
	s.frame()
	ed := w.cur.ed
	key := remHunkKey(t, w, w.cur, 10, 14)
	remHunkKey(t, w, w.cur, 20, 24) // present, closed
	pt, ok := remWinPoint(w, paneLeft, key)
	if !ok {
		t.Fatal("triangle for [10,14) not painted")
	}
	click(s, pt)
	s.frame()
	if !paintedBlockText(ed, "line 11") || paintedBlockText(ed, "line 21") {
		t.Fatal("setup: want [10,14) open and [20,24) closed")
	}

	// delete buffer lines 10..15 (base 14..19, the unchanged lines between)
	snap := w.cur.doc.Buf.Snapshot()
	ed.SelectRange(paneHost{s.h}, snap.Text().LineStart(10), snap.Text().LineStart(16))
	s.frame()
	s.driver().Key(port.KeyBackspace, 0)
	s.settle()
	t.Logf("after merge: hunks %v", w.cur.chg.baseLines)

	s.driver().Press("cmd-Z")
	s.settle()
	s.frame()
	t.Logf("after undo: hunks %v open %v", w.cur.chg.baseLines, w.sides[paneLeft].cur.remOpen)
	if w.sides[paneLeft].cur.remOpen[baseRange{20, 24}] != 0 || paintedBlockText(ed, "line 21") {
		t.Errorf("after merge and undo, hunk [20,24), never opened, is open: open set %v", w.sides[paneLeft].cur.remOpen)
	}
}
