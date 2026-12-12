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
	"github.com/somefunprojects/kaagaz/review/claim"
)

// countLooks counts the shown pane's stat looks and every whole look.
func countLooks(t *testing.T) (stats, wholes *atomic.Int32) {
	stats, wholes = new(atomic.Int32), new(atomic.Int32)
	rs, rm := reviewRestat, reviewMoved
	reviewRestat = func(ctx context.Context, cs *changeset.ChangeSet) (string, error) { stats.Add(1); return rs(ctx, cs) }
	reviewMoved = func(ctx context.Context, cs *changeset.ChangeSet) (string, error) { wholes.Add(1); return rm(ctx, cs) }
	t.Cleanup(func() { reviewRestat, reviewMoved = rs, rm })
	return stats, wholes
}

func f2iiRig(t *testing.T) *fabRig {
	r := fabNew(t, "feat", map[string]string{"n.txt": "one\n", "d.txt": "d1\nd2\n", "k.txt": "k1\nk2\n"})
	r.write("d.txt", "d1\nD2\n")
	r.write("k.txt", "k1\nK2\n")
	r.open("n.txt")
	if !r.l.W.reviewShown() {
		t.Fatal("premise: the review is not shown")
	}
	return r
}

// frames runs frames every 10 ms for d, or till until says so; the share
// of them Busy.
func (r *fabRig) f2iiFrames(d time.Duration, until func() bool) (busy float64, ok bool) {
	n, b := 0, 0
	for start := time.Now(); time.Since(start) < d; time.Sleep(10 * time.Millisecond) {
		r.s.frame()
		n++
		if r.l.W.Busy() {
			b++
		}
		if until != nil && until() {
			return float64(b) / float64(n), true
		}
	}
	return float64(b) / float64(n), false
}

// F2(ii): a new file, no host call, no focus change: the shown pane's
// whole look marks the head within ~10 s (+ the 2 s of a check).
func TestZZF2iiNewFileSeenWithoutFocus(t *testing.T) {
	r := f2iiRig(t)
	defer r.close()
	r.write("brandnew.txt", "new\n")
	if _, ok := r.f2iiFrames(14*time.Second, func() bool { return strings.Contains(r.cov(), "changed since loaded") }); !ok {
		t.Fatalf("14 s after a new file the head is not marked: %q", r.cov())
	}
	if w := r.l.W; !strings.Contains(w.Message(), "brandnew.txt changed since the review loaded") ||
		!strings.Contains(w.ReviewText(), "WITHDRAWN") {
		t.Errorf("strip %q, review text %q", w.Message(), strings.SplitN(w.ReviewText(), "\n", 2)[0])
	}
}

// F2(ii)'s bounds: an idle shown pane checks each 2 s (stats) and looks
// whole no sooner than 10 s apart, holds no verdict back meanwhile and is
// rarely Busy; a hidden pane does neither; a marked head stops them.
func TestZZF2iiIdleShownHiddenAndMarked(t *testing.T) {
	r := f2iiRig(t)
	defer r.close()
	w := r.l.W
	stats, wholes := countLooks(t)
	busy, _ := r.f2iiFrames(7*time.Second, func() bool {
		if c := r.cov(); strings.Contains(c, claim.Unconfirmed) {
			t.Fatalf("an idle check held the verdict back: %q", c)
		}
		return false
	})
	if s, h := stats.Load(), wholes.Load(); s < 2 || s > 4 || h > 1 {
		t.Errorf("7 s shown and idle: %d stat checks (want 2..4), %d whole looks (want <= 1)", s, h)
	}
	if busy > 0.05 {
		t.Errorf("idle shown pane Busy in %.0f%% of frames", busy*100)
	}

	w.cfg.Layout = LayoutFile
	w.Run(r.s.h, CmdFilePane)
	r.s.frame()
	if w.reviewShown() {
		t.Fatal("premise: the review is still shown")
	}
	r.s.settle()
	stats.Store(0)
	wholes.Store(0)
	r.f2iiFrames(5*time.Second, nil)
	if s, h := stats.Load(), wholes.Load(); s+h != 0 {
		t.Errorf("hidden 5 s: %d stat checks, %d whole looks", s, h)
	}

	w.Run(r.s.h, CmdReviewPane)
	r.s.settle()
	if r.f2iiFrames(3*time.Second, nil); stats.Load() == 0 {
		t.Fatal("shown again, no check in 3 s")
	}
	// a delete, no host call: no reload (TestZZFabTicks2DeleteMoveOrNewFileKeepsDone)
	if err := os.Remove(filepath.Join(r.root, "k.txt")); err != nil {
		t.Fatal(err)
	}
	if _, ok := r.f2iiFrames(4*time.Second, func() bool { return w.rv.moved != "" && !w.LookingAtTree() }); !ok {
		t.Fatalf("shown again, the write is not marked: %q", r.cov())
	}
	stats.Store(0)
	wholes.Store(0)
	r.f2iiFrames(5*time.Second, nil)
	if s, h := stats.Load(), wholes.Load(); s+h != 0 {
		t.Errorf("marked: %d stat checks, %d whole looks in 5 s", s, h)
	}
}
