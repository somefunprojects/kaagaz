package view

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

// r93SeenOnlyPainted fails if SeenAsIs says the main selection is all
// seen while one of its lines has no whole row in the latest frame.
func r93SeenOnlyPainted(t *testing.T, e *Editor, what string) {
	t.Helper()
	m := e.Selections().Main()
	if m.Empty() || !e.SeenAsIs(m.From(), m.To(), true) {
		return
	}
	_, pls := e.PaintedRows()
	l0, l1 := e.text.OffsetToPoint(m.From()).Line, e.text.OffsetToPoint(m.To()).Line
	if e.text.OffsetToPoint(m.To()).Col == 0 && l1 > l0 {
		l1--
	}
	for ln := l0; ln <= l1; ln++ {
		if !slicesContainsLine(pls, ln) {
			t.Errorf("%s: lines %d-%d count as seen, line %d not painted", what, l0, l1, ln)
			return
		}
	}
}

// From TestTFSeenOneRuleEveryCommand and TestTFSeenOriginTravels
// (retired by R93, view/tf_seen_test.go): every selection command from a
// caret, a small selection, and a jump's selection taller than the view,
// with and without a frame; and undo/redo of typing over the tall one.
// What counts as seen was painted.
func TestZZRevR93EveryCommandNeverQuotesUnpainted(t *testing.T) {
	var b strings.Builder
	for i := range 100 {
		fmt.Fprintf(&b, "line %03d word word\n", i)
	}
	text := b.String()
	cmds := []string{"select.charRight", "select.charLeft", "select.lineDown", "select.docEnd", "select.word", "select.line", "select.expand",
		"select.allOccurrences", "select.addNextOccurrence", "select.addCursorBelow", "select.collapse", "select.all"}
	starts := []struct {
		name string
		set  func(x *harness)
	}{
		{"a caret", func(x *harness) { x.ed.SelectRange(x.host, 40, 40); x.frame() }},
		{"his own", func(x *harness) { x.ed.SelectRange(x.host, 40, 44); x.frame() }},
		{"jump, painted", func(x *harness) { x.ed.Jump(x.host, 40, 44); x.frame() }},
		{"jump, tall", func(x *harness) { x.ed.Jump(x.host, 0, x.ed.text.LineEnd(79)); x.frame() }},
		{"jump, before its frame", func(x *harness) { x.ed.Jump(x.host, 40, 44) }},
	}
	for _, st := range starts {
		for _, c := range cmds {
			x := newHarness(t, text)
			st.set(x)
			x.do(c)
			r93SeenOnlyPainted(t, x.ed, st.name+", "+c+" (no frame)")
			x.frame()
			r93SeenOnlyPainted(t, x.ed, st.name+", "+c)
		}
	}
	x := newHarness(t, text)
	e := x.ed
	x.frame()
	e.Jump(x.host, 0, e.text.LineEnd(79))
	x.frame()
	x.pause(5 * time.Second)
	x.typ("z")
	x.frame()
	x.pause(5 * time.Second)
	x.do("edit.undo")
	r93SeenOnlyPainted(t, e, "undo, no frame")
	x.frame()
	r93SeenOnlyPainted(t, e, "undo")
	x.do("edit.redo")
	x.do("edit.undo")
	x.frame()
	r93SeenOnlyPainted(t, e, "redo, undo")
	agentEdit(t, x, 0, 0, "agent\n")
	x.frame()
	r93SeenOnlyPainted(t, e, "after an agent's edit")
	if m := e.Selections().Main(); !m.Empty() && e.SeenAsIs(m.From(), m.To(), true) {
		t.Errorf("the restored 80-line selection counts as seen")
	}
}

// From TestZZRev2SeenShiftFromPlacedCaretIsHis (rev2-tf-seen1 86540c90,
// retired by R93): a short selection made from a jump's caret, painted
// whole by the next frame, is seen (acts; no refusal loop).
func TestZZRevR93ShortSelectionFromJumpCaretSeen(t *testing.T) {
	var b strings.Builder
	for i := range 100 {
		fmt.Fprintf(&b, "line %03d word word\n", i)
	}
	for _, c := range []string{"select.lineDown", "select.word", "select.charRight"} {
		x := newHarness(t, b.String())
		e := x.ed
		x.frame()
		e.Jump(x.host, 40, 40)
		x.do(c)
		x.frame()
		m := e.Selections().Main()
		if m.Empty() || !e.SeenAsIs(m.From(), m.To(), true) {
			t.Errorf("%s from a jump's caret, painted: %+v not seen", c, m)
		}
	}
}
