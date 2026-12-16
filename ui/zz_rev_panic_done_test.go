package ui

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/review/changeset"
)

// Finding (SMALL): runCheck (ui/reviewtree.go:204-253) adds to w.bg and defers
// w.bg.Done() inside armCheck's outer defer safego.Catch (ui/reviewtree.go:189-192).
// A panic in look() is caught by the inner closure before w.bg.Done(), but a
// panic in runCheck outside that closure (e.g. w.wakeUp() at line 251) runs
// w.bg.Done() before armCheck's safego.Catch calls w.layerPanicked, so
// OnServiceDown runs after Workspace.Close() has returned.
func TestZZRevPanicDoneRunCheckWakeReportsBeforeClose(t *testing.T) {
	entered, ended := make(chan struct{}), make(chan struct{})
	var enterOnce sync.Once
	var closed, late, armWake atomic.Bool

	r, _ := newRevHovRig(t, nil, func(cfg *Config) {
		cfg.Strict = false
		cfg.OnServiceDown = func(string, string, any, []byte) {
			enterOnce.Do(func() {
				close(entered)
				time.Sleep(200 * time.Millisecond)
				late.Store(closed.Load())
				close(ended)
			})
		}
	})

	r.w.SetWake(func() {
		if armWake.CompareAndSwap(true, false) {
			panic("zz_rev_panic_done: wakeUp panic in runCheck")
		}
	})

	r.w.mu.Lock()
	r.w.chk.on = true
	r.w.chk.due = true
	r.w.chk.cs = &changeset.ChangeSet{}
	r.w.chk.restat = func(context.Context, *changeset.ChangeSet) (string, error) {
		return "changed", nil
	}
	r.w.chk.moved = r.w.chk.restat
	armWake.Store(true)
	r.w.armCheck()
	r.w.mu.Unlock()

	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("premise: runCheck wakeUp panic was not reported to OnServiceDown")
	}

	r.w.Close()
	closed.Store(true)

	select {
	case <-ended:
	case <-time.After(5 * time.Second):
		t.Fatal("OnServiceDown never ended")
	}
	if late.Load() {
		t.Fatal("OnServiceDown ran after Workspace.Close returned (runCheck deferred w.bg.Done inside armCheck's safego.Catch)")
	}
}
