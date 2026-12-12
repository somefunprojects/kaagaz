package ui

import (
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
)

// BIG (R36, relayout drops painted w.lay.inputBox):
// relayout() (ui/frame.go) preserves the painted inner rects of the input slot
// (keep.inputText, keep.inputOther, keep.inputAll, keep.quick, keep.sym) but
// overwrites w.lay.inputBox with doLayout()'s newly computed rect. Because
// pointer() gates input-slot clicks (including replacePress for inputOther and
// inputAll) on in(w.lay.inputBox, e.Pos), any between-frame relayout() that
// shifts doLayout()'s inputBox away from the last painted frame (e.g. a narrow
// two-side focus move where tab-strip heights differ) makes clicking the
// painted "replace all" button or input text line close the input slot instead
// of acting on what the last frame painted.
func TestZZRevCutCRelayoutPreservesInputBoxHitRect(t *testing.T) {
	setupNarrowSplit := func(t *testing.T, aContent string) (*Workspace, *surface) {
		t.Helper()
		w, _, s := newMemWorkspace(t, map[string]string{
			"a.go": aContent,
			"b.go": "package p\nfunc B() {}\n",
		}, "a.go", nil)
		s.size = port.Point{X: 1600, Y: 600}
		s.settle()
		if rv := w.reviewTab(); rv != nil {
			w.closeView(s.h, w.whereIs(rv), rv)
		}
		s.frame()

		// Open b.go on paneLeft so paneLeft has 2 tabs (tab strip visible),
		// then switch back to a.go and split a.go side-by-side to paneRight
		// (1 tab, no strip). Then narrow the window so only kside is shown.
		w.openListed(s.h, "b.go")
		s.settle()
		w.openListed(s.h, "a.go")
		s.settle()
		if !w.Run(s.h, CmdTabSplit) {
			t.Fatalf("setup: CmdTabSplit failed: %q", w.Message())
		}
		s.frame()
		w.focusSide(s.h, paneLeft)
		s.size = port.Point{X: 220, Y: 500}
		s.frame()
		if len(w.sides[paneLeft].tabs) != 2 || len(w.sides[paneRight].tabs) != 1 {
			t.Fatalf("setup: tabs L=%d R=%d, want 2 and 1", len(w.sides[paneLeft].tabs), len(w.sides[paneRight].tabs))
		}
		if w.lay.strips[paneLeft].tabs.Dy() <= 0 || w.lay.body[paneRight].Dx() > 0 {
			t.Fatalf("setup: expected narrow single-side paneLeft with tab strip, got stripL=%+v bodyR=%+v", w.lay.strips[paneLeft].tabs, w.lay.body[paneRight])
		}
		return w, s
	}

	t.Run("replace_all_button_after_relayout", func(t *testing.T) {
		w, s := setupNarrowSplit(t, "package p\nvar alpha = 1\nvar alpha2 = alpha\n")
		if !w.Run(s.h, CmdReplace) {
			t.Fatalf("CmdReplace failed: %q", w.Message())
		}
		s.typ("alpha")
		s.press(port.KeyTab, 0)
		s.typ("OMEGA")
		s.frame()

		if w.lay.inputAll.Dy() <= 0 {
			t.Fatalf("setup: expected painted replace-all button, got %+v", w.lay.inputAll)
		}
		allMid := port.Point{
			X: (w.lay.inputAll.Min.X + w.lay.inputAll.Max.X) / 2,
			Y: (w.lay.inputAll.Min.Y + w.lay.inputAll.Max.Y) / 2,
		}
		if !in(w.lay.inputBox, allMid) {
			t.Fatalf("setup: inputAll mid %+v not inside inputBox %+v", allMid, w.lay.inputBox)
		}

		// Between frames, focus shifts to paneRight (1 tab, no strip), which
		// triggers relayout() organically via moveFocus.
		w.moveFocus(s.h, paneRight)

		// Click the painted "replace all" button before another frame paints.
		s.click(allMid, 1)
		s.frame()

		if w.inp == nil {
			t.Fatalf("clicking painted replace-all button after relayout closed the replace bar instead of replacing all")
		}
		if got := w.Text(); !strings.Contains(got, "OMEGA") || strings.Contains(got, "alpha") {
			t.Fatalf("painted replace-all click after relayout did not replace matches:\n%s", got)
		}
	})

	t.Run("symbol_picker_input_click_after_relayout", func(t *testing.T) {
		w, s := setupNarrowSplit(t, outlineGo)
		s.until("outline", func() bool {
			_, _, _, ready, ok := w.cur.ed.Outline()
			return ready && ok
		})
		if !w.Run(s.h, CmdSymbolFile) {
			t.Fatalf("CmdSymbolFile failed: %q", w.Message())
		}
		s.frame()

		if w.lay.inputText.Dy() <= 0 {
			t.Fatalf("setup: expected painted inputText, got %+v", w.lay.inputText)
		}
		textMid := port.Point{
			X: (w.lay.inputText.Min.X + w.lay.inputText.Max.X) / 2,
			Y: (w.lay.inputText.Min.Y + w.lay.inputText.Max.Y) / 2,
		}
		if !in(w.lay.inputBox, textMid) {
			t.Fatalf("setup: inputText mid %+v not inside inputBox %+v", textMid, w.lay.inputBox)
		}

		// Between frames, focus shifts to paneRight (1 tab, no strip), calling relayout().
		w.moveFocus(s.h, paneRight)

		// Click inside the painted symbol query input box before another frame paints.
		s.click(textMid, 1)
		s.frame()

		if w.inp == nil || w.inp.kind != inputSymbolFile {
			t.Fatalf("clicking painted symbol input box after relayout closed the picker (inp=%v)", w.inp)
		}
	})
}
