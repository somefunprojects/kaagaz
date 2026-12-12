// Package interleave is a test helper (notes/design/TEST-GUARDS.md, helper
// 1). It is imported by tests only.
//
// It reruns one operation many times on a fresh world. Each run places
// events (an edit, a save, a disk check, ...) at passes of the yield points
// (yield.Point) the operation passes, so every order "this event lands
// between that decision and its commit" is tried without the test naming
// the order. The test states rules any order must keep (Check).
//
// The promise is small on purpose. An event runs on the operation's own
// goroutine, inside the point, and the operation goes on when it returns:
// so a point must hold no lock an event takes. Only passes on the
// operation's goroutine count; a point passed on any other goroutine while
// the operation runs fails the order (the harness cannot place an event
// there).
//
// Orders tried, in this order:
//  1. the operation alone, twice (discovery: which points it passes, how
//     often, and whether two runs agree);
//  2. each event before the operation, at every pass of every point, and
//     after the operation;
//  3. with Pairs, every second event at every place the run of a passing
//     order of step 2 reached at or after its event (the same pass
//     included), and after the operation.
//
// A failing order prints INTERLEAVE_ORDER='...', which runs only it. A run
// that hangs once its operation has started (in it, after it, in the check
// or Close) stops Explore: nothing after it could be trusted. One that
// hangs before is abandoned: only its Close still runs.
package interleave

import (
	"cmp"
	"errors"
	"fmt"
	"os"
	"runtime/debug"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/internal/goid"
	"github.com/somefunprojects/kaagaz/internal/yield"
)

// Event is one thing that may happen at a yield point. Do runs on the
// operation's goroutine, inside the point; points it passes itself do not
// count.
type Event struct {
	Name string
	Do   func()
}

// World is one fresh run, built by Scenario.Setup for every order.
type World struct {
	Op     func()       // the operation under test; it passes the yield points
	Events []Event      // the same names, in the same order, every run
	Check  func() error // the rules, once Op and every event returned
	Close  func()       // optional; run when the run ends
}

// Scenario describes what to rerun.
type Scenario struct {
	Setup func(t testing.TB) World
	// Points the operation must pass, by name. Only these are used, and
	// the test fails if one is not passed alone (the scenario no longer
	// covers it) or a replayed order names another. Empty: every point.
	Points  []string
	Pairs   bool // also run every two-event order (step 3)
	MaxFail int  // stop after this many failing orders (default 3)
}

// Inject places one event at the N-th pass (1-based) of a point. N 0 with
// Point "before" or "after" places it around the operation.
type Inject struct {
	Point string
	N     int
	Event string
}

// Order is one run's schedule. Events at the same place run in order.
type Order []Inject

func (o Order) String() string {
	if len(o) == 0 {
		return "alone"
	}
	var b []string
	for _, in := range o {
		if in.N == 0 {
			b = append(b, in.Event+"@"+in.Point)
		} else {
			b = append(b, fmt.Sprintf("%s@%s#%d", in.Event, in.Point, in.N))
		}
	}
	return strings.Join(b, ",")
}

// Failure is one failing order.
type Failure struct {
	Order Order
	Err   error
}

// Result says what was run.
type Result struct {
	Passes   map[string]int // point -> passes in the discovery run
	Orders   int
	Fails    []Failure
	Elapsed  time.Duration
	Unstable bool // the two discovery runs passed the points differently
}

// hang is how long one run (before, the operation, its events, after and
// the check) may take: a guard against a deadlock, never a timing
// assertion. The harness's own tests shorten it.
var hang = 20 * time.Second

var errLeftRunning = errors.New("interleave: the run is still going, so no further order is run")

// Explore runs the scenario and returns what it found. It fails t on a
// broken scenario (a listed point is not passed, events are missing or
// share a name, a replayed order names an unlisted point). The operation
// alone failing is a failure of order "alone", and nothing else is run. It installs a yield handler until it returns
// (yield.Set): t must not be parallel.
func Explore(t testing.TB, sc Scenario) Result {
	t.Helper()
	start := time.Now()
	sc.MaxFail = cmp.Or(sc.MaxFail, 3)
	var res Result
	r := &runner{sc: sc}
	defer yield.Set(t, r.hit)()

	if only := os.Getenv("INTERLEAVE_ORDER"); only != "" {
		o, err := parseOrder(only)
		if err != nil {
			t.Fatalf("interleave: INTERLEAVE_ORDER: %v", err)
		}
		for _, in := range o {
			if in.N > 0 && len(sc.Points) > 0 && !slices.Contains(sc.Points, in.Point) {
				t.Fatalf("interleave: INTERLEAVE_ORDER names %s, not one of the scenario's points %v", in.Point, sc.Points)
			}
		}
		res.Orders = 1
		if _, err := r.run(t, o); err != nil {
			res.Fails = append(res.Fails, Failure{o, err})
		}
		res.Elapsed = time.Since(start)
		return res
	}

	alone, err := r.run(t, nil)
	if err == nil {
		var again ran
		again, err = r.run(t, nil)
		res.Unstable = !slices.Equal(alone.passes, again.passes)
	}
	res.Orders = 2
	if err != nil { // nothing else can be trusted
		res.Fails = append(res.Fails, Failure{nil, fmt.Errorf("the operation alone: %w", err)})
		res.Elapsed = time.Since(start)
		return res
	}
	res.Passes = map[string]int{}
	for _, p := range alone.passes {
		res.Passes[p]++
	}
	for _, p := range sc.Points {
		if res.Passes[p] == 0 {
			t.Fatalf("interleave: the operation alone never passes %s (passes %v)", p, res.Passes)
		}
	}
	events := alone.events
	if len(events) == 0 {
		t.Fatalf("interleave: the world has no events")
	}

	left := false // an operation the hang guard gave up on is still running
	try := func(o Order) (ran, bool) {
		res.Orders++
		got, err := r.run(t, o)
		if err != nil {
			res.Fails = append(res.Fails, Failure{o, err})
		}
		left = left || errors.Is(err, errLeftRunning)
		return got, err == nil
	}
	var passed []struct {
		o   Order
		got ran
	}
	for _, pl := range append(append([]Inject{{Point: "before"}}, places(alone.passes, 0)...), Inject{Point: "after"}) {
		for _, e := range events {
			pl.Event = e
			o := Order{pl}
			if got, ok := try(o); ok {
				passed = append(passed, struct {
					o   Order
					got ran
				}{o, got})
			}
			if left || len(res.Fails) >= sc.MaxFail {
				res.Elapsed = time.Since(start)
				return res
			}
		}
	}
	for _, p := range passed {
		if !sc.Pairs {
			continue
		}
		var then []Inject
		switch {
		case p.o[0].N > 0:
			then = places(p.got.passes, p.got.at[0])
		case p.o[0].Point == "before":
			then = append([]Inject{{Point: "before"}}, places(p.got.passes, 0)...)
		}
		then = append(then, Inject{Point: "after"})
		for _, pl := range then {
			for _, e := range events {
				pl.Event = e
				try(Order{p.o[0], pl})
				if left || len(res.Fails) >= sc.MaxFail {
					res.Elapsed = time.Since(start)
					return res
				}
			}
		}
	}
	res.Elapsed = time.Since(start)
	return res
}

// places returns every pass in passes[from:], numbered as in the whole
// run.
func places(passes []string, from int) []Inject {
	n := map[string]int{}
	var out []Inject
	for k, p := range passes {
		n[p]++
		if k >= from {
			out = append(out, Inject{Point: p, N: n[p]})
		}
	}
	return out
}

// Run is Explore that fails t on every failing order, naming the order so
// it can be replayed.
func Run(t *testing.T, sc Scenario) Result {
	t.Helper()
	res := Explore(t, sc)
	for _, f := range res.Fails {
		t.Errorf("order %s: %v\n\treplay: INTERLEAVE_ORDER='%s'", f.Order, f.Err, f.Order)
	}
	if res.Unstable {
		t.Logf("interleave: the operation passes its points differently from run to run; orders by pass number may not reproduce")
	}
	return res
}

// runner is one Explore's state; cur is the run whose operation is going.
type runner struct {
	sc  Scenario
	mu  sync.Mutex
	cur *order
}

// order is the state of one run.
type order struct {
	o Order
	g uint64 // the operation's goroutine (0: not started)
	// abandoned: the hang guard gave up on this run; it never becomes r.cur
	// again, and its operation, after-events and check do not start
	abandoned bool
	byName    map[string]Event
	passes    []string
	count     map[string]int
	fired     []bool
	at        []int // index in passes where each inject fired
	inEvent   bool  // the operation's goroutine is running an event
	errs      []error
}

func (r *runner) hit(point string) {
	if len(r.sc.Points) > 0 && !slices.Contains(r.sc.Points, point) {
		return
	}
	g := goid.ID()
	r.mu.Lock()
	cur := r.cur
	switch {
	case cur == nil || cur.g == g && cur.inEvent:
		r.mu.Unlock()
		return
	case cur.g != g:
		cur.errs = append(cur.errs, fmt.Errorf("%s was passed on goroutine %d, not the operation's (%d): no event can be placed there", point, g, cur.g))
		r.mu.Unlock()
		return
	}
	cur.passes = append(cur.passes, point)
	cur.count[point]++
	n := cur.count[point]
	var due []Event
	for i, in := range cur.o {
		if !cur.fired[i] && in.Point == point && in.N == n {
			cur.fired[i], cur.at[i] = true, len(cur.passes)-1
			due = append(due, cur.byName[in.Event])
		}
	}
	cur.inEvent = len(due) > 0
	r.mu.Unlock()
	defer func() {
		r.mu.Lock()
		cur.inEvent = false
		r.mu.Unlock()
	}()
	for _, e := range due {
		guard(cur, &r.mu, "event "+e.Name, e.Do)
	}
}

// ran is what one run saw.
type ran struct {
	passes []string // the points the operation passed, in order
	at     []int    // index in passes where each inject fired (-1: not, or around the operation)
	events []string // the world's event names
}

// run runs one order on a fresh world, all of it (before, the operation,
// after, the check) under one hang guard, and returns what it saw and the
// order's error.
func (r *runner) run(t testing.TB, o Order) (ran, error) {
	w := r.sc.Setup(t)
	cur := &order{o: o, byName: map[string]Event{}, count: map[string]int{}, fired: make([]bool, len(o)), at: make([]int, len(o))}
	got := ran{}
	for _, e := range w.Events {
		if _, dup := cur.byName[e.Name]; dup || e.Do == nil || e.Name == "" || strings.ContainsAny(e.Name, ",@") {
			t.Fatalf("interleave: event %q is named twice, has a name an order cannot spell, or does nothing", e.Name)
		}
		cur.byName[e.Name] = e
		got.events = append(got.events, e.Name)
	}
	for i, in := range o {
		cur.at[i] = -1
		if _, ok := cur.byName[in.Event]; !ok {
			return got, fmt.Errorf("no event %q", in.Event)
		}
	}
	around := func(at string) bool {
		for i, in := range o {
			if in.Point == at && in.N == 0 {
				cur.fired[i] = true
				if !guard(cur, &r.mu, "event "+in.Event, cur.byName[in.Event].Do) {
					return false
				}
			}
		}
		return true
	}
	var cerr error
	done := make(chan struct{})
	go func() { // the whole run; deferred steps run even after a Goexit
		defer close(done)
		defer func() {
			if w.Close != nil {
				guard(cur, &r.mu, "Close", w.Close)
			}
		}()
		if !around("before") {
			return
		}
		opDone := make(chan struct{})
		go func() {
			defer close(opDone)
			r.mu.Lock()
			if cur.abandoned {
				r.mu.Unlock()
				return
			}
			cur.g = goid.ID()
			r.cur = cur
			r.mu.Unlock()
			defer func() {
				r.mu.Lock()
				if r.cur == cur {
					r.cur = nil
				}
				r.mu.Unlock()
			}()
			guard(cur, &r.mu, "the operation", w.Op)
		}()
		<-opDone
		r.mu.Lock()
		gaveUp := cur.abandoned
		r.mu.Unlock()
		if gaveUp || !around("after") {
			return
		}
		guard(cur, &r.mu, "the check", func() { cerr = w.Check() })
	}()
	select {
	case <-done:
	case <-time.After(hang):
		r.mu.Lock()
		defer r.mu.Unlock()
		cur.abandoned = true
		if r.cur == cur {
			r.cur = nil
		}
		got.passes = slices.Clone(cur.passes)
		err := fmt.Errorf("the run hung for %v (an event waits for a lock held at its point, or for the operation)", hang)
		if cur.g != 0 { // hung in the operation or after it: still running
			err = errors.Join(err, errLeftRunning)
		}
		return got, err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	got.passes, got.at = cur.passes, cur.at
	errs := append(cur.errs, cerr)
	for i, in := range o {
		if !cur.fired[i] {
			errs = append(errs, fmt.Errorf("%s never fired: %s#%d was not reached", in.Event, in.Point, in.N))
		}
	}
	return got, errors.Join(errs...)
}

// guard runs fn and records a panic (recovered) or a Goexit (which goes
// on unwinding) in it as the order's failure; it reports whether fn
// returned.
func guard(cur *order, mu *sync.Mutex, what string, fn func()) (ok bool) {
	defer func() {
		if ok {
			return
		}
		err := fmt.Errorf("%s called runtime.Goexit (t.Fatal or t.Skip?)", what)
		if p := recover(); p != nil {
			err = fmt.Errorf("%s panicked: %v\n%s", what, p, debug.Stack())
		}
		mu.Lock()
		cur.errs = append(cur.errs, err)
		mu.Unlock()
	}()
	fn()
	return true
}

func parseOrder(s string) (Order, error) {
	var o Order
	if s == "alone" {
		return o, nil
	}
	for _, part := range strings.Split(s, ",") {
		ev, at, ok := strings.Cut(part, "@")
		if !ok || ev == "" || at == "" {
			return nil, fmt.Errorf("%q: want event@point[#n]", part)
		}
		in := Inject{Event: ev, Point: at}
		if p, n, ok := strings.Cut(at, "#"); ok {
			k, err := strconv.Atoi(n)
			if err != nil || k < 1 {
				return nil, fmt.Errorf("%q: pass %q is not a number from 1", part, n)
			}
			in.Point, in.N = p, k
		} else if at != "before" && at != "after" {
			return nil, fmt.Errorf("%q: a point needs #n (only before and after have none)", part)
		}
		o = append(o, in)
	}
	return o, nil
}

// Summary is a one-line account for t.Log: points and passes, orders, time.
func (r Result) Summary() string {
	var ps []string
	for p, n := range r.Passes {
		ps = append(ps, fmt.Sprintf("%s x%d", p, n))
	}
	slices.Sort(ps)
	return fmt.Sprintf("points [%s], %d orders, %d failing, %v",
		strings.Join(ps, ", "), r.Orders, len(r.Fails), r.Elapsed.Round(time.Millisecond))
}
