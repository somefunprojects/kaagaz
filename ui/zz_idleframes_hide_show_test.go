package ui

import (
	"context"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/review/changeset"
	"github.com/somefunprojects/kaagaz/review/claim"
)

// BIG: Promise: "a change in the tree still shows as fast as on editor".
// On editor, hiding the review stopped checkWake and zeroed rv.checkNext, so
// showing the review again (without crossing focus from the file pane, e.g.
// returning from the Keys tab or a results tab on the review side, or switching
// LayoutFile back to LayoutSplit) ran a check immediately on the first frame
// (~20-50 ms). On this branch, pollCheck unconditionally arms a fresh 2 s timer
// on show, delaying detection of changes made while hidden by 2 full seconds.
func TestZZIdleFramesHideThenShowNoticesChangeAsFastAsEditor(t *testing.T) {
	t.Run("listed_file_via_keys_tab", func(t *testing.T) {
		r := idleOpen(t)
		w := r.w

		// Focus the review tab, then hide it behind the Keys tab on the same
		// side (keysRole stays paneRight, so returning does not trigger
		// focusSide's lookAtTree).
		w.Run(r.sf, CmdReviewPane)
		settleTextSurface(t, r.sf, w)
		w.Run(r.sf, CmdKeysList)
		settleTextSurface(t, r.sf, w)
		if w.reviewShown() {
			t.Fatal("premise: review still shown behind Keys tab")
		}

		// Modify a listed file while the review is hidden, then return to it.
		uiMBWrite(t, r.root, "k.txt", "k1\nK2\nk3\n")
		w.Run(r.sf, CmdReviewPane)

		// On editor, the check runs immediately on the show frame (~20 ms).
		// Waiting 800 ms is >15x editor's time and well under the 2 s timer.
		found := false
		for end := time.Now().Add(800 * time.Millisecond); time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
			r.sf.Frame(time.Now())
			if strings.Contains(r.cov(), claim.ChangedShort) {
				found = true
				break
			}
		}
		if !found {
			t.Fatalf("listed file changed while hidden was not noticed within 800 ms of returning from Keys tab (editor notices immediately): cov=%q", r.cov())
		}
	})

	t.Run("new_file_after_fullnext_via_layout_split", func(t *testing.T) {
		r := unaccOpen(t, map[string]string{})
		w := r.l.W

		// Hide the review by switching to LayoutFile while focused on the file
		// pane (paneLeft).
		w.cfg.Layout = LayoutFile
		w.Run(r.s.h, CmdFilePane)
		r.s.settle()
		if w.reviewShown() {
			t.Fatal("premise: review still shown in LayoutFile")
		}

		// Simulate being hidden past fullNext (>10 s) while a new file appears.
		w.mu.Lock()
		w.rv.fullNext = time.Now().Add(-time.Second)
		w.mu.Unlock()
		uiMBWrite(t, r.root, "brandnew.txt", "new\n")

		// Show the review again by returning to LayoutSplit.
		w.cfg.Layout = LayoutSplit
		found := false
		for end := time.Now().Add(800 * time.Millisecond); time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
			r.s.frame()
			if strings.Contains(r.cov(), claim.ChangedShort) {
				found = true
				break
			}
		}
		if !found {
			t.Fatalf("new file created while hidden (past fullNext) was not noticed within 800 ms of returning to LayoutSplit (editor notices immediately): cov=%q", r.cov())
		}
	})
}

// BIG: When a periodic whole-tree check is cancelled by hiding the review and
// the review is shown again before that cancelled check exits, runCheck still
// pushes rv.fullNext 10+ s into the future (line 219) and takes the
// `case c.on && (quiet || c.gen != gen): w.armCheck()` branch (line 224),
// silently dropping the unfinished check. The review keeps showing a confirmed
// clean verdict ("1 reviewed · 0 open") instead of withdrawing or marking
// "checking for changes…" (as editor did), and delays noticing a new file
// created while hidden by 10+ seconds.
func TestZZIdleFramesReshowBeforeCancelledWholeCheckExits(t *testing.T) {
	r := unaccOpen(t, map[string]string{})
	w := r.l.W

	started := make(chan struct{}, 4)
	cancelled := make(chan struct{}, 1)
	release := make(chan struct{})
	var held atomic.Bool
	prevRM := reviewMoved
	reviewMoved = func(ctx context.Context, cs *changeset.ChangeSet) (string, error) {
		if held.CompareAndSwap(false, true) {
			started <- struct{}{}
			<-ctx.Done()
			select {
			case cancelled <- struct{}{}:
			default:
			}
			<-release
			return "", ctx.Err()
		}
		return prevRM(ctx, cs)
	}
	t.Cleanup(func() {
		select {
		case <-release:
		default:
			close(release)
		}
		reviewMoved = prevRM
	})

	// Make the next periodic check a whole-tree look and wait for it to start.
	w.mu.Lock()
	w.rv.fullNext = time.Now().Add(-time.Second)
	w.mu.Unlock()
	r.s.frame()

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
	if !gotStart {
		t.Fatal("premise: periodic whole-tree check did not start")
	}

	// Hide the review (pollCheck cancels the whole check and bumps c.gen).
	w.cfg.Layout = LayoutFile
	w.Run(r.s.h, CmdFilePane)
	r.s.frame()
	if w.reviewShown() {
		t.Fatal("premise: review still shown after hide")
	}
	select {
	case <-cancelled:
	case <-time.After(500 * time.Millisecond):
		t.Fatal("premise: hide did not cancel running whole check")
	}

	// Create a new file while hidden, then show the review again before the
	// cancelled whole check exits.
	uiMBWrite(t, r.root, "brandnew.txt", "new\n")
	w.cfg.Layout = LayoutSplit
	r.s.frame()
	if !w.reviewShown() {
		t.Fatal("premise: review not shown after returning to LayoutSplit")
	}
	close(release)

	// Drive frames for 2.5 s (past one 2 s check interval). On editor, the
	// unfinished check set rv.unsure ("checking for changes…"); on this branch,
	// fullNext was pushed 10 s out and the cancelled check was dropped silently,
	// leaving a confirmed clean verdict while brandnew.txt sits unnoticed.
	sawChangedOrUnconfirmed := false
	for end := time.Now().Add(2500 * time.Millisecond); time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
		r.s.frame()
		if c := r.cov(); strings.Contains(c, claim.ChangedShort) || strings.Contains(c, claim.Unconfirmed) {
			sawChangedOrUnconfirmed = true
			break
		}
	}
	if !sawChangedOrUnconfirmed {
		t.Fatalf("after reshowing before a hide-cancelled whole check exited, review kept confirmed clean verdict for 2.5 s with brandnew.txt on disk: cov=%q", r.cov())
	}
}
