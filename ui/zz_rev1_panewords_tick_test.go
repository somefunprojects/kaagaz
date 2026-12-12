package ui

import (
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/ui/reviewcomp"
	"github.com/somefunprojects/kaagaz/view"
)

// BIG (Promise 3):
// Promise 3 says that after a tick or untick, the count ("N reviewed · M open")
// is said once, in the header counter, not also as a note. Single-item ticks
// removed sayMarks, but bulk ticks and unticks (file checkbox, section
// checkbox, and CmdMarkReviewed on a folded file head) still call sayTicks
// (ui/bulktick.go:172-174), which appends claim.Marks ("N reviewed · M open")
// to the strip note beside the header counter.
func TestZZRev1PaneWordsBulkTickRepeatsCountInNote(t *testing.T) {
	t.Run("file_checkbox", func(t *testing.T) {
		r := unaccOpen(t, map[string]string{})
		w, s := r.l.W, r.s
		// Start unticked.
		w.markItem(w.rv.shown.Items[0])
		s.settle()
		if r.cov() != "0 reviewed · 1 open" {
			t.Fatalf("premise: expected 0 reviewed · 1 open, got %q", r.cov())
		}

		items, what := w.bulkOf(w.rv.shown.Items[0], reviewcomp.ActMarkFile)
		if what == "" {
			t.Fatal("premise: bulkOf(ActMarkFile) returned empty")
		}
		w.markMany(items, what)
		s.settle()
		if r.cov() != "1 reviewed · 0 open" {
			t.Fatalf("premise: file tick did not update header counter: %q", r.cov())
		}
		if m := w.Message(); strings.Contains(m, "reviewed") || strings.Contains(m, "open") {
			t.Errorf("file tick repeated count in strip note %q while header counter says %q", m, r.cov())
		}
	})

	t.Run("section_checkbox_tick_and_untick", func(t *testing.T) {
		r := unaccOpen(t, map[string]string{})
		w, s := r.l.W, r.s
		w.markItem(w.rv.shown.Items[0])
		s.settle()

		snap := w.ReviewComposite()
		var codeID view.ItemID
		for _, idx := range snap.LaneHeads() {
			it := snap.Item(idx)
			if it.Head != nil && len(it.Head.Cells) > 0 && it.Head.Cells[0].Text == reviewdoc.SectionCode.String() {
				codeID = it.ID
				break
			}
		}
		if codeID == 0 {
			t.Fatal("premise: Code section head not found")
		}

		w.tickSection(codeID, reviewdoc.SectionCode)
		s.settle()
		if m := w.Message(); strings.Contains(m, "reviewed") || strings.Contains(m, "open") {
			t.Errorf("section tick repeated count in strip note %q while header counter says %q", m, r.cov())
		}

		w.tickSection(codeID, reviewdoc.SectionCode)
		s.settle()
		if m := w.Message(); strings.Contains(m, "reviewed") || strings.Contains(m, "open") {
			t.Errorf("section untick repeated count in strip note %q while header counter says %q", m, r.cov())
		}
	})
}
