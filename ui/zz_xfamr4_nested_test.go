package ui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/review/claim"
	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/view"
)

// Cross-family review of R117 nested fallback (86a7b1879 / 3b3871e14).
// Fallback promise: any review with NotExamined > 0 never reports Done.
// Progress.Done() requires NotExamined == 0, the header says "not done: N not
// examined", and in narrow headers "not examined" never folds into "+N".

// TestZZXfamR4NarrowHeaderNeverFoldsNotExamined (BIG):
// coverageForms gives "not done: N not examined" rank 2, below "N reviewed"
// (rank 3), "0 open" when empty (rank 4), "N open" (rank 4) and warnings
// (rank 5). Every narrow form past rank 2 folds "not done: 1 not examined"
// into "+N" (e.g. "1 reviewed · +2" or "0 open · +2"), and LayoutHeader picks
// those forms at narrow widths.
func TestZZXfamR4NarrowHeaderNeverFoldsNotExamined(t *testing.T) {
	ne := claim.NotExaminedCount(1) // "not done: 1 not examined"
	cases := []struct {
		name   string
		counts string
		extra  string
	}{
		{"all_counted_reviewed", claim.Marks(1, 0, 0, 0), ""},
		{"only_not_examined", claim.Marks(0, 0, 0, 0), ""},
		{"some_open", claim.Marks(1, 1, 0, 0), ""},
		{"with_reload_warning", claim.Marks(1, 0, 0, 0), claim.ChangedReload("⌘R")},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cov := tc.counts + " · " + ne
			if tc.extra != "" {
				cov += " · " + tc.extra
			}
			forms, warn := coverageForms(cov, tc.counts)
			for _, f := range forms {
				if !strings.Contains(f, ne) {
					t.Errorf("coverageForms(%q) emitted %q which folds %q into +N (all forms: %q)", cov, f, ne, forms)
				}
			}

			// Lay out the review header as ui/frame.go does, at a narrow split width.
			var sh sizeShaper
			th := view.Theme{Code: port.FontSpec{Size: 14}}.Resolve()
			small, name := th.UI(view.StepSmall, 400), th.UI(view.StepUI, 600)
			m := func(s string, strong, counter bool) float32 {
				f := small
				if !counter {
					f = name
				}
				return sh.ShapeLine(s, []port.FontRun{{Len: len(s), Font: f}}).Width
			}
			k := view.Counter{Text: cov, Alts: forms, Warn: warn}
			spec := view.HeaderSpec{
				Title:      "Review",
				Help:       true,
				Button:     "Important ▾",
				KeepButton: true,
				Counters:   []view.Counter{k, {Text: "base abcdef012345 · HEAD", Quiet: true}},
			}
			for _, width := range []float32{320, 400} {
				l := view.LayoutHeader(&th, width, spec, m)
				placed := false
				for _, p := range l.Counters {
					if p.Of == 0 {
						placed = true
						if !strings.Contains(p.Text, ne) {
							t.Errorf("LayoutHeader(width=%v) painted %q, hiding %q behind +N", width, p.Text, ne)
						}
					}
				}
				if width >= 400 && tc.extra == "" && !placed {
					t.Errorf("LayoutHeader(width=%v) dropped the coverage counter entirely (counters=%+v), hiding %q", width, l.Counters, ne)
				}
			}
		})
	}
}

// TestZZXfamR4SectionBoxNotDoneWithNotExamined (BIG):
// When a section (Code) holds both a reviewed file (f1.txt) and an untracked
// nested repository (sub/), SectionHeader excludes sub/ from Items (1 of 1),
// so sectionMark(1, 1) paints a ticked MarkDone box on Code and the lane strip
// shows "1 of 1" full — reporting the section done while sub/ inside it keeps
// Progress.Done() false.
func TestZZXfamR4SectionBoxNotDoneWithNotExamined(t *testing.T) {
	r := newR77(t, nil)
	sub := filepath.Join(r.o.Root, "sub")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	runGit(t, sub, "init", "-q")
	r.write("sub/s.txt", "s\n")
	r.write("f1.txt", "two\n")
	r.reload()

	for _, it := range r.w.rv.shown.Items {
		if it.Unmarkable == "" {
			if err := r.w.rv.sess.Mark(it.Content); err != nil {
				t.Fatalf("mark %s: %v", it.NewPath, err)
			}
		}
	}
	r.w.refreshReview()
	r.s.settle()

	p := r.w.rv.shown.Progress()
	if p.NotExamined != 1 || p.Done() {
		t.Fatalf("premise: expected NotExamined=1 and Done=false, got %+v Done=%v", p, p.Done())
	}

	snap := r.w.rv.code.src.Current()
	foundCode := false
	for _, idx := range snap.LaneHeads() {
		it := snap.Item(idx)
		if it.Head == nil || len(it.Head.Cells) == 0 || it.Head.Cells[0].Text != reviewdoc.SectionCode.String() {
			continue
		}
		foundCode = true
		for _, cell := range it.Head.Cells {
			if cell.Role == view.CellMark && cell.Mark == view.MarkDone {
				t.Errorf("Code section box is MarkDone (ticked) while Code contains not-examined sub/ and review is not done (Progress=%+v)", p)
			}
		}
	}
	if !foundCode {
		t.Fatal("premise: Code section head not found")
	}
}

// TestZZXfamR4NotExaminedOnlySectionDoesNotSayNothingToReview (SMALL):
// When a section (Tests) holds only a not-examined nested repository
// (tests/nested/), its section header prints "nothing to review" with no
// mention of "not examined" or "not done", contradicting the review header.
func TestZZXfamR4NotExaminedOnlySectionDoesNotSayNothingToReview(t *testing.T) {
	r := newR77(t, nil)
	nested := filepath.Join(r.o.Root, "tests", "nested")
	if err := os.MkdirAll(nested, 0o755); err != nil {
		t.Fatal(err)
	}
	runGit(t, nested, "init", "-q")
	r.write("tests/nested/n.txt", "n\n")
	r.write("f1.txt", "two\n")
	r.reload()

	p := r.w.rv.shown.Progress()
	if p.NotExamined != 1 || p.Done() {
		t.Fatalf("premise: expected NotExamined=1 and Done=false, got %+v Done=%v", p, p.Done())
	}

	snap := r.w.rv.code.src.Current()
	foundTests := false
	for _, idx := range snap.LaneHeads() {
		it := snap.Item(idx)
		if it.Head == nil || len(it.Head.Cells) == 0 || it.Head.Cells[0].Text != reviewdoc.SectionTests.String() {
			continue
		}
		foundTests = true
		for _, cell := range it.Head.Cells {
			if cell.Role == view.CellDim && cell.Text == "nothing to review" {
				t.Errorf("Tests section holds not-examined tests/nested/ (keeping review not done), yet its header says %q", cell.Text)
			}
		}
	}
	if !foundTests {
		t.Fatal("premise: Tests section head not found")
	}
}

// TestZZXfamR4StatusStripMentionsNotExamined (SMALL):
// Ticking the last countable item when NotExamined > 0 posts "1 reviewed · 0
// open" in the status strip (sayMarks) without saying "not done: 1 not
// examined", unlike unmarkable items which appear in claim.Marks.
func TestZZXfamR4StatusStripMentionsNotExamined(t *testing.T) {
	r := newR77(t, nil)
	sub := filepath.Join(r.o.Root, "sub")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	runGit(t, sub, "init", "-q")
	r.write("sub/s.txt", "s\n")
	r.write("f1.txt", "two\n")
	r.reload()

	var target *reviewdoc.Item
	for _, it := range r.w.rv.shown.Items {
		if it.Unmarkable == "" {
			target = it
			break
		}
	}
	if target == nil {
		t.Fatal("premise: no markable item found")
	}
	r.w.markItem(target)
	r.s.settle()

	p := r.w.rv.shown.Progress()
	if p.NotExamined != 1 || p.Done() {
		t.Fatalf("premise: expected NotExamined=1 and Done=false, got %+v Done=%v", p, p.Done())
	}
	// the count is said once, by the header's counter (no strip note at a
	// tick): it says what is not examined, and the strip claims no count
	if cov, _ := r.w.Coverage(); !strings.Contains(cov, "not examined") {
		t.Errorf("the header's count after ticking last countable item says %q, omitting \"not examined\" while review is not done", cov)
	}
	if msg := r.w.Message(); strings.Contains(msg, "open") && !strings.Contains(msg, "not examined") {
		t.Errorf("status strip after ticking last countable item says %q, omitting \"not examined\" while review is not done", msg)
	}
}
