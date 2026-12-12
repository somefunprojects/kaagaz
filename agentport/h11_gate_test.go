package agentport_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/agentport"
	"github.com/somefunprojects/kaagaz/agentport/fake"
	"github.com/somefunprojects/kaagaz/comments"
)

// h11: the Book's gate refuses a claim (Held -> Sending) that this Outbox's
// own reading let through: a Sink that cannot be asked first (no SendGate),
// holding a batch the Outbox does not know of or thinks is past. The pump
// must not spin on it with o.mu held: the batch stays Held, saying why, the
// Outbox stays answerable, and it goes once the gate opens.

// bareSink is a Book that is only a Sink: no SendGate, no AtSend.
type bareSink struct{ agentport.Sink }

// tapPort lets a test post events (EvTaken) to the Outbox's subscription.
type tapPort struct {
	*fake.Agent
	mu   sync.Mutex
	subs map[agentport.SessionID]func(agentport.Event)
}

func (p *tapPort) Subscribe(id agentport.SessionID, fn func(agentport.Event)) (func(), error) {
	p.mu.Lock()
	p.subs[id] = fn
	p.mu.Unlock()
	return p.Agent.Subscribe(id, fn)
}

func (p *tapPort) post(id agentport.SessionID, ev agentport.Event) {
	p.mu.Lock()
	fn := p.subs[id]
	p.mu.Unlock()
	fn(ev)
}

// h11Watchdog fails the binary (a goroutine spinning under a lock cannot
// be stopped otherwise) if the test runs past d.
func h11Watchdog(t *testing.T, d time.Duration) {
	done := make(chan struct{})
	t.Cleanup(func() { close(done) })
	go func() {
		select {
		case <-done:
		case <-time.After(d):
			panic(fmt.Sprintf("HANG (%s): still running after %v", t.Name(), d))
		}
	}()
}

func h11Flush(t *testing.T, o *agentport.Outbox) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := o.Flush(ctx); err != nil {
		t.Fatal("outbox did not settle (spinning?): ", err)
	}
}

func h11Wait(t *testing.T, o *agentport.Outbox, b comments.Batch, what string, ok func(agentport.Delivery) bool) agentport.Delivery {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		d, _ := o.Delivery(b.ID)
		if ok(d) {
			return d
		}
		if time.Now().After(deadline) {
			t.Fatalf("batch %s: %s %q; waited for %s", b.ID, d.State, d.Detail, what)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// bindTo moves b, in the Book only, to Held for session to and then
// through states, as another window's Outbox would.
func bindTo(t *testing.T, book *comments.Book, b comments.Batch, to agentport.SessionID, states ...comments.DeliveryState) {
	t.Helper()
	if err := book.SetDelivery(b.ID, comments.DeliveryUpdate{State: comments.Held, Target: string(to)}); err != nil {
		t.Fatal(err)
	}
	for _, st := range states {
		if err := book.SetDelivery(b.ID, comments.DeliveryUpdate{State: st}); err != nil {
			t.Fatal(st, err)
		}
	}
}

// Another writer's batch is Sending, Uncertain or handed over and not
// taken: an Outbox over a bare Sink sends its own batch to the same
// session, the claim is refused, the batch waits saying why, and goes once
// the gate opens and the Outbox is woken (Kick: a bare Sink tells nothing).
func TestH11BareSinkGateRefusedDoesNotSpin(t *testing.T) {
	for _, c := range []struct {
		name   string
		states []comments.DeliveryState
		why    string
		open   func(*comments.Book, comments.BatchID) error
	}{
		{"sending", []comments.DeliveryState{comments.Sending}, "behind a batch being sent",
			func(bk *comments.Book, id comments.BatchID) error {
				return bk.SetDelivery(id, comments.DeliveryUpdate{State: comments.Delivered})
			}},
		{"uncertain", []comments.DeliveryState{comments.Sending, comments.Uncertain}, "behind a batch whose delivery is uncertain",
			func(bk *comments.Book, id comments.BatchID) error {
				return bk.SetDelivery(id, comments.DeliveryUpdate{State: comments.Failed})
			}},
		{"untaken", []comments.DeliveryState{comments.Sending, comments.HandedOver}, "waiting for you to say",
			func(bk *comments.Book, id comments.BatchID) error {
				return bk.SetDelivery(id, comments.DeliveryUpdate{State: comments.HandedOver, Taken: true})
			}},
	} {
		t.Run(c.name, func(t *testing.T) {
			h11Watchdog(t, 30*time.Second)
			r := newRig(t, agentport.StateIdle, agentport.Caps{Queue: true})
			other := r.seal(1)
			mine := r.seal(1)
			out := agentport.NewOutbox(r.agent, bareSink{r.book}, agentport.OutboxOptions{})
			t.Cleanup(out.Close)
			bindTo(t, r.book, other, s1, c.states...)
			if err := out.Send(mine, s1); err != nil {
				t.Fatal(err)
			}
			h11Flush(t, out)
			d, _ := out.Delivery(mine.ID)
			if d.State != comments.Held || !strings.Contains(d.Detail, c.why) {
				t.Fatalf("held behind the Book's gate: %s %q; want held, %q", d.State, d.Detail, c.why)
			}
			if n := len(r.agent.Attempts()); n != 0 {
				t.Fatalf("%d sends through a closed gate", n)
			}
			// Answerable meanwhile: every method takes o.mu.
			_ = out.Deliveries()
			out.Kick()
			h11Flush(t, out)
			if d, _ := out.Delivery(mine.ID); d.State != comments.Held {
				t.Fatalf("after a Kick with the gate still shut: %s", d.State)
			}
			if err := c.open(r.book, other.ID); err != nil {
				t.Fatal(err)
			}
			out.Kick()
			d = h11Wait(t, out, mine, "the send once the gate opened", func(d agentport.Delivery) bool { return d.State == comments.Delivered })
			if d.Detail != "" {
				t.Fatalf("line not cleared: %q", d.Detail)
			}
			if n := len(r.agent.Attempts()); n != 1 {
				t.Fatalf("%d sends", n)
			}
		})
	}
}

// One Outbox and its own Book, nothing else writing: the human says a
// hand-over was taken while the journal cannot write. The Outbox lets the
// session go (taken: "the release stands"), the Book still holds it. The
// next send must wait, not spin, saying why without asking again, and go
// once the journal writes, with nothing more from the human.
func TestH11TakenNotRecordedOneOutbox(t *testing.T) {
	h11Watchdog(t, 30*time.Second)
	r := newRig(t, agentport.StateIdle, agentport.Caps{Queue: true})
	r.out.Close() // this test makes its own
	handed := r.seal(1)
	bindTo(t, r.book, handed, s1, comments.Sending, comments.HandedOver)
	p := &tapPort{Agent: r.agent, subs: map[agentport.SessionID]func(agentport.Event){}}
	for _, sink := range []struct {
		name string
		s    agentport.Sink
	}{{"bare", bareSink{r.book}}} {
		out := agentport.NewOutbox(p, sink.s, agentport.OutboxOptions{})
		t.Cleanup(out.Close)
		mine := r.seal(1)
		if err := out.Send(mine, s1); err != nil {
			t.Fatal(err)
		}
		h11Wait(t, out, mine, "held behind the adopted hand-over", func(d agentport.Delivery) bool {
			return d.State == comments.Held && strings.Contains(d.Detail, "waiting for you to say")
		})
		boom := errors.New("disk full")
		r.j.FailAppend = func([]byte) error { return boom }
		p.post(s1, agentport.Event{Kind: agentport.EvTaken, Key: string(handed.ID)})
		h11Flush(t, out)
		if got, _ := r.book.Batch(handed.ID); got.Taken {
			t.Fatal("the journal failed, yet the Book says taken")
		}
		d, _ := out.Delivery(mine.ID)
		if d.State != comments.Held || !strings.Contains(d.Detail, "cannot be written") || strings.Contains(d.Detail, "waiting for you") {
			t.Fatalf("%s: after a taken the Book could not record: %s %q; want held, saying the file cannot be written, not asking again", sink.name, d.State, d.Detail)
		}
		if n := len(r.agent.Attempts()); n != 0 {
			t.Fatalf("%d sends while the Book holds the session", n)
		}
		r.j.FailAppend = nil // recovered: the word is written by itself (the timer's wake), not said again
		d = h11Wait(t, out, mine, "the send once taken was recorded", func(d agentport.Delivery) bool { return d.State == comments.Delivered })
		if d.Detail != "" {
			t.Fatalf("line not cleared: %q", d.Detail)
		}
	}
}

// Two Outboxes over one Book, each through a bare Sink, one agent: A's send
// is in progress (Sending in the Book) when B sends to the same session.
func TestH11TwoOutboxesBareSinks(t *testing.T) {
	h11Watchdog(t, 30*time.Second)
	r := newRig(t, agentport.StateIdle, agentport.Caps{Queue: true})
	r.out.Close()
	gate := make(chan struct{})
	r.agent.Script(s1, fake.After(gate, fake.Queue()), fake.Queue())
	a := agentport.NewOutbox(r.agent, bareSink{r.book}, agentport.OutboxOptions{})
	b := agentport.NewOutbox(r.agent, bareSink{r.book}, agentport.OutboxOptions{})
	t.Cleanup(a.Close)
	t.Cleanup(b.Close)
	ba, bb := r.seal(1), r.seal(1)
	if err := a.Send(ba, s1); err != nil {
		t.Fatal(err)
	}
	h11Wait(t, a, ba, "a sending", func(d agentport.Delivery) bool { return d.State == comments.Sending })
	if err := b.Send(bb, s1); err != nil {
		t.Fatal(err)
	}
	h11Flush(t, b)
	if d, _ := b.Delivery(bb.ID); d.State != comments.Held || !strings.Contains(d.Detail, "behind a batch being sent") {
		t.Fatalf("b: %s %q", d.State, d.Detail)
	}
	close(gate)
	h11Wait(t, a, ba, "a queued", func(d agentport.Delivery) bool { return d.State == comments.Queued })
	b.Kick()
	h11Wait(t, b, bb, "b queued", func(d agentport.Delivery) bool { return d.State == comments.Queued })
	if n := len(r.agent.Attempts()); n != 2 {
		t.Fatalf("%d sends", n)
	}
}

// The journal fails at one step of a send (the claim, the agent's answer,
// the turn's start, an outcome, the turn's end) and recovers before the
// next. Each time: nothing is sent twice, the Book ends where the Outbox
// is (Done, the outcome kept), and the next batch goes with nothing from
// the person (no Kick).
func TestH11JournalFailsAtEachStep(t *testing.T) {
	steps := []string{"claim", "answer", "start", "outcome", "end"}
	for _, at := range steps {
		t.Run(at, func(t *testing.T) {
			h11Watchdog(t, 60*time.Second)
			r := newRig(t, agentport.StateRequiresAction, agentport.Caps{Queue: true})
			r.agent.Script(s1, fake.Queue(), fake.Queue())
			b1, b2 := r.seal(1), r.seal(1)
			boom := errors.New("disk full")
			fail := func(step string) {
				if step == at {
					r.j.FailAppend = func([]byte) error { return boom }
				}
			}
			heal := func() { r.j.FailAppend = nil }
			key := string(b1.ID)
			if err := r.out.Send(b1, s1); err != nil {
				t.Fatal(err)
			}
			r.flush()
			fail("claim")
			r.agent.SetState(s1, agentport.StateIdle)
			if at == "claim" {
				h11Wait(t, r.out, b1, "held, the claim not written", func(d agentport.Delivery) bool {
					return d.State == comments.Held && errors.Is(d.RecordErr, boom)
				})
				if n := len(r.agent.Attempts()); n != 0 {
					t.Fatalf("%d sends without a written claim", n)
				}
				heal()
			}
			h11Wait(t, r.out, b1, "queued", func(d agentport.Delivery) bool { return d.State == comments.Queued })
			heal()
			fail("start")
			r.agent.StartTurn(s1, key)
			h11Wait(t, r.out, b1, "delivered", func(d agentport.Delivery) bool { return d.State == comments.Delivered })
			heal()
			fail("outcome")
			r.agent.Reply(s1, key, b1.Items[0].Comment, comments.Edited, "did it")
			r.flush()
			heal()
			fail("end")
			r.agent.EndTurn(s1, key, agentport.StopEndTurn)
			h11Wait(t, r.out, b1, "done", func(d agentport.Delivery) bool { return d.State == comments.Done })
			heal()
			if err := r.out.Send(b2, s1); err != nil {
				t.Fatal(err)
			}
			h11Wait(t, r.out, b2, "b2 queued", func(d agentport.Delivery) bool { return d.State == comments.Queued })
			deadline := time.Now().Add(5 * time.Second)
			for {
				bk, _ := r.book.Batch(b1.ID)
				v, _ := r.book.Get(b1.Items[0].Comment)
				if bk.Delivery == comments.Done && v.Outcome == comments.Edited {
					break
				}
				if time.Now().After(deadline) {
					d, _ := r.out.Delivery(b1.ID)
					t.Fatalf("after recovery the Book says %s (outcome %q), the Outbox %s (%v)", bk.Delivery, v.Outcome, d.State, d.RecordErr)
				}
				time.Sleep(10 * time.Millisecond)
			}
			if d, _ := r.out.Delivery(b1.ID); d.RecordErr != nil || d.Ignored != 0 {
				t.Fatalf("b1 after recovery: %+v", d)
			}
			if n := len(r.agent.Attempts()); n != 2 {
				t.Fatalf("%d sends for two batches", n)
			}
		})
	}
}
