package embed

import (
	"context"
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/agentport"
	"github.com/somefunprojects/kaagaz/comments"
)

// TestDeliverQueuedBehindBlockedSettlesOnClose checks that a batch waiting on
// p.delivering when Close decides (via p.closed, e.closing, or ctx.Err) never
// enters Deliver, cleans up hostPort.batch and p.delivering, and settles in the
// Book as Held (ErrNotSent / agentport.ErrDisconnected), never lost silently.
func TestDeliverQueuedBehindBlockedSettlesOnClose(t *testing.T) {
	t.Run("hp_close_and_outbox_held", func(t *testing.T) {
		inA := make(chan struct{})
		relA := make(chan struct{})
		var relOnce sync.Once
		releaseA := func() { relOnce.Do(func() { close(relA) }) }

		var enteredOther atomic.Bool
		book := h11MemBook(t)
		r := newRig(t, Options{
			Root: localRoot(t),
			Book: book,
			Deliver: func(_ context.Context, b Batch) (Reach, error) {
				if b.ID == "A" {
					close(inA)
					<-relA
					return HandedOver, nil
				}
				enteredOther.Store(true)
				return HandedOver, nil
			},
		})
		t.Cleanup(releaseA)
		r.open("a.go", Lines{})

		// 1. Hold p.delivering with a timed-out Deliver for batch A.
		ctxA, cancelA := context.WithCancel(context.Background())
		doneA := make(chan error, 1)
		go func() {
			_, err := r.ed.hp.Send(ctxA, hostSession, agentport.Prompt{Key: "A", Text: "batch A"})
			doneA <- err
		}()
		select {
		case <-inA:
		case <-time.After(5 * time.Second):
			t.Fatal("Deliver was not entered for batch A")
		}
		cancelA()
		if err := <-doneA; !errors.Is(err, agentport.ErrUncertain) {
			t.Fatalf("batch A err = %v, want ErrUncertain", err)
		}

		// 2. Send a real comment batch through the Outbox; it reaches hp.Send
		// and blocks on p.delivering behind A.
		r.comment("a.go", Lines{From: 2, To: 2}, "keep me")
		if err := r.ed.Send(); err != nil {
			t.Fatalf("Send: %v", err)
		}
		var batchID comments.BatchID
		waitFor(t, "real batch queued behind A in hp.Send", func() bool {
			bs := book.Batches()
			if len(bs) != 1 {
				return false
			}
			batchID = bs[0].ID
			r.ed.hp.mu.Lock()
			defer r.ed.hp.mu.Unlock()
			return r.ed.hp.batch[string(batchID)] == bsSending
		})

		// 3. Also queue a direct hp.Send with an uncancelled ctx (mirrors DC6).
		doneB := make(chan error, 1)
		go func() {
			_, err := r.ed.hp.Send(context.Background(), hostSession, agentport.Prompt{Key: "B", Text: "batch B"})
			doneB <- err
		}()
		waitFor(t, "batch B passed initial closed check", func() bool {
			r.ed.hp.mu.Lock()
			defer r.ed.hp.mu.Unlock()
			return r.ed.hp.batch["B"] == bsSending
		})

		// 4. Close decides and returns nil, then release A.
		if err := r.ed.Close(); err != nil {
			t.Fatalf("Close: %v", err)
		}
		releaseA()

		select {
		case err := <-doneB:
			if !errors.Is(err, ErrNotSent) || !strings.Contains(err.Error(), "the editor is closing") {
				t.Fatalf("batch B err = %v, want ErrNotSent wrapping closing", err)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("batch B Send did not return")
		}
		select {
		case <-r.ed.Done():
		case <-time.After(5 * time.Second):
			t.Fatal("Done did not close")
		}

		if enteredOther.Load() {
			t.Fatal("R73: Deliver was entered after Close decided")
		}
		r.ed.hp.mu.Lock()
		stB := r.ed.hp.batch["B"]
		stReal := r.ed.hp.batch[string(batchID)]
		r.ed.hp.mu.Unlock()
		if stB != bsNone || stReal != bsNone {
			t.Fatalf("hostPort.batch states after close refusal: B=%v real=%v, want bsNone", stB, stReal)
		}
		if n := len(r.ed.hp.delivering); n != 0 {
			t.Fatalf("p.delivering still held (%d)", n)
		}

		bt, ok := book.Batch(batchID)
		if !ok {
			t.Fatalf("batch %s missing from Book", batchID)
		}
		if bt.Delivery != comments.Held {
			t.Fatalf("book batch %s state = %s (%q), want Held", batchID, bt.Delivery, bt.Detail)
		}
	})

	t.Run("closing_flag_before_hp_close", func(t *testing.T) {
		var entered atomic.Bool
		r := newRig(t, Options{
			Root: localRoot(t),
			Deliver: func(_ context.Context, _ Batch) (Reach, error) {
				entered.Store(true)
				return HandedOver, nil
			},
		})
		t.Cleanup(func() { closeOK(t, r.ed) })

		// Hold p.delivering directly, let Send enter wait, then flip e.closing
		// before hp.close has run.
		r.ed.hp.delivering <- struct{}{}
		done := make(chan error, 1)
		go func() {
			_, err := r.ed.hp.Send(context.Background(), hostSession, agentport.Prompt{Key: "C", Text: "batch C"})
			done <- err
		}()
		waitFor(t, "batch C entered bsSending", func() bool {
			r.ed.hp.mu.Lock()
			defer r.ed.hp.mu.Unlock()
			return r.ed.hp.batch["C"] == bsSending
		})

		r.ed.closing.Store(true)
		<-r.ed.hp.delivering

		select {
		case err := <-done:
			if !errors.Is(err, ErrNotSent) || !strings.Contains(err.Error(), "the editor is closing") {
				t.Fatalf("batch C err = %v, want ErrNotSent wrapping closing", err)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("batch C Send did not return")
		}
		if entered.Load() {
			t.Fatal("Deliver entered despite e.closing being true")
		}
		r.ed.closing.Store(false) // restore so cleanup Close runs normally
	})

	t.Run("cancelled_ctx_never_enters_deliver", func(t *testing.T) {
		var entered atomic.Bool
		r := newRig(t, Options{
			Root: localRoot(t),
			Deliver: func(_ context.Context, _ Batch) (Reach, error) {
				entered.Store(true)
				return HandedOver, nil
			},
		})
		t.Cleanup(func() { closeOK(t, r.ed) })

		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		for range 20 {
			_, err := r.ed.hp.Send(ctx, hostSession, agentport.Prompt{Key: "D", Text: "batch D"})
			if !errors.Is(err, ErrNotSent) {
				t.Fatalf("cancelled Send err = %v, want ErrNotSent", err)
			}
		}
		if entered.Load() {
			t.Fatal("Deliver entered with an already-cancelled ctx")
		}
	})
}
