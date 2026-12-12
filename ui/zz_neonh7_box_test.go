package ui

import (
	"strings"
	"testing"
)

// h7 review: reviewer's failing tests at the workspace.

// Composing in the comment box with a clause selected (or caret at the end
// of the marked text), then clicking into the code: if the input method
// edits its selected clause (or inserts at its caret inside its still-open
// composing range) before the next frame, nothing may land in the code.
func TestNeonH7BoxClauseEditAfterPressDoesNotLandInCode(t *testing.T) {
	for _, tc := range []struct {
		name    string
		selS    int
		selE    int
		repS    int
		repE    int
		repText string
	}{
		{"selectedClause", 0, 1, 0, 1, "仮"},
		{"caretInsideMark", 2, 2, 2, 2, "ん"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newDefRig(t)
			before := r.text()
			// Open comment box on "Helper" and compose "かな" (runes 0..2).
			at := strings.Index(before, "Helper")
			r.w.cur.ed.SelectRange(r.h, at, at+6)
			r.frame()
			r.w.Run(r.h, CmdComment)
			r.frame()
			if r.w.comp == nil || r.w.target() != paneComposer {
				t.Fatal("premise: no comment box")
			}
			ti := r.w.TextInput()
			ti.ReplaceText(0, 0, "かな")
			ti.SetMarkedRange(0, 2)
			ti.SetSelection(tc.selS, tc.selE)
			r.frame()
			if !r.w.comp.ed.Composing() {
				t.Fatal("premise: not composing in comment box")
			}
			// Click into code (same drain, before a frame).
			r.press(r.point("Other"), 0)
			// Input method sends a subrange edit inside its composing range.
			ti.ReplaceText(tc.repS, tc.repE, tc.repText)
			r.frame()
			if got := r.text(); got != before {
				t.Fatalf("comment box composition leaked into code: got %q, want unchanged", got[:min(80, len(got))])
			}
		})
	}
}
