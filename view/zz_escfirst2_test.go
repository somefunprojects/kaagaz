package view

import (
	"strconv"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/selection"
)

// Re-review of be-esc (keepFirst). "Same count: the first keeps its place
// counted from the top" assumes cursors never pass one another. Home
// (cursor.lineStart, smart: indentation, then column 0) swaps two carets on
// one line: the one at column 0 goes to the indentation, the one at the
// indentation goes to column 0. The first cursor is the one that moved
// right; esc must keep it.
func TestZZEscFirstHomeSwapsCarets(t *testing.T) {
	x := newHarness(t, "    xy\nzz\n")
	x.setSel(0, selection.Caret(0))                     // the person starts at column 0
	x.setSel(1, selection.Caret(0), selection.Caret(4)) // and adds one at the indentation (alt-click)
	if f := x.ed.Selections().First(); f != selection.Caret(0) {
		t.Fatalf("setup: first %v; %s", f, x.sel())
	}
	x.do("cursor.lineStart") // the first goes to 4, the added one to 0
	if f := x.ed.Selections().First(); f != selection.Caret(4) {
		t.Errorf("after Home the first cursor is %v, want the caret at 4 (it moved from 0); %s", f, x.sel())
	}
	x.do("select.collapse")
	x.wantSel("4")
}

// The same with alt-click, the way a person adds the second caret.
func TestZZEscFirstHomeSwapsAltClick(t *testing.T) {
	x := newHarness(t, "    xy\nzz\n")
	x.click(0, 1.5, 1, 0)           // in the indentation, column 1
	x.click(0, 4.2, 1, port.ModAlt) // a cursor at the text (column 4)
	if rs := x.ed.Selections().Ranges(); len(rs) != 2 {
		t.Fatalf("setup: %s", x.sel())
	}
	if f := x.ed.Selections().First(); f.Head < 1 || f.Head > 3 {
		t.Fatalf("setup: first %v, want a caret in the indentation; %s", f, x.sel())
	}
	x.do("cursor.lineStart") // the indentation caret goes to 4, the one at 4 goes to 0
	x.do("select.collapse")
	x.wantSel("4")
}

// An edit whose deletions overlap leaves fewer carets than cursors; the
// first, elsewhere, moved, so "found by value" misses it and the main
// (newest) one is kept instead.
func TestZZEscFirstOverlappingDeletes(t *testing.T) {
	x := newHarness(t, "ab cd\nxyz\n")
	x.setSel(0, selection.Caret(8)) // the person starts in "xyz"
	x.setSel(1, selection.Caret(8), selection.Caret(5))
	x.setSel(2, selection.Caret(5), selection.Caret(8), selection.Caret(4)) // then 4, the newest
	if f := x.ed.Selections().First(); f != selection.Caret(8) {
		t.Fatalf("setup: first %v; %s", f, x.sel())
	}
	x.do("delete.wordLeft") // 4 and 5 both delete back to 3: the deletions overlap
	t.Logf("after: %q %s", x.text(), x.sel())
	x.do("select.collapse")
	x.wantSel("4") // "ab \n|z": the caret that was the first (it deleted "xy")
}

// Undo then redo of that overlapping edit, then esc.
func TestZZEscFirstOverlappingDeletesRedo(t *testing.T) {
	x := newHarness(t, "ab cd\nxyz\n")
	x.setSel(0, selection.Caret(8))
	x.setSel(1, selection.Caret(8), selection.Caret(5))
	x.setSel(2, selection.Caret(5), selection.Caret(8), selection.Caret(4))
	x.pause(2e9)
	x.do("delete.wordLeft")
	x.pause(2e9)
	x.do("edit.undo")
	x.do("cursor.docStart")
	x.do("edit.redo")
	t.Logf("after redo: %q %s", x.text(), x.sel())
	x.do("select.collapse")
	x.wantSel("4")
}

// Undo/redo chain: cursors added above the first, two typing groups, undo
// both, redo both; esc keeps the first (the bottom one) at every step.
func TestZZEscFirstUndoRedoChain(t *testing.T) {
	x := newHarness(t, "aa\nbb\ncc\n")
	x.setSel(0, selection.Caret(8)) // the person starts on line 3
	x.do("select.addCursorAbove")
	x.do("select.addCursorAbove")
	x.pause(2e9)
	x.do("edit.newline") // a group of its own
	x.pause(2e9)
	x.typ("Z")
	x.pause(2e9)
	check := func(step string) {
		t.Helper()
		if n := len(x.ed.Selections().Ranges()); n != 3 {
			t.Fatalf("%s: %d cursors, want 3; %s", step, n, x.sel())
		}
		last := x.ed.Selections().Ranges()[2]
		if f := x.ed.Selections().First(); f != last {
			t.Errorf("%s: first %v, want the bottom cursor %v; %s", step, f, last, x.sel())
		}
	}
	check("typed")
	x.do("edit.undo")
	check("undo 1")
	x.do("edit.undo")
	check("undo 2")
	x.do("cursor.docStart")
	x.do("edit.redo")
	check("redo 1")
	x.do("cursor.docStart")
	x.do("edit.redo")
	check("redo 2")
}

// Esc, then undo of the edit made with several cursors: the cursors come
// back with their first; esc again keeps it.
func TestZZEscFirstUndoAfterEsc(t *testing.T) {
	x := newHarness(t, "aa\nbb\ncc\n")
	x.setSel(0, selection.Caret(5)) // line 2
	x.do("select.addCursorAbove")
	x.do("select.addCursorBelow")
	x.pause(2e9)
	x.typ("Z")
	x.do("select.collapse")
	x.wantSel("7") // "aaZ\nbbZ|"
	x.pause(2e9)
	x.typ("Y")
	x.pause(2e9)
	x.do("edit.undo")
	x.do("edit.undo")
	if n := len(x.ed.Selections().Ranges()); n != 3 {
		t.Fatalf("undo: %s", x.sel())
	}
	x.do("select.collapse")
	x.wantSel("5")
}

// IME with cursors added below, and with one added by alt-click above and
// one below: the commit keeps the first.
func TestZZEscFirstIMEMixed(t *testing.T) {
	for _, tc := range []struct {
		name  string
		build func(x *harness)
		want  int // the first caret's offset after "é" is committed at each
	}{
		{"below", func(x *harness) {
			x.setSel(0, selection.Caret(2))
			x.do("select.addCursorBelow")
			x.do("select.addCursorBelow")
		}, 4},
		{"middle", func(x *harness) {
			x.setSel(0, selection.Caret(5))
			x.do("select.addCursorBelow")
			x.do("select.addCursorAbove")
		}, len("aaé\nbbé")},
		{"altclick", func(x *harness) {
			x.setSel(0, selection.Caret(5))
			rs := append(x.ed.Selections().Ranges(), selection.Caret(8))
			x.setSel(1, rs...)
			rs = append(x.ed.Selections().Ranges(), selection.Caret(2))
			x.setSel(2, rs...)
		}, len("aaé\nbbé")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			x := newHarness(t, "aa\nbb\ncc\n")
			tc.build(x)
			if n := len(x.ed.Selections().Ranges()); n != 3 {
				t.Fatalf("setup: %s", x.sel())
			}
			x.pause(2e9)
			imeStart(x, "e")
			imeUpdate(t, x, "é")
			x.ed.SetMarkedRange(0, 0)
			x.wantText("aaé\nbbé\nccé\n")
			x.do("select.collapse")
			x.wantSel(strconv.Itoa(tc.want))
		})
	}
}

// Redo of an edit that merged two added cursors (not the first).
func TestZZEscFirstRedoMerged(t *testing.T) {
	x := newHarness(t, "foo\nfoofoo\n")
	x.setSel(0, selection.Range{Anchor: 0, Head: 3})
	x.do("select.addNextOccurrence")
	x.do("select.addNextOccurrence")
	x.pause(2e9)
	x.do("delete.charLeft")
	x.wantText("\n\n")
	x.pause(2e9)
	x.do("edit.undo")
	x.do("cursor.docEnd")
	x.do("edit.redo")
	x.wantText("\n\n")
	x.do("select.collapse")
	x.wantSel("0")
}
