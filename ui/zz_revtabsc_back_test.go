package ui

import (
	"testing"

	"github.com/somefunprojects/kaagaz/port"
)

// Reviewer (rev-tabs-c, of 598ec0dc): "a second esc returns the keys to
// the tab they came from". The Keys tab, already open in the review's
// side, reached by a press on its strip tab from a.go: the keys came from
// a.go, so the second esc gives them back to a.go. keysPane.back is set
// only by openKeys, so it still names the review the tab was first
// opened from, and the keys land in the review.
func TestZZRevTabsCBackIsWhereTheKeysCameFrom(t *testing.T) {
	w, s, _ := newSearch(t)
	s.key("cmd-alt-R")
	s.key("cmd-shift-/") // opened from the review: in its side
	s.press(port.KeyEscape, 0)
	if w.Focus() != "review" {
		t.Fatalf("esc: %q", w.Focus())
	}
	s.key("cmd-alt-\\") // the keys to a.go
	if w.Focus() != "file" {
		t.Fatalf("cmd-alt-\\: %q", w.Focus())
	}
	s.frame()
	sl := &w.lay.strips[paneRight]
	pressed := false
	for _, p := range sl.tabStrip.Tabs {
		if sl.tabsOf[p.Of].kind == kindKeys {
			s.click(port.Point{X: sl.tabs.Min.X + p.Name.X + p.Name.W/2, Y: sl.tabs.Min.Y + sl.tabs.Dy()/2}, 1)
			pressed = true
		}
	}
	if !pressed || w.Focus() != "keys" {
		t.Fatalf("the Keys tab's strip tab: pressed %v, focus %q", pressed, w.Focus())
	}
	s.press(port.KeyEscape, 0) // empty filter: back
	if w.Focus() != "file" || w.cur.path != "a.go" {
		t.Errorf("esc gave the keys to %q, not a.go where they came from", w.Focus())
	}
}
