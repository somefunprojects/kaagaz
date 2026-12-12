package wire

// Adversarial review of the control channel (stream B reviewer, 2026-11-20).
// Each test is one finding and fails on the code as reviewed. Waits are hang
// guards, never measurements: every test decides on what arrived, not when.

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/agentport"
)

// zzGuard bounds how long a test waits for something that, on the reviewed
// code, never comes.
const zzGuard = 2 * time.Second

// zzEventually reports whether cond became true within the guard.
func zzEventually(cond func() bool) bool {
	for end := time.Now().Add(zzGuard); ; {
		if cond() {
			return true
		}
		if time.Now().After(end) {
			return false
		}
		time.Sleep(2 * time.Millisecond)
	}
}

// zzSync makes n round trips, so that frames the client wrote before it are
// known to have been taken by the server's read loop.
func zzSync(t *testing.T, c *Client, n int) {
	t.Helper()
	for range n {
		if _, err := c.Resolve(ctx5(t), ResolveRequest{}); err != nil {
			t.Fatalf("round trip: %v", err)
		}
	}
}

func zzFocus(id string) Event {
	return Event{Kind: EvFocus, View: &ViewInfo{ID: id, Kind: ShowFile, Path: id + ".go"}}
}

// ---------------------------------------------------------------- cancellation

// zzGateEditor holds Subscribe until the test lets it go on.
type zzGateEditor struct {
	*fakeEditor
	in, out chan struct{}
	gate    chan struct{}
}

func (g *zzGateEditor) Subscribe(ctx context.Context, r SubscribeRequest, fn func(Event)) (func(), error) {
	g.in <- struct{}{}
	<-g.gate
	cancel, err := g.fakeEditor.Subscribe(ctx, r, fn)
	g.out <- struct{}{}
	return cancel, err
}

// Finding (leak, wrong routing; high). A Subscribe the host gave up on
// (its context ended, CANCEL sent) while the editor was still setting it up
// is registered all the same: the server takes the CANCEL before the
// subscription exists and forgets it. The editor is left with a subscriber
// nobody listens to, which still offers its terminal, so the next batch for
// that session is handed to nobody and ends "may or may not have been typed".
func TestZZReviewCancelledSubscribeLeavesNoGhost(t *testing.T) {
	each(t, func(t *testing.T, tr transport) {
		g := &zzGateEditor{fakeEditor: newFake(), in: make(chan struct{}, 1), out: make(chan struct{}, 1), gate: make(chan struct{})}
		c := dial(t, tr, g)
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan error, 1)
		go func() {
			_, err := c.Subscribe(ctx, SubscribeRequest{Terminals: []Terminal{{Session: "s1"}}}, func(Event) {})
			done <- err
		}()
		<-g.in
		cancel()
		if err := <-done; !errors.Is(err, context.Canceled) {
			t.Fatalf("Subscribe after its context ended: %v", err)
		}
		zzSync(t, c, 1) // the CANCEL was written before Subscribe returned
		close(g.gate)
		<-g.out
		if !zzEventually(func() bool { return g.subCount() == 0 }) {
			t.Errorf("the abandoned subscription is still registered (%d subscriber(s))", g.subCount())
		}
		if ts := g.Hub.Terminals(); len(ts) != 0 {
			t.Errorf("the editor still offers terminal %q of a host that gave up subscribing", ts[0].Session)
		}
	})
}

// Finding (side effect after abandonment; low). A call whose context has
// already ended is sent anyway: the editor adds the comment, the caller is
// told "context canceled", and a caller that retries gets a second comment.
func TestZZReviewDeadContextSendsNothing(t *testing.T) {
	each(t, func(t *testing.T, tr transport) {
		f := newFake()
		c := dial(t, tr, f)
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		for range 20 {
			if _, err := c.Comment(ctx, CommentRequest{Ref: Ref{Path: "a.go", Lines: &LineRange{From: 1, To: 1}}, Body: "x"}); err == nil {
				continue // answered before the context was looked at: also a comment made
			}
		}
		zzSync(t, c, 3)
		f.mu.Lock()
		n := f.cmts
		f.mu.Unlock()
		if n != 0 {
			t.Fatalf("%d of 20 comments were added by calls whose context had ended before the call", n)
		}
	})
}

// ---------------------------------------------------------------- events

// Finding (silent loss; high). A host whose callback falls QueueBound
// events behind is dropped by its own Client without a word: the queue is
// emptied, EvEnd with it, and the callback is never called again. The host
// believes it is subscribed (and offering its terminals) for ever. Wire.go
// promises EvEnd as the last event of every subscription.
func TestZZReviewSlowSubscriberIsToldItWasEnded(t *testing.T) {
	each(t, func(t *testing.T, tr transport) {
		ed := &zzDirectEditor{fakeEditor: newFake(), fns: make(chan func(Event), 1), cancelled: make(chan struct{})}
		c := dial(t, tr, ed)
		gate := make(chan struct{})
		var mu sync.Mutex
		var calls int
		var last Event
		_, err := c.Subscribe(ctx5(t), SubscribeRequest{}, func(e Event) {
			<-gate
			mu.Lock()
			calls++
			last = e
			mu.Unlock()
		})
		if err != nil {
			t.Fatal(err)
		}
		publish := <-ed.fns
		over := func() bool {
			select {
			case <-ed.cancelled:
				return true
			default:
				return false
			}
		}
		// Paced, so that the editor's side keeps up and it is the host's
		// queue that fills. Either way the editor's cancel runs only once
		// everything it will ever send has been sent.
		for i := 0; i < 3*QueueBound && !over(); i++ {
			publish(zzFocus("v"))
			if i%128 == 127 {
				zzSync(t, c, 2)
			}
		}
		if !zzEventually(over) {
			close(gate)
			t.Fatalf("a subscriber %d events behind is still subscribed", 3*QueueBound)
		}
		close(gate)
		ended := zzEventually(func() bool {
			mu.Lock()
			defer mu.Unlock()
			return last.Kind == EvEnd
		})
		mu.Lock()
		defer mu.Unlock()
		if !ended {
			t.Fatalf("the subscription was ended behind the host's back: %d events delivered, the last %q, no EvEnd", calls, last.Kind)
		}
	})
}

// zzDirectEditor hands the test the function a subscriber's events go to
// (no hub in between) and says when the subscription was cancelled.
type zzDirectEditor struct {
	*fakeEditor
	fns       chan func(Event)
	cancelled chan struct{}
	once      sync.Once
}

func (d *zzDirectEditor) Subscribe(_ context.Context, _ SubscribeRequest, fn func(Event)) (func(), error) {
	d.fns <- fn
	return func() { d.once.Do(func() { close(d.cancelled) }) }, nil
}

// Finding (silent loss; high). An event that does not fit a frame (a batch
// of text over the bound) kills the subscription on the editor's side and
// tells the host nothing: no EvEnd, no later event. The host keeps a dead
// subscription; HandOver answers "may or may not have been typed" for text
// that never left.
func TestZZReviewEventOverTheFrameBoundIsNotSilent(t *testing.T) {
	each(t, func(t *testing.T, tr transport) {
		f := newFake()
		c, err := tr.pair(t, f, Options{MaxFrame: 4096}, Options{MaxFrame: 4096})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { c.Close() })
		got := make(chan Event, 64)
		_, err = c.Subscribe(ctx5(t), SubscribeRequest{}, func(e Event) { got <- e })
		if err != nil {
			t.Fatal(err)
		}
		next(t, got) // the state
		big := zzFocus("big")
		big.View.Note = strings.Repeat("n", 8192)
		f.Publish(big)
		f.Publish(zzFocus("after"))
		for end := time.After(zzGuard); ; {
			select {
			case e := <-got:
				if e.Kind == EvEnd || (e.View != nil && e.View.ID == "after") {
					return // told it ended, or the subscription lived on
				}
			case <-end:
				t.Fatalf("after an event larger than a frame the host heard nothing more: no EvEnd, no later event (editor-side subscribers: %d)", f.subCount())
			}
		}
	})
}

// Finding (lost update; medium). Hub.Subscribe takes the state, then
// registers the subscriber. A change published in between reaches neither:
// the new subscriber starts from stale state and is never corrected, which
// is exactly what a reconnecting host relies on not happening.
func TestZZReviewSubscribeDoesNotLoseAChangeBehindTheState(t *testing.T) {
	run := func(t *testing.T, f *fakeEditor, ed Editor) {
		var mu sync.Mutex
		cur := "a"
		arm := make(chan struct{}, 1)
		f.SetState(func() []Event {
			mu.Lock()
			snap := zzFocus(cur)
			mu.Unlock()
			select {
			case <-arm:
			default:
				return []Event{snap}
			}
			// The state is taken; now the editor moves on before the
			// subscriber is in place.
			mu.Lock()
			cur = "b"
			mu.Unlock()
			published := make(chan struct{})
			go func() { f.Publish(zzFocus("b")); close(published) }()
			select {
			case <-published:
			case <-time.After(200 * time.Millisecond): // a hub that makes Publish wait for us
			}
			return []Event{snap}
		})
		arm <- struct{}{}
		got := make(chan Event, 64)
		cancel, err := ed.Subscribe(ctx5(t), SubscribeRequest{}, func(e Event) { got <- e })
		if err != nil {
			t.Fatal(err)
		}
		defer cancel()
		waitFor(t, func() bool { return f.subCount() == 1 })
		f.Publish(Event{Kind: EvViewClosed, ViewID: "marker"})
		var seen []string
		for end := time.After(zzGuard); ; {
			select {
			case e := <-got:
				if e.Kind == EvViewClosed {
					if len(seen) == 0 || seen[len(seen)-1] != "b" {
						t.Fatalf("the editor shows b; the subscriber was told %v and nothing after", seen)
					}
					return
				}
				if e.View != nil {
					seen = append(seen, e.View.ID)
				}
			case <-end:
				t.Fatalf("no marker; saw %v", seen)
			}
		}
	}
	t.Run("direct", func(t *testing.T) {
		f := newFake()
		run(t, f, f)
	})
	each(t, func(t *testing.T, tr transport) {
		f := newFake()
		run(t, f, dial(t, tr, f))
	})
}

// ---------------------------------------------------------------- reconnect

// Finding (reconnect; medium). A host that subscribes again for the same
// terminal while its earlier subscription has not yet died (a half-open
// substream, a host that forgot to cancel) does not get the batches: the
// hub hands them to the oldest subscriber that named the session.
func TestZZReviewBatchGoesToTheNewestOfferOfASession(t *testing.T) {
	each(t, func(t *testing.T, tr transport) {
		f := newFake()
		type hit struct {
			who string
			key string
		}
		hits := make(chan hit, 4)
		sub := func(who string) *Client {
			c := dial(t, tr, f)
			_, err := c.Subscribe(ctx5(t), SubscribeRequest{Terminals: []Terminal{{Session: "s1"}}}, func(e Event) {
				if e.Kind == EvBatch {
					hits <- hit{who, e.Batch.Key}
				}
			})
			if err != nil {
				t.Fatal(err)
			}
			return c
		}
		sub("old")
		waitFor(t, func() bool { return f.subCount() == 1 })
		c := sub("new")
		waitFor(t, func() bool { return f.subCount() == 2 })
		done := make(chan error, 1)
		go func() { _, err := f.HandOver(ctx5(t), "s1", "text"); done <- err }()
		var h hit
		select {
		case h = <-hits:
		case <-time.After(zzGuard):
			t.Fatal("no subscriber got the batch")
		}
		if err := c.Ack(ctx5(t), Ack{Key: h.key, Outcome: NotTyped}); err != nil {
			t.Fatal(err)
		}
		<-done
		if h.who != "new" {
			t.Fatalf("the batch went to the %s subscription of the session", h.who)
		}
	})
}

// ---------------------------------------------------------------- retries

// Finding (retry applied twice; high). Taken names only a session. A host
// whose Taken lost its reply sends it again; by then the editor has typed
// the next batch, and the retry releases that one too, so a third batch is
// typed on top of text nobody submitted. The request needs the batch it is
// about: the test sends the batch's key as "key" (as Ack and Batch name it),
// which the reviewed TakenRequest drops.
func TestZZReviewRetriedTakenDoesNotReleaseALaterBatch(t *testing.T) {
	each(t, func(t *testing.T, tr transport) {
		f := newFake()
		c := dial(t, tr, f)
		keys := make(chan string, 8)
		_, err := c.Subscribe(ctx5(t), SubscribeRequest{Terminals: []Terminal{{Session: "s1"}}}, func(e Event) {
			if e.Kind == EvBatch {
				keys <- e.Batch.Key
				go c.Ack(context.Background(), Ack{Key: e.Batch.Key, Outcome: Typed})
			}
		})
		if err != nil {
			t.Fatal(err)
		}
		route := TextRoute(f.Hub)
		waitFor(t, func() bool { return len(f.Hub.Terminals()) == 1 })
		if _, err := route.Send(ctx5(t), "s1", agentport.Prompt{Text: "one"}); err != nil {
			t.Fatal(err)
		}
		var taken TakenRequest
		raw, _ := json.Marshal(map[string]string{"session": "s1", "key": <-keys})
		if err := json.Unmarshal(raw, &taken); err != nil {
			t.Fatal(err)
		}
		if err := c.Taken(ctx5(t), taken); err != nil {
			t.Fatal(err)
		}
		if _, err := route.Send(ctx5(t), "s1", agentport.Prompt{Text: "two"}); err != nil {
			t.Fatalf("after Taken: %v", err)
		}
		// The reply to the first Taken was lost: the host says it again.
		if err := c.Taken(ctx5(t), taken); err != nil {
			t.Logf("retried Taken: %v", err) // an error is fine; releasing is not
		}
		if _, err := route.Send(ctx5(t), "s1", agentport.Prompt{Text: "three"}); !errors.Is(err, agentport.ErrBusy) {
			t.Fatalf("a retried Taken for batch one released batch two: the third batch was typed over it (err %v)", err)
		}
	})
}

// Finding (retry duplicates; medium). A Comment whose reply was lost cannot
// be retried safely: the request has nothing a second attempt could repeat
// to say "the same comment", and ui.Control.Comment adds a draft each time.
// Show has ID for this; Comment needs the like. The test only asks that the
// request can carry such a key ("id", as ShowRequest names it).
func TestZZReviewCommentRequestCanCarryARetryKey(t *testing.T) {
	var r CommentRequest
	if err := json.Unmarshal([]byte(`{"ref":{"path":"a.go","lines":{"from":1,"to":1}},"body":"x","id":"retry-1"}`), &r); err != nil {
		t.Fatal(err)
	}
	out, _ := json.Marshal(r)
	if !strings.Contains(string(out), "retry-1") {
		t.Fatalf("CommentRequest drops the caller's id (%s): a retry after a lost reply adds the comment twice", out)
	}
}

// ---------------------------------------------------------------- sessions

// Finding (wrong session; medium). Any request that names a session makes
// it "the one that asked last", known or not. A `dt open` from a terminal
// with a stale DT_SESSION leaves no terminal active, and sending turns
// ambiguous for a person who touched nothing.
func TestZZReviewUnknownSessionDoesNotUnseatTheActiveTerminal(t *testing.T) {
	h := NewHub(nil)
	for _, s := range []string{"s1", "s2"} {
		cancel, err := h.Subscribe(context.Background(), SubscribeRequest{Terminals: []Terminal{{Session: s}}}, func(Event) {})
		if err != nil {
			t.Fatal(err)
		}
		defer cancel()
	}
	active := func() string {
		var out []string
		for _, ti := range h.Terminals() {
			if ti.Active {
				out = append(out, ti.Session)
			}
		}
		return strings.Join(out, ",")
	}
	h.Asked(Origin{Session: "s1"})
	if got := active(); got != "s1" {
		t.Fatalf("active after s1 asked: %q", got)
	}
	h.Asked(Origin{Session: "closed-long-ago", Program: "dt open"})
	if got := active(); got != "s1" {
		t.Fatalf("a request from a session no host offers changed the active terminal from s1 to %q", got)
	}
}
