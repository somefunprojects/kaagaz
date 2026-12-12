package agentport_test

// Tests for the fixes of review 2 beyond the reviewer's own.

import (
	"strings"
	"sync/atomic"
	"testing"

	"github.com/somefunprojects/kaagaz/agentport"
	"github.com/somefunprojects/kaagaz/agentport/fake"
	"github.com/somefunprojects/kaagaz/comments"
)

// panicSink is a Book whose ReportOutcome panics: a panic deep in the
// worker, under its lock, while it handles the end of a turn.
type panicSink struct{ *comments.Book }

func (panicSink) ReportOutcome(comments.BatchID, comments.ID, comments.Outcome, string) error {
	panic("sink exploded")
}

func TestWorkerPanicMakesItsBatchUncertainAndTheOutboxGoesOn(t *testing.T) {
	r := newRig(t, agentport.StateIdle, agentport.Caps{})
	r.out.Close()
	out := agentport.NewOutbox(r.agent, panicSink{r.book}, agentport.OutboxOptions{})
	defer out.Close()
	b := r.seal(1)
	if err := out.Send(b, s1); err != nil {
		t.Fatal(err)
	}
	review1Flush(t, out)
	id := b.Items[0].Comment
	r.agent.Say(s1, string(b.ID), string(id)+": reply | fine\n")
	r.agent.EndTurn(s1, string(b.ID), agentport.StopEndTurn)
	review1Flush(t, out)
	d, _ := out.Delivery(b.ID)
	if d.State != comments.Uncertain || !strings.Contains(d.Detail, "sink exploded") {
		t.Fatalf("after a panic handling its turn end the batch is %s (%q)", d.State, d.Detail)
	}
	if err := out.Fault(); err == nil || !strings.Contains(err.Error(), "sink exploded") {
		t.Fatalf("Fault() = %v", err)
	}
	// The worker is still there: the human's way out works.
	if err := out.Abandon(b.ID); err != nil {
		t.Fatal(err)
	}
	b2 := r.seal(1)
	if err := out.Send(b2, s1); err != nil {
		t.Fatal(err)
	}
	review1Flush(t, out)
	if d, _ := out.Delivery(b2.ID); d.State != comments.Delivered {
		t.Fatalf("the next batch is %s (%q)", d.State, d.Detail)
	}
}

func TestOnChangePanicIsRecordedAndChangesKeepComing(t *testing.T) {
	r := newRig(t, agentport.StateIdle, agentport.Caps{})
	r.out.Close()
	var calls atomic.Int32
	out := agentport.NewOutbox(r.agent, r.book, agentport.OutboxOptions{OnChange: func(agentport.Delivery) {
		if calls.Add(1) == 1 {
			panic("ui callback exploded")
		}
	}})
	b := r.seal(1)
	if err := out.Send(b, s1); err != nil {
		t.Fatal(err)
	}
	review1Flush(t, out)
	out.Close()
	if calls.Load() < 2 {
		t.Fatalf("OnChange called %d times: the panic stopped the notifier", calls.Load())
	}
	if err := out.Fault(); err == nil || !strings.Contains(err.Error(), "ui callback exploded") {
		t.Fatalf("Fault() = %v", err)
	}
}

// Every non-terminal state has a user-visible exit: a Queued batch adopted
// for a session that no longer exists becomes Uncertain too.
func TestQueuedBatchOfAVanishedSessionBecomesUncertain(t *testing.T) {
	r := newRig(t, agentport.StateRunning, agentport.Caps{Queue: true})
	r.agent.Script(s1, fake.Queue())
	b := r.seal(1)
	r.send(b, s1)
	r.is(b, comments.Queued)
	r.out.Close()
	agent2 := fake.New(agentport.SessionInfo{ID: s2, State: agentport.StateIdle, Active: true})
	out2 := agentport.NewOutbox(agent2, r.book, agentport.OutboxOptions{})
	defer out2.Close()
	review1Flush(t, out2)
	d, _ := out2.Delivery(b.ID)
	if d.State != comments.Uncertain {
		t.Fatalf("batch is %s (%q)", d.State, d.Detail)
	}
	if err := out2.Abandon(b.ID); err != nil {
		t.Fatal(err)
	}
}
