package ui

import (
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// SERIOUS: A reload is in flight (having already read the tree before the
// agent writes a new file). The review pane is hidden while that reload is in
// flight. The agent writes brandnew.txt and the host calls CheckDisk. Because
// w.rv.load != nil and !w.inReview("brandnew.txt"), CheckDisk does NOT set
// w.rv.again; lookForUnaccounted runs against the OLD load (L1). When the
// in-flight reload (L2) lands, it resets w.rv.moved = "" and calls
// w.lookAtTree() (host=false), which is skipped because !w.reviewShown().
// Result: L2 has no row for brandnew.txt, rv.moved is "", and Coverage() /
// ReviewText() falsely say "1 reviewed · 0 open" with no WITHDRAWN line.
func TestZZRev1F2iUnaccountedDuringReloadWhilePaneHiddenLost(t *testing.T) {
	r := unaccOpen(t, map[string]string{})
	w := r.l.W

	read, release := holdLoads(t)
	w.Run(r.s.h, CmdReviewReload)
	framesUntil(t, r.s, read)
	if !w.rv.loading || w.rv.load == nil {
		t.Fatalf("premise: loading=%v load=%v", w.rv.loading, w.rv.load != nil)
	}

	// Hide the review pane while the reload (which already read the tree) is
	// still in flight.
	w.cfg.Layout = LayoutFile
	w.Run(r.s.h, CmdFilePane)
	r.s.frame()
	if w.reviewShown() {
		t.Fatal("premise: review pane must be hidden")
	}

	// Agent writes a brand-new file and host reports it.
	uiMBWrite(t, r.root, "brandnew.txt", "by agent\n")
	w.CheckDisk(filepath.Join(r.root, "brandnew.txt"))
	// Pump frames (without settle, since the reload is still held) until the
	// host-asked look on L1 lands, then release L2.
	for start := time.Now(); time.Since(start) < 2*time.Second; {
		r.s.frame()
		if w.rv.moved != "" && !w.rv.looking {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}

	release()
	r.rest(1500 * time.Millisecond)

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
		t.Fatalf("unaccounted write during in-flight reload while hidden: rows=%d, cov=%q, reviewText first line=%q",
			rows, cov, rev1f2iFirstLine(txt))
	}
}
