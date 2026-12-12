package ui

import (
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/wire"
)

// A comment on a tour (tourcomment.go): the comment key with nothing
// selected opens the slot over the tour; enter copies the comment, quoted
// with the title and the caret's stop, for the agent.

func tourReady(t *testing.T) (*controlled, *mbPane) {
	t.Helper()
	x := newControlled(t)
	refsFiles(t, x)
	if _, err := x.show(t, tourOf(t, x, tourText)); err != nil {
		t.Fatal(err)
	}
	x.waitMB(t, "c line 2", "c line 7", "d line 4")
	x.s.frame()
	return x, x.l.W.listResults()
}

func tourComment(t *testing.T, x *controlled, text string) {
	t.Helper()
	w := x.l.W
	w.Run(x.s.h, CmdComment)
	x.s.frame()
	if w.inp == nil || w.inp.kind != inputTourComment || w.comp != nil {
		t.Fatalf("the comment key in a tour opened no tour box (inp %v, comp %v): %q", w.inp != nil, w.comp != nil, w.Message())
	}
	x.s.typ(text)
	x.s.press(port.KeyEnter, 0)
	x.s.frame()
}

func TestTourCommentQuotesTitleAndStop(t *testing.T) {
	x, p := tourReady(t)
	if p.tourStopIn() != 0 {
		t.Fatalf("setup: caret in stop %d", p.tourStopIn())
	}
	tourComment(t, x, "why only once?")
	want := "[on the tour: How c reaches d]\n[stop 1 of 3, pkg/c.go:2-3: Here c starts.]\n| why only once?\n"
	if x.s.h.clip != want || x.l.W.inp != nil {
		t.Fatalf("the agent gets %q, want %q (slot open %v)", x.s.h.clip, want, x.l.W.inp != nil)
	}
	// a second in a row, the caret in the last stop
	id, _ := p.m.ID(p.stops[2].code)
	p.list.FocusItem(x.s.h, id)
	x.s.frame()
	if p.tourStopIn() != 2 {
		t.Fatalf("setup: caret in stop %d, want the last", p.tourStopIn())
	}
	tourComment(t, x, "and d?")
	if want := "[on the tour: How c reaches d]\n[stop 3 of 3, pkg/d.go:4: d takes it.]\n| and d?\n"; x.s.h.clip != want {
		t.Fatalf("second comment: %q, want %q", x.s.h.clip, want)
	}
}

func TestTourCommentInNoStopAndEmpty(t *testing.T) {
	x, p := tourReady(t)
	w := x.l.W
	p.list.OffText = true // the last press was on the title row
	w.Run(x.s.h, CmdComment)
	x.s.frame()
	if w.inp == nil {
		t.Fatalf("no box: %q", w.Message())
	}
	x.s.press(port.KeyEnter, 0) // empty: stays, nothing copied
	x.s.frame()
	if w.inp == nil || w.inp.kind != inputTourComment || x.s.h.clip != "" {
		t.Fatalf("empty enter: slot %v, clip %q", w.inp != nil, x.s.h.clip)
	}
	w.Run(x.s.h, CmdComment) // again: the same box, nothing lost
	x.s.typ("overall: good")
	x.s.press(port.KeyEnter, 0)
	if want := "[on the tour: How c reaches d]\n| overall: good\n"; x.s.h.clip != want {
		t.Fatalf("got %q, want %q", x.s.h.clip, want)
	}
}

func TestTourCommentGoneWhenTourReplaced(t *testing.T) {
	x, _ := tourReady(t)
	w := x.l.W
	w.Run(x.s.h, CmdComment)
	x.s.frame()
	x.s.typ("half")
	if _, err := x.show(t, wire.ShowRequest{Kind: wire.ShowRefs, Refs: []wire.Ref{ref(t, "pkg/b.go:3-4"), ref(t, "pkg/d.go:1")}}); err != nil {
		t.Fatal(err)
	}
	x.waitMB(t, "b line 3", "d line 1")
	x.s.frame()
	if w.inp != nil && w.inp.kind == inputTourComment {
		t.Fatal("the tour box outlived its tour")
	}
	// the comment key in a results tab that is no tour: the comment box, as before
	w.Run(x.s.h, CmdComment)
	x.s.frame()
	if w.comp == nil || w.inp != nil || x.s.h.clip != "" {
		t.Fatalf("comment key in plain results: comp %v inp %v clip %q (%q)", w.comp != nil, w.inp != nil, x.s.h.clip, w.Message())
	}
}

func TestTourCommentSelectionIsCode(t *testing.T) {
	x, _ := tourReady(t)
	w := x.l.W
	ed, _ := w.caretEditor()
	if ed == nil {
		t.Fatal("setup: no caret editor in stop 1")
	}
	l := ed.TextView().Text
	ed.SelectRange(x.s.h, l.LineStart(1), l.LineEnd(1))
	x.s.frame()
	w.Run(x.s.h, CmdComment)
	x.s.frame()
	if w.comp == nil || w.inp != nil {
		t.Fatalf("a selection in a tour's excerpt is not commented on as code: comp %v inp %v (%q)", w.comp != nil, w.inp != nil, w.Message())
	}
	if !strings.Contains(w.comp.sel.Quote, "c line") {
		t.Fatalf("quote %q", w.comp.sel.Quote)
	}
}
