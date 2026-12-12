package closegate

import (
	"slices"
	"sync"
)

// ---------------------------------------------------------------- the close gate (R98)
//
// From the moment a close (embed's Close and Sleep, the standalone
// window's quit, a session's Sleep) has made its "nothing unsaved" check
// until the editor is shut, nothing may change a buffer or write a file.
// Gate is the one place every delivery that could do so passes: the
// person's input, the jobs a frame runs (language-server answers, loads,
// agent and host requests, timer results), the start of every flight of a
// Document (a save, a reload, a merge of a change on disk, a discard's
// reload), and the multi-file applies (rename, replace across files),
// which hold it for their whole run. Once a close has decided, every
// delivery is refused and its caller drops it whole.
//
// The check is atomic with the deliveries: Look begins it (false while a
// delivery is under way or a hold is taken), the caller reads the close
// states, and Decide ends it: true only if no delivery entered meanwhile,
// and from then on every Enter is refused. A check that refuses (Unlook,
// or a Decide that saw a delivery) refuses nothing: nothing is dropped,
// held or replayed.
//
// Lock order: a Document's lock may be held while entering (a flight is
// installed under it); the gate never calls out while holding its own.
// A nil *Gate admits everything and never decides.
type Gate struct {
	mu      *sync.Mutex // the gate's moves and every admission (NewWith: the owner's)
	state   gateState
	busy    int    // deliveries under way, holds included
	entered uint64 // deliveries admitted while a check looked
	holds   map[uint64]string
	nextID  uint64
	// moved is closed (and dropped) at the gate's next move that may
	// change what a Look answers: the last delivery leaving, a check
	// ending, the gate closing for good or opening again. Made only when
	// a refused LookOrWait asks for it (nil: nobody waits).
	moved chan struct{}
}

type gateState uint8

const (
	gateOpen    gateState = iota
	gateLooking           // a check is reading the close states: deliveries pass, counted
	gateShut              // a check decided (Sleep's, a quit's): deliveries are dropped
	gateClosed            // the editor closes: dropped for good
)

// New returns an open gate.
func New() *Gate { return &Gate{mu: new(sync.Mutex)} }

// NewWith returns an open gate whose moves and admissions are made under
// mu, a lock its owner keeps (and may watch: embed's lock probe). The gate
// never calls out while holding it.
func NewWith(mu *sync.Mutex) *Gate { return &Gate{mu: mu} }

// Enter admits one delivery; the caller calls Leave when it has ended.
// False once a close has decided: the caller drops the delivery whole
// (and does not call Leave).
func (g *Gate) Enter() bool {
	if g == nil {
		return true
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	switch g.state {
	case gateShut, gateClosed:
		return false
	case gateLooking:
		g.entered++
	}
	g.busy++
	return true
}

// Leave ends a delivery Enter admitted.
func (g *Gate) Leave() {
	if g == nil {
		return
	}
	g.mu.Lock()
	g.busy--
	if g.busy == 0 && g.state == gateOpen { // while a check looks, its end wakes
		g.movedLocked()
	}
	g.mu.Unlock()
}

// closedForGood is the wake LookOrWait gives once the gate is closed for
// good: closed already, since no move will follow to close another.
var closedForGood = func() chan struct{} { c := make(chan struct{}); close(c); return c }()

// movedLocked wakes every LookOrWait waiting for a move (g.mu held; a
// close of a channel, never a call out).
func (g *Gate) movedLocked() {
	if g.moved != nil {
		close(g.moved)
		g.moved = nil
	}
}

// Hold admits a delivery that runs on beyond its caller (a multi-file
// apply off the UI goroutine), named what for the close that waits for it
// (Holding). Until release is called no check can pass: the whole change
// lands before a close's check or none of it after. ok false: a close has
// decided, start nothing.
func (g *Gate) Hold(what string) (release func(), ok bool) {
	if g == nil {
		return func() {}, true
	}
	if !g.Enter() {
		return nil, false
	}
	g.mu.Lock()
	g.nextID++
	id := g.nextID
	if g.holds == nil {
		g.holds = map[uint64]string{}
	}
	g.holds[id] = what
	g.mu.Unlock()
	var once sync.Once
	return func() {
		once.Do(func() {
			g.mu.Lock()
			delete(g.holds, id)
			g.mu.Unlock()
			g.Leave()
		})
	}, true
}

// Holding names the holds taken now, sorted.
func (g *Gate) Holding() []string {
	if g == nil {
		return nil
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	var out []string
	for _, w := range g.holds {
		out = append(out, w)
	}
	slices.Sort(out)
	return out
}

// InFlight is how many deliveries and holds are under way now.
func (g *Gate) InFlight() int {
	if g == nil {
		return 0
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.busy
}

// Busy reports whether a delivery or a hold is under way.
func (g *Gate) Busy() bool {
	if g == nil {
		return false
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.busy > 0
}

// Look begins a close's check: false if a delivery is under way, or a
// check is looking or has decided already.
func (g *Gate) Look() (uint64, bool) {
	if g == nil {
		return 0, true
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.state != gateOpen || g.busy != 0 {
		return 0, false
	}
	g.state = gateLooking
	return g.entered, true
}

// LookOrWait is Look; when it refuses, moved is closed at the gate's next
// move that may change that answer (the last delivery under way leaving,
// another check ending, the gate closing for good or opening again). The
// channel is taken under the same lock as the refused look, so a move
// made after the look and before the caller waits is never missed: the
// channel is closed already. Every channel it gives is one a later move
// closes: once the gate is closed for good (no move follows) it is one
// closed already, and the caller finds the gate closed (ClosedForGood).
// ok true: moved is nil. A nil gate: 0, true.
func (g *Gate) LookOrWait() (n uint64, ok bool, moved <-chan struct{}) {
	if g == nil {
		return 0, true, nil
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.state == gateClosed {
		return 0, false, closedForGood
	}
	if g.state != gateOpen || g.busy != 0 {
		if g.moved == nil {
			g.moved = make(chan struct{})
		}
		return 0, false, g.moved
	}
	g.state = gateLooking
	return g.entered, true, nil
}

// Unlook ends a check that refused: the gate opens unless a close shut it.
func (g *Gate) Unlook() {
	if g == nil {
		return
	}
	g.mu.Lock()
	if g.state == gateLooking {
		g.state = gateOpen
		g.movedLocked()
	}
	g.mu.Unlock()
}

// Decide ends a check that found nothing to lose: if no delivery entered
// since Look (n) and none is under way, every delivery is refused from now
// (true). Otherwise the gate opens again (false): the check must be made
// again. After CloseForGood, true.
func (g *Gate) Decide(n uint64) bool {
	if g == nil {
		return true
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	switch {
	case g.state == gateClosed:
		return true
	case g.state != gateLooking:
		return false
	case g.busy == 0 && g.entered == n:
		g.state = gateShut
		g.movedLocked()
		return true
	}
	g.state = gateOpen
	g.movedLocked()
	return false
}

// Check is Look, ok() and Decide in one: true if ok found nothing to lose
// and no delivery came meanwhile (the gate is then shut). ok runs with the
// gate looking, never under its lock.
func (g *Gate) Check(ok func() bool) bool {
	n, looked := g.Look()
	if !looked {
		return false
	}
	if !ok() {
		g.Unlook()
		return false
	}
	return g.Decide(n)
}

// CloseForGood refuses every delivery from now, whatever was decided
// (the editor closes: a forced close, or after a check decided).
func (g *Gate) CloseForGood() {
	if g == nil {
		return
	}
	g.mu.Lock()
	g.state = gateClosed
	g.movedLocked()
	g.mu.Unlock()
}

// Decided reports whether a close has decided: every delivery is refused.
func (g *Gate) Decided() bool {
	if g == nil {
		return false
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.state == gateShut || g.state == gateClosed
}

// ClosedForGood reports whether CloseForGood was called.
func (g *Gate) ClosedForGood() bool {
	if g == nil {
		return false
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.state == gateClosed
}

// State is the gate's state: 0 open, 1 a check looks, 2 a check decided,
// 3 closed for good (tests, and embed's view of its input gate).
func (g *Gate) State() int {
	if g == nil {
		return 0
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	return int(g.state)
}

// Reset opens the gate again whatever its state: a test that decided by
// hand and goes on using the editor, or a close that decided and found
// the document changed past the gate after all (never through it): it
// refuses and asks again rather than close over it.
func (g *Gate) Reset() {
	g.mu.Lock()
	g.state = gateOpen
	g.movedLocked()
	g.mu.Unlock()
}
