package ui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/review/claim"
	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/ui/reviewcomp"
	"github.com/somefunprojects/kaagaz/view"
)

// Cross-family round-5 review of R117 nested fallback (2a4e1a6b2).
// Promise: "not examined" means not done; it is never hidden on any surface
// that shows done-ness, and nothing may show a review or section as done,
// complete, all reviewed, or full while NotExamined > 0.

// TestZZXfamR5BulkTickStripMentionsNotExamined (SMALL):
// Bulk-ticking a file (ActMarkFile) or section (ActMarkLane) posts counts via
// sayTicks (ui/bulktick.go), which formats claim.Marks without appending
// claim.NotExaminedCount(p.NotExamined) as sayMarks does. Ticking the last
// countable item while NotExamined > 0 therefore shows "... · 1 reviewed · 0 open"
// in the status strip (and embed.State.Note) with no mention of not examined.
func TestZZXfamR5BulkTickStripMentionsNotExamined(t *testing.T) {
	setup := func(t *testing.T) *r77Rig {
		t.Helper()
		r := newR77(t, nil)
		sub := filepath.Join(r.o.Root, "sub")
		if err := os.MkdirAll(sub, 0o755); err != nil {
			t.Fatal(err)
		}
		runGit(t, sub, "init", "-q")
		r.write("sub/s.txt", "s\n")
		r.write("f1.txt", "two\n")
		r.reload()
		return r
	}

	t.Run("file_bulk_tick", func(t *testing.T) {
		r := setup(t)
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
		items, what := r.w.bulkOf(target, reviewcomp.ActMarkFile)
		if what == "" {
			t.Fatal("premise: bulkOf(ActMarkFile) returned empty")
		}
		r.w.markMany(items, what)
		r.s.settle()

		p := r.w.rv.shown.Progress()
		if p.NotExamined != 1 || p.Reviewed != 1 || p.Done() {
			t.Fatalf("premise: expected Reviewed=1 NotExamined=1 Done=false, got %+v Done=%v", p, p.Done())
		}
		msg := r.w.Message()
		if !strings.Contains(msg, "not examined") {
			t.Errorf("status strip after file bulk-tick says %q, omitting \"not examined\" while review is not done", msg)
		}
	})

	t.Run("section_bulk_tick", func(t *testing.T) {
		r := setup(t)
		snap := r.w.rv.code.src.Current()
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
		r.w.tickSection(codeID, reviewdoc.SectionCode)
		r.s.settle()

		p := r.w.rv.shown.Progress()
		if p.NotExamined != 1 || p.Reviewed != 1 || p.Done() {
			t.Fatalf("premise: expected Reviewed=1 NotExamined=1 Done=false, got %+v Done=%v", p, p.Done())
		}
		msg := r.w.Message()
		if !strings.Contains(msg, "not examined") {
			t.Errorf("status strip after section bulk-tick says %q, omitting \"not examined\" while review is not done", msg)
		}
	})
}

// TestZZXfamR5NarrowHeaderNeverHidesNotExaminedBehindPlusOne (BIG):
// At narrow review-pane widths, LayoutHeader folds counter 0 into "+1"
// (hiding "not done: N not examined" completely) whenever:
//   - "N not markable" (rank 6 beside not examined), "changed since loaded:
//     ctrl-alt-L reloads" (rank 5), or tornWords (rank 5) stay glued to
//     "not done: N not examined" in the shortest coverageForms alt, making it
//     wider than 320–400 px; or
//   - at ~240 px, placeCounters succeeds at k=0 with "+1" so len(got.Counters)
//     is 1 (not 0), skipping the Help-cap drop in view/header.go even though
//     "not done: 1 not examined · +2" fits once "?" yields.
func TestZZXfamR5NarrowHeaderNeverHidesNotExaminedBehindPlusOne(t *testing.T) {
	ne := claim.NotExaminedCount(1) // "not done: 1 not examined"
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

	cases := []struct {
		name   string
		counts string
		extra  string
		width  float32
	}{
		{"not_markable_at_320", claim.Marks(1, 0, 1, 0), "", 320},
		{"changed_reload_default_key_at_400", claim.Marks(1, 0, 0, 0), claim.ChangedReload("ctrl-alt-L"), 400},
		{"torn_at_400", claim.Marks(1, 0, 0, 0), tornWords, 400},
		{"narrow_240_keeps_help_over_warn", claim.Marks(1, 0, 0, 0), "", 240},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cov := tc.counts + " · " + claim.NotExaminedWayOut(1)
			if tc.extra != "" {
				cov += " · " + tc.extra
			}
			forms, warn := coverageForms(cov, tc.counts)
			k := view.Counter{Text: cov, Alts: forms, Warn: warn}
			spec := view.HeaderSpec{
				Title:      "Review",
				Help:       true,
				KeepButton: true,
				Counters:   []view.Counter{k, {Text: "base abcdef012345 · HEAD", Quiet: true}},
			}
			l := view.LayoutHeader(&th, tc.width, spec, m)
			placed := false
			for _, p := range l.Counters {
				if p.Of == 0 {
					placed = true
					if !strings.Contains(p.Text, ne) && !strings.Contains(p.Text, "1 not examined") {
						t.Errorf("LayoutHeader(width=%v) painted %q, hiding %q", tc.width, p.Text, ne)
					}
				}
			}
			if !placed {
				t.Errorf("LayoutHeader(width=%v) hid coverage counter (counters=%+v, title=%q, help=%q), hiding %q (shortest alt=%q)",
					tc.width, l.Counters, l.Title.Text, l.Help.Text, ne, forms[len(forms)-1])
			}
		})
	}
}
