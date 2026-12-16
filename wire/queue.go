package wire

import (
	"github.com/somefunprojects/kaagaz/internal/display"
	"sync"

	"github.com/somefunprojects/kaagaz/internal/safego"
)

// QueueBound is how many events may wait for one subscriber. Events are
// state, so a subscriber that falls this far behind is ended (EvEnd,
// "overflow") rather than slowing the editor down; it subscribes again and
// gets the current state.
const QueueBound = 1024

// evq delivers events to one function, one at a time, in order, on its own
// goroutine, so that whoever pushes never waits for the function and the
// function may call back into the Editor.
//
// It is the one rule for a subscription's lifetime, on both ends and in the
// hub: delivery ends either because the subscriber's owner said so (stop:
// no call after it), or with an EvEnd as the last call, which nothing can
// take out of the queue once it is in (end, an EvEnd pushed, overflow).
type evq struct {
	mu      sync.Mutex
	q       []Event
	wake    chan struct{}
	ended   bool // no more pushes; deliver what is queued, then stop
	stopped bool // no more calls at all
	gone    chan struct{}
}

func newEvq() *evq {
	return &evq{wake: make(chan struct{}, 1), gone: make(chan struct{})}
}

// push queues e. It reports false if the queue no longer takes events. A
// full queue ends with an EvEnd of reason overflow.
func (q *evq) push(e Event) bool {
	q.mu.Lock()
	if q.ended || q.stopped {
		q.mu.Unlock()
		return false
	}
	if len(q.q) >= QueueBound {
		q.q = append(q.q, Event{Kind: EvEnd, Reason: "overflow: the subscriber fell too far behind; subscribe again"})
		q.ended = true
		q.mu.Unlock()
		q.poke()
		return false
	}
	q.q = append(q.q, e)
	if e.Kind == EvEnd {
		q.ended = true
	}
	q.mu.Unlock()
	q.poke()
	return true
}

func (q *evq) poke() {
	select {
	case q.wake <- struct{}{}:
	default:
	}
}

// end closes the queue with an EvEnd saying why: what is queued is
// delivered, then the EvEnd, even when the queue is full. It reports false
// if the queue had already ended or stopped.
func (q *evq) end(reason string) bool {
	q.mu.Lock()
	if q.ended || q.stopped {
		q.mu.Unlock()
		return false
	}
	q.q = append(q.q, Event{Kind: EvEnd, Reason: reason})
	q.ended = true
	q.mu.Unlock()
	q.poke()
	return true
}

// stop ends delivery because the subscriber's owner asked: no call starts
// after stop returns (one under way may finish), and no EvEnd is sent. Any
// other end uses end.
func (q *evq) stop() {
	q.mu.Lock()
	was := q.stopped
	q.stopped = true
	q.q = nil
	q.mu.Unlock()
	if !was {
		q.poke()
	}
}

// done is closed when delivery has ended for good.
func (q *evq) done() <-chan struct{} { return q.gone }

// start runs the delivery loop on a guarded goroutine. after, if set, runs
// once the loop ends.
func (q *evq) start(what string, fn func(Event), after func()) {
	logged := func(what string, r any, stack []byte) {
		display.Logf("wire: %s panicked: %v\n%s", what, r, stack)
	}
	safego.Go(what, logged, func() {
		defer func() {
			q.mu.Lock()
			q.stopped = true
			q.q = nil
			q.mu.Unlock()
			close(q.gone)
			if after != nil {
				after()
			}
		}()
		defer safego.Catch(what, logged) // the loop's panic is logged before after (LIFO)
		for {
			q.mu.Lock()
			for len(q.q) == 0 && !q.stopped && !q.ended {
				q.mu.Unlock()
				<-q.wake
				q.mu.Lock()
			}
			if q.stopped || len(q.q) == 0 {
				q.mu.Unlock()
				return
			}
			e := q.q[0]
			q.q = q.q[1:]
			q.mu.Unlock()
			fn(e)
			if e.Kind == EvEnd {
				return
			}
		}
	})
}
