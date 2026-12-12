package interleave

import (
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/internal/yield"
)

// Explore marks the test goroutine and all pre-existing goroutines as `other`
// (interleave.go:152-155), and Setup runs on the test goroutine. A long-lived
// worker started in Setup (or before Explore) therefore has creator `other`.
// When Op dispatches work to that worker and the worker hits a tracked yield
// point, classLocked silently classifies the pass as `other` (err == nil) and
// hit() drops it. If Op also passes the point once on its own goroutine,
// Explore never tests the worker's race and reports a false pass.
func TestZZTgrev2SetupWorkerPassesNotSilentlyDropped(t *testing.T) {
	res := Explore(t, Scenario{
		Setup: func(t testing.TB) World {
			a := &account{balance: 10}
			req := make(chan struct{})
			done := make(chan struct{})
			stop := make(chan struct{})
			go func() { // worker started in Setup (creator is the test goroutine = other)
				for {
					select {
					case <-req:
						a.withdraw(10, false, false) // passes zz.worker while deciding
						close(done)
					case <-stop:
						return
					}
				}
			}()
			return World{
				Op: func() {
					yield.Point("toy.decided") // Op passes the point once itself
					req <- struct{}{}
					<-done
				},
				Events: []Event{
					{Name: "spend", Do: func() { a.withdraw(10, true, false) }},
				},
				Check: func() error {
					if a.balance < 0 {
						return fmt.Errorf("balance %d", a.balance)
					}
					return nil
				},
				Close: func() { close(stop) },
			}
		},
		Points: []string{"toy.decided"},
	})
	if len(res.Fails) == 0 {
		t.Fatalf("worker started in Setup had a race at toy.decided, but its pass was silently attributed to other and skipped (%s)", res.Summary())
	}
}

// When Op itself schedules work through time.AfterFunc, the Go runtime creates
// the callback goroutine outside Op's `created by` chain (parent == 0 or an
// unrelated goroutine). classLocked silently classifies it as `other` instead
// of counting the pass or failing loudly, so a race inside the timer callback
// passes falsely.
func TestZZTgrev2TimerGoroutinePassesNotSilentlyDropped(t *testing.T) {
	res := Explore(t, Scenario{
		Setup: func(testing.TB) World {
			a := &account{balance: 10}
			return World{
				Op: func() {
					yield.Point("toy.decided") // Op passes the point once itself
					var wg sync.WaitGroup
					wg.Add(1)
					time.AfterFunc(0, func() {
						defer wg.Done()
						a.withdraw(10, false, false) // passes toy.decided on runtime timer goroutine
					})
					wg.Wait()
				},
				Events: []Event{
					{Name: "spend", Do: func() { a.withdraw(10, true, false) }},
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
	})
	if len(res.Fails) == 0 {
		t.Fatalf("time.AfterFunc started by Op had a race at toy.decided, but its pass was silently attributed to other and skipped (%s)", res.Summary())
	}
}
