package ui

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/review/claim"
	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/view"
)

// Cross-family review of 75fd84017 (ui/review.go, section headers, lanes):
// Promise: the count and the header are true and progress is not held back by
// rows the review cannot examine.

// TestZZXfamNestedOnlySectionNotShownOpen checks what happens when a section
// (here Tests, via tests/nested/) holds only a not-examined item while every
// countable item in the review (f1.txt in Code) is reviewed. Today the Tests
// section header shows an open, unticked checkbox (MarkOpen) that can never
// be ticked and reads "0 of 0 reviewed", contradicting a done review.
func TestZZXfamNestedOnlySectionNotShownOpen(t *testing.T) {
	r := newR77(t, nil)
	nested := filepath.Join(r.o.Root, "tests", "nested")
	if err := os.MkdirAll(nested, 0o755); err != nil {
		t.Fatal(err)
	}
	runGit(t, nested, "init", "-q")
	r.write("tests/nested/n.txt", "n\n")
	r.write("f1.txt", "two\n")
	r.reload()

	// Mark every markable item so the review is completely done.
	for _, it := range r.w.rv.shown.Items {
		if it.Unmarkable == "" {
			if err := r.w.rv.sess.Mark(it.Content); err != nil {
				t.Fatalf("mark %s: %v", it.NewPath, err)
			}
		}
	}
	r.w.refreshReview()
	r.s.settle()

	if !r.w.rv.shown.Progress().Done() {
		t.Fatalf("premise: review not done: %+v", r.w.rv.shown.Progress())
	}

	// Find the Tests section header row in the painted composite.
	snap := r.w.rv.code.src.Current()
	foundTests := false
	for _, idx := range snap.LaneHeads() {
		it := snap.Item(idx)
		if it.Head == nil || len(it.Head.Cells) == 0 || it.Head.Cells[0].Text != reviewdoc.SectionTests.String() {
			continue
		}
		foundTests = true
		for _, cell := range it.Head.Cells {
			if cell.Role == view.CellMark && cell.Mark == view.MarkOpen {
				t.Errorf("Tests section holds only a not-examined nested repo and the review is done, yet its section box is MarkOpen (unticked, never tickable)")
			}
		}
	}
	if !foundTests {
		t.Fatal("premise: Tests section head not found for tests/nested/")
	}
}

// TestZZXfamNestedCoverageFormsRankNotMarkableAboveNotExamined checks that on
// a narrow header, blocking "N not markable" items are not dropped behind "+N"
// while non-blocking "N not examined" items stay visible.
func TestZZXfamNestedCoverageFormsRankNotMarkableAboveNotExamined(t *testing.T) {
	counts := claim.Marks(0, 0, 1, 0) // "0 reviewed · 0 open · 1 not markable"
	cov := counts + " · " + claim.NotExaminedCount(1)
	forms, _ := coverageForms(cov, counts)
	for _, f := range forms {
		if strings.Contains(f, "1 not examined") && !strings.Contains(f, "1 not markable") {
			t.Errorf("narrow coverage form %q hides blocking \"1 not markable\" while keeping non-blocking \"1 not examined\" (all forms: %q)", f, forms)
		}
	}
	if len(forms) == 0 || slices.Contains(forms, "") {
		t.Fatalf("premise: unexpected forms %q", forms)
	}
}
