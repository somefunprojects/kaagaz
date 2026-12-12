package interleave

import (
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/internal/yield"
)

// The hang guard only covers Op and in-Op events (interleave.go:442-451);
// Check runs synchronously on the test goroutine with no hang guard
// (interleave.go:454). A deadlock in Check (e.g. view's d.WaitSave() waiting
// on a stranded flight) hangs the whole test binary instead of failing after
// `hang` and printing the order.
func TestZZTgrev2HangInCheckIsGuarded(t *testing.T) {
	was := hang
	hang = 50 * time.Millisecond
	t.Cleanup(func() { hang = was })

	t.Setenv("INTERLEAVE_ORDER", "noop@zz.chk#1")
	unblock := make(chan struct{})
	done := make(chan Result, 1)
	go func() {
		done <- Explore(t, Scenario{
			Setup: func(testing.TB) World {
				return World{
					Op:     func() { yield.Point("zz.chk") },
					Events: []Event{{Name: "noop", Do: func() {}}},
					Check: func() error {
						<-unblock
						return nil
					},
				}
			},
			Points: []string{"zz.chk"},
		})
	}()
	select {
	case res := <-done:
		close(unblock)
		if len(res.Fails) == 0 {
			t.Fatalf("hung Check returned 0 failures (%s)", res.Summary())
		}
	case <-time.After(10 * hang):
		close(unblock)
		<-done
		t.Fatalf("Check hung past %v without triggering the %v hang guard", 10*hang, hang)
	}
}

// around("before") and around("after") also run outside the hang guard
// (interleave.go:422, 452). An event that deadlocks at "after" (e.g. waiting
// on a lock Op leaked) hangs the test binary instead of failing after `hang`.
func TestZZTgrev2HangInAfterEventIsGuarded(t *testing.T) {
	was := hang
	hang = 50 * time.Millisecond
	t.Cleanup(func() { hang = was })

	t.Setenv("INTERLEAVE_ORDER", "stuck@after")
	unblock := make(chan struct{})
	done := make(chan Result, 1)
	go func() {
		done <- Explore(t, Scenario{
			Setup: func(testing.TB) World {
				return World{
					Op:     func() { yield.Point("zz.after") },
					Events: []Event{{Name: "stuck", Do: func() { <-unblock }}},
					Check:  func() error { return nil },
				}
			},
			Points: []string{"zz.after"},
		})
	}()
	select {
	case res := <-done:
		close(unblock)
		if len(res.Fails) == 0 {
			t.Fatalf("hung after event returned 0 failures (%s)", res.Summary())
		}
	case <-time.After(10 * hang):
		close(unblock)
		<-done
		t.Fatalf("after event hung past %v without triggering the %v hang guard", 10*hang, hang)
	}
}
