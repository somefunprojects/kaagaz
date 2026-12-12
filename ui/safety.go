package ui

import (
	"context"
	"fmt"

	"github.com/somefunprojects/kaagaz/agentport"
	"github.com/somefunprojects/kaagaz/comments"
	"github.com/somefunprojects/kaagaz/internal/display"
	"github.com/somefunprojects/kaagaz/internal/safego"
)

// A panic does not take the text down, on any goroutine (DECISIONS 8):
//
//   - the UI goroutine's entry points (Event, Frame, the text router) run
//     under guard;
//   - every goroutine ui starts goes through spawn (safego.Go; a source
//     test bans any other `go` statement under ui/);
//   - what ui hands to goroutines it does not own (the outbox's workers call
//     the Port, the Book as its Sink, and OnChange) is wrapped at that
//     boundary: a panic there becomes an error of that one call.
//
// With Strict a panic still propagates, wherever it happens (tests).

// panicked records a panic in the workspace's own code caught off the UI
// goroutine: the host's OnPanic if it has one, else notePanic.
func (w *Workspace) panicked(what string, r any, stack []byte) {
	if w.cfg.Strict {
		panic(r)
	}
	if fn := w.cfg.OnPanic; fn != nil {
		fn("ui: "+what, r, stack)
		return
	}
	w.notePanic(what, r, stack)
}

// spawnLayer is spawn for a smart layer's work (the review's): a panic in
// it is that layer's (layerPanicked), never a stop of the editor.
func (w *Workspace) spawnLayer(service, what string, fn func()) {
	w.bg.Add(1)
	safego.Go(what, func(what string, r any, stack []byte) { w.layerPanicked(service, what, r, stack) }, func() {
		defer w.bg.Done()
		fn()
	})
}

// layerPanicked reports a panic in a smart layer: the host's
// OnServiceDown, else logged and noted. With Strict it is raised again
// (tests).
func (w *Workspace) layerPanicked(service, what string, r any, stack []byte) {
	if w.cfg.Strict {
		panic(r)
	}
	if fn := w.cfg.OnServiceDown; fn != nil {
		fn(service, "ui: "+what, r, stack)
		return
	}
	w.notePanic(what, r, stack)
}

// ownerReport is the workspace's report handed to the code it owns that
// starts goroutines of its own (its documents and their buffers, the
// syntax service, the outbox): the host's OnPanic, else logged and noted.
// It never re-panics, Strict or not: it runs inside those packages'
// recovery, which must finish (a document's flight ends after it).
func (w *Workspace) ownerReport(what string, r any, stack []byte) {
	if fn := w.cfg.OnPanic; fn != nil {
		fn("ui: "+what, r, stack)
		return
	}
	display.Logf("ui: internal error in %s: %v\n%s", what, r, display.Lines(stack))
	w.mu.Lock()
	w.panics++
	w.lastPanic = fmt.Sprint(r)
	w.panicNote = true
	w.mu.Unlock()
	w.wakeUp()
}

// notePanic logs a panic and puts the message in the strip by the next
// poll, on the UI goroutine. A foreign call's panic (shield: it is that
// call's error) and a bug found without a panic (the sweep) come here
// whatever the host.
func (w *Workspace) notePanic(what string, r any, stack []byte) {
	if w.cfg.Strict {
		panic(r)
	}
	display.Logf("ui: internal error in %s: %v\n%s", what, r, display.Lines(stack))
	w.mu.Lock()
	w.panics++
	w.lastPanic = fmt.Sprint(r)
	w.panicNote = true
	w.mu.Unlock()
	w.wakeUp()
}

// spawn runs fn on a goroutine of its own, guarded, and counted in w.bg so
// that Close waits for it.
func (w *Workspace) spawn(what string, fn func()) {
	w.bg.Add(1)
	safego.Go(what, w.panicked, func() {
		defer w.bg.Done()
		fn()
	})
}

// shield runs fn and turns a panic in it into an error.
func (w *Workspace) shield(what string, fn func() error) (err error) {
	safego.Run(what, func(what string, r any, stack []byte) {
		w.notePanic(what, r, stack)
		err = &safego.Error{What: what, Val: r}
	}, func() { err = fn() })
	return err
}

// guardedPort is the Port as the outbox's goroutines see it. A panic in
// Send becomes an error the outbox reads as "the agent may or may not have
// it" (Uncertain), which is what is known.
type guardedPort struct {
	w *Workspace
	p agentport.Port
}

func (g guardedPort) Sessions(ctx context.Context) (out []agentport.SessionInfo, err error) {
	err = g.w.shield("agent port: Sessions", func() (e error) { out, e = g.p.Sessions(ctx); return e })
	return out, err
}

func (g guardedPort) Send(ctx context.Context, id agentport.SessionID, p agentport.Prompt) (acc agentport.Acceptance, err error) {
	err = g.w.shield("agent port: Send", func() (e error) { acc, e = g.p.Send(ctx, id, p); return e })
	return acc, err
}

func (g guardedPort) Subscribe(id agentport.SessionID, fn func(agentport.Event)) (cancel func(), err error) {
	safe := func(e agentport.Event) {
		g.w.shield("agent event", func() error { fn(e); return nil })
	}
	err = g.w.shield("agent port: Subscribe", func() (e error) { cancel, e = g.p.Subscribe(id, safe); return e })
	if cancel == nil {
		cancel = func() {}
	}
	inner := cancel
	return func() { g.w.shield("agent port: cancel", func() error { inner(); return nil }) }, err
}

func (w *Workspace) guardPort(p agentport.Port) agentport.Port {
	return guardedPort{w: w, p: p}
}

// bookSink is the Book as the outbox's Sink: guarded, and every change it
// makes moves the workspace's view of the Book on (commentList).
type bookSink struct{ w *Workspace }

func (s bookSink) book() *comments.Book { return s.w.cfg.Book }

// settled marks the review due when a batch reaches a final state or
// becomes Uncertain. OnChange does the same, but from a goroutine the
// outbox does not wait for: here it happens before the outbox can be idle,
// so Busy never reports a quiet workspace whose review is about to reload.
func (s bookSink) settled(st comments.DeliveryState) {
	if st.Final() || st == comments.Uncertain {
		s.w.reviewDirty.Store(true)
	}
}

// SendGate lets the outbox read the Book's gate for a batch's session
// before it claims the batch (agentport's sendGater): a hand-over, a send or
// an uncertain batch the Book holds for the session that this outbox does
// not know of (another editor over the same Book, or a record this one
// failed to write) shows as Held with its reason instead of a refused claim.
func (s bookSink) SendGate(id comments.BatchID) error {
	return s.w.shield("comments: SendGate", func() error { return s.book().SendGate(id) })
}

func (s bookSink) Batches() (out []comments.Batch) {
	s.w.shield("comments: Batches", func() error { out = s.book().Batches(); return nil })
	return out
}

func (s bookSink) BatchNow(id comments.BatchID) (b comments.Batch, err error) {
	err = s.w.shield("comments: BatchNow", func() (e error) { b, e = s.book().BatchNow(id); return e })
	return b, err
}

func (s bookSink) SetDelivery(id comments.BatchID, u comments.DeliveryUpdate) error {
	defer s.w.bookChanged()
	s.settled(u.State)
	return s.w.shield("comments: SetDelivery", func() error { return s.book().SetDelivery(id, u) })
}

func (s bookSink) RetryDelivery(id comments.BatchID) error {
	defer s.w.bookChanged()
	return s.w.shield("comments: RetryDelivery", func() error { return s.book().RetryDelivery(id) })
}

func (s bookSink) SettleDelivery(id comments.BatchID, st comments.DeliveryState, ev string) error {
	defer s.w.bookChanged()
	s.settled(st)
	return s.w.shield("comments: SettleDelivery", func() error { return s.book().SettleDelivery(id, st, ev) })
}

func (s bookSink) ReportOutcome(b comments.BatchID, id comments.ID, o comments.Outcome, note string) error {
	defer s.w.bookChanged()
	return s.w.shield("comments: ReportOutcome", func() error { return s.book().ReportOutcome(b, id, o, note) })
}
