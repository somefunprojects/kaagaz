package ui

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/wire"
)

type fakeWaitTicker struct {
	ch        chan time.Time
	started   chan struct{}
	stopped   chan struct{}
	startOnce sync.Once
	stopOnce  sync.Once
}

func newFakeWaitTicker(w *Workspace) *fakeWaitTicker {
	ft := &fakeWaitTicker{
		ch:      make(chan time.Time),
		started: make(chan struct{}),
		stopped: make(chan struct{}),
	}
	w.waitTick = func() (<-chan time.Time, func()) {
		ft.startOnce.Do(func() { close(ft.started) })
		return ft.ch, func() { ft.stopOnce.Do(func() { close(ft.stopped) }) }
	}
	return ft
}

// Attack (gopls-keep): when a lookup is cancelled by Esc (nothing waits in the
// UI) while defAsk is still blocked (e.g., hung feed or slow refresh), waitLine
// ignores at.ctx.Done() and keeps posting jobs and waking the frame loop every
// second.
func TestZZGK_WaitLineStopsWakingAfterCancelWhileBlocked(t *testing.T) {
	r := newRefsRig(t, landFiles())
	r.settle()
	ft := newFakeWaitTicker(r.w)
	var wakes, doingCalls atomic.Int32
	woke := make(chan struct{}, 8)
	r.w.SetWake(func() {
		wakes.Add(1)
		select {
		case woke <- struct{}{}:
		default:
		}
	})
	r.w.SetDoing(func() (string, time.Time) {
		doingCalls.Add(1)
		return "loading packages", time.Time{}
	})

	a := r.run(CmdReferences, "Helper")
	<-ft.started
	// Drive one tick while active so waitLine is observed running before Esc.
	ft.ch <- time.Now()
	<-woke
	r.frame()

	// User presses Esc: the UI cancels the lookup (at.ctx cancelled, noteOwner cleared).
	// The backend def call (a) is still blocked, like a hung feed.
	r.w.Event(r.h, port.KeyEvent{Key: port.KeyEscape})
	r.frame()
	if r.w.noteOwner != nil {
		t.Fatalf("Esc did not clear noteOwner")
	}

	wakes.Store(0)
	doingCalls.Store(0)
	<-ft.stopped
	r.frame()

	gotWakes, gotDoing := wakes.Load(), doingCalls.Load()
	// Unblock backend for clean teardown.
	a.answer <- wire.LookupResult{}
	r.settle()

	if gotWakes > 0 || gotDoing > 0 {
		t.Fatalf("after Esc cancelled lookup, waitLine kept running: wakes=%d doingCalls=%d (want 0)", gotWakes, gotDoing)
	}
}

// Attack (gopls-keep): if defAsk panics (recovered by w.loader per R100),
// waitLine's stop() is not deferred and leaks forever, waking the frame loop
// every second even when nothing waits.
func TestZZGK_WaitLineStopsOnDefPanic(t *testing.T) {
	r := newRefsRig(t, landFiles())
	r.settle()
	ft := newFakeWaitTicker(r.w)
	panicked := make(chan struct{}, 1)
	r.w.cfg.Strict = false
	r.w.cfg.OnPanic = func(string, any, []byte) {
		select {
		case panicked <- struct{}{}:
		default:
		}
	}
	var wakes, doingCalls atomic.Int32
	r.w.SetWake(func() { wakes.Add(1) })
	r.w.SetDoing(func() (string, time.Time) {
		doingCalls.Add(1)
		return "loading packages", time.Time{}
	})
	r.w.SetDef(func(context.Context, DefRequest) (wire.LookupResult, error) {
		panic("boom")
	})

	r.caret("Helper")
	if !r.w.Run(r.h, CmdReferences) {
		t.Fatal("CmdReferences did not run")
	}
	<-panicked
	<-ft.started
	// Clear the note via Esc so nothing is waiting.
	r.w.Event(r.h, port.KeyEvent{Key: port.KeyEscape})
	r.frame()

	wakes.Store(0)
	doingCalls.Store(0)
	<-ft.stopped
	r.frame()

	if gotWakes, gotDoing := wakes.Load(), doingCalls.Load(); gotWakes > 0 || gotDoing > 0 {
		t.Fatalf("after defAsk panic, waitLine leaked and kept waking: wakes=%d doingCalls=%d (want 0)", gotWakes, gotDoing)
	}
}

// Verify (gopls-keep): once a normal Go lookup finishes, waitLine stops and
// does not wake the frame loop while idle.
func TestZZGK_WaitLineNoWakeWhenIdleAfterAnswer(t *testing.T) {
	r := newRefsRig(t, landFiles())
	var wakes, doingCalls atomic.Int32
	r.w.SetWake(func() { wakes.Add(1) })
	r.w.SetDoing(func() (string, time.Time) {
		doingCalls.Add(1)
		return "loading packages", time.Time{}
	})

	a := r.run(CmdReferences, "Helper")
	a.answer <- wire.LookupResult{}
	r.settle()

	wakes.Store(0)
	doingCalls.Store(0)
	time.Sleep(1300 * time.Millisecond)

	if gotWakes, gotDoing := wakes.Load(), doingCalls.Load(); gotWakes > 0 || gotDoing > 0 {
		t.Fatalf("after answer, waitLine still woke: wakes=%d doingCalls=%d (want 0)", gotWakes, gotDoing)
	}
}
