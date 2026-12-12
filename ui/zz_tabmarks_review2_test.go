package ui

import (
	"testing"

	"github.com/somefunprojects/kaagaz/port"
)

// TestZZTabMarksReview2BoundKeyInCommentBoxKeepsBox: Run(h, CmdToggleTabMarks)
// keeps an open comment box open (ui/keymap.go), so a bound shortcut key for
// CmdToggleTabMarks must also keep the comment box open instead of parking it
// (ui/frame.go key).
func TestZZTabMarksReview2BoundKeyInCommentBoxKeepsBox(t *testing.T) {
	_, s := tmLoop(t)
	w := s.w

	st, ok := ParseKey("ctrl-alt-T")
	if !ok {
		t.Fatal("bad key")
	}
	k, err := HostKeymap(PresetVSCode, map[string][]port.Stroke{CmdToggleTabMarks: {st}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	w.cfg.Keys = &k

	w.setFocus(s.h, paneLeft)
	s.settle()
	if !w.Run(s.h, CmdComment) || w.comp == nil {
		t.Fatal("premise: comment box did not open")
	}
	comp := w.comp
	w.Event(s.h, port.PasteEvent{Text: "my draft"})
	s.settle()

	// Toggle via the bound shortcut key while the comment box is open.
	w.Event(s.h, st)
	if !w.cfg.TabMarks {
		t.Errorf("pressing bound Toggle Tab Marks key while comment box is open did not turn tab marks on")
	}
	if w.comp != comp {
		t.Errorf("pressing bound Toggle Tab Marks key closed/parked the comment box, whereas Run(CmdToggleTabMarks) keeps it open")
	}
	if w.comp != nil && w.comp.ed.Text() != "my draft" {
		t.Errorf("comment draft became %q, want %q", w.comp.ed.Text(), "my draft")
	}
}
