package ui

import (
	"context"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/review/changeset"
)

// BIG: A host notice (CheckDisk / lookForUnaccounted, F2(i)) for a path the
// review holds no row for promises to mark the review "changed since loaded"
// (and ReviewText "WITHDRAWN") even while the review pane is hidden.
//
// Because runCheck no longer sets rv.looking, poll() consumes rv.hostAsk=false
// and calls lookAtTreeFor(true) while a periodic check is still in flight or
// winding down after hide. lookAtTreeFor(true) sees c.stop != nil and turns the
// host look into rv.lookAgain=true, losing host=true. When the check lands with
// res.host==false while the pane is hidden, takeTreeLook drops rv.lookAgain and
// never runs the host's look — leaving the hidden review claiming "1 reviewed".
func TestZZIdleFramesHostLookDroppedWhenCheckInFlightAndHidden(t *testing.T) {
	for _, tc := range []string{"shown_then_hidden_during_check", "hidden_while_check_winding_down"} {
		t.Run(tc, func(t *testing.T) {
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
					<-ctx.Done()
					select {
					case cancelled <- struct{}{}:
					default:
					}
					if tc == "hidden_while_check_winding_down" {
						<-release
					}
					return "", ctx.Err()
				}
				return prevRS(ctx, cs)
			}
			t.Cleanup(func() {
				select {
				case <-release:
				default:
					close(release)
				}
				reviewRestat = prevRS
			})

			// Wait for the periodic stat check to start while the review is shown.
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

			hide := func() {
				w.cfg.Layout = LayoutFile
				w.Run(r.s.h, CmdFilePane)
				r.s.frame()
				if w.reviewShown() {
					t.Fatal("premise: review is still shown after hide")
				}
			}

			// waitCheckDisk waits for CheckDisk's async naming (namedThen) to
			// land and poll() to pick up rv.hostAsk while the check is still held.
			waitCheckDisk := func() {
				end := time.Now().Add(2 * time.Second)
				for time.Now().Before(end) {
					r.s.frame()
					if w.rv.hostAsk || w.rv.lookAgain {
						return
					}
					time.Sleep(5 * time.Millisecond)
				}
				t.Fatal("premise: CheckDisk did not reach lookForUnaccounted/poll")
			}

			switch tc {
			case "shown_then_hidden_during_check":
				// Host reports a new file while the periodic check is in flight,
				// poll() consumes rv.hostAsk into lookAtTreeFor(true), then the
				// user hides the review pane before the check finishes.
				uiMBWrite(t, r.root, "brandnew.txt", "new\n")
				w.CheckDisk("brandnew.txt")
				waitCheckDisk()
				hide()
			case "hidden_while_check_winding_down":
				// User hides the review pane (pollCheck cancels the check), and
				// while the cancelled check is winding down, the host reports a
				// new file via CheckDisk.
				hide()
				select {
				case <-cancelled:
				case <-time.After(500 * time.Millisecond):
					t.Fatal("premise: hide did not cancel running check")
				}
				uiMBWrite(t, r.root, "brandnew.txt", "new\n")
				w.CheckDisk("brandnew.txt")
				waitCheckDisk()
				close(release)
			}

			// Drive frames while the review remains hidden; the host's look must
			// still run and mark the review withdrawn.
			for end := time.Now().Add(3 * time.Second); time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
				r.s.frame()
				if strings.Contains(r.cov(), "changed since loaded") && strings.HasPrefix(w.ReviewText(), "WITHDRAWN") {
					break
				}
			}
			if w.reviewShown() {
				t.Fatal("premise: review became shown")
			}
			if !strings.Contains(r.cov(), "changed since loaded") || !strings.HasPrefix(w.ReviewText(), "WITHDRAWN") {
				t.Fatalf("%s: host CheckDisk for brandnew.txt was dropped while hidden: cov=%q reviewText=%q",
					tc, r.cov(), strings.SplitN(w.ReviewText(), "\n", 2)[0])
			}
		})
	}
}
