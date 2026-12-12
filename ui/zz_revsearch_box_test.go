package ui

import (
	"context"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/wire"
)

// Review of find-3 (search across files).

// cmd-G and cmd-shift-G (find next / previous) are kept by the input slot
// ("the box stays"), but the slot is the search's: there is no finding to
// step through. The keys must not crash the editor; the search box stays.
func TestZZRevSearchFindNextInSearchBox(t *testing.T) {
	for _, m := range []port.Mods{0, port.ModShift} {
		w, s, _ := newSearch(t)
		s.search()
		s.typ("beta")
		func() {
			defer func() {
				if r := recover(); r != nil {
					t.Fatalf("cmd-%sG in the search box panicked: %v", map[port.Mods]string{0: "", port.ModShift: "shift-"}[m], r)
				}
			}()
			s.chord('g', m)
			s.frame()
		}()
		if w.inp == nil || w.inp.kind != inputSearch || w.inp.ed.Text() != "beta" {
			t.Fatalf("the search box went: %v", w.inp)
		}
	}
}

// The ordinary second search: from the multibuffer the first one opened,
// cmd-shift-F, new text, enter. The new hits replace the old ones, the box
// closes, and the strip says the new search.
func TestZZRevSearchAgainFromItsMultibuffer(t *testing.T) {
	w, s, f := newSearch(t)
	f.res["beta"] = hits(false, false, "a.go:1", "b.go:1")
	f.res["two"] = hits(false, false, "b.go:2", "a.go:3")
	s.search()
	s.typ("beta")
	s.press(port.KeyEnter, 0)
	s.settle()
	if w.listResults() == nil || w.Focus() != "results" {
		t.Fatalf("first search: mb %v focus %q: %q", w.listResults() != nil, w.Focus(), w.Message())
	}
	s.search()
	if w.inp == nil || w.inp.kind != inputSearch {
		t.Fatalf("cmd-shift-F over the multibuffer opened no search box (focus %q)", w.Focus())
	}
	s.typ("two") // the seed is selected: typing replaces it
	s.press(port.KeyEnter, 0)
	s.settle()
	d := w.MultibufferDump()
	if w.inp != nil || w.listResults() == nil || !strings.Contains(d, "beta two") || strings.Contains(d, "alpha beta") ||
		!strings.Contains(w.Message(), "“two”") {
		t.Fatalf("second search: box open %v, said %q, multibuffer:\n%s", w.inp != nil, w.Message(), d)
	}
}

// An engine that panics (a bug in the index, recovered by safego): the box
// must not say "searching…" for ever, and the window must not stay Busy.
func TestZZRevSearchEnginePanics(t *testing.T) {
	w, s, _ := newSearch(t)
	w.cfg.Strict = false // the shipped editor: a panic is recovered and logged
	w.searchSvc.Store(&searchSvc{func(context.Context, wire.SearchRequest) (wire.LookupResult, error) {
		panic("index: bug")
	}, func(context.Context, wire.ShowRequest) (wire.ViewInfo, error) { return wire.ViewInfo{}, nil }})
	s.search()
	s.typ("beta")
	s.press(port.KeyEnter, 0)
	for range 500 {
		s.frame()
		if !w.Busy() {
			break
		}
	}
	if w.Busy() || boxSays(w) == "searching…" {
		t.Fatalf("after the engine panicked: busy %v, box says %q", w.Busy(), boxSays(w))
	}
}
