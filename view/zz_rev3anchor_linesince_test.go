package view

import (
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/internal/loadbudget"
)

// Reviewer (rev3-undo-anchor). lineSince now decides by bytes, one edit at
// a time back to the painted frame. Three attacks on that walk.

// Edits that cancel out: an agent puts "Q" into the painted line 10 and
// takes it out again before the key. The line's bytes and its place are
// what the latest frame showed, yet each step alone changed it, so the
// walk refuses. R84: refusals only when the person's text truly changed.
func TestZZRev3AnchorCancelledEditsRefuse(t *testing.T) {
	doc, ed, _, frame := rev3View(t, rev3Lines(40), false)
	frame()
	tx := doc.Buf.Snapshot().Text()
	a := tx.LineStart(9)
	rev3Agent(t, doc, a+2, a+2, "Q")
	rev3Agent(t, doc, a+2, a+3, "")
	ed.sync()
	if ed.text.String() != tx.String() {
		t.Fatal("setup: text not restored")
	}
	if !ed.SeenRange(a, a+len("line 10")) {
		t.Error("line 10 reads exactly as painted (an agent's Q put in and taken out), yet SeenRange refuses it")
	}
}

// Empty lines: a pure insertion collapses both ends of any line inside it
// to one point, and an empty line there passes the bytes check against the
// painted empty line it was put at. Thirty empty lines put at the start of
// the painted empty line 10: line 40 (off every painted row: the frame
// showed 20) is called seen.
func TestZZRev3AnchorNewEmptyLineCalledSeen(t *testing.T) {
	text := strings.Replace(rev3Lines(60), "line 10\n", "\n", 1)
	doc, ed, _, frame := rev3View(t, text, false)
	frame()
	tx := doc.Buf.Snapshot().Text()
	rev3Agent(t, doc, tx.LineStart(9), tx.LineStart(9), strings.Repeat("\n", 30))
	ed.sync()
	at := ed.text.LineStart(39)
	if ed.text.LineEnd(39) != at {
		t.Fatal("setup: line 40 not empty")
	}
	if ed.SeenRange(at, at) {
		t.Error("line 40 is one of thirty empty lines an agent put after the frame (no frame painted it, the frame showed lines 1-20), yet SeenRange calls it seen")
	}
	if ed.SeenAsIs(at, at, true) {
		t.Error("R84: a host caret on line 40 (never in a painted frame) passes SeenAsIs: cmd-K would act on it")
	}
}

// Cost per press: a 4 MB line (minified data) painted, then 300 agent
// edits one per token on another line. Each step copies the whole line
// twice to compare it: 300 x 8 MB per key.
func TestZZRev3AnchorWalkCostLongLine(t *testing.T) {
	loadbudget.Watch(t)
	long := strings.Repeat("x", 4<<20)
	doc, ed, _, frame := rev3View(t, "head\n"+long+"\n"+rev3Lines(30), false)
	frame()
	for range 300 {
		tx := doc.Buf.Snapshot().Text()
		at := tx.LineEnd(10)
		rev3Agent(t, doc, at, at, "t")
	}
	ed.sync()
	a := ed.text.LineStart(1)
	t0 := time.Now()
	ed.SeenRange(a, a+4)
	if d := time.Since(t0); d > loadbudget.Budget(50*time.Millisecond) {
		t.Errorf("SeenRange on the painted long line after 300 agent tokens elsewhere took %v (want under 50ms per key)", d)
	}
}
