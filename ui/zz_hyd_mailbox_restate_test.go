package ui

import (
	"testing"

	"github.com/somefunprojects/kaagaz/port"
)

func assertNoSide1FileTab(t *testing.T, w *Workspace, phase string) {
	t.Helper()
	for _, v := range w.sides[paneRight].tabs {
		if v.kind != kindReview {
			t.Fatalf("%s: side 1 holds non-review tab kind=%v: %+v", phase, v.kind, w.TabsState())
		}
	}
	if ts := w.TabsState(); len(ts) > 1 && len(ts[1].Tabs) > 0 {
		t.Fatalf("%s: TabsState side 1 holds file tabs: %+v", phase, ts)
	}
}

// Restated from TestZZHydMailboxRunCommandsOnPlaceholderDoNothing/tab_split_does_not_leak_placeholder_tab:
// CmdTabSplit on NewEmpty's placeholder opens no second side holding a file tab
// (side 1 always contains the review tab, so twoSides() alone is always true).
func TestZZHydMailboxRunCommandsOnPlaceholderDoNothingRestate(t *testing.T) {
	t.Run("tab_split_does_not_leak_placeholder_tab", func(t *testing.T) {
		w := emptyWorkspace(t, map[string]string{"a.go": "package a\n"}, nil)
		s := &surface{t: t, w: w, h: &testHost{}, c: &testCanvas{}, size: port.Point{X: 1100, Y: 1400}, sidesOff: true}
		s.frame()

		if w.Run(s.h, CmdTabSplit) {
			t.Errorf("CmdTabSplit on placeholder returned true, want false")
		}
		assertNoSide1FileTab(t, w, "after CmdTabSplit on placeholder")

		s.load("a.go")
		s.settle()

		for i, side := range w.TabsState() {
			for _, ts := range side.Tabs {
				if ts.Path == "" {
					t.Fatalf("side %d leaked placeholder tab with empty path into TabsState: %+v", i, side.Tabs)
				}
			}
		}
		assertNoSide1FileTab(t, w, "after loading a.go")
	})
}
