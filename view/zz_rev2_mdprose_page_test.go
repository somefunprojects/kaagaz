package view

import (
	"fmt"
	"strings"
	"testing"
)

func TestZZRev2MdprosePageUpIntoUnlaidLongH1(t *testing.T) {
	line := "# " + strings.Repeat("word ", 20000)
	var sb strings.Builder
	sb.WriteString(line)
	for i := 1; i <= 40; i++ {
		fmt.Fprintf(&sb, "\ntail %d", i)
	}
	rig := newProse1bRig(t, sb.String(), 800, 400)
	rig.ed.Wrap = true
	rig.settle()
	// Jump to end ("tail 40"): 40 tail lines (> 2*viewH) keep the bottom of line 0 unlaid out.
	rig.runCmd("cursor.docEnd", Args{})
	rig.settle()

	// PageUp with Count=3 crosses the 40 tail lines and enters unlaid-out line 0.
	rig.runCmd("cursor.pageUp", Args{Count: 3})
	lAfter, rAfter, _ := rig.ed.caretPos(rig.ed.sel.Main().Head)
	if lAfter != 0 {
		t.Fatalf("expected pageUp Count=3 to enter line 0, landed at line %d row %d", lAfter, rAfter)
	}
	l0 := rig.ed.ln(0)
	for r := rAfter; r < l0.rows(); r++ {
		l0.row(r)
	}
	colAfter := rig.ed.pt(rig.ed.sel.Main().Head).Col
	rh := rig.ed.heights().RowHeight(0)
	distUnits := Units(l0.rows()-rAfter) * rh
	for ln := 1; ln <= 40; ln++ {
		distUnits += rig.ed.heights().RowHeight(ln)
	}
	distPx := float32(distUnits) / float32(UnitsPerPx)
	if distPx > 3*rig.ed.viewH()+float32(rh) {
		t.Fatalf("pageUp Count=3 into unlaid long H1 jumped %.0f px (col=%d/%d, rAfter=%d/%d), more than 3*viewH %.0f px",
			distPx, colAfter, len(line), rAfter, l0.rows(), 3*rig.ed.viewH())
	}
}

func TestZZRev2MdprosePageDownLargeCountTallHeadings(t *testing.T) {
	var sb strings.Builder
	for i := range 2000 {
		fmt.Fprintf(&sb, "# Heading number %d with extra words to wrap onto multiple visual rows\n", i)
	}
	for _, wrap := range []bool{true, false} {
		t.Run(fmt.Sprintf("wrap=%v", wrap), func(t *testing.T) {
			rig := newProse1bRig(t, sb.String(), 420, 400)
			rig.ed.Wrap = wrap
			rig.settle()
			rig.ed.SelectRange(rig.host, 0, 0)
			rig.settle()

			rig.runCmd("cursor.pageDown", Args{Count: 40})
			line := rig.ed.pt(rig.ed.sel.Main().Head).Line
			var actualPx float32
			for i := range line {
				if wrap {
					l := rig.ed.ln(i)
					actualPx += float32(l.rows()) * rig.ed.lineMetrics(i).rowH
				} else {
					actualPx += rig.ed.lineMetrics(i).rowH
				}
			}
			maxExpected := 40 * rig.ed.viewH()
			if actualPx > maxExpected {
				t.Fatalf("cursor.pageDown Count=40 (wrap=%v) moved %.0f px (line %d), exceeding 40 * viewH (%.0f px)",
					wrap, actualPx, line, maxExpected)
			}
		})
	}
}
