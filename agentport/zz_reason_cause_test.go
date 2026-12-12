package agentport_test

// The error itself, not only its text (Delivery.Cause): errors.Is finds the
// sentinel, errors.As reaches what the Port wrapped.

import (
	"context"
	"errors"
	"testing"

	"github.com/somefunprojects/kaagaz/agentport"
)

func TestReasonIsInCauseChain(t *testing.T) {
	for _, c := range reasonCases {
		t.Run(c.name, func(t *testing.T) {
			r := newRig(t, agentport.StateIdle, agentport.Caps{})
			r.out.Close()
			p := &errPort{Agent: r.agent, err: func(context.Context) error { return c.err }}
			r.out = agentport.NewOutbox(p, r.book, agentport.OutboxOptions{})
			t.Cleanup(r.out.Close)
			b := r.seal(1)
			r.send(b, s1)
			d, _ := r.out.Delivery(b.ID)
			if d.Cause == nil {
				t.Fatalf("no Cause; Detail %q", d.Detail)
			}
			if c.sentinel != nil && !errors.Is(d.Cause, c.sentinel) {
				t.Errorf("Cause %v does not wrap %v", d.Cause, c.sentinel)
			}
			if !errors.Is(d.Cause, c.err) {
				t.Errorf("Cause %v is not the Port's error %v", d.Cause, c.err)
			}
			var he *hostErr
			if errors.As(c.err, &he) && !errors.As(d.Cause, &he) {
				t.Errorf("errors.As cannot reach the host's own error in %v", d.Cause)
			}
		})
	}
}

// The cause ends with the state it explained.
func TestCauseClearsWhenTheBatchMovesOn(t *testing.T) {
	r := newRig(t, agentport.StateIdle, agentport.Caps{})
	b := r.seal(1)
	r.send(b, s1)
	d, _ := r.out.Delivery(b.ID)
	if d.Cause != nil {
		t.Fatalf("Cause %v on a delivered batch", d.Cause)
	}
}
