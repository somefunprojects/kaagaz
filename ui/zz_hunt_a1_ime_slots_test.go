package ui

import (
	"testing"

	"github.com/somefunprojects/kaagaz/port"
)

// Angle 1 — R91 IME composition in input slots (Replace, Go to symbol, Quick open).
// ui/find.go:191 only guards KeyEscape and KeyEnter while w.inp.ed.Composing().
// Other IME candidate-navigation keys (Tab in Replace, Up/Down in Quick open
// and Go to symbol) bypass the composing editor: Tab rips focus to the other
// Replace line mid-composition, and Up/Down moves picker selection mid-composition.
func TestZZHuntA1IMESlotsReplaceTabAndPickerArrows(t *testing.T) {
	t.Run("ReplaceTabDuringCompositionDoesNotSwapLines", func(t *testing.T) {
		r := newDefRig(t)
		r.w.Run(r.h, CmdReplace)
		r.frame()
		if r.w.inp == nil || !r.w.inp.repl {
			t.Fatal("premise: replace box not open")
		}
		// Ensure focus is on the find line (onRepl == false).
		if r.w.inp.onRepl {
			r.w.replaceSwap(r.h)
			r.frame()
		}
		ti := r.w.TextInput()
		a, b := ti.Selection()
		ti.ReplaceText(a, b, "ka")
		ti.SetMarkedRange(a, a+2)
		ti.SetSelection(a+2, a+2)
		r.frame()
		if !r.w.inp.ed.Composing() {
			t.Fatal("premise: find line is not composing")
		}

		// Tab during an active IME composition must not swap lines and abort composition.
		r.w.Event(r.h, port.Stroke{Key: port.KeyTab})
		r.frame()
		if r.w.inp.onRepl {
			t.Fatalf("Tab during IME composition in Replace ripped focus to the replace line (onRepl=%v)", r.w.inp.onRepl)
		}
		if !r.w.inp.ed.Composing() {
			t.Fatal("Tab during IME composition ended the composition in the find line")
		}
	})

	t.Run("QuickOpenDownArrowDuringCompositionDoesNotMoveSelection", func(t *testing.T) {
		w, s, _ := newSearchIn(t, map[string]string{
			"a.go": "package p\n\nfunc Alpha() {}\n",
			"b.go": "package p\n\nfunc Beta() {}\n",
			"c.go": "package p\n\nfunc Gamma() {}\n",
		})
		s.open("a.go")
		s.open("b.go")
		s.open("c.go")
		s.frame()

		w.Run(s.h, CmdQuickOpen)
		s.frame()
		if w.inp == nil || w.inp.open == nil {
			t.Fatal("premise: quick open not open")
		}
		ti := w.TextInput()
		ti.ReplaceText(0, 0, "g")
		ti.SetMarkedRange(0, 1)
		ti.SetSelection(1, 1)
		s.frame()
		if !w.inp.ed.Composing() {
			t.Fatal("premise: quick open input is not composing")
		}
		rows, selBefore := w.QuickRows()
		if len(rows) < 2 {
			t.Fatalf("premise: need at least 2 matching rows, got %v", rows)
		}

		// Down arrow while composing belongs to the IME candidate list, not the file list.
		w.Event(s.h, port.Stroke{Key: port.KeyDown})
		s.frame()
		_, selAfter := w.QuickRows()
		if selAfter != selBefore {
			t.Fatalf("Down arrow during IME composition in Quick Open moved list selection from %d to %d", selBefore, selAfter)
		}
	})

	t.Run("SymbolFileDownArrowDuringCompositionDoesNotMoveSelection", func(t *testing.T) {
		w, s, _ := newSearchIn(t, map[string]string{
			"a.go": "package p\n\nfunc Alpha() {}\n\nfunc AlsoAlpha() {}\n",
		})
		s.open("a.go")
		s.settle()
		s.frame()

		w.Run(s.h, CmdSymbolFile)
		s.settle()
		s.frame()
		if w.inp == nil || w.inp.symFile == nil {
			t.Fatalf("premise: go to symbol in file not open (msg=%q)", w.Message())
		}
		ti := w.TextInput()
		ti.ReplaceText(0, 0, "a")
		ti.SetMarkedRange(0, 1)
		ti.SetSelection(1, 1)
		s.frame()
		if !w.inp.ed.Composing() {
			t.Fatal("premise: symbol input is not composing")
		}
		w.symbolFileSync(s.h)
		if len(w.inp.symFile.rows) < 2 {
			t.Fatalf("premise: need at least 2 symbol rows, got %d", len(w.inp.symFile.rows))
		}
		selBefore := w.inp.symFile.sel

		w.Event(s.h, port.Stroke{Key: port.KeyDown})
		s.frame()
		if selAfter := w.inp.symFile.sel; selAfter != selBefore {
			t.Fatalf("Down arrow during IME composition in Go to symbol moved selection from %d to %d", selBefore, selAfter)
		}
	})
}
