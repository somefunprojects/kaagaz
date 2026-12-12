package ui

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/review/changeset"
)

// SERIOUS: A periodic check started while the Review pane is shown runs under
// context.WithTimeout(w.life, 60s) with no per-look cancel. Hiding the Review
// pane or closing the Review tab neither cancels the in-flight periodic check
// nor clears Busy: the check keeps running while the pane is hidden/closed and
// holds Workspace.Busy() true until it finishes.
func TestZZRev1F2iiHideOrCloseCancelsPeriodicCheck(t *testing.T) {
	for _, action := range []string{"hide", "close_tab"} {
		t.Run(action, func(t *testing.T) {
			r := unaccOpen(t, map[string]string{})
			w := r.l.W

			started := make(chan struct{}, 4)
			cancelled := make(chan struct{}, 1)
			release := make(chan struct{})
			var held atomic.Bool
			prevRS := reviewRestat
			reviewRestat = func(ctx context.Context, cs *changeset.ChangeSet) (string, error) {
				if held.CompareAndSwap(false, true) {
					started <- struct{}{}
					select {
					case <-ctx.Done():
						cancelled <- struct{}{}
						return "", ctx.Err()
					case <-release:
					}
				}
				return cs.Restat(ctx)
			}
			t.Cleanup(func() {
				select {
				case <-release:
				default:
					close(release)
				}
				reviewRestat = prevRS
			})

			// Wait for the real 2 s periodic check to start.
			deadline := time.Now().Add(4 * time.Second)
			gotStart := false
			for time.Now().Before(deadline) {
				r.s.frame()
				select {
				case <-started:
					gotStart = true
				default:
				}
				if gotStart {
					break
				}
				time.Sleep(10 * time.Millisecond)
			}
			if !gotStart || !w.LookingAtTree() {
				t.Fatalf("premise: periodic check did not start (gotStart=%v looking=%v)", gotStart, w.LookingAtTree())
			}

			switch action {
			case "hide":
				w.cfg.Layout = LayoutFile
				w.Run(r.s.h, CmdFilePane)
			case "close_tab":
				v := w.reviewTab()
				if v == nil {
					t.Fatal("premise: review tab nil")
				}
				w.closeReview(r.s.h, w.whereIs(v), v)
			}
			r.s.frame()
			if w.reviewShown() {
				t.Fatalf("premise: review is still shown after %s", action)
			}

			var wasCancelled bool
			end := time.Now().Add(500 * time.Millisecond)
			for time.Now().Before(end) {
				r.s.frame()
				select {
				case <-cancelled:
					wasCancelled = true
				default:
				}
				if wasCancelled && !w.Busy() {
					break
				}
				time.Sleep(10 * time.Millisecond)
			}
			busyWhileHidden := w.Busy()
			close(release)
			r.s.settle()

			if !wasCancelled || busyWhileHidden {
				t.Fatalf("after %s: periodic check kept running (cancelled=%v, Busy=%v)", action, wasCancelled, busyWhileHidden)
			}
		})
	}
}

// MINOR: The 2 s time.AfterFunc wake timer armed by takeTreeLook is never
// stored or stopped when the Review pane is hidden or the Review tab is closed,
// so it still fires wakeUp() up to 2 s after hiding or closing the tab.
func TestZZRev1F2iiHideOrCloseStopsWakeTimer(t *testing.T) {
	for _, action := range []string{"hide", "close_tab"} {
		t.Run(action, func(t *testing.T) {
			r := unaccOpen(t, map[string]string{})
			w := r.l.W

			switch action {
			case "hide":
				w.cfg.Layout = LayoutFile
				w.Run(r.s.h, CmdFilePane)
			case "close_tab":
				v := w.reviewTab()
				if v == nil {
					t.Fatal("premise: review tab nil")
				}
				w.closeReview(r.s.h, w.whereIs(v), v)
			}
			r.s.frame()
			r.s.settle()
			if w.reviewShown() {
				t.Fatalf("premise: review is still shown after %s", action)
			}

			var wakes atomic.Int32
			w.SetWake(func() { wakes.Add(1) })
			time.Sleep(2400 * time.Millisecond)

			if n := wakes.Load(); n > 0 {
				t.Fatalf("after %s: armed 2 s check wake timer still fired %d time(s)", action, n)
			}
		})
	}
}
