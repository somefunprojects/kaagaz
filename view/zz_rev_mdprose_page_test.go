package view

import (
	"fmt"
	"strings"
	"testing"
)

// Reviewer: page motions count rows by the body row height. motionCtx sets
// PageLines = viewH/lineH - 2 (command.go) and pageDown moves the caret that
// many rows, but in Prose an H1 row is ~1.6x lineH, so in a run of headings
// one PageDown moves the caret about 1.4 screens while the view scrolls
// PageLines*lineH: the caret skips rows the person never paged past and
// drifts down the screen each press. A page motion moves at most a page.
func TestZZRevMdprosePageDownMovesAtMostAPage(t *testing.T) {
	var sb strings.Builder
	for i := range 200 {
		fmt.Fprintf(&sb, "# Heading %d\n", i)
	}
	rig := newProse1bRig(t, sb.String(), 800, 400)
	rig.settle()
	rig.ed.SelectRange(rig.host, 0, 0)
	rig.settle()
	h1 := rig.ed.proseMet[proseH1].rowH
	if h1 <= rig.ed.lineH {
		t.Fatalf("setup: H1 row %v not taller than body row %v", h1, rig.ed.lineH)
	}
	rig.runCmd("cursor.pageDown", Args{})
	rig.settle()
	line := rig.ed.pt(rig.ed.sel.Main().Head).Line
	if line == 0 {
		t.Fatal("setup: pageDown did not move the caret")
	}
	// Every line above the caret is a one-row H1: the caret moved this far down.
	if moved := float32(line) * h1; moved > rig.ed.viewH() {
		t.Fatalf("pageDown moved the caret %d H1 rows = %.0f px, more than the %.0f px view (PageLines counted in %.0f px body rows)",
			line, moved, rig.ed.viewH(), rig.ed.lineH)
	}
}
