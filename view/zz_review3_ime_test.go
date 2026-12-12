package view

import (
	"testing"
	"unicode/utf8"

	"github.com/somefunprojects/kaagaz/text/selection"
)

// Review 3, input method (ruling R7).
//
// The builder's tests drive the editor with a hand-made sequence
// (ime_multi_test.go: ReplaceText, SetMarkedRange) that leaves out calls the
// platform really makes. zzr3Gio replays what Gio 0.10.3 does on macOS, read
// from its source (not copied):
//
//	app/os_macos.go gio_setMarkedText: EditorReplace(compose or selection, text);
//	    SetComposingRegion(start, start+runes); SetEditorSelection(end, end)
//	app/os_macos.go gio_insertText:    EditorReplace(compose or selection, text);
//	    SetComposingRegion(-1, -1);          SetEditorSelection(end, end)
//
// and backend/giosurface/gio.go drain() forwards each: key.EditEvent ->
// ReplaceText, key.CompositionEvent -> SetMarkedRange, key.SelectionEvent ->
// SetSelection. Gio keeps the composing range itself between calls
// (app/ime.go editorState.compose, adjusted by its own Replace).
type zzr3Gio struct {
	x          *harness
	cs, ce     int // Gio's compose range in runes; -1: none
	selS, selE int // Gio's idea of the selection
}

func zzr3NewGio(x *harness) *zzr3Gio {
	g := &zzr3Gio{x: x, cs: -1, ce: -1}
	g.frame()
	return g
}

// frame is what a frame's syncIME does: the editor's selection becomes Gio's.
func (g *zzr3Gio) frame() { g.selS, g.selE = g.x.ed.Selection() }

func (g *zzr3Gio) rng() (int, int) {
	s, e := g.cs, g.ce
	if s == -1 {
		s, e = g.selS, g.selE
	}
	return min(s, e), max(s, e)
}

func (g *zzr3Gio) setMarkedText(text string) {
	s, e := g.rng()
	n := utf8.RuneCountInString(text)
	g.x.ed.ReplaceText(s, e, text)
	g.cs, g.ce = s, s+n
	g.x.ed.SetMarkedRange(g.cs, g.ce)
	g.selS, g.selE = g.ce, g.ce
	g.x.ed.SetSelection(g.selS, g.selE)
}

func (g *zzr3Gio) insertText(text string) {
	s, e := g.rng()
	g.x.ed.ReplaceText(s, e, text)
	g.cs, g.ce = -1, -1
	g.x.ed.SetMarkedRange(-1, -1)
	p := s + utf8.RuneCountInString(text)
	g.selS, g.selE = p, p
	g.x.ed.SetSelection(p, p)
}

// Plain typing with three cursors, as Gio delivers a key press: the text
// goes to every cursor (input layer), and then Gio echoes the selection it
// expects. SetSelection replaces the whole selection set with one range
// (ime.go: e.setSel(0, selection.Range{...})), so after the first letter
// two cursors are gone and the second letter is typed at one place.
//
// Promise (R7, and multi-cursor typing as such): "the default types it at
// every cursor" (ime.go ReplaceText).
func TestZZReview3IMEGioTypingKeepsEveryCursor(t *testing.T) {
	x := newHarness(t, "aa\nbb\ncc\n")
	x.setSel(0, selection.Caret(2), selection.Caret(5), selection.Caret(8))
	g := zzr3NewGio(x)
	g.insertText("x")
	if n := len(x.ed.Selections().Ranges()); n != 3 {
		t.Errorf("after one typed letter (Gio's sequence) %d cursors, want 3: %s", n, x.sel())
	}
	g.frame()
	g.insertText("y")
	x.wantText("aaxy\nbbxy\nccxy\n")
}

// A whole composition with three cursors in Gio's sequence. R7: "on commit
// the committed text is inserted at every cursor as one transaction (one
// undo step)". The selection echo after the first setMarkedText removes the
// suspended cursors, so they keep the first letter and never get the text.
func TestZZReview3IMEGioCompositionCommitsAtEveryCursor(t *testing.T) {
	for main := 0; main < 3; main++ {
		x := newHarness(t, "aa\nbb\ncc\n")
		x.setSel(main, selection.Caret(2), selection.Caret(5), selection.Caret(8))
		x.pause(2e9)
		g := zzr3NewGio(x)
		g.setMarkedText("k")
		if n := len(x.ed.Selections().Ranges()); n != 3 {
			t.Errorf("main %d: %d cursors after the composition began, want 3 (two suspended)", main, n)
		}
		g.frame()
		g.setMarkedText("か")
		g.frame()
		g.setMarkedText("漢")
		g.frame()
		g.insertText("漢字")
		if got, want := x.text(), "aa漢字\nbb漢字\ncc漢字\n"; got != want {
			t.Errorf("main %d: text %q, want %q", main, got, want)
		}
		if n := len(x.ed.Selections().Ranges()); n != 3 {
			t.Errorf("main %d: %d cursors after the commit, want 3", main, n)
		}
		x.do("edit.undo")
		if got := x.text(); got != "aa\nbb\ncc\n" {
			t.Errorf("main %d: after one undo %q, want the text from before the composition", main, got)
		}
	}
}

// A cancelled composition in Gio's sequence: setMarkedText("") then nothing.
// R7: "on cancel nothing changed anywhere".
func TestZZReview3IMEGioCancelLeavesNothing(t *testing.T) {
	x := newHarness(t, "aa\nbb\ncc\n")
	x.setSel(1, selection.Caret(2), selection.Caret(5), selection.Caret(8))
	g := zzr3NewGio(x)
	g.setMarkedText("k")
	g.frame()
	g.setMarkedText("か")
	g.frame()
	g.setMarkedText("")
	x.wantText("aa\nbb\ncc\n")
	if n := len(x.ed.Selections().Ranges()); n != 3 {
		t.Errorf("%d cursors after a cancelled composition, want 3: %s", n, x.sel())
	}
}

// The suspended ranges are known only "if the marked range is exactly what
// the editor's latest entry inserted" (ime.go suspend). Another writer's
// entry that lands between the first keystroke and the mark (two calls of
// one event batch; the agent commits from its own goroutine) makes the
// latest entry the agent's: nothing is suspended, and the first letter
// stays at the other cursors for good, on commit and on cancel.
//
// R7: commit: "the committed text is inserted at every cursor"; cancel:
// "nothing changed anywhere". The builder's own sequence, no SetSelection.
func TestZZReview3IMEForeignEditBetweenFirstKeyAndMark(t *testing.T) {
	start := func() *harness {
		x := newHarness(t, "aa\nbb\ncc\nzz\n")
		x.setSel(0, selection.Caret(2), selection.Caret(5), selection.Caret(8))
		a, b := x.ed.Selection()
		x.ed.ReplaceText(min(a, b), max(a, b), "k") // aak bbk cck
		z2Agent(t, x, 13, 14, "Z")                  // far away, in the last line
		_, h := x.ed.Selection()
		x.ed.SetMarkedRange(h-1, h)
		return x
	}
	x := start()
	imeUpdate(t, x, "漢字")
	x.ed.SetMarkedRange(0, 0)
	x.wantText("aa漢字\nbb漢字\ncc漢字\nzZ\n")

	x = start()
	imeUpdate(t, x, "")
	x.ed.SetMarkedRange(0, 0)
	x.wantText("aa\nbb\ncc\nzZ\n")
}

// Composition begun over selections that touch. "ab" with a selected and b
// selected: the first key gives "kk", the main one's k marked, the other's
// suspended right behind it.
func TestZZReview3IMEAdjacentSelections(t *testing.T) {
	for main := 0; main < 2; main++ {
		x := newHarness(t, "ab\n")
		x.setSel(main, selection.Range{Anchor: 0, Head: 1}, selection.Range{Anchor: 1, Head: 2})
		imeStart(x, "k")
		x.wantText("kk\n")
		imeUpdate(t, x, "か")
		imeUpdate(t, x, "漢字")
		x.ed.SetMarkedRange(0, 0)
		if got := x.text(); got != "漢字漢字\n" {
			t.Errorf("main %d: text %q, want %q", main, got, "漢字漢字\n")
		}
		if n := len(x.ed.Selections().Ranges()); n != 2 {
			t.Errorf("main %d: %d cursors, want 2: %s", main, n, x.sel())
		}
	}
}

// The first key of a composition typed over a selection that already is
// that letter changes nothing there, so the entry suspend reads has fewer
// edits than there are cursors (or is an older entry altogether).
func TestZZReview3IMEFirstKeyEqualsSelectedText(t *testing.T) {
	x := newHarness(t, "k1\nx2\nk3\n")
	x.setSel(1, selection.Range{Anchor: 0, Head: 1}, selection.Range{Anchor: 3, Head: 4}, selection.Range{Anchor: 6, Head: 7})
	imeStart(x, "k")
	x.wantText("k1\nk2\nk3\n")
	imeUpdate(t, x, "漢字")
	x.ed.SetMarkedRange(0, 0)
	x.wantText("漢字1\n漢字2\n漢字3\n")
}
