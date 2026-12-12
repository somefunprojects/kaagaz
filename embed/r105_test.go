package embed

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/internal/loadbudget"
)

// R105 (front, 2026-11-26): Close, Sleep, SaveAll, DiscardAll and
// CloseDiscard wait for input under way to be taken in, then decide. The
// wait is bounded (inputWait), holds no lock the host's thread could need
// (R101), and a host never sees a transient "busy": past the bound it is
// ErrInputStuck, exported and documented.

// r105Input holds the input gate open as an input being taken in (what
// client.Event and the input method's edits do) until the returned func.
func r105Input(t *testing.T, r *rig) (end func()) {
	t.Helper()
	if !r.ed.cl.enter() {
		t.Fatal("the input gate is shut")
	}
	var once bool
	return func() {
		if !once {
			once = true
			r.ed.cl.leave()
		}
	}
}

// TestR105CloseRacingAFocusEvent: Close right after Open, racing the
// focus event the view delivers on its own goroutine (the shape that made
// TestCloseIsIdempotentAndStopsCallbacks fail under load): Close is nil
// both times, never "busy", and Done comes. Stress: see the report's
// command (GOMAXPROCS=2, -race, -count, CPU burners).
func TestR105CloseRacingAFocusEvent(t *testing.T) {
	r := newRig(t, Options{Root: localRoot(t)})
	r.open("a.go", Lines{})
	for i := range 2 {
		if err := r.ed.Close(); err != nil {
			t.Fatalf("Close %d: %v", i+1, err)
		}
	}
	select {
	case <-r.ed.Done():
	case <-time.After(20 * time.Second):
		t.Fatal("Close did not finish")
	}
}

// TestR105CloseWaitsForInputUnderWay: an input under way when Close is
// called is waited for (the person's last key lands), then Close decides:
// nil, closed.
func TestR105CloseWaitsForInputUnderWay(t *testing.T) {
	r := newRig(t, Options{Root: localRoot(t)})
	r.open("a.go", Lines{})
	end := r105Input(t, r)
	go func() {
		time.Sleep(150 * time.Millisecond)
		end()
	}()
	start := time.Now()
	if err := r.ed.Close(); err != nil {
		t.Fatalf("Close with input under way: %v", err)
	}
	if took := time.Since(start); took < 100*time.Millisecond {
		t.Errorf("Close decided in %v, before the input under way ended (150 ms)", took)
	}
	if !r.ed.isClosed() {
		t.Error("not closed")
	}
}

// TestR105NeverEndingInputSaysStuck: an input handler that never ends.
// Close, Sleep, SaveAll and DiscardAll return ErrInputStuck after the
// bound, having done nothing; while they wait, the host's other calls are
// not held up (no lock is held: R101). CloseDiscard closes all the same.
func TestR105NeverEndingInputSaysStuck(t *testing.T) {
	loadbudget.Watch(t)
	const bound = 200 * time.Millisecond
	was := inputWait.Swap(int64(bound))
	defer inputWait.Store(was)
	root, dir := stateRoot(t)
	r := newRig(t, Options{Root: root, StateDir: dir})
	r.open("b.go", Lines{})
	end := r105Input(t, r)
	defer end()

	for _, c := range []struct {
		name string
		call func() error
		also error
	}{
		{"Close", r.ed.Close, nil},
		{"Sleep", r.ed.Sleep, ErrNotAsleep},
		{"SaveAll", func() error { _, err := r.ed.SaveAll(context.Background()); return err }, nil},
		{"DiscardAll", func() error { _, err := r.ed.DiscardAll(context.Background()); return err }, nil},
	} {
		start := time.Now()
		held := make(chan time.Duration, 1)
		go func() { // the host's thread meanwhile: never held up by the wait
			time.Sleep(bound / 4)
			s := time.Now()
			r.ed.SetFrame(1, 2, 300, 200)
			_ = r.ed.Focused()
			_ = r.ed.Unsaved()
			_ = r.ed.State()
			held <- time.Since(s)
		}()
		err := c.call()
		took := time.Since(start)
		if !errors.Is(err, ErrInputStuck) || c.also != nil && !errors.Is(err, c.also) {
			t.Errorf("%s with input that never ends: %v, want ErrInputStuck", c.name, err)
		}
		if took < bound || took > bound+loadbudget.Budget(2*time.Second) {
			t.Errorf("%s answered after %v; the bound is %v", c.name, took, bound)
		}
		if d := <-held; d > loadbudget.Budget(bound/2) {
			t.Errorf("while %s waited, the host's calls took %v: held up by the wait", c.name, d)
		}
		if r.ed.isClosed() {
			t.Fatalf("%s closed the editor although it said ErrInputStuck", c.name)
		}
	}

	r.ed.CloseDiscard() // the person chose to drop: closes all the same, after the bound
	if !r.ed.isClosed() {
		t.Error("CloseDiscard did not close with input stuck")
	}
	end()
	select {
	case <-r.ed.Done():
	case <-time.After(20 * time.Second):
		t.Fatal("Close did not finish")
	}
}

// TestR105CloseNeverWaitsOnAHostCallback (the class from R105's review): a
// host's OnEvent that does not return (waiting for the host's thread)
// holds up none of Close's work: Done closes, and StateDir and the
// host's Book are let go, well within CloseWait; no callback starts after
// Close decided.
func TestR105CloseNeverWaitsOnAHostCallback(t *testing.T) {
	loadbudget.Watch(t)
	root, dir := stateRoot(t)
	book := r101Book(t)
	in, release := make(chan struct{}), make(chan struct{})
	defer close(release)
	var started atomic.Int32
	var once sync.Once
	m := &fakeMaker{}
	ed, err := newEditor(Options{Root: root, StateDir: dir, Book: book, CloseWait: 5 * time.Second, OnEvent: func(Event) {
		started.Add(1)
		once.Do(func() {
			close(in)
			<-release
		})
	}}, m.make)
	if err != nil {
		t.Fatal(err)
	}
	if err := ed.Attach(1); err != nil {
		t.Fatal(err)
	}
	if err := ed.Open("b.go", Lines{}); err != nil {
		t.Fatal(err)
	}
	<-in
	waitFor(t, "b.go open", func() bool { return ed.cl.ws.Load() != nil })
	if err := ed.Close(); err != nil {
		t.Fatal(err)
	}
	startedAtClose := started.Load()
	start := time.Now()
	select {
	case <-ed.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("Done waited for the host's OnEvent")
	}
	if took := time.Since(start); took > loadbudget.Budget(time.Second) {
		t.Errorf("Done came %v after Close: it waited on the host's callback (CloseWait 5 s)", took)
	}
	waitFor(t, "StateDir let go", func() bool {
		holders.Lock()
		defer holders.Unlock()
		for _, h := range holders.m {
			if h == ed.hold {
				return false
			}
		}
		return true
	})
	waitFor(t, "the host's Book let go", func() bool {
		bookHolders.Lock()
		defer bookHolders.Unlock()
		return bookHolders.m[book] == nil
	})
	if n := started.Load(); n != startedAtClose {
		t.Errorf("%d OnEvent calls started after Close decided", n-startedAtClose)
	}
}
