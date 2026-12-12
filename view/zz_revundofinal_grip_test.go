package view

import (
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/selection"
)

// Reviewer (rev-undo-final). Attack "the hold with the scrollbar lane drag
// starting mid-stream", and its sibling, a text drag held at the edge.
// The person's hand holds the mouse button still (no event comes) while an
// agent streams at the end of the file, and presses cmd-Z twice with the
// other hand. R60a(2): no press sequence loops; after the press that shows
// it, the next press undoes unless a person's EVENT came between. A button
// held still sends none, yet the frame (a held thumb re-aimed as the
// height changes, laneTo; an edge-held drag's tick) scrolls the change
// away again after every showing press: every press is a first press.

func revFinalGripSetup(t *testing.T) *gripRig {
	t.Helper()
	r := newGripRig(t, 1000)
	r.ed.Aside = true // every undo is two presses
	at := r.ed.Doc.Buf.Snapshot().Text().LineStart(500)
	r.ed.setSel(0, selection.Caret(at))
	r.ed.Exec(r.h, "edit.insert", Args{Text: "XYZ"})
	r.ed.setSel(0, selection.Caret(0))
	r.frame()
	r.frame()
	return r
}

func revFinalXYZ(r *gripRig) bool {
	return strings.Contains(r.ed.Doc.Buf.Snapshot().Text().String(), "XYZ")
}

func revFinalPressUntilUndone(t *testing.T, r *gripRig, stream func()) int {
	t.Helper()
	for n := 1; n <= 8; n++ {
		r.ev(cmdZ(false))
		for range 3 {
			stream()
			r.frame()
		}
		if !revFinalXYZ(r) {
			return n
		}
	}
	return -1
}

func TestZZRevUndoFinalHeldThumbWhileAgentStreamsLoops(t *testing.T) {
	r := revFinalGripSetup(t)
	if !revFinalXYZ(r) {
		t.Fatal("premise: no XYZ")
	}
	top, _, _ := r.thumb()
	r.press(port.Point{X: laneX, Y: top + 3}, 0) // the thumb held still from here on
	r.frame()
	stream := func() { agentInsert(t, r.ed.Doc, r.ed.Doc.Buf.Snapshot().Text().Len(), "more\n") }
	if n := revFinalPressUntilUndone(t, r, stream); n < 0 {
		t.Errorf("8 presses with the thumb held still (no event) while an agent appends a line each frame: never undone; every press went to the change and the held thumb took the view back (scroll %v)", r.ed.ScrollY())
	} else {
		t.Logf("undone on press %d", n)
	}
}

func TestZZRevUndoFinalEdgeHeldDragLoops(t *testing.T) {
	r := revFinalGripSetup(t)
	r.edgeRig.pressAt(r.at(2, 1))
	r.edgeRig.dragAt(r.below(30)) // held at the bottom edge from here on: the view scrolls each frame
	r.frame()
	if n := revFinalPressUntilUndone(t, r, func() { time.Sleep(0) }); n < 0 {
		t.Errorf("8 presses with a drag held still at the bottom edge (no event): never undone (scroll %v)", r.ed.ScrollY())
	} else {
		t.Logf("undone on press %d", n)
	}
}
