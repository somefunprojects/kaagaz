package agentport_test

// A batch that was not sent, or is held, says why (front, 2026-11-26: the
// host must always be able to learn the cause). These use only what an
// Outbox already exposed: the Delivery's Detail and the Book's record.

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/agentport"
	"github.com/somefunprojects/kaagaz/agentport/fake"
	"github.com/somefunprojects/kaagaz/comments"
)

// errPort is the fake agent whose Send answers with a given error.
type errPort struct {
	*fake.Agent
	err func(ctx context.Context) error
}

func (p *errPort) Send(ctx context.Context, id agentport.SessionID, pr agentport.Prompt) (agentport.Acceptance, error) {
	return agentport.Acceptance{}, p.err(ctx)
}

// hostErr is an error type a host might return: reachable with errors.As.
type hostErr struct{ Pane int }

func (e *hostErr) Error() string { return fmt.Sprintf("pane %d closed", e.Pane) }

var reasonCases = []struct {
	name     string
	err      error
	state    comments.DeliveryState
	sentinel error // errors.Is must find it in the Delivery's Cause
	says     string
}{
	{"disconnected", fmt.Errorf("%w: %w", agentport.ErrDisconnected, &hostErr{3}), comments.Held, agentport.ErrDisconnected, "pane 3 closed"},
	{"no session", fmt.Errorf("tab gone (%w): %w", agentport.ErrNoSession, &hostErr{4}), comments.Held, agentport.ErrNoSession, "pane 4 closed"},
	{"busy", fmt.Errorf("%w: terminal is mid-paste", agentport.ErrBusy), comments.Held, agentport.ErrBusy, "terminal is mid-paste"},
	{"rejected", fmt.Errorf("%w: 90 KB is too big", agentport.ErrRejected), comments.Rejected, agentport.ErrRejected, "90 KB is too big"},
	{"other error", fmt.Errorf("link broke: %w", &hostErr{5}), comments.Uncertain, nil, "pane 5 closed"},
	{"timeout", fmt.Errorf("the pipe did not answer: %w", context.DeadlineExceeded), comments.Uncertain, context.DeadlineExceeded, "the pipe did not answer"},
}

func TestReasonIsInDetailAndBook(t *testing.T) {
	for _, c := range reasonCases {
		t.Run(c.name, func(t *testing.T) {
			r := newRig(t, agentport.StateIdle, agentport.Caps{})
			r.out.Close()
			p := &errPort{Agent: r.agent, err: func(context.Context) error { return c.err }}
			r.out = agentport.NewOutbox(p, r.book, agentport.OutboxOptions{})
			t.Cleanup(r.out.Close)
			b := r.seal(1)
			r.send(b, s1)
			r.is(b, c.state)
			d, _ := r.out.Delivery(b.ID)
			if !strings.Contains(d.Detail, c.says) {
				t.Errorf("Delivery.Detail %q does not name the cause %q", d.Detail, c.says)
			}
			stored, _ := r.book.Batch(b.ID)
			if !strings.Contains(stored.Detail, c.says) {
				t.Errorf("the Book's record %q (what a restart keeps) does not name the cause %q", stored.Detail, c.says)
			}
		})
	}
}

// A call that outlives CallTimeout is cut off; the batch says so.
func TestTimeoutIsInDetail(t *testing.T) {
	r := newRig(t, agentport.StateIdle, agentport.Caps{})
	r.out.Close()
	p := &errPort{Agent: r.agent, err: func(ctx context.Context) error { <-ctx.Done(); return context.Cause(ctx) }}
	r.out = agentport.NewOutbox(p, r.book, agentport.OutboxOptions{CallTimeout: 50 * time.Millisecond})
	t.Cleanup(r.out.Close)
	b := r.seal(1)
	r.send(b, s1)
	r.is(b, comments.Uncertain)
	if d, _ := r.out.Delivery(b.ID); !strings.Contains(d.Detail, "deadline") {
		t.Errorf("Detail %q does not say the call timed out", d.Detail)
	}
}

// A Subscribe that fails holds the batch with the error's words.
func TestUnreachableSessionDetailNamesTheError(t *testing.T) {
	r := newRig(t, agentport.StateIdle, agentport.Caps{})
	r.out.Close()
	sp := &subFailPort{Agent: r.agent, err: errors.New("the socket path is gone")}
	r.out = agentport.NewOutbox(sp, r.book, agentport.OutboxOptions{})
	t.Cleanup(r.out.Close)
	b := r.seal(1)
	r.send(b, s1)
	r.is(b, comments.Held)
	if d, _ := r.out.Delivery(b.ID); !strings.Contains(d.Detail, "the socket path is gone") {
		t.Errorf("Detail %q", d.Detail)
	}
}

type subFailPort struct {
	*fake.Agent
	err error
}

func (p *subFailPort) Subscribe(agentport.SessionID, func(agentport.Event)) (func(), error) {
	return nil, p.err
}
