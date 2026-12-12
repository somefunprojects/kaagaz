package ui

import (
	"context"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/review/changeset"
)

// Two reports during one running host look are answered by one spaced
// look after it, shown or hidden, and Busy clears while the gap runs.
func TestS1WakeTwoReportsInALookOneLookAfter(t *testing.T) {
	for _, hidden := range []bool{false, true} {
		name := map[bool]string{false: "shown", true: "hidden"}[hidden]
		t.Run(name, func(t *testing.T) {
			r := unaccOpen(t, map[string]string{})
			w := r.l.W
			if hidden {
				w.cfg.Layout = LayoutFile
				w.Run(r.s.h, CmdFilePane)
				r.s.settle()
				if w.reviewShown() {
					t.Fatal("premise: the review is shown")
				}
			}
			var looks atomic.Int32
			hold := make(chan struct{})
			prev := reviewMoved
			reviewMoved = func(ctx context.Context, cs *changeset.ChangeSet) (string, error) {
				if looks.Add(1) == 1 {
					select {
					case <-hold:
					case <-ctx.Done():
					}
				}
				return "", nil
			}
			t.Cleanup(func() { reviewMoved = prev })
			report := func() {
				uiMBWrite(t, r.root, "n.txt", "one\n")
				w.CheckDisk(filepath.Join(r.root, "n.txt"))
			}
			frames := func(until func() bool, d time.Duration) bool {
				for start := time.Now(); time.Since(start) < d; {
					r.s.frame()
					if until() {
						return true
					}
					time.Sleep(5 * time.Millisecond)
				}
				return false
			}
			report()
			if !frames(func() bool { return looks.Load() == 1 && w.rv.looking }, 3*time.Second) {
				t.Fatal("premise: look 1 did not start")
			}
			report()
			report()
			if !frames(func() bool { return w.rv.hostAsk }, time.Second) {
				t.Fatal("premise: the reports during look 1 asked nothing")
			}
			close(hold)
			cleared := false
			frames(func() bool {
				if looks.Load() == 1 && !w.rv.looking && !w.Busy() {
					cleared = true
				}
				return false
			}, 3500*time.Millisecond)
			if n := looks.Load(); n != 2 || w.rv.hostAsk || !cleared {
				t.Fatalf("%s: %d looks (want 2), hostAsk=%v, Busy cleared in the gap=%v", name, n, w.rv.hostAsk, cleared)
			}
		})
	}
}
