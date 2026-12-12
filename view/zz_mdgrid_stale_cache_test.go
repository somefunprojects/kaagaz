package view

import (
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/text/selection"
)

func editDoc(t *testing.T, r *prose1bRig, from, to int, text string) {
	t.Helper()
	snap := r.doc.Buf.Snapshot()
	cs, err := change.New(snap.Text().Len(), change.Replace{Start: from, End: to, Text: text})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.doc.Buf.Apply(buffer.Tx{Actor: Agent, Base: snap.Rev(), Changes: cs}); err != nil {
		t.Fatal(err)
	}
}

// Open question 2: can a stale box show after a text change?
// lookupGrid builds its cache key without the delimiter row (first+1). Editing
// only the delimiter row to stop wrapping keeps the stale boxed gridBox alive
// in grid.boxes (marked used every frame); editing it to wrap keeps the stale
// in-place gridBox.
func TestZZMdgridStaleBoxAfterDelimiterEdit(t *testing.T) {
	t.Run("shorten-delimiter-keeps-stale-box", func(t *testing.T) {
		longDelim := "|" + strings.Repeat("-", 120) + "|---|\n"
		src := "| A | B |\n" + longDelim + "| 1 | 2 |\n\nafter\n"
		r := newProse1bRig(t, src, 500, 800)
		r.ed.setSel(0, selection.Caret(r.ed.text.Len()))
		r.settle()
		if !hasGridBox(r.ed) {
			t.Fatal("premise: wrapping delimiter row produces a boxed grid")
		}
		// Shorten only the delimiter row so every source line fits on one row.
		from := r.ed.text.LineStart(1)
		to := r.ed.text.LineEnd(1)
		editDoc(t, r, from, to, "|---|---|")
		r.settle()
		r.ed.setSel(0, selection.Caret(r.ed.text.Len()))
		r.settle()
		if hasGridBox(r.ed) {
			t.Fatal("stale read-only grid box stayed after shortening the delimiter row so every line fits one row")
		}
		if r.ed.gridShown(0) == nil {
			t.Fatal("expected in-place grid after shortening the delimiter row")
		}
	})

	t.Run("lengthen-delimiter-keeps-stale-inplace", func(t *testing.T) {
		src := "| A | B |\n|---|---|\n| 1 | 2 |\n\nafter\n"
		r := newProse1bRig(t, src, 500, 800)
		r.ed.setSel(0, selection.Caret(r.ed.text.Len()))
		r.settle()
		if r.ed.gridShown(0) == nil || hasGridBox(r.ed) {
			t.Fatal("premise: short table shows in-place grid")
		}
		// Lengthen only the delimiter row so it wraps onto multiple rows.
		from := r.ed.text.LineStart(1)
		to := r.ed.text.LineEnd(1)
		editDoc(t, r, from, to, "|"+strings.Repeat("-", 120)+"|---|")
		r.settle()
		r.ed.setSel(0, selection.Caret(r.ed.text.Len()))
		r.settle()
		if !hasGridBox(r.ed) {
			t.Fatal("stale in-place grid kept after lengthening the delimiter row past wrapW; want boxed grid")
		}
	})
}

// Open question 2: can a stale box show after a font or tab-width change?
// Editor.setTheme triggers reshape() when InterfaceFont bytes change under the
// same family name, but reshape() does not clear grid.boxes and grid.env does
// not include InterfaceFont, CodeFont or TabWidth.
func TestZZMdgridStaleCacheOnFontBytesAndTabWidth(t *testing.T) {
	t.Run("interface-font-bytes", func(t *testing.T) {
		src := "| Area | Decision |\n|---|---|\n| Toolkit | " + strings.Repeat("words that wrap ", 10) + "|\n\nafter\n"
		r := newProse1bRig(t, src, 500, 800)
		r.ed.setSel(0, selection.Caret(r.ed.text.Len()))
		r.settle()
		if !hasGridBox(r.ed) {
			t.Fatal("premise: boxed grid")
		}
		// Change Theme.InterfaceFont bytes under the same family name.
		// Editor.setTheme marks relay=true and calls reshape(), which replaces
		// e.cache, but grid.env only checks e.Font/charW/lineH/bf.Family.
		th := r.ed.Theme
		th.InterfaceFont = "fake-font-bytes-v2"
		clear(r.shaper.seen)
		r.ed.SetTheme(th)
		r.settle()
		if len(r.shaper.seen["Toolkit"]) == 0 {
			t.Fatal("grid box reused stale cached LineLayout after Theme.InterfaceFont bytes changed")
		}
	})

	t.Run("tab-width", func(t *testing.T) {
		src := "| Col | Val |\n|---|---|\n| a\tb | " + strings.Repeat("words that wrap ", 10) + "|\n\nafter\n"
		r := newProse1bRig(t, src, 500, 800)
		r.ed.setSel(0, selection.Caret(r.ed.text.Len()))
		r.settle()
		gb1 := gridOf(r, 0)
		if gb1 == nil || !gb1.boxed {
			t.Fatal("premise: boxed grid")
		}
		w4 := gb1.rows[1][0].ll.Width
		r.ed.TabWidth = 8
		r.settle()
		gb2 := gridOf(r, 0)
		if gb2 == nil {
			t.Fatal("no grid after TabWidth change")
		}
		if w8 := gb2.rows[1][0].ll.Width; w8 <= w4 {
			t.Fatalf("grid cell with tab kept stale width %v after TabWidth 4 -> 8 (got %v)", w4, w8)
		}
	})
}
