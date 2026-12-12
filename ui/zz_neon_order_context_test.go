package ui

import (
	"fmt"
	"path/filepath"
	"testing"

	"github.com/somefunprojects/kaagaz/wire"
)

// Walking from a context stop to the next change stop must return to the
// review even when the review tab is not currently visible on another side
// (single-pane layout where review and files share one side, or a results tab
// covering the review, or the review tab closed).
func TestZZNeonOrderContextReturnToReview(t *testing.T) {
	t.Run("same_side_as_files", func(t *testing.T) {
		r := newOrderRig(t)
		r.w.Run(r.s.h, CmdTabToFirst) // put Review on the same side as files
		r.frames()
		if _, err := r.order("notes.txt:21-26\nother.txt:1\nnotes.txt:5-6\n"); err != nil {
			t.Fatal(err)
		}
		r.wantSteps(CmdCallNext, "1/3 notes.txt:21-26 @21")
		r.step(CmdCallNext)
		r.s.until("context file", func() bool {
			return r.w.cur != nil && r.w.cur.path == "other.txt" && r.w.Focus() == "file"
		})
		r.frames()
		msg, line := r.step(CmdCallNext)
		if got := fmt.Sprintf("%s @%d", msg, line); got != "3/3 notes.txt:5-6 @5" {
			t.Fatalf("step after context stop in one pane: got %q, want %q", got, "3/3 notes.txt:5-6 @5")
		}
	})
	t.Run("results_tab_covers_review", func(t *testing.T) {
		r := newOrderRig(t)
		if _, err := r.order("other.txt:1\nnotes.txt:5-6\n"); err != nil {
			t.Fatal(err)
		}
		// Open a refs multibuffer on the right side, covering the review tab.
		if _, err := r.show(wire.ShowRequest{
			Kind: wire.ShowRefs,
			Refs: []wire.Ref{
				{Path: filepath.Join(r.root, "notes.txt"), Lines: &wire.LineRange{From: 1, To: 2}},
				{Path: filepath.Join(r.root, "other.txt"), Lines: &wire.LineRange{From: 1, To: 1}},
			},
		}); err != nil {
			t.Fatal(err)
		}
		r.frames()
		// Start walk from file side onto context stop, then step to change stop.
		r.w.setFocus(r.s.h, paneLeft)
		r.step(CmdCallNext)
		r.s.until("context file", func() bool {
			return r.w.cur != nil && r.w.cur.path == "other.txt" && r.w.Focus() == "file"
		})
		r.frames()
		msg, line := r.step(CmdCallNext)
		if got := fmt.Sprintf("%s @%d", msg, line); got != "2/2 notes.txt:5-6 @5" {
			t.Fatalf("step after context stop with results tab covering review: got %q, want %q", got, "2/2 notes.txt:5-6 @5")
		}
	})
}
