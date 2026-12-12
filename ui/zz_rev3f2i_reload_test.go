package ui

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/review/changeset"
)

// SERIOUS: A review already marked "changed since loaded" (rv.moved != "") is
// reloaded (CmdReviewReload, the exact action the banner asks for). While the
// reload is in flight (having already read the tree), the user hides the
// review pane and the agent writes brandnew.txt, which the host reports via
// CheckDisk. lookForUnaccounted sees rv.moved != "" (from the OLD load being
// replaced) and drops the report without setting rv.hostAsk. When the reload
// lands, it clears rv.moved = "", skips lookAtTree() because !reviewShown(),
// and leaves the review saying "1 reviewed · 0 open" with no row for
// brandnew.txt and no "changed since loaded".
func TestZZRev3F2iReportDuringReloadAfterMovedHiddenLost(t *testing.T) {
	r := unaccOpen(t, map[string]string{})
	w := r.l.W

	// 1. Mark load #1 "changed since loaded" with a temporary file, then remove it.
	uiMBWrite(t, r.root, "tmp.txt", "temp\n")
	w.CheckDisk(filepath.Join(r.root, "tmp.txt"))
	r.rest(1500 * time.Millisecond)
	if !strings.Contains(r.cov(), "changed since loaded") || w.rv.moved == "" {
		t.Fatalf("premise: load #1 did not mark changed: cov=%q moved=%q", r.cov(), w.rv.moved)
	}
	if err := os.Remove(filepath.Join(r.root, "tmp.txt")); err != nil {
		t.Fatal(err)
	}

	// 2. User reloads (CmdReviewReload); hold load #2 just after it reads the tree.
	read, release := holdLoads(t)
	w.Run(r.s.h, CmdReviewReload)
	framesUntil(t, r.s, read)
	if !w.rv.loading || w.rv.moved == "" {
		t.Fatalf("premise: loading=%v moved=%q", w.rv.loading, w.rv.moved)
	}

	// 3. Hide the review pane while load #2 is in flight.
	w.cfg.Layout = LayoutFile
	w.Run(r.s.h, CmdFilePane)
	r.s.frame()
	if w.reviewShown() {
		t.Fatal("premise: review pane must be hidden")
	}

	// 4. Agent writes brandnew.txt and host reports it during load #2.
	uiMBWrite(t, r.root, "brandnew.txt", "by the agent\n")
	w.CheckDisk(filepath.Join(r.root, "brandnew.txt"))
	for i := 0; i < 10; i++ {
		r.s.frame()
		time.Sleep(5 * time.Millisecond)
	}

	// 5. Release load #2 and rest past hostGap.
	release()
	r.rest(2500 * time.Millisecond)

	rows := 0
	if w.rv.shown != nil {
		for _, it := range w.rv.shown.Items {
			if it.NewPath == "brandnew.txt" {
				rows++
			}
		}
	}
	cov := r.cov()
	txt := w.ReviewText()
	if rows == 0 && (!strings.Contains(cov, "changed since loaded") || !strings.Contains(txt, "WITHDRAWN")) {
		t.Fatalf("report during reload after rv.moved != \"\" (pane hidden) was dropped: rows=%d, cov=%q, hostAsk=%v",
			rows, cov, w.rv.hostAsk)
	}
}

// MINOR/SERIOUS (Attack 2): A new load resets rv.hostN to 0, but does NOT
// reset rv.hostNext. After 4 host looks on load #1 set rv.hostNext = now + 8s,
// a reload lands with rv.hostN == 0, yet the very first unaccounted report on
// load #2 waits ~8 s (not 0 s or 1 s), leaving the review saying
// "1 reviewed · 0 open" past 3 s.
func TestZZRev3F2iHostNextNotResetAcrossReloadWaits8s(t *testing.T) {
	r := unaccOpen(t, map[string]string{})
	w := r.l.W

	var useReal atomic.Bool
	var calls atomic.Int32
	prev := reviewMoved
	reviewMoved = func(ctx context.Context, cs *changeset.ChangeSet) (string, error) {
		calls.Add(1)
		if useReal.Load() {
			return cs.Moved(ctx)
		}
		return "", nil
	}
	t.Cleanup(func() { reviewMoved = prev })

	// Drive hostN to 4 (gaps 1s, 2s, 4s -> ~7s total) so hostNext = now + 8s.
	for start := time.Now(); w.rv.hostN < 4 && time.Since(start) < 12*time.Second; {
		w.CheckDisk(filepath.Join(r.root, "n.txt"))
		r.s.frame()
		time.Sleep(20 * time.Millisecond)
	}
	if w.rv.hostN < 4 {
		t.Fatalf("premise: wanted hostN >= 4, got %d (calls=%d)", w.rv.hostN, calls.Load())
	}
	remBefore := time.Until(w.rv.hostNext)
	if remBefore < 6*time.Second {
		t.Fatalf("premise: expected hostNext ~8s ahead, got %v", remBefore)
	}

	// Reload: load #2 lands and resets hostN to 0.
	useReal.Store(true)
	w.Run(r.s.h, CmdReviewReload)
	r.s.settle()
	if w.rv.hostN != 0 {
		t.Fatalf("premise: reload did not reset hostN (got %d)", w.rv.hostN)
	}

	// Immediately report a real new file on load #2.
	uiMBWrite(t, r.root, "after_reload.txt", "new after reload\n")
	w.CheckDisk(filepath.Join(r.root, "after_reload.txt"))

	// Rest 3 s (well past 1 s; first host look of a new load should run at once).
	r.rest(3 * time.Second)
	if !strings.Contains(r.cov(), "changed since loaded") {
		t.Fatalf("first report after reload waited for previous load's 8s hostNext (remaining %v): cov=%q",
			time.Until(w.rv.hostNext), r.cov())
	}
}
