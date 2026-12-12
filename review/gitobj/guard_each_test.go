package gitobj

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"
)

// GuardEach hands back every step's result, in order.
func TestGuardEachResults(t *testing.T) {
	got, err := GuardEach(NewBudget(context.Background(), 0, 0), 5, func(i int) int { return i * i })
	if err != nil || len(got) != 5 {
		t.Fatalf("got %v, %v", got, err)
	}
	for i, v := range got {
		if v != i*i {
			t.Fatalf("step %d: %d", i, v)
		}
	}
	if got, err := GuardEach(nil, 0, func(int) int { t.Error("ran"); return 0 }); got != nil || err != nil {
		t.Fatalf("no steps: %v, %v", got, err)
	}
}

// The limit is each step's, as with a GuardValue per step: a run of quick
// steps longer in all than IOTimeout does not time out.
func TestGuardEachLimitIsPerStep(t *testing.T) {
	old := IOTimeout
	IOTimeout = 40 * time.Millisecond
	t.Cleanup(func() { IOTimeout = old })
	start := time.Now()
	got, err := GuardEach(nil, 20, func(i int) int { time.Sleep(10 * time.Millisecond); return i })
	if err != nil || len(got) != 20 {
		t.Fatalf("%d steps, %v", len(got), err)
	}
	if took := time.Since(start); took < 2*IOTimeout {
		t.Fatalf("the run took %v: not longer than the limit, the test proves nothing", took)
	}
}

// A step that hangs gives up with ErrTimeout within IOTimeout of its own
// start, whatever ran before it; the run stops before its next step, and
// what it had returned is closed.
func TestGuardEachHungStep(t *testing.T) {
	old := IOTimeout
	IOTimeout = 50 * time.Millisecond
	t.Cleanup(func() { IOTimeout = old })
	release := make(chan struct{})
	var ran atomic.Int32
	closers := make([]*closer, 6) // made here: the test reads them with no hand-back from the run
	for i := range closers {
		closers[i] = &closer{closed: make(chan struct{})}
	}
	var hungAt atomic.Int64
	start := time.Now()
	got, err := GuardEach(nil, 6, func(i int) *closer {
		ran.Add(1)
		if i < 3 {
			time.Sleep(30 * time.Millisecond) // the run is past one limit before the hang
		}
		if i == 3 {
			hungAt.Store(int64(time.Since(start)))
			<-release
		}
		return closers[i]
	})
	took := time.Since(start)
	if !errors.Is(err, ErrTimeout) || got != nil {
		t.Fatalf("got %v, %v; want nil, ErrTimeout", got, err)
	}
	if over := took - time.Duration(hungAt.Load()); over < IOTimeout || over > IOTimeout+500*time.Millisecond {
		t.Fatalf("gave up %v after the hung step began, want about %v", over, IOTimeout)
	}
	close(release)
	for i := 0; i <= 3; i++ {
		select {
		case <-closers[i].closed:
		case <-time.After(5 * time.Second):
			t.Fatalf("step %d's result was not closed after the give-up", i)
		}
	}
	time.Sleep(20 * time.Millisecond)
	if n := ran.Load(); n != 4 {
		t.Fatalf("%d steps ran, want 4: an abandoned run stops before its next step", n)
	}
}

// The budget's deadline ends a step as it ends a GuardValue: ErrBudget, and
// the budget is spent.
func TestGuardEachBudgetDeadline(t *testing.T) {
	b := NewBudget(context.Background(), 60*time.Millisecond, 0)
	release := make(chan struct{})
	defer close(release)
	start := time.Now()
	_, err := GuardEach(b, 3, func(i int) int {
		if i == 1 {
			<-release
		}
		return i
	})
	if !errors.Is(err, ErrBudget) || !b.Exhausted() {
		t.Fatalf("%v, exhausted %v; want ErrBudget", err, b.Exhausted())
	}
	if took := time.Since(start); took > 2*time.Second {
		t.Fatalf("took %v", took)
	}
	if _, err := GuardEach(b, 1, func(int) int { t.Error("ran on a spent budget"); return 0 }); !errors.Is(err, ErrBudget) {
		t.Fatalf("on a spent budget: %v", err)
	}
}

// A context cancelled mid-run ends it with the context's error.
func TestGuardEachCancel(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	release := make(chan struct{})
	defer close(release)
	_, err := GuardEach(NewBudget(ctx, 0, 0), 4, func(i int) int {
		if i == 2 {
			cancel()
			<-release
		}
		return i
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("%v, want context.Canceled", err)
	}
}

// A panic in a step marks git object reads dead (R100): the run ends with
// ErrDead and hands nothing back (its results would land after the death);
// later runs do not start.
func TestGuardEachPanic(t *testing.T) {
	t.Cleanup(Revive)
	got, err := GuardEach(nil, 5, func(i int) int {
		if i == 2 {
			panic("stat bug")
		}
		return i
	})
	if !errors.Is(err, ErrDead) || got != nil {
		t.Fatalf("got %v, %v; want nil, ErrDead", got, err)
	}
	if _, err := GuardEach(nil, 1, func(int) int { t.Error("ran while dead"); return 0 }); !errors.Is(err, ErrDead) {
		t.Fatalf("a later run: %v", err)
	}
	if _, err := GuardValue(nil, func() (int, error) { return 0, nil }); !errors.Is(err, ErrDead) {
		t.Fatalf("a later GuardValue: %v", err)
	}
}

// A panic in an abandoned run still marks reads dead.
func TestGuardEachPanicAbandoned(t *testing.T) {
	t.Cleanup(Revive)
	old := IOTimeout
	IOTimeout = 20 * time.Millisecond
	t.Cleanup(func() { IOTimeout = old })
	release := make(chan struct{})
	_, err := GuardEach(nil, 2, func(i int) int {
		<-release
		panic("late bug")
	})
	if !errors.Is(err, ErrTimeout) {
		t.Fatalf("%v, want ErrTimeout", err)
	}
	close(release)
	deadline := time.Now().Add(5 * time.Second)
	for deadErr() == nil {
		if time.Now().After(deadline) {
			t.Fatal("the abandoned run's panic did not mark reads dead")
		}
		time.Sleep(time.Millisecond)
	}
}

// A death elsewhere while a step runs stops the run and drops every result:
// they would land after the death.
func TestGuardEachDeathElsewhere(t *testing.T) {
	t.Cleanup(Revive)
	got, err := GuardEach(nil, 4, func(i int) int {
		if i == 1 {
			_, _ = GuardValue(nil, func() (int, error) { panic("another reader's bug") })
		}
		return i
	})
	if !errors.Is(err, ErrDead) || got != nil {
		t.Fatalf("got %v, %v; want nil, ErrDead", got, err)
	}
}
