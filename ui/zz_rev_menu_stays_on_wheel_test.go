package ui

import (
	"testing"

	"github.com/somefunprojects/kaagaz/port"
)

// Q2: a lost menu (menuLost, before paintDrop runs) must not swallow wheels.
func TestZZRevMenuWheelLostMenuSwallowsScroll(t *testing.T) {
	s, l, body, _ := meMenuReview(t)
	w := s.w
	_, item1, _, _ := meCodeAt(t, s, l, body, "Zero()")
	_, item2, _, _ := meCodeAt(t, s, l, body, "Edited")
	s.size.Y = 400
	l.ScrollToItem(item1)
	s.frame()
	p1, _, _, _ := meCodeAt(t, s, l, w.bodyOf(w.whereIs(w.reviewTab())), "Zero()")
	meRclick(s, p1, 0)
	if !w.dropdown.isMenu() {
		t.Fatal("premise: no menu")
	}
	l.FocusItem(s.h, item2)
	if !w.menuLost(w.dropdown) {
		t.Fatal("premise: menu should be lost")
	}
	before, fr, dy := w.cur.ed.ScrollY(), w.fileRect(), float32(200)
	if before > 0 {
		dy = -200
	}
	ev := port.ScrollEvent{Pos: port.Point{X: fr.Min.X + 40, Y: fr.Min.Y + 40}, Delta: port.Point{Y: dy}}
	w.Event(s.h, ev)
	w.Event(s.h, ev)
	stillMenu := w.dropdown.isMenu()
	s.frame()
	if stillMenu || w.cur.ed.ScrollY() == before {
		t.Fatalf("lost menu took wheels in batch: stillMenu=%v scrollY=%v (was %v)", stillMenu, w.cur.ed.ScrollY(), before)
	}
}
