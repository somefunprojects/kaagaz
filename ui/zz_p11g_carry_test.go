package ui

import (
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
)

// Same, but the second hunk was opened and then closed by the person before
// the merge: after merge and undo it flips back open.
func TestP11gCarryMergeUndoKeepsClosedByPersonClosed(t *testing.T) {
	ls := chgLines(40, "\n")
	now := append(append(append([]string{}, ls[:10]...), ls[14:20]...), ls[24:]...)
	l, s := chgLoop(t, map[string]string{"m.go": strings.Join(ls, "")}, map[string]string{"m.go": strings.Join(now, "")}, "m.go")
	w := l.W
	s.frame()
	v := w.sides[paneLeft].cur
	h := paneHost{s.h}
	w.toggleRemoved(h, v, remKey(baseRange{10, 14}))
	w.toggleRemoved(h, v, remKey(baseRange{20, 24}))
	w.toggleRemoved(h, v, remKey(baseRange{20, 24})) // closed again by the person
	s.frame()

	ed := v.ed
	snap := w.cur.doc.Buf.Snapshot()
	ed.SelectRange(h, snap.Text().LineStart(10), snap.Text().LineStart(16))
	s.frame()
	s.driver().Key(port.KeyBackspace, 0)
	s.settle()
	s.driver().Press("cmd-Z")
	s.settle()
	if v.remOpen[baseRange{20, 24}] != 0 {
		t.Errorf("hunk [20,24), closed by the person, is open after an edit and its undo: open set %v (hunks %v)", v.remOpen, w.cur.chg.baseLines)
	}
}
