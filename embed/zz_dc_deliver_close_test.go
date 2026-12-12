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

// TestDC6DeliverStartsAfterCloseDecided tests decide-commit sweep row #6:
// hostPort.Send checks p.closed under p.mu and unlocks before calling
// deliverWithin. When an earlier timed-out Deliver (batch A) still holds
// p.delivering, batch B passes the p.closed check and blocks at line 375;
// Close() decides, sets hp.closed at embed.go:2163, and returns nil; when
// batch A releases p.delivering, deliverWithin calls the host's Deliver
// for batch B after Close has decided (breaking R73).
func TestDC6DeliverStartsAfterCloseDecided(t *testing.T) {
	inA := make(chan struct{})
	relA := make(chan struct{})
	var relOnce sync.Once
	releaseA := func() { relOnce.Do(func() { close(relA) }) }

	var enteredB atomic.Bool
	r := newRig(t, Options{
		Root: localRoot(t),
		Deliver: func(_ context.Context, b Batch) (Reach, error) {
			if b.ID == "A" {
				close(inA)
				<-relA
				return HandedOver, nil
			}
			enteredB.Store(true)
			return HandedOver, nil
		},
	})
	t.Cleanup(releaseA)
	r.open("a.go", Lines{})

	// 1. Batch A enters Deliver and blocks on relA; A's ctx cancels so A
	// returns ErrUncertain while still holding p.delivering.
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
	select {
	case err := <-doneA:
		if !errors.Is(err, agentport.ErrUncertain) {
			t.Fatalf("batch A Send err = %v, want ErrUncertain", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("batch A Send did not return after ctx cancel")
	}

	// 2. Batch B passes p.closed check (bsSending) and waits on p.delivering.
	doneB := make(chan error, 1)
	go func() {
		_, err := r.ed.hp.Send(context.Background(), hostSession, agentport.Prompt{Key: "B", Text: "batch B"})
		doneB <- err
	}()
	waitFor(t, "batch B passed p.closed check", func() bool {
		r.ed.hp.mu.Lock()
		defer r.ed.hp.mu.Unlock()
		return r.ed.hp.batch["B"] == bsSending
	})

	// 3. Close the clean editor: hp.close sets p.closed = true and Close returns nil.
	if err := r.ed.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	// 4. Release batch A so p.delivering becomes free.
	releaseA()
	select {
	case <-doneB:
	case <-time.After(5 * time.Second):
		t.Fatal("batch B Send did not finish")
	}

	// 5. R73: Deliver must never be entered after Close has decided.
	if enteredB.Load() {
		t.Fatal("R73: Deliver was entered for batch B after Editor.Close decided and returned nil")
	}
}
