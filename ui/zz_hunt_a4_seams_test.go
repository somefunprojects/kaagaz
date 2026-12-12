package ui

import (
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/internal/godecl"
	"github.com/somefunprojects/kaagaz/port"
)

// TestZZHuntA4SymbolFileArrowAfterFileGrowsPastOutlineLimitNoPanic verifies
// that pressing Down in inputSymbolFile after the file grows past
// godecl.MaxBytes closes the picker cleanly instead of panicking on nil w.inp.
func TestZZHuntA4SymbolFileArrowAfterFileGrowsPastOutlineLimitNoPanic(t *testing.T) {
	w, _, s := newOutline(t, outlineGo)
	if !w.Run(s.h, CmdSymbolFile) {
		t.Fatalf("CmdSymbolFile failed: %q", w.Message())
	}
	s.frame()
	if w.inp == nil || w.inp.symFile == nil {
		t.Fatal("inputSymbolFile did not open")
	}

	// Grow the file past godecl.MaxBytes so ed.Outline() returns ok=false.
	ed := w.cur.ed
	big := "// " + strings.Repeat("x", godecl.MaxBytes+64) + "\n"
	n := ed.Len()
	ed.ReplaceText(n, n, big)

	// Pressing Down calls moveSymbolSel -> symbolFileSync -> closeInput (sets w.inp = nil),
	// which must not panic on w.inp.symFile.
	s.press(port.KeyDown, 0)
	s.frame()
	if w.inp != nil {
		t.Fatalf("expected inputSymbolFile to close when file grew past outline limit")
	}
}

// TestZZHuntA4RelayoutPreservesSymbolAndReplaceHitRects verifies R36:
// relayout() between frames must preserve w.lay.sym, w.lay.symRows,
// w.lay.inputOther, and w.lay.inputAll alongside w.lay.quick and w.lay.inputText.
func TestZZHuntA4RelayoutPreservesSymbolAndReplaceHitRects(t *testing.T) {
	t.Run("symbol_picker", func(t *testing.T) {
		w, _, s := newOutline(t, outlineGo)
		if !w.Run(s.h, CmdSymbolFile) {
			t.Fatalf("CmdSymbolFile failed: %q", w.Message())
		}
		s.frame()
		if w.lay.sym.Dy() <= 0 || w.lay.symRows == 0 {
			t.Fatalf("expected painted symbol list, got sym=%+v rows=%d", w.lay.sym, w.lay.symRows)
		}
		wantSym, wantRows := w.lay.sym, w.lay.symRows
		w.relayout()
		if w.lay.sym != wantSym || w.lay.symRows != wantRows {
			t.Fatalf("relayout dropped symbol picker layout: got (%+v, %d), want (%+v, %d)",
				w.lay.sym, w.lay.symRows, wantSym, wantRows)
		}
	})

	t.Run("replace_bar", func(t *testing.T) {
		w, _, s := newOutline(t, outlineGo)
		if !w.Run(s.h, CmdReplace) {
			t.Fatalf("CmdReplace failed: %q", w.Message())
		}
		s.frame()
		if w.lay.inputOther.Dy() <= 0 || w.lay.inputAll.Dy() <= 0 {
			t.Fatalf("expected painted replace rects, got other=%+v all=%+v", w.lay.inputOther, w.lay.inputAll)
		}
		wantOther, wantAll := w.lay.inputOther, w.lay.inputAll
		w.relayout()
		if w.lay.inputOther != wantOther || w.lay.inputAll != wantAll {
			t.Fatalf("relayout dropped replace rects: got (other=%+v, all=%+v), want (other=%+v, all=%+v)",
				w.lay.inputOther, w.lay.inputAll, wantOther, wantAll)
		}
	})
}
