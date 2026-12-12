package ui

import (
	"strings"
	"testing"
)

// h7 (notes/design/18-ime-sync.md): a composition belongs to the editor it
// began in. The keys move to another editor (a press in the code, a slot
// closing) before or after the platform hears, and the input method's
// commit, in the old editor's offsets, lands in neither. The first is
// rev2-nav-menu a5f36bd7's press case on editor's rig.

func h7FileText(r *defRig) string { return r.w.cur.doc.Buf.Snapshot().Text().String() }

// h7ComposeInBox opens a comment box on "Helper" and leaves "ni" marked in it.
func h7ComposeInBox(t *testing.T, r *defRig) {
	t.Helper()
	at := strings.Index(h7FileText(r), "Helper")
	r.w.cur.ed.SelectRange(r.h, at, at+6)
	r.frame()
	r.w.Run(r.h, CmdComment)
	r.frame()
	if r.w.comp == nil || r.w.target() != paneComposer {
		t.Fatal("no comment box")
	}
	ti := r.w.TextInput()
	ti.ReplaceText(0, 0, "ni")
	ti.SetMarkedRange(0, 2)
	r.frame()
}

// The commit after a frame: what Gio sends when the input method answers
// discardMarkedText by committing while Gio still holds the old composing
// range (app/window.go updateState keeps it across the report). Today: "に"
// replaces the code's first two letters.
func TestH7BoxCommitAfterPressAndFrame(t *testing.T) {
	r := newDefRig(t)
	before := h7FileText(r)
	h7ComposeInBox(t, r)
	r.press(r.point("Other"), 0)
	r.frame()
	ti := r.w.TextInput()
	ti.ReplaceText(0, 2, "に")
	ti.SetMarkedRange(-1, -1)
	r.frame()
	if got := h7FileText(r); got != before {
		t.Fatalf("the comment box's composition landed in the code: starts %q", got[:12])
	}
}

// The commit in the same drain as the press, before any report.
func TestH7BoxCommitAfterPressSameDrain(t *testing.T) {
	r := newDefRig(t)
	before := h7FileText(r)
	h7ComposeInBox(t, r)
	r.press(r.point("Other"), 0)
	ti := r.w.TextInput()
	ti.ReplaceText(0, 2, "に")
	ti.SetMarkedRange(-1, -1)
	ti.SetSelection(1, 1)
	r.frame()
	if got := h7FileText(r); got != before {
		t.Fatalf("the comment box's composition landed in the code: starts %q", got[:12])
	}
}

// The find slot: a composition in it, a press in the code, the commit.
func TestH7FindSlotCommitAfterPress(t *testing.T) {
	r := newDefRig(t)
	before := h7FileText(r)
	r.chord('f', 0)
	r.frame()
	if r.w.inp == nil {
		t.Fatal("no find slot")
	}
	ti := r.w.TextInput()
	a, b := ti.Selection()
	ti.ReplaceText(a, b, "ni")
	ti.SetMarkedRange(min(a, b), min(a, b)+2)
	r.frame()
	r.press(r.point("Other"), 0)
	ti = r.w.TextInput()
	ti.ReplaceText(min(a, b), min(a, b)+2, "に")
	ti.SetMarkedRange(-1, -1)
	r.frame()
	if got := h7FileText(r); got != before {
		t.Fatalf("the find slot's composition landed in the code: starts %q", got[:12])
	}
}
