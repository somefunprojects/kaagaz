package ui

// Review of R81 option N (rev-r81-n): R69a's caret rule under the failed
// state. A failure that begins at an agent update's re-read turns every
// reviewed item into "marked, not read", so every R69a fold opens at once,
// by an update that touched none of them, and the caret's line jumps
// (SMALL: an ordinary agent edit that opens one fold above moves it too,
// before R81; R81 makes one failing update open them all).

import "testing"

func TestZZRevR81NFailureOnAnAgentUpdateMovesNothingBeingRead(t *testing.T) {
	r := newProofRig(t)
	w := r.w
	r.mark(0, 1)
	if len(foldedItems(w.ReviewComposite())) == 0 {
		t.Fatal("premise: no fold")
	}
	c := r.content(2)
	r.caret(2, false)
	at := func(when string) float32 {
		t.Helper()
		if it := w.caretItem(); it == nil || it.Content != c {
			t.Fatalf("%s: the caret left its item", when)
		}
		g, ok := w.TextInput().CaretGeom()
		if !ok {
			t.Fatalf("%s: no caret", when)
		}
		return g.Baseline
	}
	before := at("before")
	update := func(kind int32, when string) {
		t.Helper()
		r.f.kind.Store(kind)
		n := w.rv.loads
		w.reviewDirty.Store(true)
		r.s.until(when, func() bool { return w.rv.loads > n && !w.Busy() })
		r.frames()
	}
	update(faultBoth, "a failing agent update")
	if w.rv.shown.Complete() {
		t.Fatal("premise: the check passed")
	}
	if y := at("failed"); y != before {
		t.Errorf("a failing agent update moved the caret's line from y %v to %v", before, y)
	}
	update(faultNone, "a passing agent update")
	if y := at("healed"); y != before {
		t.Errorf("a passing agent update moved the caret's line from y %v to %v", before, y)
	}
}
