package ui

import (
	"testing"

	"github.com/somefunprojects/kaagaz/port"
)

// Narrow (one side at a time), the review shown: cmd-shift-F opens the
// search box on the screen, inside the side shown; typing goes to it; esc
// gives the keys back to the review (replaces
// TestNeonTabsENarrowSearchFromReviewBoxVisible: the slot is a 30 px row).
func TestTabsENarrowSearchFromReviewOnScreen(t *testing.T) {
	w, s, _ := newSearch(t)
	s.size = port.Point{X: 220, Y: 1000}
	s.frame()
	s.key("cmd-alt-R")
	s.frame()
	shown := w.lay.body[paneRight]
	if !visible(shown) || visible(w.lay.body[paneLeft]) || w.Focus() != "review" {
		t.Fatalf("narrow review: L %v R %v focus %q", w.lay.body[paneLeft], shown, w.Focus())
	}
	s.search()
	s.frame()
	box := w.lay.inputBox
	if w.Focus() != "search" || box.Dx() <= 0 || box.Dy() <= 0 {
		t.Fatalf("box %v focus %q", box, w.Focus())
	}
	if box.Min.X < shown.Min.X || box.Max.X > shown.Max.X || box.Min.Y < w.lay.head[paneRight].Min.Y || box.Max.Y > shown.Max.Y {
		t.Fatalf("box %v outside the side shown %v", box, shown)
	}
	w.inp.ed.SelectRange(s.h, 0, len(w.inp.ed.Text()))
	s.typ("größe")
	if w.inp == nil || w.inp.ed.Text() != "größe" {
		t.Fatalf("typing did not reach the box: %v", w.inp)
	}
	s.key("esc")
	s.frame()
	if w.inp != nil || w.Focus() != "review" || w.kside != paneRight || !visible(w.lay.body[paneRight]) {
		t.Fatalf("esc: box %v focus %q keys %d", w.inp != nil, w.Focus(), w.kside)
	}
}
