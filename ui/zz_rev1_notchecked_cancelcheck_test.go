package ui

import (
	"context"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/review/changeset"
	"github.com/somefunprojects/kaagaz/review/claim"
)

// BIG: when a 2 s background stat check (F2(ii), checkStop) is cancelled by
// briefly hiding the review pane and the pane becomes shown again (e.g.
// LayoutFile -> LayoutSplit with focus on the file pane) before takeTreeLook
// takes in the cancelled result, takeTreeLook (ui/reviewtree.go:143-148) sets
// rv.unsure=true and rv.unchecked=false. That wipes a prior failed look's
// "not checked" word, NeedsYou colour and ReviewText NOT CHECKED line without
// any look succeeding or reload, and leaves "checking for changes…" in the
// head with no look running (rv.looking=false).
func TestZZRev1NotCheckedCancelled2sCheckWipesNotCheckedAndSticksChecking(t *testing.T) {
	r := unaccOpen(t, map[string]string{})
	w := r.l.W

	// Fail a whole look: head is "not checked" (NeedsYou), text has NOT CHECKED.
	lookWith(t, failedLook)
	w.lookAtTree()
	r.s.settle()
	if cov, col := w.Coverage(); cov != "1 reviewed · 0 open · "+claim.NotChecked || col != w.th.NeedsYou {
		t.Fatalf("premise: after failed look Coverage() = (%q, %v)", cov, col)
	}
	r.saysNotChecked(t, true, "premise")

	// Hold the next 2 s stat check so we can hide (cancelling checkStop) and
	// re-show the pane before its cancelled result is taken in.
	started := make(chan struct{})
	cancelled := make(chan struct{})
	release := make(chan struct{})
	prevRestat := reviewRestat
	reviewRestat = func(ctx context.Context, cs *changeset.ChangeSet) (string, error) {
		select {
		case <-started:
			return cs.Restat(ctx)
		default:
			close(started)
		}
		<-ctx.Done()
		close(cancelled)
		<-release
		return "", ctx.Err()
	}
	t.Cleanup(func() {
		select {
		case <-release:
		default:
			close(release)
		}
		reviewRestat = prevRestat
	})

	// Trigger the 2 s stat check immediately (fullNext is ~10 s ahead).
	// (premise moved to Save's runCheck, 500fbc634: the check is w.chk, due at once, not rv.checkNext/checkStop)
	w.mu.Lock()
	w.chk.stopTimer()
	w.chk.due = true
	w.mu.Unlock()
	r.s.frame()
	<-started
	w.mu.Lock()
	inFlight := w.chk.stop != nil
	w.mu.Unlock()
	if !inFlight {
		t.Fatalf("premise: expected 2 s check in flight (chk.stop=%v)", inFlight)
	}

	// Hide the review pane (focus stays on the file pane): poll cancels checkStop.
	w.cfg.Layout = LayoutFile
	w.Run(r.s.h, CmdFilePane)
	r.s.frame()
	if w.reviewShown() {
		t.Fatal("premise: review pane still shown")
	}
	<-cancelled

	// Show the review pane again before takeTreeLook runs (e.g. window widened
	// back to LayoutSplit while focus stays on the file pane).
	w.cfg.Layout = LayoutSplit
	if !w.reviewShown() {
		t.Fatal("premise: review pane not shown after returning to LayoutSplit")
	}

	// Now let the cancelled 2 s stat check land and be taken in.
	close(release)
	r.s.until("cancelled 2 s check taken in", func() bool { return !w.LookingAtTree() })
	r.s.frame()

	if w.rv.looking {
		t.Fatalf("premise: expected no look running, got looking=true")
	}
	cov, col := w.Coverage()
	if strings.Contains(cov, claim.Unconfirmed) {
		t.Fatalf("head says %q with no look running (looking=%v)", cov, w.rv.looking)
	}
	if !strings.HasSuffix(cov, claim.NotChecked) || col != w.th.NeedsYou {
		t.Fatalf("cancelled 2 s check wiped not checked: Coverage() = (%q, %v), want suffix %q with NeedsYou", cov, col, claim.NotChecked)
	}
	if first := rev1f2iFirstLine(w.ReviewText()); first != r.notCheckedLine() {
		t.Fatalf("cancelled 2 s check wiped ReviewText NOT CHECKED line: first=%q", first)
	}
}
