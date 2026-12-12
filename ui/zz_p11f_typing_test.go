package ui

import (
	"strings"
	"testing"
)

// The person opens the removed lines to read them while they retype or fix
// the code beside them. The first character typed on the line just below (or
// above) the block merges that line into the hunk, the hunk's base range
// changes ([20,30) becomes [20,31)), and the open block is pruned
// (reconcileRemovedOpen): the lines being read vanish under the caret and
// every line below jumps up by the block's height.
func TestP11FTypingBesideOpenBlockKeepsIt(t *testing.T) {
	ls := chgLines(60, "\n")
	now := append(append([]string{}, ls[:20]...), ls[30:]...)
	l, s := chgLoop(t, map[string]string{"a.go": strings.Join(ls, "")}, map[string]string{"a.go": strings.Join(now, "")}, "a.go")
	w := l.W
	ed := w.cur.ed
	key := remHunkKey(t, w, w.cur, 20, 30)
	pt, ok := remWinPoint(w, paneLeft, key)
	if !ok {
		t.Fatal("premise: triangle not painted")
	}
	click(s, pt)
	s.frame()
	if !paintedBlockText(ed, "line 25") {
		t.Fatal("premise: block did not open")
	}
	snap := w.cur.doc.Buf.Snapshot()
	end := snap.Text().LineStart(21) - 1 // end of the line just below the block
	ed.SelectRange(paneHost{s.h}, end, end)
	s.frame()
	s.driver().Type("x")
	s.settle()
	if !paintedBlockText(ed, "line 25") {
		t.Fatalf("typed one character on the line below an open removed block: the block closed (hunks now %v)", w.cur.chg.baseLines)
	}
}

// Keyboard access: the removed lines open only by a click on the gutter
// triangle (Esc can close). No command opens them at the caret, so the
// palette and a key cannot reach them.
func TestP11FRemovedLinesHaveACommand(t *testing.T) {
	for _, c := range Commands() {
		if strings.Contains(strings.ToLower(c.Title), "removed") {
			return
		}
	}
	t.Fatal("no command shows or hides removed lines: they open by mouse only")
}
