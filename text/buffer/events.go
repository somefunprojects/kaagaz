package buffer

import (
	"fmt"
	"runtime"
	"slices"
	"sync"
	"sync/atomic"

	"github.com/somefunprojects/kaagaz/internal/safego"
)

// dispatcher delivers events to subscribers, one at a time, in log order.
//
// Each Apply delivers its own event and nothing else: it waits until every
// earlier event has reached every subscriber, then calls the subscribers
// with its own, on its own goroutine, and returns. So a keystroke never
// runs subscribers for an agent's events. (It does wait for earlier events
// to be delivered by their own Apply calls: order needs that.)
//
// A subscriber may call Apply. That entry is committed at once, but its
// event cannot be delivered from inside the delivery of an earlier one, so
// it is handed to the goroutine that is delivering, which delivers it next
// (after the current event has reached every subscriber, and after any
// earlier events) before its own Apply returns. Those are events its own
// subscribers caused.
//
// A subscriber that panics is cancelled; the event still reaches the
// others, and the panic is raised again in the delivering goroutine once
// its events are delivered. A subscriber that exits its goroutine
// (runtime.Goexit, as t.Fatal does) is not cancelled; delivery carries on
// from the next subscriber on a new goroutine.
type dispatcher struct {
	mu        sync.Mutex
	turn      sync.Cond // signalled when delivered advances
	delivered Rev       // every event up to here has reached every subscriber
	current   int64     // the goroutine delivering now, 0 if none
	handed    map[int64][]Event
	subs      []*subscriber // copied on write
	// report is the buffer's report of a panic (Buffer.panicked), for the
	// goroutine that resumes deliveries.
	report func(what string, r any, stack []byte)
}

type subscriber struct {
	fn        func(Event)
	cancelled atomic.Bool
}

func (d *dispatcher) init(rev Rev) {
	d.turn.L = &d.mu
	d.delivered = rev
	d.handed = map[int64][]Event{}
}

// Subscribe registers fn to be called for every new log entry, in log
// order, and returns a function that stops delivery (idempotent; after it
// returns, fn is not called again, unless it is the call in progress).
//
// The entry's own Apply calls fn on its goroutine, after every earlier
// event has been delivered, and returns once every subscriber has seen
// it. A subscriber may call any method of the buffer, Apply included (see
// dispatcher), but must not wait for another goroutine's Apply: that Apply
// waits for the current delivery to finish. Use Delivering to tell whether
// code is running inside a subscriber.
//
// If a subscriber panics, it is cancelled, the event still reaches the
// other subscribers, and then the panic is raised again in the delivering
// goroutine as a SubscriberPanic.
func (b *Buffer) Subscribe(fn func(Event)) (cancel func()) {
	d := &b.events
	s := &subscriber{fn: fn}
	d.mu.Lock()
	d.subs = append(slices.Clip(d.subs), s)
	d.mu.Unlock()
	return func() { d.cancel(s) }
}

// Delivering reports whether the calling goroutine is delivering one of
// this buffer's events, that is, running inside a subscriber. Package
// history uses it to refuse an undo from a subscriber instead of waiting
// for itself.
func (b *Buffer) Delivering() bool {
	d := &b.events
	d.mu.Lock()
	cur := d.current
	d.mu.Unlock()
	return cur != 0 && cur == goid()
}

func (d *dispatcher) cancel(s *subscriber) {
	s.cancelled.Store(true)
	d.mu.Lock()
	defer d.mu.Unlock()
	if i := slices.Index(d.subs, s); i >= 0 {
		d.subs = slices.Delete(slices.Clone(d.subs), i, i+1)
	}
}

// SubscriberPanic is what the delivering goroutine panics with after a
// subscriber panicked.
type SubscriberPanic struct {
	Rev   Rev
	Value any
}

func (p SubscriberPanic) Error() string {
	return fmt.Sprintf("buffer: subscriber panicked on revision %d: %v", p.Rev, p.Value)
}

// publish delivers ev, just committed by the calling goroutine.
func (d *dispatcher) publish(ev Event) {
	d.mu.Lock()
	if d.current != 0 {
		if g := goid(); g == d.current {
			// Committed by a subscriber: the delivering goroutine delivers it.
			d.handed[g] = append(d.handed[g], ev)
			d.mu.Unlock()
			return
		}
	}
	d.mu.Unlock()
	st := &delivery{queue: []Event{ev}}
	st.run(d, 0)
	if st.panicked != nil {
		panic(*st.panicked)
	}
}

// delivery is the state of one goroutine's deliveries: its own event and
// those its subscribers committed. It survives the goroutine (see run).
type delivery struct {
	queue    []Event
	next     int // index into queue of the event being delivered
	sub      int // index into subs of the next subscriber to call
	subs     []*subscriber
	started  bool // the event at next has begun delivery
	panicked *SubscriberPanic
}

// run delivers st's events as goroutine g (0: not read yet; it is read
// only when there are subscribers to call). If a subscriber exits the
// goroutine (runtime.Goexit), a new goroutine carries on from the next
// subscriber, so delivery never stops for good.
func (st *delivery) run(d *dispatcher, g int64) {
	finished := false
	defer func() {
		if finished {
			return
		}
		if v := recover(); v != nil {
			panic(v) // not a subscriber's (call recovers those): a bug here
		}
		safego.Go("buffer: resuming deliveries", d.report, func() { st.resume(d, g) }) // a subscriber called runtime.Goexit
	}()
	for ; st.next < len(st.queue); st.next++ {
		ev := st.queue[st.next]
		d.mu.Lock()
		if !st.started {
			for d.delivered+1 != ev.Entry.Rev {
				d.turn.Wait()
			}
			st.subs, st.sub, st.started = d.subs, 0, true
		}
		if g == 0 && st.sub < len(st.subs) {
			d.mu.Unlock()
			g = goid()
			d.mu.Lock()
		}
		d.current = g
		d.mu.Unlock()
		for st.sub < len(st.subs) {
			s := st.subs[st.sub]
			st.sub++
			if p := call(s, ev); p != nil {
				d.cancel(s)
				if st.panicked == nil {
					st.panicked = p
				}
			}
		}
		d.mu.Lock()
		d.delivered, d.current, st.started = ev.Entry.Rev, 0, false
		if g != 0 {
			st.queue = append(st.queue, d.handed[g]...)
			delete(d.handed, g)
		}
		d.turn.Broadcast()
		d.mu.Unlock()
	}
	finished = true
}

// resume carries on st's deliveries on a new goroutine after the one that
// ran them (old) exited: events handed to old are handed to it instead.
func (st *delivery) resume(d *dispatcher, old int64) {
	g := goid()
	d.mu.Lock()
	if h := d.handed[old]; h != nil {
		d.handed[g] = h
		delete(d.handed, old)
	}
	if d.current == old {
		d.current = g
	}
	d.mu.Unlock()
	st.run(d, g)
	if st.panicked != nil {
		panic(*st.panicked)
	}
}

// call delivers ev to s, turning a panic into a value. A Goexit passes
// through (see delivery.run).
func call(s *subscriber, ev Event) (p *SubscriberPanic) {
	if s.cancelled.Load() {
		return nil
	}
	ok := false
	defer func() {
		if !ok {
			if v := recover(); v != nil {
				p = &SubscriberPanic{Rev: ev.Entry.Rev, Value: v}
			}
		}
	}()
	s.fn(ev)
	ok = true
	return nil
}

// goid returns the calling goroutine's ID, read from its stack header
// ("goroutine 123 [running]:"). The runtime does not export it; the
// dispatcher needs it only to recognise a subscriber calling back into the
// buffer from the goroutine that is delivering.
func goid() int64 {
	var buf [32]byte
	n := runtime.Stack(buf[:], false)
	var id int64
	for _, c := range buf[len("goroutine "):n] {
		if c < '0' || c > '9' {
			break
		}
		id = id*10 + int64(c-'0')
	}
	return id
}
