package embed

import (
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/agentport"
	"github.com/somefunprojects/kaagaz/comments"
)

// TestCauseEndsWhenHeldBatchGoesRestated is TestCauseEndsWhenHeldBatchGoes
// (embed/zz_reason_cause_test.go) with its wait on one moment: the observe
// that shows the failed Deliver's own text, not a Held seen before Deliver
// ran (a Held "waiting to send" holds no cause) paired with a later count of
// Deliver calls.
func TestCauseEndsWhenHeldBatchGoesRestated(t *testing.T) {
	r := newRig(t, Options{Root: localRoot(t)})
	r.h.answer = func(n int, _ Batch) (Reach, error) {
		if n == 1 {
			return 0, fmt.Errorf("%w: pty 2 is gone", ErrNotSent)
		}
		return Started, nil
	}
	r.open("a.go", Lines{})
	r.comment("a.go", Lines{4, 4}, "why 1")
	r.ed.Send()
	s := r.state("held", func(s State) bool {
		return s.Last.Delivery == comments.Held && strings.Contains(s.Last.Detail, "pty 2")
	})
	if r.ed.BatchErr(s.Last.ID) == nil {
		t.Fatal("held with no cause")
	}
	r.ed.Ready()
	r.state("delivered", func(s State) bool { return s.Last.Delivery == comments.Delivered })
	if err := r.ed.BatchErr(s.Last.ID); err != nil {
		t.Fatalf("the cause %v outlived the hold", err)
	}
	if s := r.ed.State(); strings.Contains(s.Last.Detail, "pty 2") {
		t.Fatalf("Detail %q outlived the hold", s.Last.Detail)
	}
}

// TestCloseErrWrapsTheHostsErrorRestated is TestCloseErrWrapsTheHostsError
// (embed/zz_reason_cause_test.go) with its wait on the host's Deliver having
// failed: a Held seen before Deliver ran ("waiting to send") let Close come
// first, so the send met the closing port ("disconnected: the editor is
// closing") and the host's error never happened.
func TestCloseErrWrapsTheHostsErrorRestated(t *testing.T) {
	r := newRig(t, Options{Root: localRoot(t), CloseWait: 150 * time.Millisecond})
	r.h.answer = func(int, Batch) (Reach, error) { return 0, fmt.Errorf("%w: %w", ErrNotSent, &paneErr{7}) }
	r.open("a.go", Lines{})
	r.comment("a.go", Lines{4, 4}, "why 1")
	r.ed.Send()
	r.state("held by the host's error", func(s State) bool {
		return s.Last.Delivery == comments.Held && strings.Contains(s.Last.Detail, "pane 7")
	})
	closeOK(t, r.ed)
	<-r.ed.Done()
	err := r.ed.Err()
	var pe *paneErr
	if !errors.Is(err, ErrUnsent) || !errors.Is(err, ErrNotSent) || !errors.Is(err, agentport.ErrDisconnected) || !errors.As(err, &pe) || pe.Pane != 7 {
		t.Fatalf("Err %v does not wrap ErrUnsent, ErrNotSent and the host's error", err)
	}
}
