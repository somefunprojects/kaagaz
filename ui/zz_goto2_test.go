package ui

import (
	"testing"

	"github.com/somefunprojects/kaagaz/port"
)

// Reviewer (be-goto2).

// ctrl-G in the search box over a search's multibuffer (the review pane's
// place): go to line refuses there. A refused key changes nothing: the
// search box stays, with what was typed.
func TestZZGoto2CtrlGInSearchBoxOverMultibuffer(t *testing.T) {
	w, s, f := newSearch(t)
	f.res["beta"] = hits(false, false, "a.go:1", "b.go:1")
	s.search()
	s.typ("beta")
	s.press(port.KeyEnter, 0)
	s.settle()
	if w.listResults() == nil || w.Focus() != "results" {
		t.Fatalf("search: mb %v focus %q: %q", w.listResults() != nil, w.Focus(), w.Message())
	}
	s.search()
	s.typ("a long query typed")
	s.w.Event(s.h, port.KeyEvent{Key: port.KeyRune, Rune: 'G', Mods: port.ModCtrl})
	s.frame()
	if w.inp == nil || w.inp.kind != inputSearch || w.inp.ed.Text() != "a long query typed" {
		t.Fatalf("ctrl-G (refused here: %q) closed the search box and lost what was typed (box %v)", w.Message(), w.inp != nil)
	}
}

// Find open over a multibuffer excerpt, ctrl-G: refused; find stays.
func TestZZGoto2CtrlGInFindOverMultibuffer(t *testing.T) {
	w, s, f := newSearch(t)
	f.res["beta"] = hits(false, false, "a.go:1", "b.go:1")
	s.search()
	s.typ("beta")
	s.press(port.KeyEnter, 0)
	s.settle()
	s.chord('f', 0)
	s.typ("gam")
	if w.inp == nil || w.inp.kind != inputFind {
		t.Skipf("cmd-F over the multibuffer opened no find box (focus %q)", w.Focus())
	}
	s.w.Event(s.h, port.KeyEvent{Key: port.KeyRune, Rune: 'G', Mods: port.ModCtrl})
	s.frame()
	if w.inp == nil || w.inp.kind != inputFind || w.inp.ed.Text() != "gam" {
		t.Fatalf("ctrl-G (refused here: %q) closed find over the multibuffer (box %v)", w.Message(), w.inp != nil)
	}
}
