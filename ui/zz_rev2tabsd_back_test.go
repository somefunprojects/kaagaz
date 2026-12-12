package ui

import (
	"strings"
	"testing"
	"time"
)

// rev2-tabs-d: the back history with two views of one file.

// waitAsked is the next lookup the rig was asked.
func (r *defRig) waitAsked(name string) *defAsked {
	r.t.Helper()
	select {
	case a := <-r.asked:
		if a.name != name {
			r.t.Fatalf("asked %q, want %q", a.name, name)
		}
		return a
	case <-time.After(5 * time.Second):
		r.t.Fatalf("no lookup for %q (%q)", name, r.w.Message())
	}
	return nil
}

// Two views of a.go (left: caret at the top; right: the keys, at Helper).
// F12 (the definition, keys-fix) in the right view lands in b.go, which the left side shows already
// (the keys go left). ctrl-minus (back) must come back to where the key was
// pressed: the right view, its caret at Helper, the keys there; the left
// view of a.go keeps its own caret (promise 2: each view its own caret).
func TestRev2TabsDBackReturnsToTheViewNotTheFile(t *testing.T) {
	r := newDefRig(t)
	w := r.w
	r.size.X = 2000 // side by side
	if err := w.Open(r.h, "b.go", nil); err != nil {
		t.Fatal(err)
	}
	r.settle()
	if err := w.Open(r.h, "a.go", nil); err != nil {
		t.Fatal(err)
	}
	r.settle()
	a := w.tabs["a.go"]
	left := w.viewIn(a, paneLeft).ed
	left.SelectRange(r.h, 0, 0)
	r.key("cmd-\\")
	r.frame()
	right := w.viewIn(a, paneRight)
	if right == nil || right.ed == left || w.kside != paneRight || w.Focus() != "file" {
		t.Fatalf("no second view with the keys: L %q R %q kside %d", sideTitles(w, paneLeft), sideTitles(w, paneRight), w.kside)
	}
	at := strings.Index(a.doc.Buf.Snapshot().Text().String(), "Helper") + 1
	right.ed.SelectRange(r.h, at, at)
	r.frame()
	r.key("F12")
	r.waitAsked("Helper").answer <- defAt("b.go")
	r.settle()
	if w.cur.path != "b.go" {
		t.Fatalf("the definition did not land: %q (%q)", w.cur.path, w.Message())
	}
	r.key("ctrl-minus")
	r.settle()
	if w.cur.path != "a.go" || w.kside != paneRight || w.cur.ed != right.ed {
		t.Errorf("back went to side %d's view (right view? %v), want the right view the key came from", w.kside, w.cur.ed == right.ed)
	}
	if m := left.Selections().Main(); m.Head != 0 || m.Anchor != 0 {
		t.Errorf("back moved the LEFT view's caret to %d..%d: the other view's place is lost", m.Anchor, m.Head)
	}
	if m := right.ed.Selections().Main(); m.Head != at {
		t.Fatalf("the right view's caret %d, want %d", m.Head, at)
	}
}
