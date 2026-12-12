package ui

import (
	"context"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/review/changeset"
)

// Round 2 (Opus): TestZZRev1F2iHiddenPaneLookKeepsBusyContinuously's claim,
// with a premise that holds: a host report that arrives while a host look
// runs (pane hidden) must not chain a second look with Busy never clearing.
// The path is tracked, has no row and is written with its own bytes, so no
// ignore memory applies and every look finds nothing.
func TestZZRev2F2iHiddenPaneBusyClearsBetweenChainedLooks(t *testing.T) {
	r := unaccOpen(t, map[string]string{})
	w := r.l.W
	w.cfg.Layout = LayoutFile
	w.Run(r.s.h, CmdFilePane)
	r.s.settle()
	if w.reviewShown() {
		t.Fatal("premise: the review is shown")
	}
	started := make(chan int, 8)
	release := make(chan struct{}, 8)
	var call, ended atomic.Int32
	prev := reviewMoved
	reviewMoved = func(ctx context.Context, cs *changeset.ChangeSet) (string, error) {
		started <- int(call.Add(1))
		defer ended.Add(1)
		select {
		case <-release:
		case <-ctx.Done():
			return "", ctx.Err()
		}
		return "", nil
	}
	t.Cleanup(func() { reviewMoved = prev })
	waitStart := func(d time.Duration) bool {
		for start := time.Now(); time.Since(start) < d; {
			r.s.frame()
			select {
			case <-started:
				return true
			default:
			}
			time.Sleep(5 * time.Millisecond)
		}
		return false
	}
	report := func() {
		uiMBWrite(t, r.root, "n.txt", "one\n")
		w.CheckDisk(filepath.Join(r.root, "n.txt"))
	}
	report()
	if !waitStart(3 * time.Second) {
		t.Fatal("premise: no host look started with the pane hidden")
	}
	report() // during look 1
	for i := 0; i < 20; i++ {
		r.s.frame()
		time.Sleep(5 * time.Millisecond)
	}
	release <- struct{}{}
	// from look 1's end to look 2's start, Busy must clear at some frame
	cleared, sawEnd := false, false
	var look2 bool
	for start := time.Now(); time.Since(start) < 4*time.Second; {
		r.s.frame()
		if ended.Load() >= 1 {
			sawEnd = true
		}
		if sawEnd && !w.Busy() {
			cleared = true
		}
		select {
		case <-started:
			look2 = true
		default:
		}
		if look2 {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	release <- struct{}{}
	release <- struct{}{}
	r.s.settle()
	if !look2 {
		t.Fatal("premise: the report during look 1 asked no second look")
	}
	if !cleared {
		t.Fatal("pane hidden: Busy never cleared between look 1's end and look 2's start")
	}
}
