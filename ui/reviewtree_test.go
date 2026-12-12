package ui

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/internal/loadbudget"
	"github.com/somefunprojects/kaagaz/port"

	"github.com/somefunprojects/kaagaz/ui/reviewcomp"

	"github.com/somefunprojects/kaagaz/review/changeset"
	"github.com/somefunprojects/kaagaz/review/claim"
)

// R61: a file written while a load reads the tree (after the walk, before
// the load is let in) is not in that load; the look when it is let in finds
// it and withdraws the verdict. cmd-R then reads it and the verdict is back.
func TestR61ChangeDuringLoadWithdrawsClaim(t *testing.T) {
	l, _ := newLoop(t)
	defer l.Close()
	s := newSurface(t, l.W)
	d := s.driver()
	s.settle()
	w := l.W
	if cov, _ := w.Coverage(); strings.Contains(cov, claim.ChangedShort) {
		t.Fatalf("before: %q", cov)
	}
	items := len(w.ReviewItems())
	var once sync.Once
	testHookTreeRead = func() {
		once.Do(func() {
			if err := os.WriteFile(filepath.Join(w.cfg.Root, "late.txt"), []byte("late\n"), 0o644); err != nil {
				t.Error(err)
			}
		})
	}
	defer func() { testHookTreeRead = nil }()
	d.Press("ctrl-alt-L")
	s.settle()
	cov, _ := w.Coverage()
	if !strings.Contains(cov, claim.ChangedSinceLoaded) {
		t.Fatalf("a file written during the load: coverage %q", cov)
	}
	if n := len(w.ReviewItems()); n != items {
		t.Fatalf("the load that missed late.txt shows %d items, was %d", n, items)
	}
	d.Press("ctrl-alt-L")
	s.settle()
	cov, _ = w.Coverage()
	if strings.Contains(cov, claim.ChangedShort) {
		t.Fatalf("after cmd-R: coverage %q", cov)
	}
	if n := len(w.ReviewItems()); n <= items {
		t.Fatalf("after cmd-R the review has %d items, want more than %d (late.txt)", n, items)
	}
}

// R61: while a look is under way (held here) the claim reads as
// unconfirmed, the workspace is busy, and frames and typing go on.
func TestR61LookInFlightIsUnconfirmedAndBlocksNothing(t *testing.T) {
	loadbudget.Watch(t)
	l, _ := newLoop(t)
	defer l.Close()
	s := newSurface(t, l.W)
	d := s.driver()
	s.settle()
	w := l.W
	release := make(chan struct{})
	started := make(chan struct{}, 8)
	reviewMoved = func(ctx context.Context, cs *changeset.ChangeSet) (string, error) {
		started <- struct{}{}
		<-release
		return cs.Moved(ctx)
	}
	defer func() {
		reviewMoved = func(ctx context.Context, cs *changeset.ChangeSet) (string, error) { return cs.Moved(ctx) }
	}()
	released := false
	defer func() {
		if !released {
			close(release)
		}
	}()

	d.Chord('R', port.ModAlt) // the review pane gets the keys: a look
	select {
	case <-started:
	case <-time.After(10 * time.Second):
		t.Fatal("the review pane got the keys and no look started")
	}
	// on a repository base, a look under way withholds the base's standing
	// (claim.Unconfirmed) without claiming the tree changed
	cov, _ := w.Coverage()
	if !strings.Contains(cov, claim.Unconfirmed) || strings.Contains(cov, claim.ChangedShort) {
		t.Fatalf("a look under way: coverage %q", cov)
	}
	if !w.Busy() {
		t.Fatal("a look under way and the workspace is not busy")
	}
	start := time.Now()
	d.Chord('\\', port.ModAlt)
	d.Type("// typed while the look runs\n")
	for range 5 {
		s.frame()
	}
	if took := time.Since(start); took > loadbudget.Budget(2*time.Second) {
		t.Fatalf("typing and five frames took %v while a look was held", took)
	}
	if !strings.Contains(w.Text(), "// typed while the look runs") {
		t.Fatal("the typed text is not in the buffer")
	}
	if !w.rv.looking {
		t.Fatal("the look is not held any more")
	}
	close(release)
	released = true
	s.settle()
	cov, _ = w.Coverage()
	if strings.Contains(cov, claim.Unconfirmed) || strings.Contains(cov, claim.ChangedSinceLoaded) {
		t.Fatalf("the look returned, nothing on disk changed: coverage %q", cov)
	}
}

// R61: a look that does not finish (here: its time ran out) cannot confirm
// the claim and is not a change either: the claim reads not checked (its
// final word, front 2026-12-11).
func TestR61LookThatTimesOutIsUnconfirmed(t *testing.T) {
	l, _ := newLoop(t)
	defer l.Close()
	s := newSurface(t, l.W)
	d := s.driver()
	s.settle()
	w := l.W
	reviewMoved = func(ctx context.Context, cs *changeset.ChangeSet) (string, error) {
		return "", context.DeadlineExceeded
	}
	defer func() {
		reviewMoved = func(ctx context.Context, cs *changeset.ChangeSet) (string, error) { return cs.Moved(ctx) }
	}()
	d.Chord('R', port.ModAlt)
	s.settle()
	cov, _ := w.Coverage()
	if !strings.Contains(cov, claim.NotChecked) || strings.Contains(cov, claim.ChangedSinceLoaded) {
		t.Fatalf("a look that timed out: coverage %q", cov)
	}
}

// R61: while the notice is up, the claim's own lines (short and long, b)
// are headed by the withdrawal; a load let in takes it away.
func TestR61ClaimLinesCarryTheWithdrawal(t *testing.T) {
	l, _ := newLoop(t)
	defer l.Close()
	s := newSurface(t, l.W)
	d := s.driver()
	s.settle()
	w := l.W
	if err := os.WriteFile(filepath.Join(w.cfg.Root, "late.txt"), []byte("late\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	d.Chord('R', port.ModAlt)
	s.settle()
	if !strings.Contains(w.ReviewText(), claim.Withdrawn) {
		t.Fatalf("the notice is up and the claim's lines do not say so:\n%s", w.ReviewText())
	}
	w.codeAction(s.h, 0, reviewcomp.ActClaim) // More: the long form
	s.settle()
	if txt := w.ReviewText(); !strings.Contains(txt, claim.Withdrawn) || !strings.Contains(txt, "base: commit=") {
		t.Fatalf("the long form without the withdrawal:\n%s", txt)
	}
	d.Press("ctrl-alt-L")
	s.settle()
	if strings.Contains(w.ReviewText(), claim.Withdrawn) {
		t.Fatalf("after cmd-R the withdrawal stays:\n%s", w.ReviewText())
	}
}

// R61: a look under way changes the coverage's words, not the colour of its
// counts (no flicker on every return to the pane; code-view's frame-is).
func TestR61LookKeepsTheCountsColour(t *testing.T) {
	l, _ := newLoop(t)
	defer l.Close()
	s := newSurface(t, l.W)
	d := s.driver()
	s.settle()
	w := l.W
	rewriteSample(t, w, "// Point is", "// Point, edited, is")
	d.Press("ctrl-alt-L")
	s.until("one item", func() bool { return !w.Busy() && len(w.ReviewItems()) == 1 })
	d.Chord('R', port.ModAlt)
	s.settle()
	if err := w.ShowReviewItem(s.h, 0); err != nil {
		t.Fatal(err)
	}
	s.frame()
	d.Press("ctrl-alt-E")
	s.settle()
	cov, want := w.Coverage()
	if !strings.Contains(cov, "1 reviewed") || want != w.th.Secondary { // done is grey (note 14 §3)
		t.Fatalf("setup: coverage %q, not in the done colour", cov)
	}
	release := make(chan struct{})
	started := make(chan struct{}, 8)
	reviewMoved = func(ctx context.Context, cs *changeset.ChangeSet) (string, error) {
		started <- struct{}{}
		<-release
		return cs.Moved(ctx)
	}
	defer func() {
		reviewMoved = func(ctx context.Context, cs *changeset.ChangeSet) (string, error) { return cs.Moved(ctx) }
	}()
	d.Chord('\\', port.ModAlt)
	d.Chord('R', port.ModAlt)
	<-started
	cov, col := w.Coverage()
	close(release)
	if strings.Contains(cov, claim.ChangedShort) || col != want {
		t.Fatalf("a look under way: coverage %q in %v, want the counts' colour %v", cov, col, want)
	}
	s.settle()
}
