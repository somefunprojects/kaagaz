package gitobj

import (
	"context"
	"errors"
	"testing"
	"time"
)

// closer records that it was closed.
type closer struct{ closed chan struct{} }

func (c *closer) Close() error { close(c.closed); return nil }

// TestGuardValueGiveUp: a guarded call that outlives the budget's deadline
// gives the zero value and ErrBudget; the value it returns later is not
// handed to anyone and, being an io.Closer, is closed (an opened file does
// not leak). Under -race this also shows that nothing the caller reads is
// written by the late call.
func TestGuardValueGiveUp(t *testing.T) {
	b := NewBudget(context.Background(), 50*time.Millisecond, 0)
	release := make(chan struct{})
	// Released by a timer, not by the test goroutine: no happens-before
	// edge from the caller's reads to the late call's work.
	time.AfterFunc(200*time.Millisecond, func() { close(release) })
	c := &closer{closed: make(chan struct{})}
	got, err := GuardValue(b, func() (*closer, error) {
		<-release
		return c, nil
	})
	if !errors.Is(err, ErrBudget) || got != nil {
		t.Fatalf("got %v, %v; want nil, ErrBudget", got, err)
	}
	if !b.Exhausted() {
		t.Error("budget not marked used up after its deadline passed in a guarded call")
	}
	select {
	case <-c.closed:
	case <-time.After(5 * time.Second):
		t.Fatal("the abandoned result was not closed")
	}
}

// TestGuardValueResult: a call that returns in time hands back its value
// with its error, both as returned.
func TestGuardValueResult(t *testing.T) {
	errX := errors.New("x")
	v, err := GuardValue(nil, func() (int, error) { return 7, errX })
	if v != 7 || err != errX {
		t.Fatalf("got %v, %v; want 7, x", v, err)
	}
	// A nil Closer abandoned is not closed (no panic).
	old := IOTimeout
	IOTimeout = 20 * time.Millisecond
	defer func() { IOTimeout = old }()
	release := make(chan struct{})
	done := make(chan struct{})
	time.AfterFunc(100*time.Millisecond, func() { close(release) })
	if _, err := GuardValue(nil, func() (*closer, error) {
		defer time.AfterFunc(10*time.Millisecond, func() { close(done) })
		<-release
		return nil, nil
	}); !errors.Is(err, ErrTimeout) {
		t.Fatalf("got %v, want ErrTimeout", err)
	}
	<-done
	time.Sleep(20 * time.Millisecond)
	// A used-up budget gives up at once.
	b := NewBudget(context.Background(), time.Minute, 0)
	b.Exhaust()
	if _, err := GuardValue(b, func() (int, error) { t.Error("ran on a used-up budget"); return 0, nil }); !errors.Is(err, ErrBudget) {
		t.Fatalf("got %v, want ErrBudget", err)
	}
}

// TestGuardValueAbandoned: an abandoned call that panics does not end the
// process, and stops git object reads until Revive; a Closer returned with
// an error is closed and not handed back.
func TestGuardValueAbandoned(t *testing.T) {
	old := IOTimeout
	IOTimeout = 10 * time.Millisecond
	defer func() { IOTimeout = old }()
	release := make(chan struct{})
	late := make(chan struct{})
	time.AfterFunc(50*time.Millisecond, func() { close(release) })
	if _, err := GuardValue(nil, func() (int, error) {
		<-release
		close(late)
		panic("late")
	}); !errors.Is(err, ErrTimeout) {
		t.Fatalf("got %v, want ErrTimeout", err)
	}
	<-late
	time.Sleep(50 * time.Millisecond) // the late panic is recovered meanwhile

	// R100 (front's ruling): the panic stopped git object reads for the
	// process until revived; nothing runs meanwhile.
	if _, err := GuardValue(nil, func() (int, error) { t.Error("ran while git object reads were stopped"); return 0, nil }); !errors.Is(err, ErrDead) {
		t.Fatalf("after a panic: %v, want ErrDead", err)
	}
	Revive()

	errX := errors.New("x")
	c := &closer{closed: make(chan struct{})}
	got, err := GuardValue(nil, func() (*closer, error) { return c, errX })
	if got != nil || err != errX {
		t.Fatalf("got %v, %v; want nil, x", got, err)
	}
	select {
	case <-c.closed:
	default:
		t.Error("a Closer returned with an error was not closed")
	}
}
