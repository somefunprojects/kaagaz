package agentport_test

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/agentport"
	"github.com/somefunprojects/kaagaz/agentport/fake"
	"github.com/somefunprojects/kaagaz/comments"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/rope"
)

const s1, s2 = agentport.SessionID("s1"), agentport.SessionID("s2")

// rig is a Book with comments, a fake agent with two sessions and an Outbox
// between them.
type rig struct {
	t     *testing.T
	book  *comments.Book
	j     *comments.MemJournal
	buf   *buffer.Buffer
	agent *fake.Agent
	out   *agentport.Outbox
	n     int
}

func newRig(t *testing.T, state agentport.State, caps agentport.Caps) *rig {
	t.Helper()
	r := &rig{t: t, j: &comments.MemJournal{}}
	ids := 0
	book, err := comments.OpenBook(r.j, comments.Options{
		NewID: func(p string) string { ids++; return fmt.Sprintf("%s%02d", p, ids) }})
	if err != nil {
		t.Fatal(err)
	}
	r.book = book
	r.buf = buffer.New(rope.FromString(strings.Repeat("line of code\n", 200)), buffer.Options{})
	if _, err := book.Attach("a.go", r.buf); err != nil {
		t.Fatal(err)
	}
	r.agent = fake.New(
		agentport.SessionInfo{ID: s1, Title: "one", State: state, Caps: caps, Root: "/w", Active: true},
		agentport.SessionInfo{ID: s2, Title: "two", State: agentport.StateIdle})
	r.out = agentport.NewOutbox(r.agent, book, agentport.OutboxOptions{})
	t.Cleanup(r.out.Close)
	return r
}

// seal makes n comments and seals them into a batch.
func (r *rig) seal(n int) comments.Batch {
	r.t.Helper()
	for range n {
		at := r.n * 13
		r.n++
		if _, err := r.book.Add("a.go", comments.Selection{Start: at, End: at + 4}, fmt.Sprintf("comment %d", r.n), comments.Human); err != nil {
			r.t.Fatal(err)
		}
	}
	b, err := r.book.Seal(comments.SealOptions{})
	if err != nil {
		r.t.Fatal(err)
	}
	return b
}

func (r *rig) send(b comments.Batch, to agentport.SessionID) {
	r.t.Helper()
	if err := r.out.Send(b, to); err != nil {
		r.t.Fatal(err)
	}
	r.flush()
}

func (r *rig) flush() {
	r.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := r.out.Flush(ctx); err != nil {
		r.t.Fatal("outbox did not settle: ", err)
	}
}

// is checks a batch's state in the Outbox and in the Book.
func (r *rig) is(b comments.Batch, want comments.DeliveryState) {
	r.t.Helper()
	d, _ := r.out.Delivery(b.ID)
	stored, _ := r.book.Batch(b.ID)
	if d.State != want || stored.Delivery != want {
		r.t.Fatalf("batch %s: outbox %s (%s), book %s; want %s", b.ID, d.State, d.Detail, stored.Delivery, want)
	}
}

func (r *rig) commentStates(b comments.Batch) string {
	var s []string
	for _, it := range b.Items {
		v, _ := r.book.Get(it.Comment)
		s = append(s, string(v.State)+"/"+string(v.Outcome))
	}
	return strings.Join(s, " ")
}

func (r *rig) received(id agentport.SessionID) []string {
	var keys []string
	for _, p := range r.agent.Received(id) {
		keys = append(keys, p.Key)
	}
	return keys
}

func TestSendToIdleSessionAndOutcomes(t *testing.T) {
	r := newRig(t, agentport.StateIdle, agentport.Caps{})
	b := r.seal(3)
	r.send(b, s1)
	r.is(b, comments.Delivered)
	got := r.agent.Received(s1)
	if len(got) != 1 || got[0].Text != agentport.Render(b, agentport.RenderOptions{Root: "/w"}).Text {
		t.Fatalf("agent received %d prompts, or not the rendered batch", len(got))
	}
	if stored, _ := r.book.Batch(b.ID); stored.Target != "s1" {
		t.Fatalf("target %q", stored.Target)
	}
	// The agent answers one comment through the structured channel and two
	// in the last lines of its message, split across chunks.
	c := b.Items
	r.agent.Reply(s1, string(b.ID), c[0].Comment, comments.Declined, "not needed")
	r.agent.Say(s1, "", "Working on it.\n"+string(c[1].Comment)+": done | fixed\n"+string(c[2].Comment))
	r.agent.Say(s1, "", ": reply | because\n")
	r.agent.EndTurn(s1, "", agentport.StopEndTurn)
	r.flush()
	r.is(b, comments.Done)
	if got := r.commentStates(b); got != "sent/declined sent/edited sent/replied" {
		t.Fatalf("comments: %s", got)
	}
	if v, _ := r.book.Get(c[2].Comment); len(v.Notes) != 1 || v.Notes[0].Text != "because" {
		t.Fatalf("note: %+v", v.Notes)
	}
}

func TestHeldWhileSessionCannotTakeIt(t *testing.T) {
	tests := []struct {
		name   string
		state  agentport.State
		caps   agentport.Caps
		detail string
	}{
		{"running, cannot queue", agentport.StateRunning, agentport.Caps{}, "agent is working"},
		{"waiting on a question", agentport.StateRequiresAction, agentport.Caps{}, "waiting on a question"},
		{"waiting on a question, can queue", agentport.StateRequiresAction, agentport.Caps{Queue: true}, "waiting on a question"},
		{"disconnected", agentport.StateDisconnected, agentport.Caps{Queue: true}, "disconnected"},
		{"state unknown", agentport.StateUnknown, agentport.Caps{}, "session state unknown"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			r := newRig(t, tc.state, tc.caps)
			b := r.seal(2)
			r.send(b, s1)
			r.is(b, comments.Held)
			if d, _ := r.out.Delivery(b.ID); d.Detail != tc.detail {
				t.Fatalf("detail %q, want %q", d.Detail, tc.detail)
			}
			r.out.Kick()
			r.flush()
			if n := len(r.agent.Attempts()); n != 0 {
				t.Fatalf("%d sends while %s", n, tc.state)
			}
			if got := r.commentStates(b); got != "sent/ sent/" {
				t.Fatalf("comments: %s", got)
			}
			// The other session being idle changes nothing: the batch is bound.
			r.agent.SetState(s2, agentport.StateIdle)
			r.flush()
			if n := len(r.agent.Attempts()); n != 0 {
				t.Fatal("sent although its own session cannot take it")
			}
			r.agent.SetState(s1, agentport.StateIdle)
			r.flush()
			r.is(b, comments.Delivered)
			if got := r.received(s1); len(got) != 1 || len(r.received(s2)) != 0 {
				t.Fatalf("received: s1 %v s2 %v", got, r.received(s2))
			}
		})
	}
}

func TestUnknownSessionHolds(t *testing.T) {
	r := newRig(t, agentport.StateIdle, agentport.Caps{})
	b := r.seal(1)
	r.send(b, "nobody")
	r.is(b, comments.Held)
	if len(r.agent.Attempts()) != 0 {
		t.Fatal("sent to a session that does not exist")
	}
	if err := r.out.Send(r.seal(1), ""); !errors.Is(err, agentport.ErrNoSession) {
		t.Fatalf("send to no session: %v", err)
	}
}

// Rewritten in the fix round after review 1. It used to assert that an
// unkeyed turn end finishes the oldest queued batch, which is the defect of
// finding 8 (TestReview1_UnkeyedEndOfEarlierWorkFinishesAQueuedBatch): that
// turn end is the end of the work the batch was queued behind. A queued
// batch now moves only on events that carry its key.
func TestQueueingAgentTakesItWhileRunning(t *testing.T) {
	r := newRig(t, agentport.StateRunning, agentport.Caps{Queue: true})
	r.agent.Script(s1, fake.Queue(), fake.Queue())
	b1, b2 := r.seal(1), r.seal(1)
	r.send(b1, s1)
	r.send(b2, s1)
	r.is(b1, comments.Queued)
	r.is(b2, comments.Queued)
	if got := r.received(s1); len(got) != 2 || got[0] != string(b1.ID) || got[1] != string(b2.ID) {
		t.Fatalf("received %v", got)
	}
	// The work they were queued behind ends, unkeyed, with text that looks
	// like answers. Nothing of it is theirs.
	r.agent.Say(s1, "", string(b1.Items[0].Comment)+": done | not about this batch\n")
	r.agent.EndTurn(s1, "", agentport.StopEndTurn)
	r.agent.StartTurn(s1, "") // a start without a key says nothing
	r.flush()
	r.is(b1, comments.Queued)
	r.is(b2, comments.Queued)
	if got := r.commentStates(b1); got != "sent/" {
		t.Fatalf("comments: %s", got)
	}
	if n := r.out.Dropped(); n != 2 {
		t.Fatalf("dropped %d, want 2", n)
	}
	// The agent starts b1, answers, ends; then b2 is cancelled.
	key1, key2 := string(b1.ID), string(b2.ID)
	r.agent.StartTurn(s1, key1)
	r.flush()
	r.is(b1, comments.Delivered)
	r.agent.Say(s1, key1, string(b1.Items[0].Comment)+": reply | yes\n")
	r.agent.Say(s1, "", string(b2.Items[0].Comment)+": done | unkeyed text is not b2's\n")
	r.agent.EndTurn(s1, key1, agentport.StopEndTurn)
	r.agent.EndTurn(s1, key2, agentport.StopCancelled)
	r.flush()
	r.is(b1, comments.Done)
	r.is(b2, comments.Failed)
	if got := r.commentStates(b1) + " " + r.commentStates(b2); got != "sent/replied open/" {
		t.Fatalf("comments: %s", got)
	}
}

func TestOrderAndOneTurnAtATime(t *testing.T) {
	r := newRig(t, agentport.StateRunning, agentport.Caps{})
	b1, b2, b3 := r.seal(1), r.seal(1), r.seal(1)
	r.send(b1, s1)
	r.send(b2, s1)
	r.send(b3, s2) // another session is not held up
	r.is(b1, comments.Held)
	r.is(b2, comments.Held)
	r.is(b3, comments.Delivered)
	r.agent.SetState(s1, agentport.StateIdle)
	r.flush()
	r.is(b1, comments.Delivered)
	r.is(b2, comments.Held) // the agent is on b1 now
	if d, _ := r.out.Delivery(b2.ID); d.Detail != "agent is working on an earlier batch" && d.Detail != "agent is working" {
		t.Fatalf("detail %q", d.Detail)
	}
	r.agent.EndTurn(s1, "", agentport.StopEndTurn)
	r.flush()
	r.is(b1, comments.Done)
	r.is(b2, comments.Delivered)
	if got := r.received(s1); len(got) != 2 || got[0] != string(b1.ID) || got[1] != string(b2.ID) {
		t.Fatalf("received %v", got)
	}
}

func TestBusyAnswerHoldsWithoutRetrying(t *testing.T) {
	r := newRig(t, agentport.StateIdle, agentport.Caps{})
	r.agent.Script(s1, fake.Busy(), fake.Disconnected())
	b := r.seal(1)
	r.send(b, s1)
	r.is(b, comments.Held)
	r.flush()
	if n := len(r.agent.Attempts()); n != 1 {
		t.Fatalf("%d attempts after a busy answer, want 1 (no polling)", n)
	}
	r.agent.SetState(s1, agentport.StateIdle)
	r.flush()
	r.is(b, comments.Held) // "disconnected" this time
	r.out.Kick()
	r.flush()
	r.is(b, comments.Delivered)
	if n := len(r.agent.Attempts()); n != 3 || len(r.received(s1)) != 1 {
		t.Fatalf("%d attempts, %d received", n, len(r.received(s1)))
	}
}

func TestRejected(t *testing.T) {
	r := newRig(t, agentport.StateIdle, agentport.Caps{})
	r.agent.Script(s1, fake.Reject("too long"))
	b := r.seal(2)
	r.send(b, s1)
	r.is(b, comments.Rejected)
	if got := r.commentStates(b); got != "open/ open/" {
		t.Fatalf("comments: %s", got)
	}
	if d, _ := r.out.Delivery(b.ID); !strings.Contains(d.Detail, "too long") {
		t.Fatalf("detail %q", d.Detail)
	}
}

func TestDroppedMidSendIsUncertainAndNeverResentByItself(t *testing.T) {
	for _, arrives := range []bool{false, true} {
		t.Run(fmt.Sprint("arrives=", arrives), func(t *testing.T) {
			r := newRig(t, agentport.StateIdle, agentport.Caps{})
			r.agent.Script(s1, fake.Drop(arrives))
			b, next := r.seal(2), r.seal(1)
			r.send(b, s1)
			r.send(next, s1)
			r.is(b, comments.Uncertain)
			r.is(next, comments.Held)
			if got := r.commentStates(b); got != "sent/ sent/" {
				t.Fatalf("comments of an uncertain batch: %s", got)
			}
			// Nothing the session or the editor does resends it.
			r.agent.SetState(s1, agentport.StateIdle)
			r.out.Kick()
			r.flush()
			if n := len(r.agent.Attempts()); n != 1 {
				t.Fatalf("%d attempts, want 1", n)
			}
			r.is(next, comments.Held)
			if err := r.out.Send(b, s1); !errors.Is(err, agentport.ErrAlreadyQueued) {
				t.Fatalf("second Send: %v", err)
			}
			// The human retries: now, and only now, it may arrive twice.
			if arrives {
				r.agent.EndTurn(s1, "", agentport.StopCancelled) // unkeyed: cannot be tied to the uncertain batch
				r.flush()
				r.is(b, comments.Uncertain)
			}
			if err := r.out.Retry(b.ID); err != nil {
				t.Fatal(err)
			}
			r.flush()
			r.is(b, comments.Delivered)
			want := 1
			if arrives {
				want = 2
			}
			if got := r.received(s1); len(got) != want {
				t.Fatalf("agent has it %d times, want %d", len(got), want)
			}
			r.agent.EndTurn(s1, string(b.ID), agentport.StopEndTurn)
			r.flush()
			r.is(b, comments.Done)
			r.is(next, comments.Delivered)
		})
	}
}

func TestUncertainResolvedByEvidenceOrAbandoned(t *testing.T) {
	r := newRig(t, agentport.StateIdle, agentport.Caps{})
	r.agent.Script(s1, fake.Drop(true), fake.Drop(false))
	b := r.seal(1)
	r.send(b, s1)
	r.is(b, comments.Uncertain)
	// The agent did get it and says so with the batch's key.
	r.agent.Reply(s1, string(b.ID), b.Items[0].Comment, comments.Edited, "")
	r.agent.EndTurn(s1, string(b.ID), agentport.StopEndTurn)
	r.flush()
	r.is(b, comments.Done)
	if got := r.commentStates(b); got != "sent/edited" {
		t.Fatalf("comments: %s", got)
	}
	// Another one is abandoned by the human.
	b2, b3 := r.seal(1), r.seal(1)
	r.send(b2, s1)
	r.send(b3, s1)
	r.is(b2, comments.Uncertain)
	if err := r.out.Withdraw(b2.ID); !errors.Is(err, agentport.ErrTooLate) {
		t.Fatalf("withdraw of an uncertain batch: %v", err)
	}
	if err := r.out.Abandon(b2.ID); err != nil {
		t.Fatal(err)
	}
	r.flush()
	r.is(b2, comments.Failed)
	if got := r.commentStates(b2); got != "open/" {
		t.Fatalf("comments: %s", got)
	}
	r.is(b3, comments.Delivered)
}

func TestAnswersTwiceAndLate(t *testing.T) {
	r := newRig(t, agentport.StateIdle, agentport.Caps{})
	b := r.seal(2)
	c0, c1 := b.Items[0].Comment, b.Items[1].Comment
	key := string(b.ID)
	r.send(b, s1)
	r.agent.Reply(s1, key, c0, comments.Edited, "first")
	r.agent.Reply(s1, key, c0, comments.Declined, "second")
	r.agent.Reply(s1, key, "c_other", comments.Edited, "")
	r.agent.Say(s1, key, string(c0)+": declined | third\n")
	r.agent.EndTurn(s1, key, agentport.StopEndTurn)
	r.agent.EndTurn(s1, key, agentport.StopCancelled) // the turn ends twice
	r.flush()
	r.is(b, comments.Done)
	if got := r.commentStates(b); got != "sent/edited sent/" {
		t.Fatalf("comments: %s", got)
	}
	if v, _ := r.book.Get(c0); len(v.Notes) != 1 || v.Notes[0].Text != "first" {
		t.Fatalf("notes: %+v", v.Notes)
	}
	if d, _ := r.out.Delivery(b.ID); d.Ignored != 4 {
		t.Fatalf("ignored %d, want 4 (second reply, unknown comment, text reply, second turn end)", d.Ignored)
	}
	// A late answer with the batch's key still lands on a waiting comment.
	r.agent.Reply(s1, key, c1, comments.Replied, "late")
	r.flush()
	if got := r.commentStates(b); got != "sent/edited sent/replied" {
		t.Fatalf("after the late answer: %s", got)
	}
	// Late and unkeyed: it cannot be tied to a batch, so it is dropped.
	r.agent.Reply(s1, "", c1, comments.Declined, "")
	r.agent.EndTurn(s1, "", agentport.StopEndTurn)
	r.flush()
	if n := r.out.Dropped(); n != 2 {
		t.Fatalf("dropped %d, want 2", n)
	}
	// A comment the human reopened and sent again is not touched by an
	// answer to the old batch.
	if err := r.book.Reopen(c1); err != nil {
		t.Fatal(err)
	}
	b2, err := r.book.Seal(comments.SealOptions{})
	if err != nil {
		t.Fatal(err)
	}
	r.send(b2, s1)
	r.agent.Reply(s1, key, c1, comments.Declined, "stale")
	r.flush()
	if v, _ := r.book.Get(c1); v.Outcome != comments.OutcomeNone || v.Batch != b2.ID {
		t.Fatalf("stale answer applied: %+v", v)
	}
}

func TestTurnEndsBadly(t *testing.T) {
	tests := []struct {
		stop     agentport.StopReason
		want     comments.DeliveryState
		comments string
	}{
		{agentport.StopCancelled, comments.Failed, "sent/edited open/"},
		{agentport.StopError, comments.Failed, "sent/edited open/"},
		{agentport.StopRefusal, comments.Failed, "sent/edited open/"},
		{agentport.StopLimit, comments.Failed, "sent/edited open/"},
		{agentport.StopLost, comments.Uncertain, "sent/edited sent/"},
	}
	for _, tc := range tests {
		t.Run(string(tc.stop), func(t *testing.T) {
			r := newRig(t, agentport.StateIdle, agentport.Caps{})
			b := r.seal(2)
			r.send(b, s1)
			r.agent.Reply(s1, "", b.Items[0].Comment, comments.Edited, "")
			// Answer lines in a turn that did not end normally are not read.
			r.agent.Say(s1, "", string(b.Items[1].Comment)+": done | x\n")
			r.agent.EndTurn(s1, "", tc.stop)
			r.flush()
			r.is(b, tc.want)
			if got := r.commentStates(b); got != tc.comments {
				t.Fatalf("comments: %s, want %s", got, tc.comments)
			}
		})
	}
}

func TestWithdraw(t *testing.T) {
	r := newRig(t, agentport.StateRunning, agentport.Caps{})
	b := r.seal(2)
	r.send(b, s1)
	if err := r.out.Withdraw(b.ID); err != nil {
		t.Fatal(err)
	}
	r.is(b, comments.Withdrawn)
	r.agent.SetState(s1, agentport.StateIdle)
	r.flush()
	if len(r.agent.Attempts()) != 0 || r.commentStates(b) != "open/ open/" {
		t.Fatalf("withdrawn batch: %d attempts, comments %s", len(r.agent.Attempts()), r.commentStates(b))
	}
	b2, err := r.book.Seal(comments.SealOptions{})
	if err != nil {
		t.Fatal(err)
	}
	r.send(b2, s1)
	r.is(b2, comments.Delivered)
	if err := r.out.Withdraw(b2.ID); !errors.Is(err, agentport.ErrTooLate) {
		t.Fatalf("withdraw after delivery: %v", err)
	}
}

func TestNoSendUnlessRecorded(t *testing.T) {
	r := newRig(t, agentport.StateRunning, agentport.Caps{})
	b := r.seal(1)
	r.send(b, s1)
	boom := errors.New("disk full")
	r.j.FailAppend = func([]byte) error { return boom }
	r.agent.SetState(s1, agentport.StateIdle)
	r.flush()
	if n := len(r.agent.Attempts()); n != 0 {
		t.Fatalf("%d sends although the sidecar could not record them", n)
	}
	d, _ := r.out.Delivery(b.ID)
	if d.State != comments.Held || !errors.Is(d.RecordErr, boom) {
		t.Fatalf("delivery: %+v", d)
	}
	r.j.FailAppend = nil
	r.out.Kick()
	r.flush()
	r.is(b, comments.Delivered)
}

func TestCrashWhileSendingIsUncertainAfterRestart(t *testing.T) {
	r := newRig(t, agentport.StateIdle, agentport.Caps{})
	gate := make(chan struct{})
	r.agent.Script(s1, fake.After(gate, fake.Accept()))
	b := r.seal(1)
	if err := r.out.Send(b, s1); err != nil {
		t.Fatal(err)
	}
	// Wait until the send is in progress, then "crash": read the sidecar as
	// a new process would. No clock: a send that never starts shows as the
	// test binary's timeout.
	for {
		if d, _ := r.out.Delivery(b.ID); d.State == comments.Sending {
			break
		}
		time.Sleep(time.Millisecond)
	}
	recs, _, _ := r.j.Load()
	crashed := &comments.MemJournal{}
	crashed.Rewrite(recs)
	book2, err := comments.OpenBook(crashed, comments.Options{})
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := book2.Batch(b.ID); got.Delivery != comments.Uncertain {
		t.Fatalf("after the crash the batch is %s", got.Delivery)
	}
	// A fresh outbox refuses to send it again without the human's Retry.
	out2 := agentport.NewOutbox(r.agent, book2, agentport.OutboxOptions{})
	defer out2.Close()
	if err := out2.Send(b, s1); !errors.Is(err, comments.ErrTransition) {
		t.Fatalf("resend after restart: %v", err)
	}
	// Closing the first outbox cancels the hung send: uncertain there too.
	r.out.Close()
	r.is(b, comments.Uncertain)
	close(gate)
}

func TestDoubleClick(t *testing.T) {
	r := newRig(t, agentport.StateIdle, agentport.Caps{})
	b := r.seal(1)
	r.send(b, s1)
	for range 3 {
		if err := r.out.Send(b, s1); !errors.Is(err, agentport.ErrAlreadyQueued) {
			t.Fatalf("second Send: %v", err)
		}
	}
	r.flush()
	if got := r.received(s1); len(got) != 1 {
		t.Fatalf("agent has it %d times", len(got))
	}
}

func TestActive(t *testing.T) {
	ctx := context.Background()
	one := fake.New(agentport.SessionInfo{ID: "a"}, agentport.SessionInfo{ID: "b", Active: true})
	if s, err := agentport.Active(ctx, one); err != nil || s.ID != "b" {
		t.Fatalf("%v %v", s, err)
	}
	if _, err := agentport.Active(ctx, fake.New(agentport.SessionInfo{ID: "a"})); !errors.Is(err, agentport.ErrNoSession) {
		t.Fatalf("none active: %v", err)
	}
	two := fake.New(agentport.SessionInfo{ID: "a", Active: true}, agentport.SessionInfo{ID: "b", Active: true})
	if _, err := agentport.Active(ctx, two); !errors.Is(err, agentport.ErrAmbiguous) {
		t.Fatalf("two active: %v", err)
	}
}

// TestRandomScripts drives the Outbox with random agents and checks, after
// every step, the promises about holding, order and at-most-once.
func TestRandomScripts(t *testing.T) {
	for seed := range uint64(30) {
		t.Run(fmt.Sprint("seed", seed), func(t *testing.T) {
			rng := rand.New(rand.NewPCG(seed, 5))
			caps := agentport.Caps{Queue: rng.IntN(3) == 0}
			r := newRig(t, agentport.StateIdle, caps)
			states := []agentport.State{agentport.StateIdle, agentport.StateIdle, agentport.StateRunning,
				agentport.StateRequiresAction, agentport.StateDisconnected, agentport.StateUnknown}
			steps := []func() fake.Step{fake.Accept, fake.Accept, fake.Accept, fake.Busy, fake.Disconnected,
				func() fake.Step { return fake.Reject("no") }, func() fake.Step { return fake.Drop(true) }, func() fake.Step { return fake.Drop(false) }}
			stops := []agentport.StopReason{agentport.StopEndTurn, agentport.StopEndTurn, agentport.StopCancelled, agentport.StopLost}
			var sent []comments.Batch
			retries := map[string]int{}
			for range 60 {
				switch rng.IntN(8) {
				case 0, 1:
					if caps.Queue && rng.IntN(2) == 0 {
						r.agent.Script(s1, fake.Queue())
					} else {
						r.agent.Script(s1, steps[rng.IntN(len(steps))]())
					}
					b := r.seal(1 + rng.IntN(2))
					sent = append(sent, b)
					if err := r.out.Send(b, s1); err != nil {
						t.Fatal(err)
					}
				case 2, 3:
					r.agent.SetState(s1, states[rng.IntN(len(states))])
				case 4, 5:
					key := ""
					if len(sent) > 0 && rng.IntN(2) == 0 {
						key = string(sent[rng.IntN(len(sent))].ID)
					}
					r.agent.EndTurn(s1, key, stops[rng.IntN(len(stops))])
				case 6:
					for _, d := range r.out.Deliveries() {
						if d.State == comments.Uncertain {
							if rng.IntN(2) == 0 {
								if r.out.Retry(d.Batch) == nil {
									retries[string(d.Batch)]++
								}
							} else {
								r.out.Abandon(d.Batch)
							}
							break
						}
					}
				case 7:
					r.out.Kick()
				}
				r.flush()

				firm := map[string]int{} // sends the port did not definitely refuse
				lastSeq := 0
				seqOf := map[string]int{}
				for _, b := range sent {
					seqOf[string(b.ID)] = b.Seq
				}
				for _, at := range r.agent.Attempts() {
					key := at.Prompt.Key
					st := at.Info.State
					if st != agentport.StateIdle && !(at.Info.Caps.Queue && (st == agentport.StateRunning || st == agentport.StateUnknown)) {
						t.Fatalf("sent %s while the session was %q (queue=%v)", key, st, at.Info.Caps.Queue)
					}
					if !errors.Is(at.Err, agentport.ErrBusy) && !errors.Is(at.Err, agentport.ErrDisconnected) {
						firm[key]++
					}
					if firm[key] > 1+retries[key] {
						t.Fatalf("%s sent %d times with %d retries", key, firm[key], retries[key])
					}
					if seqOf[key] < lastSeq && retries[key] == 0 {
						t.Fatalf("%s (seq %d) sent after seq %d", key, seqOf[key], lastSeq)
					}
					lastSeq = max(lastSeq, seqOf[key])
				}
				for _, b := range sent {
					d, _ := r.out.Delivery(b.ID)
					stored, _ := r.book.Batch(b.ID)
					if d.State != stored.Delivery {
						t.Fatalf("%s: outbox says %s, book says %s", b.ID, d.State, stored.Delivery)
					}
					for _, it := range b.Items {
						v, _ := r.book.Get(it.Comment)
						back := d.State == comments.Failed || d.State == comments.Rejected || d.State == comments.Withdrawn
						if v.Batch == b.ID && (v.State == comments.Open) != back { // unless sealed again since
							t.Fatalf("%s is %s, its comment %s", b.ID, d.State, v.State)
						}
					}
				}
			}
		})
	}
}
