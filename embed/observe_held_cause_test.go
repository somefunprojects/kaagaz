package embed

import (
	"errors"
	"fmt"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/somefunprojects/kaagaz/comments"
	"github.com/somefunprojects/kaagaz/port"
)

// TestObserveHeldCarriesCause drives observe while the outbox moves a batch
// from Sending to Held right after ws.Deliveries() returns. Each observed
// answer must come from one consistent moment: either Sending with no cause,
// or Held with its cause — never Held with a nil cause.
func TestObserveHeldCarriesCause(t *testing.T) {
	inDeliver := make(chan struct{})
	releaseDeliver := make(chan struct{})
	var enterOnce sync.Once

	r := newRig(t, Options{Root: localRoot(t)})
	r.h.answer = func(n int, _ Batch) (Reach, error) {
		if n == 1 {
			enterOnce.Do(func() { close(inDeliver) })
			<-releaseDeliver
			return 0, fmt.Errorf("%w: pty 2 is gone", ErrNotSent)
		}
		return Started, nil
	}
	t.Cleanup(func() {
		observeDeliveriesHook.Store(nil)
		select {
		case <-releaseDeliver:
		default:
			close(releaseDeliver)
		}
	})

	r.open("a.go", Lines{})
	r.comment("a.go", Lines{4, 4}, "why 1")
	if err := r.ed.Send(); err != nil {
		t.Fatal(err)
	}
	<-inDeliver
	sending := r.state("sending", func(s State) bool { return s.Last.Delivery == comments.Sending })

	var gotState State
	var gotErr error
	r.sf.on(func(_ port.Client, _ port.Host) {
		ws := r.ed.cl.ws.Load()
		var hookOnce sync.Once
		fn := func() {
			hookOnce.Do(func() {
				close(releaseDeliver)
				for {
					if st, _, ok := ws.BatchDelivery(comments.BatchID(sending.Last.ID)); ok && st == comments.Held {
						break
					}
					runtime.Gosched()
				}
			})
		}
		observeDeliveriesHook.Store(&fn)
		defer observeDeliveriesHook.Store(nil)
		r.ed.cl.observe(ws)
		gotState = r.ed.State()
		gotErr = r.ed.BatchErr(gotState.Last.ID)
	})

	switch gotState.Last.Delivery {
	case comments.Sending:
		if gotErr != nil {
			t.Fatalf("old state Sending carried cause %v", gotErr)
		}
	case comments.Held:
		if gotErr == nil {
			t.Fatal("held with no cause")
		}
	default:
		t.Fatalf("unexpected Last state %+v (err=%v)", gotState.Last, gotErr)
	}

	r.state("held with cause", func(s State) bool {
		return s.Last.Delivery == comments.Held && r.ed.BatchErr(s.Last.ID) != nil
	})
	waitFor(t, "EvDelivery with Err", func() bool {
		for _, ev := range r.h.seen(EvDelivery) {
			if ev.State.Last.Delivery == comments.Held && strings.Contains(ev.State.Last.Detail, "pty 2") {
				return true
			}
		}
		return false
	})
	for _, ev := range r.h.seen(EvDelivery) {
		if ev.State.Last.Delivery == comments.Held && strings.Contains(ev.State.Last.Detail, "pty 2") && ev.Err == nil {
			t.Fatalf("EvDelivery reported Held (%q) with Err nil", ev.State.Last.Detail)
		}
	}
}

// TestObserveHeldToDeliveredDropsCause drives observe while the outbox moves
// a Held batch (with a cause) to Delivered right after ws.Deliveries().
// Neither State/BatchErr nor EvDelivery may pair Delivered with the old cause.
func TestObserveHeldToDeliveredDropsCause(t *testing.T) {
	r := newRig(t, Options{Root: localRoot(t)})
	r.h.answer = func(n int, _ Batch) (Reach, error) {
		if n == 1 {
			return 0, fmt.Errorf("%w: pty 2 is gone", ErrNotSent)
		}
		return Started, nil
	}
	t.Cleanup(func() { observeDeliveriesHook.Store(nil) })

	r.open("a.go", Lines{})
	r.comment("a.go", Lines{4, 4}, "why 1")
	if err := r.ed.Send(); err != nil {
		t.Fatal(err)
	}
	held := r.state("held with cause", func(s State) bool {
		return s.Last.Delivery == comments.Held && r.ed.BatchErr(s.Last.ID) != nil
	})

	var gotState State
	var gotErr error
	r.sf.on(func(_ port.Client, _ port.Host) {
		ws := r.ed.cl.ws.Load()
		var hookOnce sync.Once
		fn := func() {
			hookOnce.Do(func() {
				r.ed.Ready()
				for {
					if st, _, ok := ws.BatchDelivery(comments.BatchID(held.Last.ID)); ok && st == comments.Delivered {
						break
					}
					runtime.Gosched()
				}
			})
		}
		observeDeliveriesHook.Store(&fn)
		defer observeDeliveriesHook.Store(nil)
		r.ed.cl.observe(ws)
		gotState = r.ed.State()
		gotErr = r.ed.BatchErr(gotState.Last.ID)
	})

	switch gotState.Last.Delivery {
	case comments.Held:
		if gotErr == nil {
			t.Fatalf("Held without cause")
		}
	case comments.Delivered:
		if gotErr != nil {
			t.Fatalf("Delivered kept stale cause %v", gotErr)
		}
	default:
		t.Fatalf("unexpected Last state %+v (err=%v)", gotState.Last, gotErr)
	}

	r.state("delivered", func(s State) bool {
		return s.Last.Delivery == comments.Delivered && r.ed.BatchErr(s.Last.ID) == nil
	})
	waitFor(t, "EvDelivery Delivered", func() bool {
		for _, ev := range r.h.seen(EvDelivery) {
			if ev.State.Last.Delivery == comments.Delivered {
				return true
			}
		}
		return false
	})
	for _, ev := range r.h.seen(EvDelivery) {
		if ev.State.Last.Delivery == comments.Delivered && ev.Err != nil {
			t.Fatalf("EvDelivery reported Delivered with stale Err %v", ev.Err)
		}
	}
}

type failingAppendJournal struct {
	comments.MemJournal
	fail atomic.Bool
}

func (j *failingAppendJournal) Append(rec []byte) error {
	if j.fail.Load() {
		return errors.New("disk full")
	}
	return j.MemJournal.Append(rec)
}

// TestObserveBookNotWrittenYet checks that when the Book cannot write a
// transition (ErrNotWritten) so the Book still reports Sending while the
// outbox holds Held + cause, observe takes Held, Detail, and Cause together
// from the Deliveries snapshot.
func TestObserveBookNotWrittenYet(t *testing.T) {
	j := &failingAppendJournal{}
	bk, err := comments.OpenBook(j, comments.Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = bk.Close() })

	r := newRig(t, Options{Root: localRoot(t), Book: bk})
	r.h.answer = func(n int, _ Batch) (Reach, error) {
		if n == 1 {
			j.fail.Store(true) // Book cannot record the Held transition
			return 0, fmt.Errorf("%w: pty 2 is gone", ErrNotSent)
		}
		j.fail.Store(false)
		return Started, nil
	}
	r.open("a.go", Lines{})
	r.comment("a.go", Lines{4, 4}, "why 1")
	if err := r.ed.Send(); err != nil {
		t.Fatal(err)
	}
	s := r.state("held from outbox despite unwritable book", func(s State) bool {
		return s.Last.Delivery == comments.Held && strings.Contains(s.Last.Detail, "pty 2")
	})
	if err := r.ed.BatchErr(s.Last.ID); !errors.Is(err, ErrNotSent) {
		t.Fatalf("BatchErr = %v, want ErrNotSent", err)
	}
	states := r.ed.BatchStates()
	if len(states) != 1 || states[0].Delivery != comments.Held || !strings.Contains(states[0].Detail, "pty 2") {
		t.Fatalf("BatchStates = %+v, want Held with outbox detail", states)
	}
	waitFor(t, "EvDelivery with Err", func() bool {
		for _, ev := range r.h.seen(EvDelivery) {
			if ev.State.Last.Delivery == comments.Held && strings.Contains(ev.State.Last.Detail, "pty 2") {
				if ev.Err == nil || !errors.Is(ev.Err, ErrNotSent) {
					t.Errorf("EvDelivery Held had Err=%v, want ErrNotSent", ev.Err)
				}
				return true
			}
		}
		return false
	})
}

// TestObserveNewestBatchChangesAfterBookRead seals a second batch in the
// Book right after ws.Deliveries() returns; the current observe answer must
// stay self-consistent for batch 1, and the next observe picks up batch 2.
func TestObserveNewestBatchChangesAfterBookRead(t *testing.T) {
	bk, err := comments.OpenBook(&comments.MemJournal{}, comments.Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = bk.Close() })

	r := newRig(t, Options{Root: localRoot(t), Book: bk})
	r.h.answer = func(int, Batch) (Reach, error) {
		return 0, fmt.Errorf("%w: pty 2 is gone", ErrNotSent)
	}
	t.Cleanup(func() { observeDeliveriesHook.Store(nil) })

	r.open("a.go", Lines{})
	r.comment("a.go", Lines{4, 4}, "first")
	if err := r.ed.Send(); err != nil {
		t.Fatal(err)
	}
	first := r.state("first held", func(s State) bool {
		return s.Last.Delivery == comments.Held && r.ed.BatchErr(s.Last.ID) != nil
	})

	// Add a second draft before observe so the hook can seal it while
	// observe is mid-flight between Deliveries() and assembling s.Last.
	r.comment("a.go", Lines{7, 7}, "second")

	var gotState State
	var gotErr error
	r.sf.on(func(_ port.Client, _ port.Host) {
		ws := r.ed.cl.ws.Load()
		var hookOnce sync.Once
		fn := func() {
			hookOnce.Do(func() {
				if _, err := bk.Seal(comments.SealOptions{}); err != nil {
					t.Errorf("Seal in hook: %v", err)
				}
			})
		}
		observeDeliveriesHook.Store(&fn)
		defer observeDeliveriesHook.Store(nil)
		r.ed.cl.observe(ws)
		gotState = r.ed.State()
		gotErr = r.ed.BatchErr(gotState.Last.ID)
	})

	if gotState.Last.ID != first.Last.ID || gotState.Last.Delivery != comments.Held || !errors.Is(gotErr, ErrNotSent) {
		t.Fatalf("mid-seal observe got Last=%+v err=%v, want first batch Held with ErrNotSent", gotState.Last, gotErr)
	}
}

func TestObserveNoBatches(t *testing.T) {
	r := newRig(t, Options{Root: localRoot(t)})
	r.open("a.go", Lines{})
	s := r.ed.State()
	if s.Batches != 0 || s.Last != (BatchState{}) {
		t.Fatalf("unexpected batches state: %+v", s)
	}
	if got := r.ed.BatchStates(); len(got) != 0 {
		t.Fatalf("BatchStates = %+v, want empty", got)
	}
	if err := r.ed.BatchErr(""); err != nil {
		t.Fatalf("BatchErr(\"\") = %v, want nil", err)
	}
}

func TestObserveCloseDuringObserve(t *testing.T) {
	inDeliver := make(chan struct{})
	releaseDeliver := make(chan struct{})
	var enterOnce sync.Once

	r := newRig(t, Options{Root: localRoot(t)})
	r.h.answer = func(n int, _ Batch) (Reach, error) {
		if n == 1 {
			enterOnce.Do(func() { close(inDeliver) })
			<-releaseDeliver
			return 0, fmt.Errorf("%w: pty 2 is gone", ErrNotSent)
		}
		return Started, nil
	}
	t.Cleanup(func() {
		observeDeliveriesHook.Store(nil)
		select {
		case <-releaseDeliver:
		default:
			close(releaseDeliver)
		}
	})

	r.open("a.go", Lines{})
	r.comment("a.go", Lines{4, 4}, "why 1")
	if err := r.ed.Send(); err != nil {
		t.Fatal(err)
	}
	<-inDeliver
	r.state("sending", func(s State) bool { return s.Last.Delivery == comments.Sending })

	closedCh := make(chan error, 1)
	r.sf.on(func(_ port.Client, _ port.Host) {
		ws := r.ed.cl.ws.Load()
		var hookOnce sync.Once
		fn := func() {
			hookOnce.Do(func() {
				go func() {
					closedCh <- r.ed.Close()
				}()
				close(releaseDeliver)
			})
		}
		observeDeliveriesHook.Store(&fn)
		defer observeDeliveriesHook.Store(nil)
		r.ed.cl.observe(ws)
	})

	if err := <-closedCh; err != nil {
		t.Fatalf("Close: %v", err)
	}
	<-r.ed.Done()
}
