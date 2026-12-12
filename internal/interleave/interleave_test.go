package interleave

import (
	"fmt"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/internal/goid"
	"github.com/somefunprojects/kaagaz/internal/yield"
)

// account is a toy with a decide-then-commit gap: withdraw checks the
// balance, yields, then subtracts. safe re-checks under the lock. locked
// yields once more with the lock held.
type account struct {
	mu      sync.Mutex
	balance int
	closed  bool
}

func (a *account) withdraw(n int, safe, locked bool) bool {
	a.mu.Lock()
	ok := a.balance >= n && !a.closed
	a.mu.Unlock()
	if !ok {
		return false // a shorter way: the point is not passed
	}
	yield.Point("toy.decided")
	a.mu.Lock()
	defer a.mu.Unlock()
	if locked {
		yield.Point("toy.locked")
	}
	if safe && a.balance < n {
		return false
	}
	a.balance -= n
	return true
}

func toy(safe, locked bool) Scenario {
	return Scenario{
		Setup: func(testing.TB) World {
			a := &account{balance: 10}
			return World{
				Op: func() { a.withdraw(10, safe, locked) },
				Events: []Event{
					{Name: "spend", Do: func() { a.withdraw(10, true, false) }},
					{Name: "close", Do: func() { a.mu.Lock(); a.closed = true; a.mu.Unlock() }},
				},
				Check: func() error {
					if a.balance < 0 {
						return fmt.Errorf("balance %d", a.balance)
					}
					return nil
				},
			}
		},
		Points: []string{"toy.decided"},
	}
}

func TestFindsTheGap(t *testing.T) {
	res := Explore(t, toy(false, false))
	if len(res.Fails) != 1 || res.Fails[0].Order.String() != "spend@toy.decided#1" {
		t.Fatalf("want exactly spend@toy.decided#1 to fail, got %+v (%s)", res.Fails, res.Summary())
	}
}

func TestQuietWhenFixed(t *testing.T) {
	if res := Explore(t, toy(true, false)); len(res.Fails) != 0 {
		t.Fatalf("fixed toy failed: %+v", res.Fails)
	}
}

// The printed replay string runs that one order, and it fails the same way.
func TestReplayReproduces(t *testing.T) {
	t.Setenv("INTERLEAVE_ORDER", "spend@toy.decided#1")
	res := Explore(t, toy(false, false))
	if res.Orders != 1 || len(res.Fails) != 1 || !strings.Contains(res.Fails[0].Err.Error(), "balance -10") {
		t.Fatalf("replay: %+v (%s)", res.Fails, res.Summary())
	}
	t.Setenv("INTERLEAVE_ORDER", "close@toy.decided#1")
	if res := Explore(t, toy(false, false)); len(res.Fails) != 0 {
		t.Fatalf("replay of a passing order failed: %+v", res.Fails)
	}
}

// A point reached under a lock with an event that takes the lock (which
// the promise forbids): the hang guard ends the run and the order fails.
func TestPointUnderALockHangs(t *testing.T) {
	was := hang
	hang = 100 * time.Millisecond
	t.Cleanup(func() { hang = was })
	sc := toy(true, true)
	sc.Points = []string{"toy.locked"}
	res := Explore(t, sc)
	if len(res.Fails) == 0 || !strings.Contains(res.Fails[0].Err.Error(), "hung") || res.Fails[0].Order.String() != "spend@toy.locked#1" {
		t.Fatalf("an event stuck on the lock was not reported: %+v (%s)", res.Fails, res.Summary())
	}
}

// A panic in an event fails the order instead of the test binary.
func TestPanicInEventFailsTheOrder(t *testing.T) {
	sc := toy(true, false)
	setup := sc.Setup
	sc.Setup = func(t testing.TB) World {
		w := setup(t)
		w.Events = append(w.Events, Event{Name: "boom", Do: func() { panic("boom") }})
		return w
	}
	res := Explore(t, sc)
	if len(res.Fails) == 0 || !strings.Contains(res.Fails[0].Err.Error(), "event boom panicked: boom") {
		t.Fatalf("got %+v (%s)", res.Fails, res.Summary())
	}
}

// A world with no events is a broken scenario, with or without pairs.
func TestNoEventsFails(t *testing.T) {
	ft := &fatalT{TB: t}
	sc := toy(false, false)
	setup := sc.Setup
	sc.Setup = func(t testing.TB) World { w := setup(t); w.Events = nil; return w }
	sc.Pairs = true
	func() {
		defer func() { _ = recover() }()
		Explore(ft, sc)
	}()
	if !strings.Contains(ft.msg, "no events") {
		t.Fatalf("got %q", ft.msg)
	}
}

// A listed point the operation no longer passes fails the scenario.
func TestMissingPointFails(t *testing.T) {
	ft := &fatalT{TB: t}
	sc := toy(false, false)
	sc.Points = []string{"toy.gone"}
	func() {
		defer func() { _ = recover() }()
		Explore(ft, sc)
	}()
	if !strings.Contains(ft.msg, "never passes toy.gone") {
		t.Fatalf("got %q", ft.msg)
	}
}

type fatalT struct {
	testing.TB
	msg string
}

func (f *fatalT) Fatalf(format string, args ...any) {
	f.msg = fmt.Sprintf(format, args...)
	panic(f.msg)
}

func TestOrderRoundTrip(t *testing.T) {
	o := Order{{Point: "p", N: 2, Event: "e"}, {Point: "after", Event: "f"}}
	got, err := parseOrder(o.String())
	if err != nil || got.String() != o.String() {
		t.Fatalf("%q -> %v %v", o.String(), got, err)
	}
	for _, bad := range []string{"e@p", "e@p#0", "@p#1", "e"} {
		if _, err := parseOrder(bad); err == nil {
			t.Errorf("%q parsed", bad)
		}
	}
}

// Pairs include a second event after an event placed before the operation.
func TestPairsCoverBeforeFirst(t *testing.T) {
	res := Explore(t, Scenario{
		Setup: func(testing.TB) World {
			var prep, inOp, broken bool
			return World{
				Op: func() { inOp = true; yield.Point("zz.p1"); inOp = false },
				Events: []Event{
					{Name: "prep", Do: func() { prep = true }},
					{Name: "strike", Do: func() { broken = broken || inOp && prep }},
				},
				Check: func() error {
					if broken {
						return fmt.Errorf("broken")
					}
					return nil
				},
			}
		},
		Points: []string{"zz.p1"},
		Pairs:  true,
	})
	if len(res.Fails) == 0 || res.Fails[0].Order.String() != "prep@before,strike@zz.p1#1" {
		t.Fatalf("want prep@before,strike@zz.p1#1 to fail: %+v (%s)", res.Fails, res.Summary())
	}
}

// A Goexit in the operation (t.Fatal in it) fails the order, and the run
// still ends: after-events and the check run, the world is closed.
func TestGoexitInOpFails(t *testing.T) {
	t.Setenv("INTERLEAVE_ORDER", "mark@zz.goexit#1,mark@after")
	var marks, checks, closes int
	res := Explore(t, Scenario{
		Setup: func(testing.TB) World {
			return World{
				Op:     func() { yield.Point("zz.goexit"); runtime.Goexit() },
				Events: []Event{{Name: "mark", Do: func() { marks++ }}},
				Check:  func() error { checks++; return nil },
				Close:  func() { closes++ },
			}
		},
		Points: []string{"zz.goexit"},
	})
	if len(res.Fails) != 1 || !strings.Contains(res.Fails[0].Err.Error(), "the operation called runtime.Goexit") || marks != 2 || checks != 1 || closes != 1 {
		t.Fatalf("fails %+v, marks %d, checks %d, closes %d", res.Fails, marks, checks, closes)
	}
}

// Events run on the operation's goroutine, inside the point.
func TestEventsRunOnTheOperationsGoroutine(t *testing.T) {
	t.Setenv("INTERLEAVE_ORDER", "who@zz.g#1")
	var op, ev uint64
	Explore(t, Scenario{
		Setup: func(testing.TB) World {
			return World{
				Op:     func() { op = goid.ID(); yield.Point("zz.g") },
				Events: []Event{{Name: "who", Do: func() { ev = goid.ID() }}},
				Check:  func() error { return nil },
			}
		},
		Points: []string{"zz.g"},
	})
	if op == 0 || op != ev {
		t.Fatalf("operation on goroutine %d, event on %d", op, ev)
	}
}
