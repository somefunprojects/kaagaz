package embed

import (
	"context"
	"fmt"
	"runtime/debug"
	"slices"
	"sync"

	"github.com/somefunprojects/kaagaz/agentport"
	"github.com/somefunprojects/kaagaz/comments"
	"github.com/somefunprojects/kaagaz/internal/display"
	"github.com/somefunprojects/kaagaz/internal/safego"
)

// Batch is one sealed set of comments on its way to the agent.
type Batch struct {
	ID  string // the batch's key; the same batch sent again has the same ID
	Seq int    // 1, 2, ... in sealing order
	// Text is the batch rendered for an agent (agentport.Render, the one
	// format every route sends): type it or send it as it is. It names
	// every file, line and quote, relative to Options.AgentRoot.
	Text  string
	Items []Item
}

// Item is one comment in a batch.
type Item struct {
	Comment string
	Path    string // workspace-relative, slash-separated
	Lines   Lines  // where the commented text is at sealing (else as commented)
	Quote   string // the commented text (its head, if it was long)
	Body    string
	Status  string // comments.AnchorStatus ("current", "changed", "changed-since"...), StatusRemoved or StatusDiscarded
	// Base and BaseID are set with StatusRemoved: Path, Lines and Quote are
	// then of that base, as Text's side="removed", base and base_id say.
	Base, BaseID string
}

// StatusRemoved is Item.Status of a comment on lines the change removed.
const StatusRemoved = "removed"

// StatusDiscarded is Item.Status of a comment the person deleted while its
// batch waited, as Text's discarded_since says: no words, not to act on.
const StatusDiscarded = "discarded"

// Reach is how far the host got with a batch (R26). Claim no more than the
// route can know.
type Reach uint8

const (
	// HandedOver: given to something that cannot report arrival (typed
	// into a terminal and entered, sent to a pipe). Final: the batch is
	// never "delivered" and no answer comes back. The next batch follows
	// as soon as there is one: a route that cannot take it yet answers
	// ErrBusy and calls Ready when it can.
	HandedOver Reach = iota + 1
	// Queued: the host holds it for the session; the agent's turn on it
	// has not begun. Report the turn with Turn (or Ready once the session
	// is idle), or the batch stays queued.
	Queued
	// Started: the agent's turn on it began. Report its end with Turn
	// (or Ready once the session is idle).
	Started
	// HandedOverWait: HandedOver, and the next batch must not follow
	// until the person has taken this one (text left in a terminal's line,
	// put on the clipboard): it waits until the host calls Ready.
	HandedOverWait
)

// Turn is how far the agent's turn on a batch the host answered Queued or
// Started has gone, as the host learns it (Editor.Turn).
type Turn uint8

const (
	TurnStarted Turn = iota + 1 // the agent began working on it
	TurnDone                    // the turn ended normally
	TurnFailed                  // the turn ended without doing it (refused, error, cancelled)
	TurnLost                    // the host lost track of it: how far it got is unknown
)

// Errors Deliver returns, and what each means. Any other error means the
// agent may or may not have the batch: it is shown UNCERTAIN and only the
// human sends it again. Wrap the reason in the error: it is kept, shown and
// handed back (Editor.BatchErr, Event.Err of EvDelivery), never replaced by
// the sentinel alone.
var (
	// ErrNotSent: definitely not delivered (no session, link down). The
	// batch is held and goes again after Ready. It is agentport's
	// ErrDisconnected, so errors.Is finds either; the cause is what the host
	// wraps around it (fmt.Errorf("%w: pty 2 is gone", ErrNotSent)): State.Last
	// .Detail says it and Editor.BatchErr returns the chain.
	ErrNotSent = agentport.ErrDisconnected
	// ErrBusy: the session cannot take it now; held until Ready.
	ErrBusy = agentport.ErrBusy
	// ErrRefused: refused for good.
	ErrRefused = agentport.ErrRejected
)

// hostSession is the one session the host's Deliver stands for.
const hostSession agentport.SessionID = "host"

// hostPort is the agentport.Port over Options.Deliver: the workspace's
// outbox sends through it, so delivery states, holding, uncertainty and
// at-most-once are the outbox's, the same on every route.
type hostPort struct {
	e      *Editor
	mu     sync.Mutex
	subs   map[int]func(agentport.Event)
	next   int
	closed bool
	// What this port knows of each batch it delivered, moved only by step.
	batch map[string]bstate
	// A turn's end the host reported while Deliver was still running, sent
	// once Deliver has returned Queued or Started.
	early map[string]agentport.Event
	emit  sync.Mutex // events go out one at a time, in order
	// delivering is held while a host's Deliver runs, also one the port
	// stopped waiting for (Send at ctx's end): the next waits for it, so
	// Deliver runs one batch at a time whatever happened.
	delivering chan struct{}
}

func newHostPort(e *Editor) *hostPort {
	return &hostPort{e: e, subs: map[int]func(agentport.Event){},
		batch: map[string]bstate{}, early: map[string]agentport.Event{}, delivering: make(chan struct{}, 1)}
}

// ---------------------------------------------------------------- a batch's states

// bstate is what the port knows of one batch. Three reports move a batch
// (Deliver returning, Turn, Ready); they come from different goroutines in
// any order. step is the only place a state changes, and the table below
// is every move it allows: each goes forward, so no ordering of the
// reports can take a batch back, end its turn twice, or end it as done
// after the host said it failed or was lost.
type bstate uint8

const (
	bsNone         bstate = iota // not known here (never delivered by this run, or Deliver failed)
	bsSending                    // Deliver is running
	bsSendingStart               // Deliver is running; the host already said the turn began
	bsSendingEnd                 // Deliver is running; the host already said the turn ended (hostPort.early)
	bsQueued                     // answered Queued; the turn has not begun
	bsStarted                    // answered Started, or Queued and then the turn began
	bsEnded                      // the turn ended (Turn, or Ready): final
	bsHanded                     // answered HandedOver: final
	bsWaiting                    // answered HandedOverWait: waits for Ready
	bsTaken                      // HandedOverWait, then Ready: final
)

// bevent is a report about a batch.
type bevent uint8

const (
	beDeliver   bevent = iota + 1 // Deliver is called (again, for a batch held or sent again)
	beQueued                      // Deliver returned Queued
	beStarted                     // Deliver returned Started
	beHanded                      // Deliver returned HandedOver
	beWait                        // Deliver returned HandedOverWait
	beError                       // Deliver returned an error: the outbox judges it
	beTurnStart                   // Turn(TurnStarted)
	beTurnEnd                     // Turn(TurnDone, TurnFailed or TurnLost)
	beReady                       // Ready: the session is idle
)

// bact is what a move sends to the outbox.
type bact uint8

const (
	baNone       bact = iota
	baReport          // the host's turn report, as it came
	baEarlyStart      // the turn's start, reported while Deliver ran
	baEarlyEnd        // the turn's end, reported while Deliver ran (hostPort.early)
	baKeep            // nothing yet: keep the turn's end until Deliver returns
	baIdleEnd         // the turn ended normally: the host said the session is idle
	baTaken           // EvTaken: the hand-over was taken
)

type move struct {
	to  bstate
	act bact
}

// moves is every allowed transition. A pair not listed leaves the batch as
// it is and sends nothing; that is how a report that does not fit is
// ignored: a turn report on a hand-over, a second end, a start after the
// end, and Ready while Deliver runs (the session was idle before it had
// the batch, which says nothing of its turn).
var moves = map[bstate]map[bevent]move{
	bsNone: {
		beDeliver: {bsSending, baNone},
		// A batch of an earlier run (the Book kept it Queued): the outbox
		// knows it, or counts the report and drops it.
		beTurnStart: {bsNone, baReport},
		beTurnEnd:   {bsNone, baReport},
	},
	bsSending: {
		beQueued:    {bsQueued, baNone},
		beStarted:   {bsStarted, baNone},
		beHanded:    {bsHanded, baTaken},
		beWait:      {bsWaiting, baNone},
		beError:     {bsNone, baNone},
		beTurnStart: {bsSendingStart, baNone},
		beTurnEnd:   {bsSendingEnd, baKeep},
	},
	bsSendingStart: {
		beQueued:  {bsStarted, baEarlyStart},
		beStarted: {bsStarted, baNone},
		beHanded:  {bsHanded, baTaken},
		beWait:    {bsWaiting, baNone},
		beError:   {bsNone, baEarlyStart}, // as if reported after: the outbox judges it
		beTurnEnd: {bsSendingEnd, baKeep},
	},
	bsSendingEnd: {
		beQueued:  {bsEnded, baEarlyEnd},
		beStarted: {bsEnded, baEarlyEnd},
		beHanded:  {bsHanded, baTaken},
		beWait:    {bsWaiting, baNone},
		beError:   {bsNone, baEarlyEnd}, // as if reported after: the outbox judges it
	},
	bsQueued: {
		beTurnStart: {bsStarted, baReport},
		beTurnEnd:   {bsEnded, baReport},
		beReady:     {bsEnded, baIdleEnd},
	},
	bsStarted: {
		beTurnEnd: {bsEnded, baReport},
		beReady:   {bsEnded, baIdleEnd},
	},
	bsWaiting: {
		beReady: {bsTaken, baTaken},
	},
	// Final states: only the batch going out again (sent again by the
	// human) starts it over.
	bsEnded:  {beDeliver: {bsSending, baNone}},
	bsHanded: {beDeliver: {bsSending, baNone}},
	bsTaken:  {beDeliver: {bsSending, baNone}},
}

// step is the table's lookup.
func step(s bstate, ev bevent) move {
	if m, ok := moves[s][ev]; ok {
		return m
	}
	return move{to: s}
}

// apply moves batch id by ev (rep: the turn report it carries) and returns
// what to send, in order. p.mu held.
func (p *hostPort) apply(id string, ev bevent, rep agentport.Event) []agentport.Event {
	m := step(p.batch[id], ev)
	if m.to == bsNone {
		delete(p.batch, id)
	} else {
		p.batch[id] = m.to
	}
	var out []agentport.Event
	switch m.act {
	case baReport:
		out = []agentport.Event{rep}
	case baKeep:
		p.early[id] = rep
	case baEarlyStart:
		out = []agentport.Event{{Kind: agentport.EvTurnStart, Key: id}}
	case baEarlyEnd:
		out = []agentport.Event{p.early[id]}
	case baIdleEnd:
		out = []agentport.Event{{Kind: agentport.EvTurnEnd, Key: id, Stop: agentport.StopEndTurn,
			Detail: "the host reported the session idle"}}
	case baTaken:
		out = []agentport.Event{{Kind: agentport.EvTaken, Key: id}}
	}
	if m.to != bsSendingEnd {
		delete(p.early, id)
	}
	return out
}

func (p *hostPort) info() agentport.SessionInfo {
	root := p.e.opts.AgentRoot
	if root == "" {
		root = p.e.realRoot()
	}
	return agentport.SessionInfo{
		ID: hostSession, Title: cmpOr(p.e.opts.SessionTitle, "the agent session"), Agent: "host",
		Root: root, State: agentport.StateIdle, Active: true,
		// The host decides; one that cannot take a batch now says ErrBusy.
		Caps: agentport.Caps{Queue: true},
	}
}

// Sessions implements agentport.Port.
func (p *hostPort) Sessions(context.Context) ([]agentport.SessionInfo, error) {
	if p.e.opts.Deliver == nil {
		return nil, nil // nowhere to send: the editor says "no session"
	}
	return []agentport.SessionInfo{p.info()}, nil
}

// Send implements agentport.Port: one call of Deliver.
func (p *hostPort) Send(ctx context.Context, id agentport.SessionID, pr agentport.Prompt) (agentport.Acceptance, error) {
	deliver := p.e.opts.Deliver
	if id != hostSession || deliver == nil {
		return agentport.Acceptance{}, agentport.ErrNoSession
	}
	p.mu.Lock()
	closed := p.closed || p.e.closing.Load()
	if !closed {
		p.apply(pr.Key, beDeliver, agentport.Event{})
	}
	p.mu.Unlock()
	if closed {
		return agentport.Acceptance{}, fmt.Errorf("%w: the editor is closing", agentport.ErrDisconnected)
	}
	b := Batch{ID: pr.Key, Text: pr.Text}
	if bt, ok := p.e.bk().Batch(comments.BatchID(pr.Key)); ok {
		b.Seq = bt.Seq
	}
	for _, it := range pr.Items { // what Text was rendered from
		x := Item{Comment: string(it.Comment), Path: it.Path, Quote: it.Anchor.Quote, Body: it.Body, Status: string(it.Status)}
		l := it.Now
		if it.Base != nil {
			l, x.Status, x.Base, x.BaseID = it.Anchor.Lines, StatusRemoved, it.Base.Label, it.Base.Base
		} else if l.First == 0 {
			l = it.Anchor.Lines
		}
		x.Lines = Lines{From: l.First, To: l.Last}
		if it.Since != nil && it.Since.Gone {
			x.Status, x.Body = StatusDiscarded, ""
		}
		b.Items = append(b.Items, x)
	}
	reach, err := p.deliverWithin(ctx, deliver, b)
	ev := beError
	switch {
	case err != nil:
	case reach == Started:
		ev = beStarted
	case reach == Queued:
		ev = beQueued
	case reach == HandedOver:
		ev = beHanded
	default: // HandedOverWait, or a Reach the host did not set: claim the least, hold the next until Ready
		ev = beWait
	}
	p.mu.Lock()
	out := p.apply(b.ID, ev, agentport.Event{})
	p.mu.Unlock()
	// The outbox applies an event sent during Send after Send's result
	// (agentport.Outbox): a turn reported early, or the EvTaken of a
	// hand-over that need not wait, lands on the batch as it now stands.
	for _, x := range out {
		p.emitAll(x)
	}
	switch ev {
	case beError:
		return agentport.Acceptance{}, err
	case beStarted, beQueued:
		return agentport.Acceptance{Queued: ev == beQueued}, nil
	}
	return agentport.Acceptance{HandedOver: true, Detail: "handed to " + cmpOr(p.e.opts.SessionTitle, "the host")}, nil
}

// deliverWithin calls the host's Deliver and waits for it until ctx is
// done (Close, or the outbox's bound), not longer (agentport.Port: Send
// returns soon after ctx is done). A Deliver still running then may have
// got the batch out: the answer is ErrUncertain, the outbox records it so
// in the Book, and the result Deliver returns later is dropped. So Close's
// work, Done and the release of StateDir and the Book never wait for a
// host's Deliver (R105). One Deliver at a time all the same: the next
// waits for one still running, as long as its own ctx allows (not sent).
func (p *hostPort) deliverWithin(ctx context.Context, deliver func(context.Context, Batch) (Reach, error), b Batch) (Reach, error) {
	select {
	case p.delivering <- struct{}{}:
	case <-ctx.Done():
		return 0, fmt.Errorf("%w: the host's Deliver of an earlier batch has not returned", agentport.ErrDisconnected)
	}
	if err := p.closedErr(ctx); err != nil {
		<-p.delivering
		return 0, err
	}
	type answer struct {
		reach Reach
		err   error
	}
	got := make(chan answer, 1)
	safego.Go("embed: the host's Deliver", p.e.panicked, func() { // R100: no bare goroutine
		defer func() { <-p.delivering }()
		if err := p.closedErr(ctx); err != nil {
			got <- answer{0, err}
			return
		}
		r, err := callDeliver(ctx, deliver, b)
		got <- answer{r, err}
	})
	select {
	case a := <-got:
		return a.reach, a.err
	case <-ctx.Done():
		select {
		case a := <-got: // it answered as ctx ended
			return a.reach, a.err
		default:
		}
		return 0, fmt.Errorf("%w: the host's Deliver had not returned when the editor stopped waiting (%v); its answer will be dropped", agentport.ErrUncertain, context.Cause(ctx))
	}
}

// closedErr reports why Deliver must not start (Close decided, or ctx ended).
func (p *hostPort) closedErr(ctx context.Context) error {
	p.mu.Lock()
	closed := p.closed || p.e.closing.Load()
	p.mu.Unlock()
	if closed {
		return fmt.Errorf("%w: the editor is closing", agentport.ErrDisconnected)
	}
	if ctx.Err() != nil {
		return fmt.Errorf("%w: %v", agentport.ErrDisconnected, context.Cause(ctx))
	}
	return nil
}

// callDeliver calls the host's Deliver; a panic is an error.
func callDeliver(ctx context.Context, deliver func(context.Context, Batch) (Reach, error), b Batch) (reach Reach, err error) {
	defer func() {
		if r := recover(); r != nil {
			display.Logf("embed: Deliver panicked: %v\n%s", r, display.Lines(debug.Stack()))
			// It may have got the batch out before it panicked.
			if pe, ok := r.(error); ok { // errors.As reaches the host's own error
				reach, err = 0, fmt.Errorf("%w: the host's Deliver panicked: %w", agentport.ErrUncertain, pe)
				return
			}
			reach, err = 0, fmt.Errorf("%w: the host's Deliver panicked: %v", agentport.ErrUncertain, r)
		}
	}()
	return deliver(ctx, b)
}

// Subscribe implements agentport.Port: EvSession, turn events and EvTaken.
func (p *hostPort) Subscribe(id agentport.SessionID, fn func(agentport.Event)) (func(), error) {
	if id != hostSession || p.e.opts.Deliver == nil {
		return nil, agentport.ErrNoSession
	}
	p.emit.Lock()
	defer p.emit.Unlock()
	p.mu.Lock()
	n := p.next
	p.next++
	p.subs[n] = fn
	p.mu.Unlock()
	fn(agentport.Event{Kind: agentport.EvSession, Session: p.info()})
	return func() {
		p.mu.Lock()
		delete(p.subs, n)
		p.mu.Unlock()
	}, nil
}

// ready reports the session idle again: every batch the table moves on
// Ready (a turn not ended: done; a hand-over waiting: taken) moves, and
// held batches go out.
func (p *hostPort) ready() {
	p.mu.Lock()
	ids := make([]string, 0, len(p.batch))
	for id := range p.batch {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	var out []agentport.Event
	for _, id := range ids {
		out = append(out, p.apply(id, beReady, agentport.Event{})...)
	}
	p.mu.Unlock()
	for _, ev := range out {
		p.emitAll(ev)
	}
	// Hand-overs made before this run (the Book says not taken; their keys
	// are not known here) are taken by the keyless event.
	p.emitAll(agentport.Event{Kind: agentport.EvTaken})
	p.emitAll(agentport.Event{Kind: agentport.EvSession, Session: p.info()})
}

// turn reports the agent's turn on batch id.
func (p *hostPort) turn(id string, t Turn, detail string) {
	rep := agentport.Event{Kind: agentport.EvTurnEnd, Key: id, Detail: detail}
	ev := beTurnEnd
	switch t {
	case TurnStarted:
		rep, ev = agentport.Event{Kind: agentport.EvTurnStart, Key: id}, beTurnStart
	case TurnDone:
		rep.Stop = agentport.StopEndTurn
	case TurnFailed:
		rep.Stop = agentport.StopError
	default:
		rep.Stop = agentport.StopLost
	}
	p.mu.Lock()
	out := p.apply(id, ev, rep)
	p.mu.Unlock()
	for _, x := range out {
		p.emitAll(x)
	}
}

// emitAll gives ev to every subscriber, in order with every other event.
func (p *hostPort) emitAll(ev agentport.Event) {
	p.emit.Lock()
	defer p.emit.Unlock()
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return
	}
	var fns []func(agentport.Event)
	for i := range p.next {
		if fn := p.subs[i]; fn != nil {
			fns = append(fns, fn)
		}
	}
	p.mu.Unlock()
	for _, fn := range fns {
		fn(ev)
	}
}

func (p *hostPort) close() {
	p.mu.Lock()
	p.closed = true
	p.mu.Unlock()
}
