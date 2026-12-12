package wire

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"slices"
	"sync"
	"time"

	"github.com/somefunprojects/kaagaz/internal/safego"
)

// Hub is the editor side's half of Subscribe, Ack and Taken: the
// subscribers, the events they get, and batches handed to the terminals
// they offered. An Editor implementation embeds one and calls Publish when
// its state changes.
type Hub struct {
	mu        sync.Mutex
	state     func() []Event // the current state, replayed to a new subscriber
	subs      map[int]*hubSub
	starting  map[int]*hubSub // taking the state: what is published meanwhile waits in pending
	next      int
	acks      map[string]chan Ack
	asked     string            // the session of the most recent request that named one
	submitted map[string]bool   // per session: the last hand-over was submitted by the host
	handed    map[string]string // per session: the key of the last batch handed over
	onTaken   func(session string)
}

type hubSub struct {
	q       *evq
	terms   []Terminal
	pending []Event // while starting
}

// NewHub returns a hub. state, if set, returns the events that describe the
// current state; each new subscriber gets them first.
func NewHub(state func() []Event) *Hub {
	return &Hub{state: state, subs: map[int]*hubSub{}, starting: map[int]*hubSub{}, acks: map[string]chan Ack{}, submitted: map[string]bool{}, handed: map[string]string{}}
}

// SetState sets the function that returns the current state (see NewHub).
func (h *Hub) SetState(state func() []Event) {
	h.mu.Lock()
	h.state = state
	h.mu.Unlock()
}

// Subscribe implements Editor.Subscribe. The subscription ends when cancel
// is called or ctx ends. What is published while the state is taken
// follows the state: a change is in the state, after it, or both, never
// lost behind it.
func (h *Hub) Subscribe(ctx context.Context, r SubscribeRequest, fn func(Event)) (func(), error) {
	for _, t := range r.Terminals {
		if t.Session == "" {
			return nil, Errorf(CodeBadRequest, "a terminal needs a session id")
		}
	}
	q := newEvq()
	sub := &hubSub{q: q, terms: r.Terminals}
	h.mu.Lock()
	state := h.state
	n := h.next
	h.next++
	h.starting[n] = sub
	h.mu.Unlock()
	var events []Event
	if state != nil {
		events = state()
	}
	h.mu.Lock()
	delete(h.starting, n)
	for _, e := range append(events, sub.pending...) {
		q.push(e)
	}
	sub.pending = nil
	h.subs[n] = sub
	h.mu.Unlock()
	h.Asked(r.From)
	remove := func() {
		h.mu.Lock()
		delete(h.subs, n)
		h.mu.Unlock()
	}
	q.start("wire hub subscriber", fn, remove)
	stop := context.AfterFunc(ctx, func() {
		defer safego.Catch("wire: stopping a hub subscriber", logPanic)
		q.stop()
	})
	return func() {
		stop()
		remove()
		q.stop()
	}, nil
}

// Publish sends e to every subscriber.
func (h *Hub) Publish(e Event) {
	h.mu.Lock()
	for _, s := range h.starting {
		s.pending = append(s.pending, e)
	}
	var qs []*evq
	for _, s := range h.subs {
		qs = append(qs, s.q)
	}
	h.mu.Unlock()
	for _, q := range qs {
		q.push(e)
	}
}

// Asked records the session a request came from, if it named one that a
// subscriber offers: the active terminal is the one that asked last (when
// there are several). A session nobody offers (a stale KGZ_SESSION) changes
// nothing.
func (h *Hub) Asked(o Origin) {
	if o.Session == "" {
		return
	}
	h.mu.Lock()
	if h.offering(o.Session) != nil {
		h.asked = o.Session
	}
	h.mu.Unlock()
}

// offering is the newest live subscriber that offers session, or nil: a
// host that subscribed again (a reconnect while the old stream has not yet
// died) is the one that answers. h.mu is held.
func (h *Hub) offering(session string) *hubSub {
	for i := h.next - 1; i >= 0; i-- {
		s := h.subs[i]
		if s == nil {
			continue
		}
		for _, t := range s.terms {
			if t.Session == session {
				return s
			}
		}
	}
	return nil
}

// TerminalInfo is a terminal a subscriber offered, and whether it is the
// active one.
type TerminalInfo struct {
	Terminal
	Active bool
}

// Terminals lists the terminals live subscribers offered. With one, it is
// active; with several, the one whose session asked last is.
func (h *Hub) Terminals() []TerminalInfo {
	h.mu.Lock()
	defer h.mu.Unlock()
	var out []TerminalInfo
	seen := map[string]bool{}
	for i := h.next - 1; i >= 0; i-- { // the newest offer of a session describes it
		s := h.subs[i]
		if s == nil {
			continue
		}
		for _, t := range s.terms {
			if !seen[t.Session] {
				seen[t.Session] = true
				out = append(out, TerminalInfo{Terminal: t})
			}
		}
	}
	slices.Reverse(out)
	for i := range out {
		out[i].Active = len(out) == 1 || out[i].Session == h.asked
	}
	return out
}

// Ack implements Editor.Ack.
func (h *Hub) Ack(_ context.Context, a Ack) error {
	switch a.Outcome {
	case Typed, NotTyped, Partly:
	default:
		return Errorf(CodeBadRequest, "unknown outcome %q", a.Outcome)
	}
	h.mu.Lock()
	ch := h.acks[a.Key]
	delete(h.acks, a.Key)
	h.mu.Unlock()
	if ch == nil {
		return Errorf(CodeNotFound, "no batch is waiting for an answer under that key")
	}
	ch <- a
	return nil
}

// OnTaken sets what runs when a host says a session's last batch was taken.
func (h *Hub) OnTaken(fn func(session string)) {
	h.mu.Lock()
	h.onTaken = fn
	h.mu.Unlock()
}

// Taken implements Editor.Taken. With a key it is safe to retry: it
// releases the session only while that batch is the last handed to it.
func (h *Hub) Taken(_ context.Context, r TakenRequest) error {
	if r.Session == "" {
		return Errorf(CodeBadRequest, "taken: no session named")
	}
	h.mu.Lock()
	fn := h.onTaken
	last := h.handed[r.Session]
	h.mu.Unlock()
	if r.Key != "" && r.Key != last {
		return Errorf(CodeNotFound, "taken: that batch is not the last one handed to the session; nothing released")
	}
	if fn != nil {
		fn(r.Session)
	}
	return nil
}

// Submitted reports whether the host pressed enter after the last batch
// typed into session.
func (h *Hub) Submitted(session string) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.submitted[session]
}

// HandOverWait bounds how long HandOver waits for the host's Ack when ctx
// has no deadline of its own.
var HandOverWait = 30 * time.Second

// Errors of HandOver: what is known of the text.
var (
	// ErrNoTerminal: no subscriber offers that session; nothing was typed.
	ErrNoTerminal = &Error{Code: CodeNotFound, Msg: "no host offers a terminal for that session"}
	// ErrUnanswered: the batch went to the host and no answer came (the
	// host went away, or the wait ran out); it may have been typed.
	ErrUnanswered = &Error{Code: CodeClosed, Msg: "the host did not answer: the text may or may not have been typed"}
)

// HandOver gives text to the subscriber that offered session, as an EvBatch,
// and waits for its Ack. The error is ErrNoTerminal (nothing typed) or
// ErrUnanswered (unknown); otherwise the Ack says what the host did.
func (h *Hub) HandOver(ctx context.Context, session, text string) (Ack, error) {
	key := newKey()
	ch := make(chan Ack, 1)
	h.mu.Lock()
	target := h.offering(session)
	if target == nil {
		h.mu.Unlock()
		return Ack{}, ErrNoTerminal
	}
	h.acks[key] = ch
	h.handed[session] = key
	h.mu.Unlock()
	defer func() {
		h.mu.Lock()
		delete(h.acks, key)
		h.mu.Unlock()
	}()
	if !target.q.push(Event{Kind: EvBatch, Batch: &Batch{Key: key, Session: session, Text: text}}) {
		return Ack{}, ErrNoTerminal // the queue was closed before the batch entered it
	}
	if _, ok := ctx.Deadline(); !ok {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, HandOverWait)
		defer cancel()
	}
	select {
	case a := <-ch:
		if a.Outcome == Typed {
			h.mu.Lock()
			h.submitted[session] = a.Submitted
			h.mu.Unlock()
		}
		return a, nil
	case <-target.q.done():
		return Ack{}, ErrUnanswered
	case <-ctx.Done():
		return Ack{}, fmt.Errorf("%w (%v)", ErrUnanswered, ctx.Err())
	}
}

func newKey() string {
	var b [12]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}
