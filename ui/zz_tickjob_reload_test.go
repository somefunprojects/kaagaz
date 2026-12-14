package ui

import (
	"fmt"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/ui/reviewcomp"
)

// TestZZTickJobEndsWhenAnotherLoadLands guards the ruling that a section's
// tick/untick job belongs to the load it started on (j.load) and stops with
// "the review reloaded" when another load lands, regardless of whether an open
// tab still holds the old load's bytes or has already merged the new bytes.
func TestZZTickJobEndsWhenAnotherLoadLands(t *testing.T) {
	genBody := func(n int, v0, vRest string) string {
		var b strings.Builder
		b.WriteString(hstGen)
		fmt.Fprintf(&b, "func G000() int {\n\treturn %s\n}\n\n", v0)
		for i := 1; i < n; i++ {
			fmt.Fprintf(&b, "func G%03d() int {\n\treturn %s\n}\n\n", i, vRest)
		}
		return b.String()
	}

	setup := func(t *testing.T, n int) (*Workspace, *surface, string) {
		t.Helper()
		dir := t.TempDir()
		root := filepath.Join(dir, "ws")
		if _, err := NewScratchWorkspace(root, map[string]string{
			"open.txt": "open\n",
			"a/a.go":   "package a\n\nfunc a0() int {\n\treturn 1\n}\n",
			"gen/g.go": genBody(n, "1", "1"),
		}); err != nil {
			t.Fatal(err)
		}
		fcWrite(t, root, "a/a.go", "package a\n\nfunc a0() int {\n\treturn 2\n}\n")
		fcWrite(t, root, "gen/g.go", genBody(n, "2", "2"))

		l, err := OpenLoop(LoopOptions{
			Root: root, Base: "HEAD", StateDir: filepath.Join(dir, "state"), Open: "gen/g.go",
			Font: testFont(), ManualAgent: true, Strict: true,
		})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = l.Close() })
		w := l.W
		s := newSurface(t, w)
		s.until("loaded", func() bool {
			return !w.Busy() && !w.rv.loading && !w.codeBuilding() && w.rv.shown != nil && w.rv.code.doc == w.rv.shown && w.tabs["gen/g.go"] != nil
		})
		if !w.rv.hide.Has(reviewdoc.SectionGenerated) {
			t.Fatal("premise: SectionGenerated not hidden")
		}
		return w, s, root
	}

	reloadToL2 := func(t *testing.T, w *Workspace, s *surface, oldDoc *reviewdoc.Doc) {
		t.Helper()
		loadsBefore := w.ReviewLoads()
		w.Run(s.h, CmdReviewReload)
		// Poll directly without stepping frames so the L1 tickJob does not finish before L2 lands.
		for range 5000 {
			w.poll(s.h)
			if w.ReviewLoads() > loadsBefore && !w.rv.loading && w.rv.shown != nil && w.rv.shown != oldDoc && w.rv.shown.Ledger != oldDoc.Ledger {
				break
			}
			time.Sleep(time.Millisecond)
		}
		if w.rv.shown == oldDoc || w.rv.shown.Ledger == oldDoc.Ledger {
			t.Fatal("premise: L2 did not land in w.rv.shown")
		}
		if len(w.rv.code.ticks) == 0 {
			t.Fatal("premise: tickJob was already cleared before s.frame()")
		}
	}

	logTabState := func(t *testing.T, w *Workspace, genL2 string) bool {
		t.Helper()
		merged := w.tabs["gen/g.go"].doc.Buf.Snapshot().Text().String() == genL2
		if merged {
			t.Logf("gen/g.go tab state when L2 landed: already merged L2 bytes")
		} else {
			t.Logf("gen/g.go tab state when L2 landed: holding L1 bytes")
		}
		return merged
	}

	assertAbortedOnReload := func(t *testing.T, w *Workspace, reviewedBefore int, wantDone string) {
		t.Helper()
		if got := w.rv.shown.Progress().Reviewed; got != reviewedBefore {
			t.Errorf("tickJob changed L2 reviewed count after reload: before=%d after=%d (delta=%d) msg=%q",
				reviewedBefore, got, got-reviewedBefore, strings.TrimSpace(w.Message()))
		}
		if len(w.rv.code.ticks) != 0 {
			t.Errorf("expected w.rv.code.ticks empty after reload abort, got %d job(s)", len(w.rv.code.ticks))
		}
		msg := strings.TrimSpace(w.Message())
		if !strings.Contains(msg, "the review reloaded") {
			t.Errorf("expected strip message to contain %q, got %q", "the review reloaded", msg)
		}
		if wantDone != "" && !strings.Contains(msg, wantDone) {
			t.Errorf("expected strip message to contain %q, got %q", wantDone, msg)
		}
	}

	t.Run("tick", func(t *testing.T) {
		w, s, root := setup(t, 530)

		secID, _ := hsSectionRow(t, w, reviewdoc.SectionGenerated)
		w.codeAction(s.h, secID, reviewcomp.ActMarkLane+strconv.Itoa(int(reviewdoc.SectionGenerated)))
		if len(w.rv.code.ticks) == 0 {
			t.Fatal("premise: >512-item section tick did not queue tickJob")
		}
		if got := w.rv.shown.Progress().Reviewed; got != foldSlice {
			t.Fatalf("premise: expected %d reviewed after first slice, got %d", foldSlice, got)
		}

		oldDoc := w.rv.shown
		genL2 := genBody(530, "3", "2")
		fcWrite(t, root, "gen/g.go", genL2)
		fcWrite(t, root, "a/a.go", "package a\n\nfunc a0() int {\n\treturn 3\n}\n")

		prev := codeStep
		codeStep = 2000
		defer func() { codeStep = prev }()

		reloadToL2(t, w, s, oldDoc)
		if w.ReviewComposite().Doc.Ledger == w.rv.shown.Ledger {
			t.Fatal("premise: expected cur.Doc still L1 during sliced build")
		}
		logTabState(t, w, genL2)

		reviewedBeforeStep := w.rv.shown.Progress().Reviewed
		s.frame()
		assertAbortedOnReload(t, w, reviewedBeforeStep, fmt.Sprintf("stopped after %d ticked", foldSlice))
	})

	t.Run("tick_merged_tab", func(t *testing.T) {
		w, s, root := setup(t, 530)

		secID, _ := hsSectionRow(t, w, reviewdoc.SectionGenerated)
		w.codeAction(s.h, secID, reviewcomp.ActMarkLane+strconv.Itoa(int(reviewdoc.SectionGenerated)))
		if len(w.rv.code.ticks) == 0 {
			t.Fatal("premise: >512-item section tick did not queue tickJob")
		}

		oldDoc := w.rv.shown
		genL2 := genBody(530, "3", "2")
		fcWrite(t, root, "gen/g.go", genL2)
		fcWrite(t, root, "a/a.go", "package a\n\nfunc a0() int {\n\treturn 3\n}\n")

		// Force the open tab to see and merge L2 before L2 lands in w.rv.shown.
		w.tabs["gen/g.go"].doc.CheckDisk()
		for range 5000 {
			w.poll(s.h)
			if w.tabs["gen/g.go"].doc.Buf.Snapshot().Text().String() == genL2 {
				break
			}
			time.Sleep(time.Millisecond)
		}

		prev := codeStep
		codeStep = 2000
		defer func() { codeStep = prev }()

		reloadToL2(t, w, s, oldDoc)
		if !logTabState(t, w, genL2) {
			t.Fatal("premise: expected gen/g.go tab to have merged L2")
		}

		reviewedBeforeStep := w.rv.shown.Progress().Reviewed
		s.frame()
		assertAbortedOnReload(t, w, reviewedBeforeStep, fmt.Sprintf("stopped after %d ticked", foldSlice))
	})

	t.Run("untick", func(t *testing.T) {
		w, s, root := setup(t, 530)

		secID, _ := hsSectionRow(t, w, reviewdoc.SectionGenerated)
		w.codeAction(s.h, secID, reviewcomp.ActMarkLane+strconv.Itoa(int(reviewdoc.SectionGenerated)))
		s.until("all generated ticked", func() bool {
			return len(w.rv.code.ticks) == 0 && !w.Busy() && w.rv.shown.Progress().Reviewed == 530
		})
		if !w.sectionTicked(secID) {
			t.Fatal("premise: Generated section box not ticked")
		}

		// Press to untick >512 items: first slice unticks foldSlice, rest queued in tickJob.
		w.codeAction(s.h, secID, reviewcomp.ActMarkLane+strconv.Itoa(int(reviewdoc.SectionGenerated)))
		if len(w.rv.code.ticks) == 0 || !w.rv.code.ticks[0].c.untick {
			t.Fatal("premise: >512-item section untick did not queue untick tickJob")
		}
		if got := w.rv.shown.Progress().Reviewed; got != 530-foldSlice {
			t.Fatalf("premise: expected %d reviewed after first untick slice, got %d", 530-foldSlice, got)
		}

		oldDoc := w.rv.shown
		genL2 := genBody(530, "3", "2")
		fcWrite(t, root, "gen/g.go", genL2)
		fcWrite(t, root, "a/a.go", "package a\n\nfunc a0() int {\n\treturn 3\n}\n")

		prev := codeStep
		codeStep = 2000
		defer func() { codeStep = prev }()

		reloadToL2(t, w, s, oldDoc)
		logTabState(t, w, genL2)

		reviewedBeforeStep := w.rv.shown.Progress().Reviewed
		s.frame()
		assertAbortedOnReload(t, w, reviewedBeforeStep, fmt.Sprintf("stopped after %d unticked", foldSlice))
	})

	t.Run("reload_same_bytes", func(t *testing.T) {
		w, s, _ := setup(t, 530)

		secID, _ := hsSectionRow(t, w, reviewdoc.SectionGenerated)
		w.codeAction(s.h, secID, reviewcomp.ActMarkLane+strconv.Itoa(int(reviewdoc.SectionGenerated)))
		if len(w.rv.code.ticks) == 0 {
			t.Fatal("premise: >512-item section tick did not queue tickJob")
		}

		oldDoc := w.rv.shown
		reloadToL2(t, w, s, oldDoc)

		reviewedBeforeStep := w.rv.shown.Progress().Reviewed
		s.frame()
		assertAbortedOnReload(t, w, reviewedBeforeStep, fmt.Sprintf("stopped after %d ticked", foldSlice))
	})

	t.Run("repress_same_section_during_job", func(t *testing.T) {
		const totalGen = 1100
		w, s, root := setup(t, totalGen)

		secID, _ := hsSectionRow(t, w, reviewdoc.SectionGenerated)
		w.codeAction(s.h, secID, reviewcomp.ActMarkLane+strconv.Itoa(int(reviewdoc.SectionGenerated)))
		if len(w.rv.code.ticks) == 0 {
			t.Fatal("premise: >512-item section tick did not queue tickJob")
		}
		// Step one frame so slice 2 ticks tickSlice (512) more items, leaving job active.
		s.frame()
		if len(w.rv.code.ticks) == 0 {
			t.Fatal("premise: tickJob finished too early")
		}
		wantBeforeRepress := foldSlice + tickSlice
		if got := w.rv.shown.Progress().Reviewed; got != wantBeforeRepress {
			t.Fatalf("premise: expected %d reviewed before repress, got %d", wantBeforeRepress, got)
		}

		// Re-press the same section box while its job runs: job is replaced from item 0 with current load (still L1).
		w.codeAction(s.h, secID, reviewcomp.ActMarkLane+strconv.Itoa(int(reviewdoc.SectionGenerated)))
		if len(w.rv.code.ticks) != 1 || w.rv.code.ticks[0].load != w.rv.shown.Ledger || w.rv.code.ticks[0].next != foldSlice {
			t.Fatalf("premise: replaced tickJob did not restart with current load (len=%d next=%d)", len(w.rv.code.ticks), w.rv.code.ticks[0].next)
		}

		oldDoc := w.rv.shown
		genL2 := genBody(totalGen, "3", "2")
		fcWrite(t, root, "gen/g.go", genL2)
		fcWrite(t, root, "a/a.go", "package a\n\nfunc a0() int {\n\treturn 3\n}\n")

		prev := codeStep
		codeStep = 2000
		defer func() { codeStep = prev }()

		reloadToL2(t, w, s, oldDoc)
		logTabState(t, w, genL2)

		reviewedBeforeStep := w.rv.shown.Progress().Reviewed
		s.frame()
		assertAbortedOnReload(t, w, reviewedBeforeStep, "stopped after 0 ticked")
	})
}
