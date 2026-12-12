package view

import (
	"strings"
	"testing"
)

// Promise: non-table documents do not rescan every line on every frame, and
// grid construction respects gridShapes per frame (R102).
func TestZZHydTableNoTableRescansEveryFrame(t *testing.T) {
	r := newProse1bRig(t, "plain paragraph\nsecond line\n", 900, 800)
	r.settle()
	if r.ed.grid.heads == nil {
		t.Fatal("non-table doc left grid.heads == nil; next frame will rescan all lines")
	}
}

func TestZZHydTableWideGridBypassesFrameShapeBudget(t *testing.T) {
	var wide strings.Builder
	for range 60 {
		wide.WriteString("| c ")
	}
	wide.WriteString("|\n")
	for range 60 {
		wide.WriteString("|---")
	}
	wide.WriteString("|\n")
	for range 256 {
		for range 60 {
			wide.WriteString("| v ")
		}
		wide.WriteString("|\n")
	}
	rw := newProse1bRig(t, wide.String(), 4000, 800)
	rw.settle()
	if rw.ed.grid.shaped > gridShapes {
		t.Fatalf("single table shaped %d cells in one frame, exceeds gridShapes=%d", rw.ed.grid.shaped, gridShapes)
	}
}
