package ui

import (
	"context"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/review/changeset"
	"github.com/somefunprojects/kaagaz/review/claim"
)

// SERIOUS: While a periodic check (rv.checking == true) is in flight, a
// non-checking look asked by focus return or reload hits
// `if rv.looking { rv.lookAgain = true; return }` in lookAtTreeFor without
// clearing rv.checking. Because coverage() and plainLine() suppress
// claim.Unconfirmed when rv.checking is true, the header continues to show
// a confirmed verdict ("1 reviewed · 0 open") instead of "checking for
// changes…" for the entire remaining duration of the in-flight periodic check
// — even after a reload has installed a brand-new load.
func TestZZRev1F2iiFocusAndReloadWithholdVerdictDuringPeriodicCheck(t *testing.T) {
	for _, tc := range []string{"focus_return", "reload"} {
		t.Run(tc, func(t *testing.T) {
			r := unaccOpen(t, map[string]string{})
			w := r.l.W

			started := make(chan struct{}, 4)
			release := make(chan struct{})
			var held atomic.Bool
			prevRS := reviewRestat
			reviewRestat = func(ctx context.Context, cs *changeset.ChangeSet) (string, error) {
				if held.CompareAndSwap(false, true) {
					started <- struct{}{}
					select {
					case <-release:
					case <-ctx.Done():
						return "", ctx.Err()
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

			switch tc {
			case "focus_return":
				w.Event(r.s.h, port.FocusEvent{Focused: false})
				r.s.frame()
				w.Event(r.s.h, port.FocusEvent{Focused: true})
				r.s.frame()
			case "reload":
				before := w.ReviewLoads()
				w.Run(r.s.h, CmdReviewReload)
				loadDeadline := time.Now().Add(5 * time.Second)
				for time.Now().Before(loadDeadline) && w.ReviewLoads() == before {
					r.s.frame()
					time.Sleep(5 * time.Millisecond)
				}
				if w.ReviewLoads() == before {
					t.Fatal("premise: reload did not land")
				}
				r.s.frame()
			}

			cov := r.cov()
			close(release)
			r.s.settle()

			if !strings.Contains(cov, claim.Unconfirmed) {
				t.Fatalf("%s while periodic check in flight did not withhold verdict (%q missing from %q)", tc, claim.Unconfirmed, cov)
			}
		})
	}
}
