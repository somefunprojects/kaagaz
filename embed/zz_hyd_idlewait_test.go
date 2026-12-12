package embed

import (
	"context"
	"errors"
	"runtime"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// TestZZHydIdlewaitHookFreeSeam: without using idleWaitHook, race Leave against
// Close's LookOrWait across varying micro-delays with a long inputWait bound.
// Close must never sleep to the bound when input ends around LookOrWait.
func TestZZHydIdlewaitHookFreeSeam(t *testing.T) {
	was := inputWait.Swap(int64(20 * time.Second))
	defer inputWait.Store(was)
	root := localRoot(t)
	for i := range 30 {
		r := newRig(t, Options{Root: root})
		r.open("a.go", Lines{})
		end := r105Input(t, r)
		startGate := make(chan struct{})
		done := make(chan error, 1)
		go func() {
			<-startGate
			done <- r.ed.Close()
		}()
		close(startGate)
		for range i % 8 {
			runtime.Gosched()
		}
		end()
		select {
		case err := <-done:
			if err != nil {
				t.Fatalf("iter %d Close: %v", i, err)
			}
		case <-time.After(2 * time.Second):
			t.Fatalf("iter %d: Close hung past 2s (lost wake on 20s bound)", i)
		}
		<-r.ed.Done()
	}
}

// BIG: TestZZHydIdlewaitManyWaitersOnOneIdleEvent: Close, Sleep, SaveAll and
// DiscardAll all block on the same held input and must all wake and finish
// promptly when that input ends. When Close (or Sleep) decides and runs
// e.close -> CloseForGood between another woken waiter's e.isClosed() check and
// its e.cl.lookOrWait(), LookOrWait sees gateClosed and returns an unclosed
// moved channel that nothing will ever close; that waiter then sleeps for the
// full inputWait bound (here 20s, 2s in production) before returning ErrClosed.
func TestZZHydIdlewaitManyWaitersOnOneIdleEvent(t *testing.T) {
	was := inputWait.Swap(int64(20 * time.Second))
	defer inputWait.Store(was)
	root := localRoot(t)
	names := []string{"Close", "Sleep", "SaveAll", "DiscardAll"}
	for iter := range 60 {
		r := newRig(t, Options{Root: root})
		r.open("a.go", Lines{})
		end := r105Input(t, r)

		const nWaiters = 8
		errs := make(chan error, nWaiters)
		var finished [nWaiters]atomic.Bool
		var wg sync.WaitGroup
		for w := range nWaiters {
			wg.Add(1)
			go func(id int) {
				defer wg.Done()
				defer finished[id].Store(true)
				switch id % 4 {
				case 0:
					errs <- r.ed.Close()
				case 1:
					errs <- r.ed.Sleep()
				case 2:
					_, err := r.ed.SaveAll(context.Background())
					errs <- err
				case 3:
					_, err := r.ed.DiscardAll(context.Background())
					errs <- err
				}
			}(w)
		}

		time.Sleep(10 * time.Millisecond)
		end()

		allDone := make(chan struct{})
		go func() {
			wg.Wait()
			close(allDone)
		}()
		select {
		case <-allDone:
		case <-time.After(2 * time.Second):
			var stuck []string
			for w := range nWaiters {
				if !finished[w].Load() {
					stuck = append(stuck, names[w%4])
				}
			}
			t.Fatalf("iter %d: waiter(s) %v slept past 2s on 20s bound after input ended (gate=%d busy=%d closed=%v)",
				iter, stuck, r.ed.cl.gate.Load(), r.ed.cl.busy.Load(), r.ed.isClosed())
		}
		close(errs)
		for err := range errs {
			if err != nil && !errors.Is(err, ErrClosed) {
				t.Fatalf("iter %d: unexpected error from waiter: %v", iter, err)
			}
		}
		<-r.ed.Done()
		reportLockFaults(t)
	}
}

// TestZZHydIdlewaitBusyAgainAfterWakeLoopsUntilBound: when input briefly goes
// idle and immediately becomes busy again, decideInputWithin re-looks and
// continues waiting until the bound expires, returning ErrInputStuck without
// spinning wildly.
func TestZZHydIdlewaitBusyAgainAfterWakeLoopsUntilBound(t *testing.T) {
	const bound = 150 * time.Millisecond
	was := inputWait.Swap(int64(bound))
	defer inputWait.Store(was)
	r := newRig(t, Options{Root: localRoot(t)})
	r.open("a.go", Lines{})

	end := r105Input(t, r)
	var stopChurn atomic.Bool
	var churnWG sync.WaitGroup
	churnWG.Add(1)
	go func() {
		defer churnWG.Done()
		curEnd := end
		for !stopChurn.Load() {
			time.Sleep(15 * time.Millisecond)
			curEnd()
			if !r.ed.cl.enter() {
				return
			}
			curEnd = func() { r.ed.cl.leave() }
		}
		curEnd()
	}()

	start := time.Now()
	err := r.ed.Close()
	took := time.Since(start)
	stopChurn.Store(true)
	churnWG.Wait()

	if err == nil {
		// Close looked in the churn's idle gap (between leave and enter): a
		// close of idle input is right (FLAKES 2026-12-09, the hunt: a 2 ms
		// pause there closes 50 of 50). It must be a real close, in bound.
		if !r.ed.isClosed() || took > bound+time.Second {
			t.Fatalf("Close returned nil after %v but closed=%v", took, r.ed.isClosed())
		}
		<-r.ed.Done()
		return
	}
	if !errors.Is(err, ErrInputStuck) {
		t.Fatalf("Close during churning input: %v, want ErrInputStuck (or a clean close in an idle gap)", err)
	}
	if took < bound-10*time.Millisecond || took > bound+time.Second {
		t.Fatalf("Close returned after %v; bound is %v", took, bound)
	}
	if r.ed.isClosed() {
		t.Fatal("editor closed despite ErrInputStuck")
	}
	if err := r.ed.Close(); err != nil {
		t.Fatalf("Close after input settled: %v", err)
	}
	<-r.ed.Done()
}

// TestZZHydIdlewaitBoundExpiringAtWake: when the input ends right as the
// inputWait bound expires, Close must either succeed cleanly (closed) or return
// ErrInputStuck (not closed), never hang or leave the gate looking.
func TestZZHydIdlewaitBoundExpiringAtWake(t *testing.T) {
	const bound = 25 * time.Millisecond
	was := inputWait.Swap(int64(bound))
	defer inputWait.Store(was)
	root := localRoot(t)
	for iter := range 40 {
		r := newRig(t, Options{Root: root})
		r.open("a.go", Lines{})
		rawEnd := r105Input(t, r)
		var endOnce sync.Once
		end := func() { endOnce.Do(rawEnd) }
		timer := time.AfterFunc(bound, end)
		err := r.ed.Close()
		timer.Stop()
		end()
		switch {
		case err == nil:
			if !r.ed.isClosed() {
				t.Fatalf("iter %d: Close returned nil but editor is not closed", iter)
			}
			<-r.ed.Done()
		case errors.Is(err, ErrInputStuck):
			if r.ed.isClosed() {
				t.Fatalf("iter %d: Close returned ErrInputStuck but editor closed", iter)
			}
			if r.ed.cl.gate.Load() == 1 {
				t.Fatalf("iter %d: gate left in looking state after ErrInputStuck", iter)
			}
			if err := r.ed.Close(); err != nil {
				t.Fatalf("iter %d: follow-up Close after end: %v", iter, err)
			}
			<-r.ed.Done()
		default:
			t.Fatalf("iter %d: unexpected Close error %v", iter, err)
		}
	}
}

// TestZZHydIdlewaitNoGoroutineLeak10kCloses: 10,000 Close attempts exercising
// decideInputWithin (including 1,000 refused looks waiting on brief inputs) must
// not leak goroutines.
func TestZZHydIdlewaitNoGoroutineLeak10kCloses(t *testing.T) {
	r := newRig(t, Options{Root: localRoot(t)})
	r.open("a.go", Lines{From: 1, To: 1})
	r.typeOK("// dirty\n")
	r.state("dirty", func(s State) bool { return s.Dirty })

	if err := r.ed.Close(); !errors.Is(err, ErrUnsaved) {
		t.Fatalf("warmup Close: %v", err)
	}
	runtime.GC()
	before := runtime.NumGoroutine()

	for i := range 10000 {
		if i%10 == 0 {
			end := r105Input(t, r)
			time.AfterFunc(20*time.Microsecond, end)
		}
		err := r.ed.Close()
		if !errors.Is(err, ErrUnsaved) {
			t.Fatalf("iter %d Close: %v", i, err)
		}
	}
	r.ed.CloseDiscard()
	<-r.ed.Done()

	runtime.GC()
	time.Sleep(20 * time.Millisecond)
	runtime.GC()
	after := runtime.NumGoroutine()
	if after > before+8 {
		t.Fatalf("goroutine count grew from %d to %d over 10,000 Close calls", before, after)
	}
}
