package agentport_test

import (
	"context"
	"errors"
	"math/rand/v2"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/agentport"
	"github.com/somefunprojects/kaagaz/agentport/fake"
	"github.com/somefunprojects/kaagaz/comments"
)

// Review of h11 (the pump tries a refused batch once per pass and waits for
// the next wake). These attack the promise: no state of the Book stops the
// Outbox or spins it; a held send says why and goes as soon as the reason
// clears, with nothing more from the person; nothing twice, lost or out of
// order.

// countSink is the Book as the Outbox's Sink (SendGate, WatchDelivery and
// all), counting the reads and claims the Outbox makes of it.
type countSink struct {
	*comments.Book
	gates, sets atomic.Int64
}

func (c *countSink) SendGate(id comments.BatchID) error {
	c.gates.Add(1)
	return c.Book.SendGate(id)
}

func (c *countSink) SetDelivery(id comments.BatchID, u comments.DeliveryUpdate) error {
	c.sets.Add(1)
	return c.Book.SetDelivery(id, u)
}

// countBare is a counting Sink that cannot be asked its gate (the claim is
// refused instead) but tells of changes.
type countBare struct {
	*comments.Book
	sets atomic.Int64
}

func (c *countBare) SendGate() {} // hides Book.SendGate

func (c *countBare) SetDelivery(id comments.BatchID, u comments.DeliveryUpdate) error {
	c.sets.Add(1)
	return c.Book.SetDelivery(id, u)
}

// (c) The journal fails while batch 1's answer (Queued) is recorded: the
// Outbox keeps the truth, the Book keeps Sending. The journal recovers and
// the agent ends batch 1's turn. Batch 2, sent after, must go: nothing
// holds the session any more, in the Outbox or at the agent. It waits for
// ever "behind a batch being sent", and nothing the person can do in this
// Outbox clears it (batch 1 shows Done).
func TestZZRevH11BookStuckSendingAfterJournalRecovers(t *testing.T) {
	h11Watchdog(t, 60*time.Second)
	r := newRig(t, agentport.StateIdle, agentport.Caps{Queue: true})
	gate := make(chan struct{})
	r.agent.Script(s1, fake.After(gate, fake.Queue()), fake.Queue())
	b1, b2 := r.seal(1), r.seal(1)
	if err := r.out.Send(b1, s1); err != nil {
		t.Fatal(err)
	}
	h11Wait(t, r.out, b1, "b1 sending", func(d agentport.Delivery) bool { return d.State == comments.Sending })
	r.j.FailAppend = func([]byte) error { return errors.New("disk full") }
	close(gate)
	h11Wait(t, r.out, b1, "b1 queued, not recorded", func(d agentport.Delivery) bool { return d.State == comments.Queued })
	r.j.FailAppend = nil // the journal recovers
	r.agent.EndTurn(s1, string(b1.ID), agentport.StopEndTurn)
	h11Wait(t, r.out, b1, "b1 done", func(d agentport.Delivery) bool { return d.State.Final() })
	if err := r.out.Send(b2, s1); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if d, _ := r.out.Delivery(b2.ID); d.State != comments.Held {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	d1, _ := r.out.Delivery(b1.ID)
	bk1, _ := r.book.Batch(b1.ID)
	d2, _ := r.out.Delivery(b2.ID)
	t.Fatalf("batch 2 never went after the journal recovered: %s %q (batch 1: outbox %s, Book %s); %d sends",
		d2.State, d2.Detail, d1.State, bk1.Delivery, len(r.agent.Attempts()))
}

// The same disagreement with the Book itself as the Sink (it can be asked
// its gate, as ui's bookSink now can): the person says the hand-over was
// taken while the journal fails; the journal recovers. The held batch must
// go without the person saying it again; it waits, telling him to say what
// he already said.
func TestZZRevH11TakenLostThenJournalRecovers(t *testing.T) {
	h11Watchdog(t, 60*time.Second)
	r := newRig(t, agentport.StateIdle, agentport.Caps{Queue: true})
	r.out.Close()
	handed := r.seal(1)
	bindTo(t, r.book, handed, s1, comments.Sending, comments.HandedOver)
	p := &tapPort{Agent: r.agent, subs: map[agentport.SessionID]func(agentport.Event){}}
	out := agentport.NewOutbox(p, r.book, agentport.OutboxOptions{})
	t.Cleanup(out.Close)
	mine := r.seal(1)
	if err := out.Send(mine, s1); err != nil {
		t.Fatal(err)
	}
	h11Wait(t, out, mine, "held behind the hand-over", func(d agentport.Delivery) bool {
		return d.State == comments.Held && strings.Contains(d.Detail, "taken")
	})
	r.j.FailAppend = func([]byte) error { return errors.New("disk full") }
	p.post(s1, agentport.Event{Kind: agentport.EvTaken, Key: string(handed.ID)})
	h11Flush(t, out)
	r.j.FailAppend = nil // recovered; the person has said it once
	out.Kick()           // a host reconnect, say; not the person
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if d, _ := out.Delivery(mine.ID); d.State != comments.Held {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	d, _ := out.Delivery(mine.ID)
	t.Fatalf("the person said taken once and the journal recovered; the batch still waits: %s %q", d.State, d.Detail)
}

// No spin while held, either way the Sink holds the session: over 2 s
// with nothing changing, the Outbox reads the gate and claims a handful of
// times at most (a spin makes thousands).
func TestZZRevH11HeldNoCPU(t *testing.T) {
	h11Watchdog(t, 60*time.Second)
	for _, c := range []struct {
		name string
		mk   func(*comments.Book) (agentport.Sink, func() int64)
	}{
		{"gate", func(b *comments.Book) (agentport.Sink, func() int64) {
			s := &countSink{Book: b}
			return s, func() int64 { return s.gates.Load() + s.sets.Load() }
		}},
		{"refused-claim", func(b *comments.Book) (agentport.Sink, func() int64) {
			s := &countBare{Book: b}
			return s, func() int64 { return s.sets.Load() }
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := newRig(t, agentport.StateIdle, agentport.Caps{Queue: true})
			r.out.Close()
			other := r.seal(1)
			bindTo(t, r.book, other, s1, comments.Sending, comments.Uncertain)
			sink, n := c.mk(r.book)
			out := agentport.NewOutbox(r.agent, sink, agentport.OutboxOptions{})
			t.Cleanup(out.Close)
			var mine []comments.Batch
			for range 5 {
				b := r.seal(1)
				mine = append(mine, b)
				if err := out.Send(b, s1); err != nil {
					t.Fatal(err)
				}
			}
			h11Flush(t, out)
			before := n()
			time.Sleep(2 * time.Second)
			if got := n() - before; got > 5 {
				t.Fatalf("%d gate reads or claims in 2 s while nothing changed: a spin", got)
			}
			for _, b := range mine {
				if d, _ := out.Delivery(b.ID); d.State != comments.Held {
					t.Fatalf("%s: %s", b.ID, d.State)
				}
			}
		})
	}
}

// 50 batches queued behind one the Book holds: they wait, each saying why,
// and when the gate opens they all go, once each, in the order sent.
func TestZZRevH11FiftyBehindHeld(t *testing.T) {
	h11Watchdog(t, 120*time.Second)
	r := newRig(t, agentport.StateIdle, agentport.Caps{Queue: true})
	r.out.Close()
	other := r.seal(1)
	bindTo(t, r.book, other, s1, comments.Sending, comments.HandedOver)
	sink := &countSink{Book: r.book}
	// One live Editor per Book (manager's ruling, h11): the hand-over is this
	// Outbox's own from an earlier run, and the gate opens by the Port's word
	// that it was taken (embed's Ready), not by a write from outside.
	p := &tapPort{Agent: r.agent, subs: map[agentport.SessionID]func(agentport.Event){}}
	out := agentport.NewOutbox(p, sink, agentport.OutboxOptions{})
	t.Cleanup(out.Close)
	var mine []comments.Batch
	for range 50 {
		r.agent.Script(s1, fake.Queue())
		b := r.seal(1)
		mine = append(mine, b)
		if err := out.Send(b, s1); err != nil {
			t.Fatal(err)
		}
	}
	h11Flush(t, out)
	for i, b := range mine {
		d, _ := out.Delivery(b.ID)
		if d.State != comments.Held || d.Detail == "" {
			t.Fatalf("batch %d: %s %q; want held, saying why", i, d.State, d.Detail)
		}
	}
	if n := len(r.agent.Attempts()); n != 0 {
		t.Fatalf("%d sends through a shut gate", n)
	}
	p.post(s1, agentport.Event{Kind: agentport.EvTaken, Key: string(other.ID)})
	for _, b := range mine {
		h11Wait(t, out, b, "gone once the gate opened", func(d agentport.Delivery) bool { return d.State == comments.Queued })
	}
	at := r.agent.Attempts()
	if len(at) != len(mine) {
		t.Fatalf("%d sends for %d batches", len(at), len(mine))
	}
	for i, a := range at {
		if a.Prompt.Key != string(mine[i].ID) {
			t.Fatalf("send %d was %s, want %s: out of order", i, a.Prompt.Key, mine[i].ID)
		}
	}
}

// Close with batches held behind the Book's gate: Close returns, the Book
// keeps them Held, and the next Outbox over the Book adopts them and sends
// them, in order and once each, when the gate opens.
func TestZZRevH11CloseWithHeldThenAdopt(t *testing.T) {
	h11Watchdog(t, 60*time.Second)
	r := newRig(t, agentport.StateIdle, agentport.Caps{Queue: true})
	r.out.Close()
	other := r.seal(1)
	bindTo(t, r.book, other, s1, comments.Sending, comments.Uncertain)
	out := agentport.NewOutbox(r.agent, r.book, agentport.OutboxOptions{})
	var mine []comments.Batch
	for range 3 {
		r.agent.Script(s1, fake.Queue())
		b := r.seal(1)
		mine = append(mine, b)
		if err := out.Send(b, s1); err != nil {
			t.Fatal(err)
		}
	}
	h11Flush(t, out)
	done := make(chan struct{})
	go func() { out.Close(); close(done) }()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("Close did not return with batches held behind the Book's gate")
	}
	for _, b := range mine {
		if got, _ := r.book.Batch(b.ID); got.Delivery != comments.Held {
			t.Fatalf("%s after Close: %s", b.ID, got.Delivery)
		}
	}
	again := agentport.NewOutbox(r.agent, r.book, agentport.OutboxOptions{})
	t.Cleanup(again.Close)
	h11Flush(t, again)
	if n := len(r.agent.Attempts()); n != 0 {
		t.Fatalf("%d sends through a shut gate after a restart", n)
	}
	// The new Outbox adopted the uncertain batch too: the person gives it
	// up there.
	if err := again.Abandon(other.ID); err != nil {
		t.Fatal(err)
	}
	for _, b := range mine {
		h11Wait(t, again, b, "gone once the gate opened", func(d agentport.Delivery) bool { return d.State == comments.Queued })
	}
	at := r.agent.Attempts()
	if len(at) != len(mine) {
		t.Fatalf("%d sends for %d batches", len(at), len(mine))
	}
	for i, a := range at {
		if a.Prompt.Key != string(mine[i].ID) {
			t.Fatalf("send %d was %s, want %s", i, a.Prompt.Key, mine[i].ID)
		}
	}
}

// Lost wakes: the gate opens at a random moment around the Outbox's first
// look (before, during or after its reading and its wait). The batch must
// go every time, with no Kick.
func TestZZRevH11GateOpensRacingThePump(t *testing.T) {
	h11Watchdog(t, 300*time.Second)
	for i := range 150 {
		// One live Editor per Book (manager's ruling, h11): what holds the
		// session is this Outbox's own batch, the agent working on it (an
		// agent that cannot queue), and the gate opens by its turn's end
		// (embed's Turn), not by a write from outside.
		r := newRig(t, agentport.StateIdle, agentport.Caps{})
		r.agent.Script(s1, fake.Accept(), fake.Accept())
		other := r.seal(1)
		mine := r.seal(1)
		if err := r.out.Send(other, s1); err != nil {
			t.Fatal(err)
		}
		h11Wait(t, r.out, other, "the agent working on the first", func(d agentport.Delivery) bool { return d.State == comments.Delivered })
		delay := time.Duration(rand.IntN(3000)) * time.Microsecond
		opened := make(chan error, 1)
		go func() {
			time.Sleep(delay)
			r.agent.EndTurn(s1, string(other.ID), agentport.StopEndTurn)
			opened <- nil
		}()
		if err := r.out.Send(mine, s1); err != nil {
			t.Fatal(err)
		}
		if err := <-opened; err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		for {
			if d, _ := r.out.Delivery(mine.ID); d.State == comments.Delivered {
				break
			}
			if ctx.Err() != nil {
				d, _ := r.out.Delivery(mine.ID)
				cancel()
				t.Fatalf("run %d (gate opened after %v): the batch never went: %s %q", i, delay, d.State, d.Detail)
			}
			time.Sleep(2 * time.Millisecond)
		}
		cancel()
		r.out.Close()
	}
}
