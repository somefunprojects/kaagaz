package agentport

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"runtime"
	"runtime/debug"
	"slices"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/somefunprojects/kaagaz/comments"
	"github.com/somefunprojects/kaagaz/internal/display"
	"github.com/somefunprojects/kaagaz/internal/safego"
)

// Sink is where the Outbox keeps what happens to a batch, and where it
// reads what it must know after a restart. *comments.Book implements it. A
// Sink must not call the Outbox.
type Sink interface {
	// Batches lists every batch; the Outbox adopts those that are bound to
	// a session and not final.
	Batches() []comments.Batch
	// BatchNow returns a batch with its items as they stand now.
	BatchNow(comments.BatchID) (comments.Batch, error)
	SetDelivery(comments.BatchID, comments.DeliveryUpdate) error
	RetryDelivery(comments.BatchID) error
	SettleDelivery(comments.BatchID, comments.DeliveryState, string) error
	ReportOutcome(comments.BatchID, comments.ID, comments.Outcome, string) error
}

// Delivery is what the user sees about one batch.
type Delivery struct {
	Batch   comments.BatchID
	Session SessionID
	// Route is the way the batch goes (RouteOf its session): fixed with
	// the session, shown with the state. Empty for a session of a bare Port.
	Route Route
	State comments.DeliveryState
	// Detail says why, for display: "agent is working", "waiting on a
	// question", ...; when the Port's Send said no, it also names what the
	// Port said ("disconnected: pipe closed").
	Detail string
	// Cause is the error the Port's Send (or Subscribe) returned that left
	// the batch Held, Rejected or Uncertain, as it came: errors.Is finds its
	// sentinel (ErrBusy, ErrDisconnected, ErrRejected, ErrUncertain, ...) and
	// errors.Unwrap / errors.As reach what the Port wrapped. nil when the
	// state has no such error (a held batch waiting behind another, a
	// session that says it is busy). It is not kept across a restart: the
	// Detail text is.
	Cause error
	// Ignored counts turn ends and answers for this batch that changed
	// nothing: duplicates, answers for comments not in it, answers the
	// Sink refused.
	Ignored int
	// RecordErr is the Sink's error if it could not record State. The
	// Outbox still reports the truth here.
	RecordErr error
}

// OutboxOptions configures an Outbox.
type OutboxOptions struct {
	// OnPanic is the owner's report of a panic on one of the outbox's
	// goroutines (R100: an embedded editor's host is told). nil:
	// safego.Unowned.
	OnPanic func(what string, r any, stack []byte)
	// OnChange is called after each change of a Delivery, in order, from a
	// goroutine of its own that holds no lock: it may call any method of
	// the Outbox, Close and Flush included. Close waits until every change
	// made before it has been through OnChange (unless Close is called from
	// OnChange itself: then the rest follow after that call returns).
	OnChange func(Delivery)
	// Silence is how long a session the Outbox has started to subscribe
	// to may say nothing, after a restart, before a batch the agent had
	// (Queued, Delivered) becomes Uncertain: its turn can no longer be
	// followed. The time counts from the start of the Subscribe call, so a
	// Subscribe that never returns is silence too. Zero means
	// DefaultSilence; a negative value turns the timer off, leaving Kick as
	// the only way out.
	Silence time.Duration
	// CallTimeout bounds each Port call that takes a context (Send): its
	// context is cancelled after it. Zero means
	// DefaultCallTimeout.
	CallTimeout time.Duration
}

// DefaultSilence is OutboxOptions.Silence when it is zero. A session that
// is there answers a subscription at once (EvSession); ten seconds is long
// enough for a slow harness and short enough that a vanished session does
// not read as "agent working" for long. The timer looks every quarter of
// it, so the batch turns Uncertain between 10 and 12.5 s after the Outbox
// started to subscribe.
const DefaultSilence = 10 * time.Second

// DefaultCallTimeout is OutboxOptions.CallTimeout when it is zero. Send
// returns once the agent side has the prompt, not at the end of the turn,
// so a call that takes longer is stuck; the batch then becomes Uncertain
// (the agent may or may not have it), as for any context error.
const DefaultCallTimeout = 30 * time.Second

const tailBytes = 64 << 10 // of an agent's message kept for ParseReplies

type entry struct {
	id      comments.BatchID
	ids     map[comments.ID]bool
	session SessionID
	d       Delivery
	tail    string
	skip    bool // not sendable until something changes (new session state, Kick, Retry)
	// own: this Outbox's Send started the batch's turn directly (accepted,
	// not queued). Only then can an event without a key be its.
	own bool
	// adopted: taken over from the Sink when this Outbox started.
	adopted bool
	// ask: inquire should look at it (uncertain, or adopted while the
	// agent had it).
	ask bool
	// elsewhere: another Outbox over the same Sink won the claim to send
	// it (Held -> Sending). This one shows what the Sink said then and
	// does nothing more with it.
	elsewhere bool
	// unwritten: the batch's moves (and outcomes) the Sink could not
	// write (comments.ErrNotWritten), oldest first. The Outbox's record
	// (d) is the truth; resync writes them, in order, once the Sink can.
	// While there are any, a new move waits behind them.
	unwritten []func() error
	// claimUnwritten: Held -> Sending could not be written; the claim is
	// made again once the Sink writes (resync), not only on Kick.
	claimUnwritten bool
}

type session struct {
	id          SessionID
	info        SessionInfo
	known       bool // an EvSession has arrived
	subscribed  bool
	subscribing bool      // a Subscribe call is in flight
	subAt       time.Time // when the Subscribe call started
	subErr      error
	cancel      func()
	queue       []*entry // not final, in the order they are to be sent
	// calls counts Port calls in flight for the session (at most one:
	// nothing else is started for a session while one is). Its events wait
	// in held meanwhile, so that they are seen after the call's result,
	// as when the worker made the call itself.
	calls int
	held  []sessionEvent
	// untaken: the session's HandedOver batches no human has said were
	// taken (comments.Batch.Taken), true for those adopted from the Sink.
	// While there is one the session's next batch waits, after a restart
	// too: the Sink's record, not the Port's memory, is the gate.
	untaken map[comments.BatchID]bool
}

type sessionEvent struct {
	id SessionID
	ev Event
}

// Outbox delivers sealed batches to sessions of one Port, holding each until
// its session can take it. See the package documentation for what it
// promises. Its methods are safe for concurrent use, never wait for the
// Port, and may be called from OnChange.
type Outbox struct {
	port Port
	sink Sink
	opts OutboxOptions
	now  func() time.Time // the silence timer's clock (silenceClock)

	ctx     context.Context
	cancel  context.CancelFunc
	done    chan struct{} // the worker has stopped
	closing sync.Once

	mu       sync.Mutex
	cond     *sync.Cond // wakes the worker
	entries  map[comments.BatchID]*entry
	order    []*entry
	sessions map[SessionID]*session
	events   []sessionEvent
	dirty    bool
	busy     bool
	closed   bool
	dropped  int
	waiters  []chan struct{}
	// cur is the batch the worker is working on, for a panic to name.
	cur *entry
	// fault is the first panic recovered on the Outbox's goroutines.
	fault error
	// results are what returned Port calls left for the worker to apply,
	// in the order they returned. inflight counts the calls not yet
	// returned; waited those of them that Close waits for (the ones with
	// a context, which Close cancels).
	results  []func()
	inflight int
	waited   int
	// takenUnwritten: hand-overs the human said were taken whose record
	// the Sink could not write. The release stands (taken); resync writes
	// the word once the Sink can, and the human is not asked again.
	takenUnwritten map[comments.BatchID]bool
	tdone          chan struct{} // the silence timer has stopped

	nmu     sync.Mutex
	ncond   *sync.Cond // wakes the notifier
	changes []Delivery
	nclosed bool
	ndone   chan struct{} // the notifier has stopped
	nid     atomic.Uint64 // the notifier's goroutine id

}

// sendGater is a Sink that can say, at this moment, whether another batch
// holds a batch's session (*comments.Book: SendGate). Its Held -> Sending
// applies the same gate in the same step as the claim.
type sendGater interface {
	SendGate(comments.BatchID) error
}

// sendChecker is a Sink that checks a batch against the files as it goes
// out. It only reads, and fails nothing: it is on the send's goroutine.
type sendChecker interface {
	AtSend(context.Context, comments.Batch) comments.Batch
}

// NewOutbox returns an Outbox over port that records into sink, and starts
// its goroutines. Close stops it.
//
// It first adopts what the sink already holds: every batch that is bound to
// a session and not final, in the order they were first handed over
// (comments.Batch.Order), each in the state the sink recorded. So after a
// restart held batches are still held behind the ones before them, an
// uncertain batch still blocks its session until a human decides (Retry,
// Abandon) or the Port settles it, and nothing is sent that an earlier
// Outbox had not already been asked to send. A batch the agent had when the
// editor stopped (Queued, Delivered) becomes Uncertain once its session is
// heard from, because its turn can no longer be followed.
// report is the owner's report of a panic (OutboxOptions.OnPanic).
func (o *Outbox) report(what string, r any, stack []byte) {
	if fn := o.opts.OnPanic; fn != nil {
		fn(what, r, stack)
		return
	}
	safego.Unowned(what, r, stack)
}

func NewOutbox(port Port, sink Sink, opts OutboxOptions) *Outbox {
	o := &Outbox{port: port, sink: sink, opts: opts,
		done:           make(chan struct{}),
		tdone:          make(chan struct{}),
		ndone:          make(chan struct{}),
		entries:        map[comments.BatchID]*entry{},
		sessions:       map[SessionID]*session{},
		takenUnwritten: map[comments.BatchID]bool{}}
	o.cond = sync.NewCond(&o.mu)
	o.ncond = sync.NewCond(&o.nmu)
	o.ctx, o.cancel = context.WithCancel(context.Background())

	var adopt []comments.Batch
	for _, b := range sink.Batches() {
		switch {
		case b.Target == "":
		case b.Delivery == comments.HandedOver && !b.Taken:
			o.session(SessionID(b.Target)).untaken[b.ID] = true
			o.dirty = true
		case b.Delivery != comments.Sealed && !b.Delivery.Final():
			adopt = append(adopt, b)
		}
	}
	sort.SliceStable(adopt, func(i, j int) bool { return adopt[i].Order < adopt[j].Order })
	for _, b := range adopt {
		e := o.add(b, SessionID(b.Target), b.Delivery, b.Detail)
		e.adopted = true
		e.ask = b.Delivery != comments.Held
	}
	o.dirty = o.dirty || len(adopt) > 0
	d := cmp.Or(opts.Silence, DefaultSilence)
	o.now = time.Now
	var tick <-chan time.Time
	var stopTick func()
	if d > 0 {
		o.now, tick, stopTick = silenceClock(max(d/4, time.Millisecond))
	}
	safego.Go("agentport outbox worker", o.report, o.run)
	safego.Go("agentport outbox notifier", o.report, o.notifier)
	if d > 0 {
		safego.Go("agentport outbox silence timer", o.report, func() {
			defer close(o.tdone)
			defer stopTick()
			o.watchSilence(d, tick)
		})
	} else {
		close(o.tdone)
	}
	return o
}

// keep records err, a recovered panic, for Fault (the first one) and
// writes it to the log with its stack: the editor's line for a Fault says
// "see the terminal", and every panic the Outbox recovers is there. o.mu is
// held.
func (o *Outbox) keep(err error) {
	if o.fault == nil {
		o.fault = err
	}
	logPanic(err)
}

// logPanic writes a recovered panic to the log; other errors are not
// written.
func logPanic(err error) {
	var pe *safego.Error
	if errors.As(err, &pe) {
		display.Logf("agentport: internal error in %s: %v\n%s", pe.What, pe.Val, display.Lines(pe.Stack))
	}
}

// guard is safego.Call for a Port call: a panic in it becomes its error,
// and is logged.
func guard(what string, fn func() error) error {
	err := safego.Call(what, fn)
	logPanic(err)
	return err
}

// Fault returns the first internal error (a recovered panic) on the
// Outbox's own goroutines, or nil. A panic never ends the process: the
// batch it was working on becomes Uncertain with the error in its Detail
// (a Held one stays Held and is skipped until Kick), and the Outbox goes on.
// A panic in OnChange is recorded here only. Every recovered panic is also
// written to the log with its stack (the terminal the editor points to).
func (o *Outbox) Fault() error {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.fault
}

// add makes the entry of a batch. o.mu is held (or the Outbox is not yet
// shared).
func (o *Outbox) add(b comments.Batch, to SessionID, st comments.DeliveryState, detail string) *entry {
	e := &entry{id: b.ID, ids: map[comments.ID]bool{}, session: to,
		d: Delivery{Batch: b.ID, Session: to, Route: RouteOf(to), State: st, Detail: detail}}
	for _, it := range b.Items {
		e.ids[it.Comment] = true
	}
	o.entries[b.ID] = e
	o.order = append(o.order, e)
	s := o.session(to)
	s.queue = append(s.queue, e)
	return e
}

// session returns the record of a session, made if new. o.mu is held (or
// the Outbox is not yet shared).
func (o *Outbox) session(id SessionID) *session {
	s := o.sessions[id]
	if s == nil {
		s = &session{id: id, untaken: map[comments.BatchID]bool{}}
		o.sessions[id] = s
	}
	return s
}

// Send queues a sealed batch for the session. It is the one action behind
// the Send button: it returns at once, and the batch is handed to the agent
// when, and only when, the session can take it without being interrupted.
//
// Only b.ID is used; what is sent is read from the Sink when it is sent. The
// batch must be Sealed or Held in the Sink, and bound to no other session:
// a batch once given to a session is refused for another (comments.ErrBound),
// by this Outbox and by any later one. A batch the Outbox already has
// returns ErrAlreadyQueued (if it is Uncertain, also comments.ErrTransition:
// use Retry or Abandon).
func (o *Outbox) Send(b comments.Batch, to SessionID) error {
	if to == "" {
		return ErrNoSession
	}
	if b.ID == "" {
		return fmt.Errorf("agentport: empty batch")
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.closed {
		return ErrClosed
	}
	if e := o.entries[b.ID]; e != nil {
		switch {
		case e.session != to:
			return fmt.Errorf("%w: %s is for %q", comments.ErrBound, b.ID, e.session)
		case e.d.State == comments.Uncertain:
			return fmt.Errorf("%w: %w: %s is uncertain; Retry or Abandon it", ErrAlreadyQueued, comments.ErrTransition, b.ID)
		}
		return ErrAlreadyQueued
	}
	detail := "waiting to send"
	if err := o.sink.SetDelivery(b.ID, comments.DeliveryUpdate{State: comments.Held, Target: string(to), Detail: detail}); err != nil {
		return err
	}
	stored, err := o.sink.BatchNow(b.ID)
	if err != nil {
		return err
	}
	e := o.add(stored, to, comments.Held, detail)
	o.changed(e)
	o.wake()
	return nil
}

// Withdraw pulls back a batch that is still Held: nothing was sent, and its
// comments return to Open. Any other state returns ErrTooLate.
func (o *Outbox) Withdraw(id comments.BatchID) error {
	return o.finish(id, comments.Withdrawn, "withdrawn", comments.Held)
}

// Abandon gives up on a batch that is Held or Uncertain: it becomes Failed
// and its unanswered comments return to Open.
func (o *Outbox) Abandon(id comments.BatchID) error {
	return o.finish(id, comments.Failed, "abandoned", comments.Held, comments.Uncertain)
}

func (o *Outbox) finish(id comments.BatchID, to comments.DeliveryState, detail string, from ...comments.DeliveryState) error {
	o.mu.Lock()
	defer o.mu.Unlock()
	e := o.entries[id]
	if e == nil {
		return comments.ErrNotFound
	}
	ok := false
	for _, s := range from {
		ok = ok || e.d.State == s
	}
	if !ok {
		return fmt.Errorf("%w: %s is %s", ErrTooLate, id, e.d.State)
	}
	if err := o.writeOut(e); err != nil {
		return err
	}
	if err := o.sink.SetDelivery(id, comments.DeliveryUpdate{State: to, Detail: detail}); err != nil {
		return err
	}
	e.d.State, e.d.Detail, e.d.Cause, e.d.RecordErr = to, detail, nil, nil
	o.unqueue(e)
	o.changed(e)
	o.wake()
	return nil
}

// Retry is the human choosing to send an Uncertain batch again, accepting
// that the agent may get it twice. The batch goes back to Held in its place
// in the order.
func (o *Outbox) Retry(id comments.BatchID) error {
	o.mu.Lock()
	defer o.mu.Unlock()
	e := o.entries[id]
	if e == nil {
		return comments.ErrNotFound
	}
	if e.d.State != comments.Uncertain {
		return fmt.Errorf("%w: %s is %s", ErrTooLate, id, e.d.State)
	}
	if err := o.writeOut(e); err != nil {
		return err
	}
	if err := o.sink.RetryDelivery(id); err != nil {
		return err
	}
	e.d.State, e.d.Detail, e.d.Cause, e.d.RecordErr = comments.Held, "retry", nil, nil
	e.skip, e.tail, e.ask, e.own = false, "", false, false
	o.changed(e)
	o.wake()
	return nil
}

// Kick makes the Outbox look again at batches it holds, for a caller that
// knows something changed without an event (a reconnect, say).
func (o *Outbox) Kick() {
	o.mu.Lock()
	defer o.mu.Unlock()
	for _, e := range o.order {
		e.skip = false
		e.ask = e.ask || e.d.State == comments.Uncertain
		// The human looked again and the session has still not reported
		// since the restart: its turn cannot be followed, so the batch
		// becomes Uncertain (Retry, Abandon) instead of "agent working"
		// for ever. This is the exit when Subscribe succeeds but the
		// session never says anything.
		if o.unheard(e) {
			o.set(e, comments.Uncertain, unreachable+"the session has not reported since the editor restarted")
		}
	}
	for _, s := range o.sessions {
		s.subErr = nil
	}
	o.wake()
}

// unheard: e was adopted while the agent had it, and its session, though
// subscribed or being subscribed to (a Subscribe that has not returned is
// silence too), has not reported since. o.mu is held.
func (o *Outbox) unheard(e *entry) bool {
	s := o.sessions[e.session]
	return e.adopted && !s.known && (s.subscribed || s.subscribing) && (e.d.State == comments.Queued || e.d.State == comments.Delivered)
}

// silenceClock returns the silence timer's clock: the time now, ticks every
// interval, and a stop for the ticks. A variable so that tests drive the
// timer with a clock of their own (export_test.go) instead of waiting on the
// real one.
var silenceClock = func(every time.Duration) (now func() time.Time, tick <-chan time.Time, stop func()) {
	t := time.NewTicker(every)
	return time.Now, t.C, t.Stop
}

// watchSilence is the timer behind OutboxOptions.Silence: what Kick does
// for a silent session, done without waiting for the human. It stops with
// the Outbox. A panic in a look is kept for Fault and the timer goes on.
func (o *Outbox) watchSilence(d time.Duration, tick <-chan time.Time) {
	for {
		select {
		case <-o.ctx.Done():
			return
		case now := <-tick:
			if err := safego.Call("agentport outbox silence timer", func() error { o.silent(now, d); return nil }); err != nil {
				o.mu.Lock()
				o.keep(err)
				o.mu.Unlock()
			}
		}
	}
}

// silent makes Uncertain every batch whose session has said nothing for d
// since the Outbox started to subscribe to it.
func (o *Outbox) silent(now time.Time, d time.Duration) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.closed {
		return
	}
	woke := false
	for _, e := range o.order {
		if o.unheard(e) && now.Sub(o.sessions[e.session].subAt) >= d {
			e.tail = ""
			o.set(e, comments.Uncertain, unreachable+fmt.Sprintf("the session has not reported in the %v since the editor began to subscribe to it after a restart", d))
			woke = true
		}
	}
	// The Sink may write again: a timer tick is the one wake that comes
	// with nothing else happening (resync).
	if woke || o.unsynced() {
		o.wake()
	}
}

// Deliveries returns every batch the Outbox has, in the order they are sent.
func (o *Outbox) Deliveries() []Delivery {
	o.mu.Lock()
	defer o.mu.Unlock()
	out := make([]Delivery, len(o.order))
	for i, e := range o.order {
		out[i] = e.d
	}
	return out
}

// Delivery returns one batch's delivery.
func (o *Outbox) Delivery(id comments.BatchID) (Delivery, bool) {
	o.mu.Lock()
	defer o.mu.Unlock()
	e := o.entries[id]
	if e == nil {
		return Delivery{}, false
	}
	return e.d, true
}

// Dropped counts events that could not be tied to any batch (an answer
// after its turn was over, from a Port that does not key its events).
func (o *Outbox) Dropped() int {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.dropped
}

// Flush waits until the Outbox has handled everything it knows of, has
// heard from every session it holds batches for and could subscribe to, and
// is not in the middle of a call to the Port; or until ctx is done. It does
// not wait for OnChange (so that OnChange may call it).
func (o *Outbox) Flush(ctx context.Context) error {
	o.mu.Lock()
	if o.idle() {
		o.mu.Unlock()
		return nil
	}
	ch := make(chan struct{})
	o.waiters = append(o.waiters, ch)
	o.mu.Unlock()
	select {
	case <-ch:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// Close stops the Outbox and returns when it no longer touches the Sink,
// its timer has stopped, and every change made before has been through
// OnChange. Port calls with a context (Send) are cancelled
// through it and waited for (their batch then recorded as the Port's
// answer says, usually Uncertain). A Subscribe that has not returned is not
// waited for, as it cannot be cancelled: when it returns, its subscription
// is cancelled at once and nothing of it reaches the Sink. Held batches
// stay Held in the Sink; a later Outbox adopts them. Close may be called
// more than once and from OnChange (it then does not wait for the call to
// OnChange it is in, nor for the changes after it).
func (o *Outbox) Close() {
	o.closing.Do(func() {
		o.mu.Lock()
		o.closed = true
		o.cond.Broadcast()
		o.mu.Unlock()
		o.cancel()
	})
	<-o.done
	<-o.tdone
	o.mu.Lock()
	var cancels []func()
	for _, s := range o.sessions {
		if s.cancel != nil {
			cancels = append(cancels, s.cancel)
			s.cancel = nil
		}
	}
	o.mu.Unlock()
	for _, c := range cancels {
		c()
	}
	o.nmu.Lock()
	o.nclosed = true
	o.ncond.Broadcast()
	o.nmu.Unlock()
	if goid() != o.nid.Load() {
		<-o.ndone
	}
}

// goid returns the calling goroutine's id, read from the header of its
// stack ("goroutine 7 [running]:"). It is used for one thing: Close called
// from OnChange must not wait for the notifier, which is its caller.
func goid() uint64 {
	var buf [64]byte
	b := bytes.TrimPrefix(buf[:runtime.Stack(buf[:], false)], []byte("goroutine "))
	var id uint64
	for _, c := range b {
		if c < '0' || c > '9' {
			break
		}
		id = id*10 + uint64(c-'0')
	}
	return id
}

// The rest runs with o.mu held unless it says otherwise.

// idle: nothing is in progress and nothing is known to be on its way. A
// session the Outbox has subscribed to but not yet heard from is on its
// way: a Port may deliver its first EvSession later, from another goroutine,
// and until then "held: waiting to hear from the session" is not settled.
func (o *Outbox) idle() bool {
	if o.closed {
		return true
	}
	if o.busy || o.dirty || len(o.events) > 0 || len(o.results) > 0 || o.inflight > 0 {
		return false
	}
	for _, s := range o.sessions {
		if s.subscribed && !s.known && len(s.queue) > 0 {
			return false
		}
	}
	return true
}

const (
	behindUncertain = "behind a batch whose delivery is uncertain"
	behindSending   = "behind a batch being sent"
	// The Sink holds the session for what this Outbox knows is over but
	// could not write (a taken, a turn's answer or end): not the human's
	// to say again.
	behindUnwritten = "the comments file cannot be written: an earlier batch's state is not yet recorded; trying again"
)

// sendGate says why the Sink holds e's session for another batch, or "".
// It is read now, from the Sink every window shares, never from what this
// Outbox remembers: a hand-over another window made and no human has said
// taken holds this window too. A Sink that cannot tell falls back to this
// Outbox's own record of untaken hand-overs. o.mu is held.
func (o *Outbox) sendGate(e *entry) string {
	g, ok := o.sink.(sendGater)
	if !ok {
		if len(o.sessions[e.session].untaken) > 0 {
			return takenWait
		}
		return ""
	}
	return o.gateReason(g.SendGate(e.id))
}

// gateReason is what the user is told for a gate the Sink reported, or ""
// if err is not one. A gate held by what this Outbox could not write is
// said as that, never as a question the human already answered. o.mu is
// held.
func (o *Outbox) gateReason(err error) string {
	var ge *comments.GateError
	switch {
	case !errors.As(err, &ge):
		return ""
	case o.takenUnwritten[ge.Blocker]:
		return behindUnwritten
	case o.entries[ge.Blocker] != nil && len(o.entries[ge.Blocker].unwritten) > 0:
		return behindUnwritten
	case ge.Untaken:
		return takenWait
	case ge.State == comments.Uncertain:
		return behindUncertain
	}
	return behindSending
}

func (o *Outbox) wake() {
	o.dirty = true
	o.cond.Broadcast()
}

// changed queues a Delivery for OnChange.
func (o *Outbox) changed(e *entry) {
	if o.opts.OnChange == nil {
		return
	}
	o.nmu.Lock()
	o.changes = append(o.changes, e.d)
	o.ncond.Signal()
	o.nmu.Unlock()
}

// notifier calls OnChange, in order, holding nothing. It ends when the
// Outbox is closed and everything queued has been delivered.
func (o *Outbox) notifier() {
	o.nid.Store(goid())
	defer close(o.ndone)
	o.nmu.Lock()
	defer o.nmu.Unlock()
	for {
		for len(o.changes) == 0 && !o.nclosed {
			o.ncond.Wait()
		}
		if len(o.changes) == 0 {
			return
		}
		d := o.changes[0]
		o.changes = o.changes[1:]
		o.nmu.Unlock()
		if err := safego.Call("OnChange", func() error { o.opts.OnChange(d); return nil }); err != nil {
			o.mu.Lock()
			o.keep(err)
			o.mu.Unlock()
		}
		o.nmu.Lock()
	}
}

func (o *Outbox) unqueue(e *entry) {
	s := o.sessions[e.session]
	for i, q := range s.queue {
		if q == e {
			s.queue = append(s.queue[:i:i], s.queue[i+1:]...)
			return
		}
	}
}

// set records a state the batch has reached. The Outbox keeps the truth
// even if the Sink cannot record it.
func (o *Outbox) set(e *entry, st comments.DeliveryState, detail string) {
	o.setCause(e, st, detail, nil)
}

// settle is set for an Uncertain batch whose fate the agent side has told.
func (o *Outbox) settle(e *entry, st comments.DeliveryState, evidence string) {
	e.d.State, e.d.Detail, e.d.Cause = st, display.Safe(evidence), nil
	e.d.RecordErr = o.write(e, func() error { return o.sink.SettleDelivery(e.id, st, evidence) })
	o.after(e)
}

// write makes one of e's records in the Sink, after those it could not
// write before, in order: the Sink is brought along the same path the
// Outbox took. One the Sink could not write (comments.ErrNotWritten) is
// kept for resync, and so is every later one until it has been; the error
// is returned all the same (RecordErr). Any other error is the Sink's
// refusal and is returned, the record dropped. o.mu is held.
func (o *Outbox) write(e *entry, w func() error) error {
	if len(e.unwritten) > 0 {
		e.unwritten = append(e.unwritten, w)
		if err := o.writeOut(e); err != nil {
			return err
		}
		return nil
	}
	err := w()
	if errors.Is(err, comments.ErrNotWritten) {
		e.unwritten = append(e.unwritten, w)
	}
	return err
}

// writeOut writes e's records the Sink could not write before, oldest
// first. It returns nil once all are written, the Sink's ErrNotWritten if
// it still cannot write (the rest kept), and drops a record the Sink
// refuses (it has moved on otherwise: nothing would make it take it),
// going on with the next. o.mu is held.
func (o *Outbox) writeOut(e *entry) error {
	var refused error
	for len(e.unwritten) > 0 {
		err := e.unwritten[0]()
		if errors.Is(err, comments.ErrNotWritten) {
			return err
		}
		e.unwritten = e.unwritten[1:]
		refused = err
	}
	e.unwritten = nil
	return refused
}

// resync writes what the Sink could not write before (moves, outcomes, a
// hand-over said taken) and lets a claim the Sink could not write be made
// again, so that once the Sink writes again its record and the Outbox's
// agree and nothing waits on a record that was never made. It is tried at
// every wake (the silence timer wakes the worker while anything is
// unwritten). o.mu is held.
func (o *Outbox) resync() {
	for _, e := range o.order {
		if e.claimUnwritten && e.d.State == comments.Held {
			e.skip = false
		}
		if len(e.unwritten) == 0 {
			continue
		}
		o.cur = e
		err := o.writeOut(e)
		if len(e.unwritten) == 0 {
			e.d.RecordErr = err
			o.changed(e)
		}
	}
	o.cur = nil
	if len(o.takenUnwritten) == 0 {
		return
	}
	ids := make([]comments.BatchID, 0, len(o.takenUnwritten))
	for id := range o.takenUnwritten {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	for _, id := range ids {
		err := o.sink.SetDelivery(id, comments.DeliveryUpdate{State: comments.HandedOver, Taken: true})
		if errors.Is(err, comments.ErrNotWritten) {
			continue
		}
		delete(o.takenUnwritten, id)
		if e := o.entries[id]; e != nil {
			e.d.RecordErr = err
			o.changed(e)
		}
	}
}

// unsynced: something waits for the Sink to write again. o.mu is held.
func (o *Outbox) unsynced() bool {
	if len(o.takenUnwritten) > 0 {
		return true
	}
	for _, e := range o.order {
		if len(e.unwritten) > 0 || e.claimUnwritten && e.d.State == comments.Held {
			return true
		}
	}
	return false
}

func (o *Outbox) after(e *entry) {
	if e.d.State.Final() {
		o.unqueue(e)
	}
	if e.d.State == comments.Uncertain {
		e.ask = true
	}
	o.changed(e)
}

// post is the Port's callback. It only queues.
func (o *Outbox) post(id SessionID, ev Event) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.closed {
		return
	}
	o.events = append(o.events, sessionEvent{id, ev})
	o.cond.Broadcast()
}

func (o *Outbox) run() {
	defer close(o.done)
	o.mu.Lock()
	defer o.mu.Unlock()
	for !o.loop() {
	}
}

// loop is the worker's loop. It returns true when the Outbox is closed and
// every Port call Close waits for has returned and been applied, and false
// after it recovered a panic, to be called again. Everything in it runs
// with o.mu held and it never calls the Port: Port calls run on goroutines
// of their own (portCall), so a session whose call does not return holds up
// only itself, and their results come back through o.results. A panic here
// therefore always unwinds with o.mu held, as run's deferred Unlock
// expects.
func (o *Outbox) loop() (stop bool) {
	defer func() {
		if r := recover(); r != nil {
			o.recovered(&safego.Error{What: "agentport outbox worker", Val: r, Stack: debug.Stack()})
		}
	}()
	for {
		for !o.dirty && len(o.events) == 0 && len(o.results) == 0 && !(o.closed && o.waited == 0) {
			o.busy = false
			if o.idle() {
				o.release()
			}
			o.cond.Wait()
		}
		if o.closed && o.waited == 0 && len(o.results) == 0 {
			o.release()
			return true
		}
		o.busy, o.dirty = true, false
		// The order is the one the worker had when it made the calls
		// itself: events, subscriptions, inquiries, then the results of
		// calls (where pump used to see its Send return), then pump. Events
		// a session posts during its call are held until the call's result
		// is applied (session.held), and handled after it.
		if !o.closed {
			// One at a time, so that a panic loses only the event it was in.
			for len(o.events) > 0 {
				se := o.events[0]
				o.events = o.events[1:]
				o.cur = nil
				if s := o.sessions[se.id]; s != nil && s.calls > 0 {
					s.held = append(s.held, se)
					continue
				}
				o.handle(se.id, se.ev)
			}
			o.cur = nil
			o.subscribe()
			o.inquire()
		}
		for len(o.results) > 0 {
			apply := o.results[0]
			o.results = o.results[1:]
			o.cur = nil
			apply()
		}
		o.cur = nil
		if o.closed {
			// Only the results of calls Close waits for. Events are no
			// longer handled; dropping them keeps the wait above from
			// spinning on them with o.mu held.
			o.events = nil
			continue
		}
		o.resync()
		o.pump()
		o.cur = nil
	}
}

// recovered turns a panic on the worker into a visible error: it is kept
// for Fault, and the batch the worker was on, whose turn can no longer be
// trusted to be followed, becomes Uncertain with the error as its Detail. A
// Held batch (the panic came before anything was sent) stays Held but is
// skipped until something changes, so the same panic does not loop. The
// worker then goes on.
func (o *Outbox) recovered(err error) {
	o.keep(err)
	o.dirty = true
	e := o.cur
	o.cur = nil
	if e == nil || e.d.State.Final() || e.elsewhere {
		return
	}
	detail := err.Error()
	// The Sink may be what panicked; a second panic here must not escape.
	safego.Run("agentport outbox recovery", o.report, func() {
		switch e.d.State {
		case comments.Held:
			e.skip = true
			e.d.Detail, e.d.Cause = display.Safe(detail), err
			o.changed(e)
		case comments.Uncertain:
			e.d.Detail, e.d.Cause = display.Safe(detail), err
			o.changed(e)
		default:
			e.tail = ""
			o.setCause(e, comments.Uncertain, detail+"; the agent may have acted on all, part or none of it", err)
		}
	})
}

func (o *Outbox) release() {
	for _, ch := range o.waiters {
		close(ch)
	}
	o.waiters = nil
}

// portCall makes a Port call for session s on a goroutine of its own, so
// that the worker never waits for the Port and one session whose call does
// not return holds up no other. call makes the call (o.mu not held) and
// returns what the worker is to do with its result (run with o.mu held, on
// the worker, in the order calls return). A call with a context (waited)
// gets one bounded by CallTimeout and cancelled by Close, which waits for
// it; Subscribe has none, so it is not waited for, and if it returns after
// Close, onClosed (if any) runs instead of the result. o.mu is held.
func (o *Outbox) portCall(s *session, what string, waited bool, call func(ctx context.Context) (apply func()), onClosed func()) {
	s.calls++
	o.inflight++
	if waited {
		o.waited++
	}
	safego.Go(what, o.report, func() {
		ctx, cancel := context.WithTimeout(o.ctx, cmp.Or(o.opts.CallTimeout, DefaultCallTimeout))
		defer cancel()
		apply := call(ctx)
		o.mu.Lock()
		late := o.closed && !waited
		if late {
			o.called(s, waited)
		} else {
			o.results = append(o.results, func() {
				o.called(s, waited)
				apply()
			})
		}
		o.cond.Broadcast()
		o.mu.Unlock()
		if late && onClosed != nil {
			onClosed()
		}
	})
}

// called ends the accounting of a returned Port call, before its result is
// applied: the session's held events go back in front of the others. o.mu
// is held.
func (o *Outbox) called(s *session, waited bool) {
	s.calls--
	o.inflight--
	if waited {
		o.waited--
	}
	if s.calls == 0 && len(s.held) > 0 {
		o.events = append(s.held[:len(s.held):len(s.held)], o.events...)
		s.held = nil
	}
}

// subscribe starts subscribing to sessions that have batches, or a
// hand-over not yet said taken (so that the human's word, EvTaken, is
// heard), and no subscription. The silence timer counts from here (subAt),
// not from the call's return: a Subscribe that never returns is the most
// silent session there is.
func (o *Outbox) subscribe() {
	var list []*session
	for _, e := range o.order {
		list = append(list, o.sessions[e.session])
	}
	ids := make([]SessionID, 0, len(o.sessions))
	for id, s := range o.sessions {
		if len(s.untaken) > 0 {
			ids = append(ids, id)
		}
	}
	slices.Sort(ids)
	for _, id := range ids {
		list = append(list, o.sessions[id])
	}
	for _, s := range list {
		if s.subscribed || s.subscribing || s.subErr != nil || (len(s.queue) == 0 && len(s.untaken) == 0) || o.closed {
			continue
		}
		id := s.id
		s.subscribing, s.subAt = true, o.now()
		var cancel func()
		o.portCall(s, "agentport Port.Subscribe", false, func(context.Context) func() {
			err := guard("Port.Subscribe", func() (err error) {
				cancel, err = o.port.Subscribe(id, func(ev Event) { o.post(id, ev) })
				return err
			})
			return func() { o.subscribed(s, cancel, err) }
		}, func() {
			if cancel != nil {
				cancel()
			}
		})
	}
}

// subscribed applies the result of a Subscribe call.
func (o *Outbox) subscribed(s *session, cancel func(), err error) {
	s.subscribing = false
	if err != nil {
		s.subErr = err
		for _, q := range append([]*entry(nil), s.queue...) {
			switch q.d.State {
			case comments.Held:
				q.d.Detail, q.d.Cause = display.Safe("cannot reach the session: "+err.Error()), err
				o.changed(q)
			case comments.Queued, comments.Delivered:
				// Its turn cannot be followed: without this the batch
				// would say "agent working" for ever, and Abandon
				// refuses a batch the agent has.
				q.tail = ""
				o.setCause(q, comments.Uncertain, unreachable+err.Error(), err)
			}
		}
		return
	}
	s.subscribed, s.cancel = true, cancel
}

const restarted = "the editor restarted while the agent had it; its turn can no longer be followed"

const unreachable = "the agent had it, but its session cannot be reached to follow the turn; the agent may have acted on all, part or none of it: "

// SessionLost reports whether a Delivery's Detail (or a batch's recorded
// one) says the batch became Uncertain because its session could no longer
// be reached or followed: it vanished, or stayed silent after a restart.
func SessionLost(detail string) bool { return strings.HasPrefix(detail, unreachable) }

// LostCause is what a SessionLost detail says beyond the standing words:
// the error that cut the session off ("" if the detail says none or is not
// a SessionLost one).
func LostCause(detail string) string { return strings.TrimPrefix(detail, unreachable) }

// inquire looks at batches whose fate this Outbox does not know: uncertain
// ones, and ones adopted from an earlier run while the agent had them. The
// Port cannot say what became of them, so an adopted one becomes
// Uncertain, visibly (its turn can no longer be followed), and an uncertain
// one stays so until the human decides or a keyed event settles it.
func (o *Outbox) inquire() {
	for _, e := range append([]*entry(nil), o.order...) {
		s := o.sessions[e.session]
		// Only once the session is heard from and has no call in flight
		// (e.ask stays set until then).
		if !e.ask || !s.known || o.closed || e.elsewhere || s.calls > 0 {
			continue
		}
		o.cur = e
		e.ask = false
		was := e.d.State
		if was != comments.Uncertain && !(e.adopted && (was == comments.Queued || was == comments.Delivered)) {
			continue
		}
		e.adopted = false // looked at once; from here on it is followed like any other
		if was != comments.Uncertain {
			o.set(e, comments.Uncertain, restarted)
		}
		e.ask = false
	}
}

// blocked says why e cannot be sent now, or "" if it can.
func (o *Outbox) blocked(e *entry) string {
	s := o.sessions[e.session]
	for _, q := range s.queue {
		if q == e {
			break
		}
		switch q.d.State {
		case comments.Held, comments.Sending:
			return "behind an earlier batch"
		case comments.Uncertain:
			return behindUncertain
		case comments.Queued, comments.Delivered:
			if !s.info.Caps.Queue {
				return "agent is working on an earlier batch"
			}
		}
	}
	switch {
	case s.subErr != nil:
		return "cannot reach the session: " + s.subErr.Error()
	case !s.known:
		return "waiting to hear from the session"
	}
	if why := o.sendGate(e); why != "" {
		return why
	}
	switch s.info.State {
	case StateIdle:
		return ""
	case StateRequiresAction:
		return "waiting on a question"
	case StateDisconnected:
		return "disconnected"
	case StateHandedOver:
		return takenWait
	case StateRunning:
		if s.info.Caps.Queue {
			return ""
		}
		return "agent is working"
	}
	if s.info.Caps.Queue {
		return ""
	}
	return "session state unknown"
}

// pump hands over every batch that can go now. A session with a Port call
// in flight is looked at again when the call has returned.
//
// Each batch is tried at most once per pump (tried): whatever the Sink says
// to a claim, the pump goes on to the others and then returns, so a refusal
// that nothing here can clear (the Sink's gate, read from a Book another
// window or an earlier run also writes, and this Outbox's record of the
// session disagreeing with it) waits, with o.mu released, for the next wake
// (an event of the session, a returned call, Kick, the silence timer while
// a record is unwritten), never spins.
func (o *Outbox) pump() {
	tried := map[*entry]bool{}
	for {
		var e *entry
		for _, c := range o.order {
			if c.d.State != comments.Held || c.skip || c.elsewhere || tried[c] || o.sessions[c.session].calls > 0 {
				continue
			}
			why := o.blocked(c)
			if why == "" {
				e = c
				break
			}
			var cause error
			if se := o.sessions[c.session].subErr; se != nil && strings.HasPrefix(why, "cannot reach the session: ") {
				cause = se
			}
			if c.d.Detail != why || c.d.Cause != cause {
				c.d.Detail, c.d.Cause = why, cause
				o.changed(c)
			}
		}
		if e == nil || o.closed {
			return
		}
		tried[e] = true
		o.cur = e
		hold := func(why string, err error) {
			e.skip = true
			e.d.Detail, e.d.Cause, e.d.RecordErr = display.Safe(why+err.Error()), err, err
			o.changed(e)
		}
		// What goes out is the batch as it stands now, not as it stood when
		// it was sealed and began to wait.
		now, err := o.sink.BatchNow(e.id)
		if err != nil {
			hold("cannot read the batch: ", err)
			continue
		}
		// Recorded first: no Sending in the Sink, no send. The Sink's
		// Held -> Sending is a compare-and-set (comments.Book.SetDelivery):
		// if another Outbox over the same Sink claimed the batch first,
		// this one gets ErrTransition and must not send it.
		if err := o.sink.SetDelivery(e.id, comments.DeliveryUpdate{State: comments.Sending}); err != nil {
			if errors.Is(err, comments.ErrTransition) {
				o.claimedElsewhere(e)
				continue
			}
			if why := o.gateReason(err); why != "" {
				// The Sink holds the session for another batch this
				// Outbox's reading in blocked did not see: another window
				// moved the gate between that reading and the claim, or
				// the Sink cannot be asked (no SendGate) and holds a batch
				// this Outbox does not know of or thinks is past (a
				// record it failed to write). Still Held, saying why;
				// tried again at the next wake (an event, a returned
				// call, Kick, the timer while unwritten), not in this pump.
				e.d.Detail, e.d.Cause = why, err
				o.changed(e)
				continue
			}
			// Not sent. A Sink that could not write (a full disk) is
			// tried again when it can (resync); a refusal waits for Kick.
			e.claimUnwritten = errors.Is(err, comments.ErrNotWritten)
			hold("cannot record the send: ", err)
			continue
		}
		e.claimUnwritten = false
		e.d.State, e.d.Detail, e.d.Cause, e.d.RecordErr = comments.Sending, "", nil, nil
		o.changed(e)
		s := o.sessions[e.session]
		root := s.info.Root
		o.cur = nil
		id := e.session
		o.portCall(s, "agentport Port.Send", true, func(ctx context.Context) func() {
			var acc Acceptance
			err := guard("Port.Send", func() (err error) {
				if c, ok := o.sink.(sendChecker); ok {
					now = c.AtSend(ctx, now)
				}
				acc, err = o.port.Send(ctx, id, Render(now, RenderOptions{Root: root}))
				return err
			})
			return func() { o.cur = e; o.sent(e, acc, err) }
		}, nil)
	}
}

// sent applies the answer of Port.Send for e.
func (o *Outbox) sent(e *entry, acc Acceptance, err error) {
	switch {
	case err == nil && acc.HandedOver:
		// The route cannot confirm arrival: this is its last state.
		why := "handed over; arrival cannot be confirmed and no answer will come back"
		if acc.Detail != "" {
			why = acc.Detail + ": " + why
		}
		o.set(e, comments.HandedOver, why)
		// Nothing will say when it was taken but the human (EvTaken), so
		// the session's next batch waits; the Sink's record (Taken false)
		// keeps it waiting across a restart.
		o.sessions[e.session].untaken[e.id] = false
	case err == nil && acc.Queued:
		o.set(e, comments.Queued, "")
	case err == nil:
		e.own = true
		o.set(e, comments.Delivered, "")
	case errors.Is(err, ErrBusy):
		e.skip = true
		o.setCause(e, comments.Held, why("agent is working", ErrBusy, err), err)
	case errors.Is(err, ErrDisconnected), errors.Is(err, ErrNoSession):
		e.skip = true
		sentinel := ErrDisconnected
		if !errors.Is(err, ErrDisconnected) {
			sentinel = ErrNoSession
		}
		o.setCause(e, comments.Held, why("disconnected", sentinel, err), err)
	case errors.Is(err, ErrRejected):
		o.setCause(e, comments.Rejected, err.Error(), err)
	default:
		o.setCause(e, comments.Uncertain, "the connection failed while sending; the agent may or may not have it: "+err.Error(), err)
	}
}

// why is base followed by what err says beyond its sentinel: a Port that
// wrapped ErrDisconnected with "pipe closed" gives "disconnected: pipe
// closed"; the bare sentinel gives base alone.
func why(base string, sentinel, err error) string {
	msg, sm := err.Error(), sentinel.Error()
	switch {
	case msg == sm:
		return base
	case strings.HasPrefix(msg, sm+": "):
		msg = msg[len(sm)+2:]
	case strings.HasSuffix(msg, ": "+sm):
		msg = msg[:len(msg)-len(sm)-2]
	}
	return base + ": " + msg
}

// setCause is set for a state that came from an error of the Port: the
// error stays with the Delivery (Delivery.Cause).
func (o *Outbox) setCause(e *entry, st comments.DeliveryState, detail string, cause error) {
	e.d.State, e.d.Detail, e.d.Cause = st, display.Safe(detail), cause
	e.d.RecordErr = o.write(e, func() error {
		return o.sink.SetDelivery(e.id, comments.DeliveryUpdate{State: st, Detail: detail})
	})
	o.after(e)
}

// claimedElsewhere: the Sink refused e's Held -> Sending because another
// Outbox (a second window) moved it on first. This Outbox stops handling
// it, shows the state the Sink holds, and lets the batches behind it go.
func (o *Outbox) claimedElsewhere(e *entry) {
	e.elsewhere = true
	e.d.Detail, e.d.Cause, e.d.RecordErr = "being handled by another window", nil, nil
	for _, b := range o.sink.Batches() {
		if b.ID == e.id {
			e.d.State = b.Delivery
		}
	}
	o.unqueue(e)
	o.changed(e)
}

// find returns the batch an event belongs to. With a key it is the batch
// with that id, in that session. Without one it can only be the batch whose
// turn this Outbox's own Send started and that is still running: never a
// batch the agent queued (the event is then of the work before it), and
// never one from before a restart.
func (o *Outbox) find(s *session, key string) *entry {
	if key != "" {
		if e := o.entries[comments.BatchID(key)]; e != nil && e.session == s.id && !e.elsewhere {
			o.cur = e
			return e
		}
		return nil
	}
	for _, q := range s.queue {
		if q.d.State == comments.Delivered && q.own {
			o.cur = q
			return q
		}
	}
	return nil
}

func (o *Outbox) outcome(e *entry, r Reply) {
	if !e.ids[r.Comment] {
		e.d.Ignored++
		o.changed(e)
		return
	}
	// After the moves the Sink has not written yet (it refuses an outcome
	// for a batch it still holds as Sending), and kept if it cannot write.
	err := o.write(e, func() error { return o.sink.ReportOutcome(e.id, r.Comment, r.Outcome, r.Note) })
	if err != nil && !errors.Is(err, comments.ErrNotWritten) {
		e.d.Ignored++
		o.changed(e)
	}
}

// ended applies the end of e's turn.
func (o *Outbox) ended(e *entry, stop StopReason, detail string) {
	switch e.d.State {
	case comments.Queued, comments.Delivered, comments.Uncertain:
	default:
		e.d.Ignored++
		o.changed(e)
		return
	}
	switch stop {
	case StopEndTurn:
		ids := make([]comments.ID, 0, len(e.ids))
		for id := range e.ids {
			ids = append(ids, id)
		}
		for _, r := range ParseReplies(e.tail, ids) {
			o.outcome(e, r)
		}
		o.set(e, comments.Done, detail)
	case StopLost:
		if e.d.State != comments.Uncertain {
			why := "the connection was lost during the turn; the agent may have acted on all, part or none of it"
			if detail != "" {
				why += " (" + detail + ")"
			}
			o.set(e, comments.Uncertain, why)
		}
	default:
		why := string(stop)
		if detail != "" {
			why += ": " + detail
		}
		o.set(e, comments.Failed, why)
	}
	e.tail = ""
}

func (o *Outbox) handle(id SessionID, ev Event) {
	s := o.sessions[id]
	if s == nil {
		return
	}
	switch ev.Kind {
	case EvSession:
		s.info, s.known = ev.Session, true
		for _, q := range s.queue {
			q.skip = false
			q.ask = q.ask || q.d.State == comments.Uncertain
		}
	case EvTaken:
		o.taken(s, ev.Key)
	case EvMessage:
		if e := o.find(s, ev.Key); e != nil && !e.d.State.Final() {
			e.tail += ev.Text
			if len(e.tail) > tailBytes {
				e.tail = e.tail[len(e.tail)-tailBytes:]
			}
		}
	case EvTurnStart:
		e := o.find(s, ev.Key)
		switch {
		case ev.Key == "" || e == nil:
			o.dropped++
		case e.d.State == comments.Queued:
			e.tail = ""
			o.set(e, comments.Delivered, "")
		case e.d.State == comments.Uncertain:
			o.settle(e, comments.Delivered, "the agent started its turn")
		}
	case EvReply:
		e := o.find(s, ev.Key)
		if e == nil {
			o.dropped++
			return
		}
		switch e.d.State {
		case comments.Held, comments.Sending, comments.Withdrawn, comments.Rejected, comments.HandedOver:
			// An answer to something the agent does not have, or that went
			// by a route that carries no answers.
			e.d.Ignored++
			o.changed(e)
		default:
			o.outcome(e, ev.Reply)
		}
	case EvTurnEnd:
		e := o.find(s, ev.Key)
		if e == nil {
			o.dropped++
			return
		}
		o.ended(e, ev.Stop, ev.Detail)
	}
}

const takenWait = "waiting for you to say the previous batch was taken"

// taken applies EvTaken: a human said the hand-over of batch key was taken
// (with no key: those made before the Port started, which this Outbox
// adopted from the Sink). The Sink records it (comments.Batch.Taken), so
// the session is not held for it again after a restart; the release
// stands even if the Sink cannot record it (the batch's RecordErr says so).
func (o *Outbox) taken(s *session, key string) {
	ids := make([]comments.BatchID, 0, len(s.untaken))
	for id, adopted := range s.untaken {
		if string(id) == key || (key == "" && adopted) {
			ids = append(ids, id)
		}
	}
	// Hand-overs the Sink holds for the session that this Outbox did not
	// make (another window's, or one from before a restart): the keyed one,
	// or, unkeyed (the Port has no hand-over on record), all of them.
	for _, b := range o.sink.Batches() {
		if _, mine := s.untaken[b.ID]; mine || b.Target != string(s.id) || b.Delivery != comments.HandedOver || b.Taken {
			continue
		}
		if key == "" || string(b.ID) == key {
			ids = append(ids, b.ID)
		}
	}
	slices.Sort(ids)
	for _, id := range ids {
		delete(s.untaken, id)
		err := o.sink.SetDelivery(id, comments.DeliveryUpdate{State: comments.HandedOver, Taken: true})
		if errors.Is(err, comments.ErrNotWritten) {
			o.takenUnwritten[id] = true // written by resync; never asked again
		}
		if e := o.entries[id]; e != nil {
			e.d.RecordErr = err
			o.changed(e)
		}
	}
	for _, q := range s.queue {
		q.skip = false
	}
}
