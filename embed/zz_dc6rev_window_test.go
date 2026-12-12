package embed

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/agentport"
)

// dc6revCtx is a context whose Err runs a hook on its n-th call. A hook
// stands in for the scheduler pausing the caller right there: everything
// it does happens between closedErr's look and what follows it. Err is
// read at the call's start (nil unless done was closed before the call),
// so the hook's moves come after that reading, as a pause would.
type dc6revCtx struct {
	context.Context
	done  chan struct{}
	calls atomic.Int32
	at    int32
	hook  func()
}

func newDC6RevCtx(at int32, hook func()) *dc6revCtx {
	return &dc6revCtx{Context: context.Background(), done: make(chan struct{}), at: at, hook: hook}
}

func (c *dc6revCtx) Done() <-chan struct{} { return c.done }

func (c *dc6revCtx) Err() error {
	var err error
	select {
	case <-c.done:
		err = context.Canceled
	default:
	}
	if c.calls.Add(1) == c.at && c.hook != nil {
		c.hook()
	}
	return err
}

// TestDC6RevDeliverEnteredAfterCloseReturned: closedErr reads the close
// state under p.mu, lets go of p.mu, reads ctx.Err, and only then does the
// goroutine call the host's Deliver. Close decided and returned inside
// that gap (here: during the goroutine's ctx.Err) is not seen, and the
// host's Deliver is entered after its own Close call returned nil. The
// to-host line of 2026-12-08 says no Deliver starts after Close decided.
//
// Reviewer's note: reading ctx.Err before the close state makes this
// test pass without closing the gap (p.mu is let go before callDeliver,
// R101, and Close waits for no Deliver, R105). The gap is the one
// "already under way" covers; the fix is the wording, and this test is
// then skipped by name as the stated limit, not "fixed" by reordering.
func TestDC6RevDeliverEnteredAfterCloseReturned(t *testing.T) {
	var closeReturned, enteredAfter atomic.Bool
	var ed atomic.Pointer[Editor]
	r := newRig(t, Options{
		Root: localRoot(t),
		Deliver: func(_ context.Context, _ Batch) (Reach, error) {
			if closeReturned.Load() {
				enteredAfter.Store(true)
			}
			return HandedOver, nil
		},
	})
	ed.Store(r.ed)
	r.open("a.go", Lines{})

	var closeErr error
	// Err call 1: the caller's closedErr; call 2: the goroutine's, the
	// last look before callDeliver.
	ctx := newDC6RevCtx(2, func() {
		closeErr = ed.Load().Close()
		closeReturned.Store(true)
	})
	_, err := r.ed.hp.Send(ctx, hostSession, agentport.Prompt{Key: "W", Text: "batch W"})
	if !closeReturned.Load() {
		t.Fatalf("the hook did not run (Err calls: %d); Send err = %v", ctx.calls.Load(), err)
	}
	if closeErr != nil {
		t.Fatalf("Close: %v", closeErr)
	}
	if enteredAfter.Load() {
		t.Fatalf("R73: the host's Deliver was entered after Editor.Close had decided and returned nil (Send err = %v)", err)
	}
}

// TestDC6RevRefusedBatchIsNotUncertain: the goroutine's own re-check
// refuses the batch (Deliver never called), but if the Send's ctx ended
// meanwhile (Close cancels the outbox's context) deliverWithin's select
// may take ctx.Done before the refusal reaches got, and the batch is
// said ErrUncertain ("its answer will be dropped") though the host never
// had it. The promise: a refused batch settles Held (ErrDisconnected).
func TestDC6RevRefusedBatchIsNotUncertain(t *testing.T) {
	const tries = 12
	var uncertain, entered int
	for i := range tries {
		var in atomic.Bool
		var ed atomic.Pointer[Editor]
		var once sync.Once
		r := newRig(t, Options{
			Root: localRoot(t),
			Deliver: func(_ context.Context, _ Batch) (Reach, error) {
				in.Store(true)
				return HandedOver, nil
			},
		})
		ed.Store(r.ed)
		r.open("a.go", Lines{})
		var ctx *dc6revCtx
		// Err call 1 is the caller's closedErr, after its look at the
		// close state: Close decides then, and the outbox's context ends
		// with it.
		ctx = newDC6RevCtx(1, func() {
			once.Do(func() {
				if err := ed.Load().Close(); err != nil {
					t.Errorf("try %d: Close: %v", i, err)
				}
				close(ctx.done)
			})
		})
		done := make(chan error, 1)
		go func() {
			_, err := r.ed.hp.Send(ctx, hostSession, agentport.Prompt{Key: "U", Text: "batch U"})
			done <- err
		}()
		var err error
		select {
		case err = <-done:
		case <-time.After(10 * time.Second):
			t.Fatalf("try %d: Send did not return", i)
		}
		if in.Load() {
			entered++
			continue
		}
		if errors.Is(err, agentport.ErrUncertain) {
			uncertain++
		} else if !errors.Is(err, agentport.ErrDisconnected) {
			t.Errorf("try %d: Send err = %v, want ErrDisconnected", i, err)
		}
	}
	if entered > 0 {
		t.Errorf("Deliver entered in %d of %d tries after Close decided", entered, tries)
	}
	if uncertain > 0 {
		t.Fatalf("%d of %d batches refused before Deliver (never sent) were said ErrUncertain, not Held (ErrDisconnected)", uncertain, tries)
	}
}
