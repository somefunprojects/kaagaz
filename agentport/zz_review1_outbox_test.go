package agentport_test

// Independent review, round 1. Every test here FAILS on the code as reviewed
// and names the written promise it holds the package to.

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/agentport"
	"github.com/somefunprojects/kaagaz/agentport/fake"
	"github.com/somefunprojects/kaagaz/comments"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
)

func review1Edit(t *testing.T, buf *buffer.Buffer, start, end int, text string) {
	t.Helper()
	snap := buf.Snapshot()
	cs, err := change.New(snap.Text().Len(), change.Replace{Start: start, End: end, Text: text})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := buf.Apply(buffer.Tx{Actor: 2, Base: snap.Rev(), Changes: cs}); err != nil {
		t.Fatal(err)
	}
}

func review1Flush(t *testing.T, o *agentport.Outbox) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := o.Flush(ctx); err != nil {
		t.Fatal("outbox did not settle: ", err)
	}
}

// Promise 7: "batches for one session are handed over in Send order; a later
// one never passes an earlier one that is Held, Sending or Uncertain."
// Promise 9: "a crash at any point leaves the batch Held (not sent), or
// Uncertain after restart".
//
// The editor crashes while batch A is being sent; batch B for the same
// session was already waiting behind it. After the restart A is Uncertain (the
// agent may be working on it) and B is Held, both bound to s1 in the sidecar.
// DECISIONS says "the editor would start a new ... Outbox and hand them over
// again". The new Outbox refuses A (Uncertain cannot become Held), so it does
// not know A exists, and sends B straight past it. Nor can the human Retry or
// Abandon A through this Outbox: it answers "no such batch".
func TestReview1_AfterRestartALaterBatchPassesAnUncertainOne(t *testing.T) {
	r := newRig(t, agentport.StateIdle, agentport.Caps{})
	a, b := r.seal(1), r.seal(1)
	for _, u := range []struct {
		id comments.BatchID
		st comments.DeliveryState
	}{{a.ID, comments.Held}, {b.ID, comments.Held}, {a.ID, comments.Sending}} {
		if err := r.book.SetDelivery(u.id, comments.DeliveryUpdate{State: u.st, Target: string(s1)}); err != nil {
			t.Fatal(err)
		}
	}
	// Crash and restart: a new Book on the same sidecar, a new agent
	// connection, a new Outbox.
	book2, err := comments.OpenBook(r.j, comments.Options{})
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := book2.Batch(a.ID); got.Delivery != comments.Uncertain {
		t.Fatalf("A is %s after the restart", got.Delivery)
	}
	agent2 := fake.New(agentport.SessionInfo{ID: s1, State: agentport.StateIdle})
	out2 := agentport.NewOutbox(agent2, book2, agentport.OutboxOptions{})
	defer out2.Close()
	for _, bt := range book2.Batches() { // hand over again, in sealing order
		if !bt.Delivery.Final() {
			err := out2.Send(bt, agentport.SessionID(bt.Target))
			t.Logf("Outbox.Send(%s, %s) while %s: %v", bt.ID, bt.Target, bt.Delivery, err)
		}
	}
	review1Flush(t, out2)
	t.Logf("Outbox.Retry(A): %v; Outbox.Abandon(A): %v", out2.Retry(a.ID), out2.Abandon(a.ID))
	stA, _ := book2.Batch(a.ID)
	if got := agent2.Received(s1); len(got) > 0 && stA.Delivery == comments.Uncertain {
		t.Fatalf("batch %s was sent to %s while the earlier batch %s for the same session is still %s",
			got[0].Key, s1, a.ID, stA.Delivery)
	}
}

// Promise 5: "Bound session: a batch is only ever sent to the session named
// in Outbox.Send, however long it waits." DECISIONS 4: "the session id is
// recorded in the sidecar (Batch.Target). It is never rerouted."
//
// AMBIGUOUS in one respect: the second Send below is itself an Outbox.Send
// naming a session. But the first one bound the batch to s1 and recorded
// that; a second Outbox (after a restart, or a second window) that is told s2
// (the session that happens to be active now) is not refused by anything,
// and the sidecar's Target is silently overwritten.
func TestReview1_HeldBatchIsReroutedToAnotherSession(t *testing.T) {
	r := newRig(t, agentport.StateRunning, agentport.Caps{}) // s1 is busy and cannot queue
	b := r.seal(1)
	r.send(b, s1)
	r.is(b, comments.Held)
	r.out.Close() // the editor restarts; the batch is Held for s1 in the sidecar

	stored, _ := r.book.Batch(b.ID)
	out2 := agentport.NewOutbox(r.agent, r.book, agentport.OutboxOptions{})
	defer out2.Close()
	err := out2.Send(stored, s2)
	review1Flush(t, out2)
	now, _ := r.book.Batch(b.ID)
	if err == nil || len(r.agent.Received(s2)) > 0 || now.Target != string(s1) {
		t.Fatalf("batch bound to %s: Send to %s returned %v; %s received %d prompt(s); sidecar target is now %q",
			s1, s2, err, s2, len(r.agent.Received(s2)), now.Target)
	}
}

// Note 03 §3.4: "Where the agent has no real queue we hold the batch in the
// editor; stale-risk is handled by the payload including the code as commented
// plus a staleness note if the buffer changed since (3.5)". §3.5: "<now>
// appears only if the live text differs ... This is the safeguard against
// stale queued comments." And Render's own first lines tell the agent "Line
// numbers are as of sending".
//
// Status, <now> and the line numbers are fixed at Seal. A batch the editor
// holds while the agent works is rendered from that frozen item when it is
// finally sent, so exactly the case the safeguard is for (the agent changed
// the commented code while the batch waited) goes out as status="current"
// with the old line number and no <now> block.
func TestReview1_HeldBatchIsSentWithStatusAndLinesFromSealTime(t *testing.T) {
	r := newRig(t, agentport.StateRunning, agentport.Caps{})
	b := r.seal(1) // a comment on "line", line 1
	r.send(b, s1)
	r.is(b, comments.Held)

	// While it waits, the agent (still in its turn) rewrites the commented
	// word and puts forty lines above it.
	review1Edit(t, r.buf, 1, 3, "ONG")
	review1Edit(t, r.buf, 0, 0, strings.Repeat("// new\n", 40))
	live, _ := r.book.Get(b.Items[0].Comment)
	if live.Status != comments.Changed || live.Now.First != 41 {
		t.Fatalf("setup: the Book sees status=%s lines=%v", live.Status, live.Now)
	}

	r.agent.SetState(s1, agentport.StateIdle)
	r.flush()
	got := r.agent.Received(s1)
	if len(got) != 1 {
		t.Fatalf("received %d prompts", len(got))
	}
	text := got[0].Text
	if strings.Contains(text, `status="current"`) || !strings.Contains(text, "<now") || !strings.Contains(text, `lines="41"`) {
		t.Fatalf("the Book knows the comment is %s on line %d, but the prompt sent now says:\n%s",
			live.Status, live.Now.First, text[strings.Index(text, "<comment"):strings.Index(text, "</comment>")])
	}
}

// OutboxOptions.OnChange: "It may call the Outbox."
//
// Close (and Flush with a context that has no deadline) called from OnChange
// waits for the Outbox's own goroutine, which is the one running OnChange.
// (This test leaves that goroutine blocked; nothing else depends on it.)
func TestReview1_OnChangeCallingCloseDeadlocks(t *testing.T) {
	r := newRig(t, agentport.StateIdle, agentport.Caps{}) // only for a sealed batch and an agent
	b := r.seal(1)
	r.out.Close()

	var out *agentport.Outbox
	closed := make(chan struct{})
	out = agentport.NewOutbox(r.agent, r.book, agentport.OutboxOptions{OnChange: func(d agentport.Delivery) {
		if d.State == comments.Delivered {
			out.Close() // "the batch is out; shut the outbox down"
			close(closed)
		}
	}})
	if err := out.Send(b, s1); err != nil {
		t.Fatal(err)
	}
	select {
	case <-closed:
	case <-time.After(3 * time.Second):
		t.Fatal("Outbox.Close called from OnChange did not return within 3 s")
	}
}

// Promise 12: "Outcomes come only from structured replies (EvReply) or from
// ParseReplies at a normal turn end." Promise 10: a turn end that is not the
// batch's "changes nothing". comments.Queued: "the agent accepted it and holds
// it behind running work".
//
// AMBIGUOUS: DECISIONS 8 says an event without a key goes to the oldest batch
// the agent has. But for a batch the Outbox itself recorded as Queued behind
// running work, the next unkeyed turn end is by definition the end of that
// other work. The Outbox takes it as the batch's own: the batch is Done
// before the agent has started it, and the other turn's closing lines are
// read as answers to its comments. Any Port that queues without keys (a
// harness in front of an ACP v1 agent) is in this position.
func TestReview1_UnkeyedEndOfEarlierWorkFinishesAQueuedBatch(t *testing.T) {
	r := newRig(t, agentport.StateRunning, agentport.Caps{Queue: true}) // busy with the human's own prompt
	r.agent.Script(s1, fake.Queue())
	b := r.seal(1)
	r.send(b, s1)
	r.is(b, comments.Queued)

	// The turn that was already running ends, as an unkeyed Port reports it.
	// Its message happens to end with a line about the same comment id (the
	// comment was sent before, reopened with a follow-up, and resent).
	id := string(b.Items[0].Comment)
	r.agent.Say(s1, "", "Finished the earlier request.\n"+id+": declined | not doing that\n")
	r.agent.EndTurn(s1, "", agentport.StopEndTurn)
	r.flush()

	d, _ := r.out.Delivery(b.ID)
	v, _ := r.book.Get(b.Items[0].Comment)
	if d.State == comments.Done || v.Outcome != comments.OutcomeNone {
		t.Fatalf("the agent has not started batch %s, yet it is %s and its comment has outcome %q",
			b.ID, d.State, v.Outcome)
	}
}
