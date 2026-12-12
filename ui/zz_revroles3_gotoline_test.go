package ui

import (
	"strings"
	"testing"
)

// When focus is on the review (or results) side and the user opens Quick Open
// (cmd-P) or Search (cmd-shift-F), the input slot opens over the file side
// (inp.pane == paneLeft) while recording inp.from == review/results side.
// Pressing ctrl-G (CmdGoToLine) while that slot is open switches the slot to
// Go to line (because inp.pane == paneLeft), keeping inp.from on the non-file
// side. Pressing Enter runs gotoGo: closeInput(h, true) restores w.kside to
// inp.from (review/results), so focusedEditor() returns nil and gotoGo
// silently drops the jump (and any error message) instead of jumping the file
// editor (w.cur.ed) as in 3db9f5c5.
func TestZZRevRoles3GotoFromInputOverNonFileSide(t *testing.T) {
	for _, tc := range []struct {
		name string
		open string
	}{
		{"QuickOpen", CmdQuickOpen},
		{"Search", CmdSearch},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w, s, _ := newSearch(t)
			s.settle()
			wantKinds(t, w, "file|review")

			// Put a.go's caret at line 1 (offset 0) so a jump to line 2 is visible.
			ed := w.cur.ed
			ed.SelectRange(paneHost{s.h}, 0, 0)
			if got := ed.TextView().Text.LineCount(); got < 2 {
				t.Fatalf("setup: a.go has %d lines, need >= 2", got)
			}
			wantOff := ed.TextView().Text.LineStart(1)
			if wantOff == 0 {
				t.Fatal("setup: line 2 starts at 0")
			}

			// Move keys to the review side, then open Quick Open or Search.
			w.focusSide(s.h, paneRight)
			s.frame()
			if w.Focus() != "review" {
				t.Fatalf("setup: focus=%q, want review", w.Focus())
			}
			w.Run(s.h, tc.open)
			s.frame()
			if w.inp == nil {
				t.Fatalf("setup: %s did not open input slot", tc.open)
			}

			// Switch the open slot to Go to line, type "2", and press Enter.
			if !w.Run(s.h, CmdGoToLine) || w.inp == nil || w.inp.kind != inputGoto {
				t.Fatalf("setup: CmdGoToLine did not open over %s (msg=%q)", tc.open, w.Message())
			}
			s.typeText("2")
			s.key("enter")
			s.frame()

			if got := ed.Selections().Main().Head; got != wantOff {
				t.Fatalf("goto 2 from %s while review focused: caret=%d, want %d (line 2); msg=%q", tc.name, got, wantOff, w.Message())
			}
		})
	}

	t.Run("InvalidInputReportsError", func(t *testing.T) {
		w, s, _ := newSearch(t)
		s.settle()
		w.focusSide(s.h, paneRight)
		s.frame()
		w.Run(s.h, CmdQuickOpen)
		s.frame()
		if !w.Run(s.h, CmdGoToLine) || w.inp == nil || w.inp.kind != inputGoto {
			t.Fatalf("setup: CmdGoToLine did not open (msg=%q)", w.Message())
		}
		s.typeText("abc")
		s.key("enter")
		s.frame()

		if !strings.Contains(w.Message(), "Invalid line number") {
			t.Fatalf("goto \"abc\" from QuickOpen while review focused: msg=%q, want \"Invalid line number\"", w.Message())
		}
	})
}
