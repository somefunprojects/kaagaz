package ui

import (
	"context"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/review/changeset"
)

// Attack 3: When a host look errors once (e.g. timeout / cancelled git),
// hostAsk was already cleared and is never retried; the report is lost,
// Coverage stays stuck at "checking for changes…" (no error shown, Busy false),
// and ReviewText still says "1 of 1 items reviewed" with no change or warning.
func TestZZRev3F2iHostLookTransientErrorLostAndReviewTextStillReviewed(t *testing.T) {
	r := unaccOpen(t, map[string]string{})
	w := r.l.W

	var calls atomic.Int32
	prev := reviewMoved
	reviewMoved = func(ctx context.Context, cs *changeset.ChangeSet) (string, error) {
		if calls.Add(1) == 1 {
			return "", context.DeadlineExceeded
		}
		return cs.Moved(ctx)
	}
	t.Cleanup(func() { reviewMoved = prev })

	uiMBWrite(t, r.root, "brandnew.txt", "by the agent\n")
	w.CheckDisk(filepath.Join(r.root, "brandnew.txt"))
	r.rest(2500 * time.Millisecond)

	cov := r.cov()
	txt := w.ReviewText()
	t.Logf("after transient error: calls=%d, cov=%q, msg=%q, Busy=%v, firstLine=%q",
		calls.Load(), cov, w.Message(), w.Busy(), rev1f2iFirstLine(txt))
	if !strings.Contains(cov, "changed since loaded") || !strings.Contains(txt, "changed since") {
		t.Fatalf("transient error on host look lost report (calls=%d, no retry): cov=%q, ReviewText first line=%q",
			calls.Load(), cov, rev1f2iFirstLine(txt))
	}
}

// Attack 1 (Close): time.AfterFunc(max(time.Until(rv.hostNext), 0), w.wakeUp)
// is never stopped in Workspace.Close(), so the wake callback still fires
// after Close() has returned.
func TestZZRev3F2iAfterFuncWakesAfterClose(t *testing.T) {
	r := unaccOpen(t, map[string]string{})
	w := r.l.W

	// Run 1 host look so hostNext = now + 1s.
	w.CheckDisk(filepath.Join(r.root, "n.txt"))
	r.s.settle()
	if w.rv.hostN < 1 {
		t.Fatalf("premise: expected hostN >= 1, got %d", w.rv.hostN)
	}

	var closed atomic.Bool
	var wakesAfterClose atomic.Int32
	w.SetWake(func() {
		if closed.Load() {
			wakesAfterClose.Add(1)
		}
	})

	// Arm time.AfterFunc(~1s, w.wakeUp) via CheckDisk, then Close immediately.
	// Use a fresh path or pump one frame so namedThen posts lookForUnaccounted.
	w.CheckDisk(filepath.Join(r.root, "n.txt"))
	for start := time.Now(); !w.rv.hostAsk && time.Since(start) < 200*time.Millisecond; {
		r.s.frame()
		time.Sleep(5 * time.Millisecond)
	}
	if !w.rv.hostAsk {
		t.Fatal("premise: hostAsk should be true")
	}
	r.l.Close()
	closed.Store(true)

	time.Sleep(1300 * time.Millisecond)
	if n := wakesAfterClose.Load(); n > 0 {
		t.Fatalf("lookForUnaccounted's time.AfterFunc called wakeUp %d time(s) after Close() returned", n)
	}
}
