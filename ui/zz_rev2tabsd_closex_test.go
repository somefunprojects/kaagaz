package ui

import (
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
)

// rev2-tabs-d: a close in the side without the keys takes them.
//
// closeTabNow shows the closed view's neighbour with showIn, whose "the
// keys were on a file: on this one now" is for opens. With the keys in
// b.go in the second side, the × of c.go (clean) in the first side closes
// it and moves the keys to a.go, its neighbour there: the person's next
// letters land in a.go, not in b.go where the caret was blinking.
func TestRev2TabsDCloseXOtherSideKeepsTheKeys(t *testing.T) {
	w, s, _ := newSearchIn(t, map[string]string{"a.go": searchA, "b.go": "bee\n", "c.go": "sea\n"})
	s.size = port.Point{X: 1800, Y: 1000}
	w.Event(s.h, port.FocusEvent{Focused: true})
	s.frame()
	s.open("b.go")
	s.open("c.go")
	s.key("cmd-shift-[") // b.go
	s.key("ctrl-cmd-right")
	s.settle()
	if got := sideTitles(w, paneLeft) + " | " + sideTitles(w, paneRight); got != "a.go c.go | Review b.go" || w.cur.path != "b.go" || w.kside != paneRight {
		t.Fatalf("setup: %q keys in %q side %d", got, w.cur.path, w.kside)
	}
	if w.sides[paneLeft].cur.file.path != "c.go" {
		t.Fatalf("setup: the first side shows %q", w.sides[paneLeft].cur.file.path)
	}
	sl := &w.lay.strips[paneLeft]
	var at port.Point
	for _, p := range sl.tabStrip.Tabs {
		if v := sl.tabsOf[p.Of]; v.kind == kindFile && v.file.path == "c.go" {
			at = port.Point{X: sl.tabs.Min.X + p.Close.X + p.Close.W/2, Y: sl.tabs.Min.Y + sl.tabs.Dy()/2}
		}
	}
	s.click(at, 1)
	s.settle()
	if w.tabs["c.go"] != nil && w.fileTab(w.tabs["c.go"]) != nil {
		t.Fatalf("setup: the × did not close c.go (%q)", w.Message())
	}
	if w.kside != paneRight || w.cur.path != "b.go" {
		t.Errorf("a × in the side without the keys took them: keys in %q (side %d), were in b.go (side 1)", w.cur.path, w.kside)
	}
	s.typeText("Z")
	s.frame()
	if !strings.HasPrefix(w.tabs["b.go"].doc.Buf.Snapshot().Text().String(), "Z") {
		t.Errorf("typing after the × went elsewhere: a.go %q", w.tabs["a.go"].doc.Buf.Snapshot().Text().String()[:5])
	}
}
