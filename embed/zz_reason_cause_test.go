package embed

// The error itself, not only its text: BatchErr and EvDelivery's Err, and
// Close's Err, wrap the host's own error: errors.Is finds the sentinel the
// host returned, errors.As reaches the host's type.

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/comments"
)

func TestReasonIsInTheErrorChain(t *testing.T) {
	for _, c := range []struct {
		name     string
		err      error
		state    comments.DeliveryState
		sentinel error
	}{
		{"not sent", fmt.Errorf("%w: %w", ErrNotSent, &paneErr{3}), comments.Held, ErrNotSent},
		{"busy", fmt.Errorf("%w: %w", ErrBusy, &paneErr{4}), comments.Held, ErrBusy},
		{"refused", fmt.Errorf("%w: %w", ErrRefused, &paneErr{5}), comments.Rejected, ErrRefused},
		{"deliver error", fmt.Errorf("link broke: %w", &paneErr{6}), comments.Uncertain, nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := newRig(t, Options{Root: localRoot(t)})
			r.h.answer = func(int, Batch) (Reach, error) { return 0, c.err }
			r.open("a.go", Lines{})
			r.comment("a.go", Lines{4, 4}, "why 1")
			r.ed.Send()
			s := r.state(string(c.state), func(s State) bool { return s.Last.Delivery == c.state })
			check := func(what string, err error) {
				t.Helper()
				var pe *paneErr
				switch {
				case err == nil:
					t.Fatalf("%s: no error", what)
				case !errors.As(err, &pe):
					t.Errorf("%s: errors.As cannot reach the host's error in %v", what, err)
				case c.sentinel != nil && !errors.Is(err, c.sentinel):
					t.Errorf("%s: %v does not wrap %v", what, err, c.sentinel)
				}
			}
			// Held first reads "waiting to send" (no cause yet): the cause
			// is there once Deliver has answered.
			waitFor(t, "BatchErr", func() bool { return r.ed.BatchErr(s.Last.ID) != nil })
			check("BatchErr", r.ed.BatchErr(s.Last.ID))
			waitFor(t, "EvDelivery with Err", func() bool {
				for _, ev := range r.h.seen(EvDelivery) {
					if ev.Err != nil && ev.State.Last.Delivery == c.state {
						return true
					}
				}
				return false
			})
			for _, ev := range r.h.seen(EvDelivery) {
				if ev.Err != nil {
					check("EvDelivery.Err", ev.Err)
				}
			}
		})
	}
}

func TestBatchErrIsNilWhenThereIsNone(t *testing.T) {
	r := newRig(t, Options{Root: localRoot(t)})
	r.open("a.go", Lines{})
	r.comment("a.go", Lines{4, 4}, "why 1")
	r.ed.Send()
	s := r.state("handed over", func(s State) bool { return s.Last.Delivery == comments.HandedOver })
	if err := r.ed.BatchErr(s.Last.ID); err != nil {
		t.Fatalf("BatchErr %v for a handed-over batch", err)
	}
	if err := r.ed.BatchErr("no such batch"); err != nil {
		t.Fatalf("BatchErr %v for an unknown batch", err)
	}
}

// Every batch's reason is reachable by ID while the editor runs, the older
// ones too: BatchStates (text, state) and BatchErr (the error), and an
// EvDelivery comes when an older batch's state moves.
func TestBatchStatesListEveryBatchWithItsReason(t *testing.T) {
	r := newRig(t, Options{Root: localRoot(t)})
	r.h.answer = func(n int, _ Batch) (Reach, error) {
		switch n {
		case 1:
			return 0, fmt.Errorf("%w: %w", ErrNotSent, &paneErr{1})
		}
		return Started, nil
	}
	r.open("a.go", Lines{})
	r.comment("a.go", Lines{4, 4}, "first")
	r.ed.Send()
	r.state("first held", func(s State) bool { return s.Last.Delivery == comments.Held && r.ed.BatchErr(s.Last.ID) != nil })
	r.comment("a.go", Lines{7, 7}, "second")
	r.ed.Send()
	waitFor(t, "both reasons", func() bool {
		l := r.ed.BatchStates()
		return len(l) == 2 && strings.Contains(l[0].Detail, "pane 1 closed") && strings.Contains(l[1].Detail, "behind")
	})
	l := r.ed.BatchStates()
	if l[0].Seq != 1 || l[1].Seq != 2 || l[0].Delivery != comments.Held || l[1].Delivery != comments.Held {
		t.Fatalf("BatchStates %+v", l)
	}
	// The older batch's reason, by its ID, while a newer one is held too.
	err := r.ed.BatchErr(l[0].ID)
	var pe *paneErr
	if !errors.Is(err, ErrNotSent) || !errors.As(err, &pe) || pe.Pane != 1 {
		t.Errorf("BatchErr(older batch) = %v", err)
	}
	if err := r.ed.BatchErr(l[1].ID); err != nil {
		t.Errorf("BatchErr(batch held behind another) = %v: it has no error of its own", err)
	}
	// The older batch moving on is reported and its reason ends.
	n := len(r.h.seen(EvDelivery))
	r.ed.Ready()
	waitFor(t, "both delivered", func() bool {
		l := r.ed.BatchStates()
		return len(l) == 2 && l[0].Delivery == comments.Delivered
	})
	if len(r.h.seen(EvDelivery)) <= n {
		t.Error("no EvDelivery when the older batch moved")
	}
	if err := r.ed.BatchErr(l[0].ID); err != nil {
		t.Errorf("the older batch's cause %v outlived its hold", err)
	}
}
