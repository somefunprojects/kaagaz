package ui

import (
	"context"
	"testing"

	"github.com/somefunprojects/kaagaz/wire"
)

// A late tour (openTourBehind: its tab made behind, no side's shown tab
// changed) reached by the person's tab key in LayoutFile, the embed's
// default: mb.enter, then nav.back, is the tour at the stop (the owner's
// miniharness report of 2026-11-29, by the late path).
func TestLateTourEnterThenBack(t *testing.T) {
	for _, layout := range []Layout{LayoutFile, LayoutSplit} {
		x := newControlled(t)
		refsFiles(t, x)
		w, h := x.l.W, x.s.h
		w.cfg.Layout = layout
		setKeys(w, PresetKeymap(PresetVSCode))
		req := tourOf(t, x, tourText)
		ctl := NewControl(w, wire.NewHub(nil))
		_, xs, err := ctl.checks().showTour(context.Background(), req)
		if err != nil {
			t.Fatal(err)
		}
		if err := w.openTourAs(h, req.Title, req.Tour, xs, false, true); err != nil {
			t.Fatal(err)
		}
		x.s.settle()
		var p *mbPane
		for _, r := range w.results() {
			if r.by == byTour {
				p = r
			}
		}
		if p == nil {
			t.Fatal("no tour tab")
		}
		v := w.resultsTab(p)
		at := w.whereIs(v)
		for i := 0; i < 8 && w.sides[at].cur != v; i++ {
			w.focusSide(h, at)
			x.s.key("ctrl-tab")
			x.s.settle()
		}
		if w.sides[at].cur != v {
			w.setCur(at, v) // as a click on its tab
			w.focusSide(h, at)
		}
		x.s.settle()
		x.waitMB(t, "c line 7")
		if err := w.MultibufferGoTo(h, "c line 7"); err != nil {
			t.Fatal(err)
		}
		stop, _ := p.list.Focused()
		x.s.key("cmd-alt-shift-enter")
		x.s.until("entered", func() bool { x.s.frame(); return w.cur != nil && w.cur.path == "pkg/c.go" && w.Focus() == "file" })
		x.s.key("ctrl-minus")
		x.s.settle()
		if w.focusedResults() != p || w.Focus() != "results" {
			t.Fatalf("layout %d: back did not return to the late tour: focus %q, file %q, %q", layout, w.Focus(), w.Summary().File, w.Message())
		}
		if f, _ := p.list.Focused(); f != stop {
			t.Fatalf("layout %d: back at item %d, want %d", layout, f, stop)
		}
	}
}
