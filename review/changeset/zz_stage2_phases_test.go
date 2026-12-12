package changeset_test

// Stage 2 L0 (notes/experiments/stage2-design-review-2026-11-26.md): where
// the review load's time goes, phase by phase, on a real working tree.
// Skipped unless KAAGAZ_PHASES names a git working tree; never part of
// scripts/check. The phases are the review loader's calls (ui/review.go
// loadReview) in its order, run on one goroutine each in turn; each is
// timed for wall time and for the process's CPU time (getrusage, every
// thread: a phase that runs in parallel shows CPU > wall).
//
//   KAAGAZ_PHASES       fixture root (required); base is its HEAD commit
//   KAAGAZ_PHASES_RUNS  runs in this process (default 3; the first is cold-ish)
//   KAAGAZ_PHASES_OUT   JSON file: every run's phases
//   KAAGAZ_PHASES_SHARE 0: Split and the document build each parse every Go
//                       file (the path before Stage 2 L1), for before/after
//   KAAGAZ_PHASES_CPU   CPU profile; each phase under pprof label phase=NAME,
//                       so finish's parts split with
//                       go tool pprof -tagfocus=phase=finish -top -cum BIN PROF
//
// Each run's total carries peak_heap_mb: the largest live heap sampled
// (runtime/metrics, every 2 ms) over the run.
//
// TestZZStage2L1Identity (KAAGAZ_PHASES too) loads the fixture once and
// builds its document both ways (shared analyses and the old path): the
// same rows, items, marks and review text, byte for byte.
//
// The phase table (TestZZStage2Phases, scripts/stage2-l0) measured the walk's
// load and went with it at R117 B 3c.

import (
	"context"
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/internal/testgit"
	"github.com/somefunprojects/kaagaz/review/changeset"
	"github.com/somefunprojects/kaagaz/review/gitsource"
	"github.com/somefunprojects/kaagaz/review/gounits"
	"github.com/somefunprojects/kaagaz/review/ledger"
	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/review/reviewdoc/docview"
	"github.com/somefunprojects/kaagaz/review/wsfacts"
)

func TestZZStage2L1Identity(t *testing.T) {
	root := os.Getenv("KAAGAZ_PHASES")
	if root == "" {
		t.Skip("KAAGAZ_PHASES not set: real-repository check only")
	}
	head, err := testgit.Command(root, "rev-parse", "HEAD").Output()
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	cs, err := changeset.Load(ctx, root, strings.TrimSpace(string(head)), "", changeset.Options{Git: gitsource.Git})
	if err != nil {
		t.Fatal(err)
	}
	facts := wsfacts.Gather(ctx, cs)
	o := reviewdoc.Options{Facts: facts, Task: "Regenerate the protos and fix Split", Summary: "Changed review.go and gounits."}
	type built struct {
		doc  *reviewdoc.Doc
		text string
	}
	mk := func(share bool) built {
		var an *gounits.Analyses
		if share {
			an = gounits.NewAnalyses()
		}
		l, err := ledger.Build(gounits.SplitWith(cs, an))
		if err != nil {
			t.Fatal(err)
		}
		oo := o
		oo.Analyses = an
		s, err := reviewdoc.Open(reviewdoc.NewMemStore(), l, oo)
		if err != nil {
			t.Fatal(err)
		}
		if share {
			k, h := an.Stats()
			t.Logf("shared: %d Go files kept, %d handed out", k, h)
		}
		snap, _ := docview.Flat(s.Doc(), nil)
		var b strings.Builder
		for i := range snap.Len() {
			b.WriteString(snap.Entry(i).Text)
		}
		return built{s.Doc(), b.String()}
	}
	old, new := mk(false), mk(true)
	if old.text != new.text {
		t.Fatalf("review text differs (%d vs %d bytes)", len(old.text), len(new.text))
	}
	if len(old.doc.Items) != len(new.doc.Items) {
		t.Fatalf("%d vs %d items", len(old.doc.Items), len(new.doc.Items))
	}
	for i := range old.doc.Items {
		a, b := old.doc.Items[i], new.doc.Items[i]
		if !reflect.DeepEqual(a, b) {
			t.Fatalf("item %d (%s) differs", i, a.Header.Title)
		}
	}
	if !reflect.DeepEqual(old.doc.Rows, new.doc.Rows) || !reflect.DeepEqual(old.doc.Marks, new.doc.Marks) ||
		!reflect.DeepEqual(old.doc.Orphans, new.doc.Orphans) {
		t.Fatal("rows or marks differ")
	}
	t.Logf("%d items, %d rows, %d bytes of text: identical", len(old.doc.Items), len(old.doc.Rows), len(old.text))
}
