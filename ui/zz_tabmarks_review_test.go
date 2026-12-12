package ui

import "testing"

// TestZZTabMarksReviewKeysTabAllowsToggle: Toggle Tab Marks (view.toggleTabMarks)
// is a workspace-wide view setting (like split.turn or review.reload), not a
// per-buffer code command. Even when the Keys tab is open and focused (for
// example beside a file tab in split layout, or after the person opened ? to
// check shortcuts), running Toggle Tab Marks must flip the setting and repaint
// visible code views instead of refusing it as unavailable in the Keys tab.
func TestZZTabMarksReviewKeysTabAllowsToggle(t *testing.T) {
	_, s := tmLoop(t)
	w := s.w
	w.cfg.Layout = LayoutSplit
	// File tab on left, Keys tab on right (focused).
	w.setFocus(s.h, paneRight)
	if !w.Run(s.h, CmdKeysList) {
		t.Fatal("premise: CmdKeysList refused")
	}
	s.settle()
	if w.keysFocused() == nil {
		t.Fatal("premise: Keys tab is not focused")
	}
	if n := tmMarks(s); n != 0 {
		t.Fatalf("premise: off drew %d marks", n)
	}
	w.Run(s.h, CmdToggleTabMarks)
	if !w.cfg.TabMarks {
		t.Errorf("Toggle Tab Marks while Keys tab is focused did not turn tab marks on (status: %q)", w.msg)
	}
	if n := tmMarks(s); n == 0 {
		t.Errorf("visible file tab beside Keys tab drew 0 tab marks after Toggle Tab Marks")
	}
}
