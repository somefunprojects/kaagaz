package agentport_test

import (
	"bytes"
	"log"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/agentport"
	"github.com/somefunprojects/kaagaz/agentport/fake"
	"github.com/somefunprojects/kaagaz/comments"
)

// hangPort's Subscribe to s1 does not return until gate closes: a harness
// that waits on a remote session that is gone (R25: sessions move to remote
// machines).
type hangPort struct {
	agentport.Port
	gate chan struct{}
}

func (p hangPort) Subscribe(id agentport.SessionID, fn func(agentport.Event)) (func(), error) {
	if id == s1 {
		<-p.gate
		return func() {}, nil
	}
	return p.Port.Subscribe(id, fn)
}

// Class: timer (vanished session). The batch the agent had when the editor
// stopped must become Uncertain within Silence when its session never
// answers after the restart. A Subscribe that never returns is the most
// silent session there is, yet the timer counts only from a Subscribe that
// returned, so the batch reads "agent working" for ever (and the worker,
// stuck in Subscribe, serves no other session meanwhile).
func TestZZReview1cHangingSubscribeNeverTurnsUncertain(t *testing.T) {
	r := newRig(t, agentport.StateIdle, agentport.Caps{})
	b := r.seal(1)
	r.send(b, s1)
	r.is(b, comments.Delivered)
	r.out.Close()

	gate := make(chan struct{})
	agent2 := hangPort{fake.New(agentport.SessionInfo{ID: s2, State: agentport.StateIdle, Active: true}), gate}
	out2 := agentport.NewOutbox(agent2, r.book, agentport.OutboxOptions{Silence: 40 * time.Millisecond})
	defer out2.Close()
	defer close(gate)
	deadline := time.Now().Add(2 * time.Second)
	for {
		d, _ := out2.Delivery(b.ID)
		if d.State == comments.Uncertain {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("2 s after a restart with Silence 40ms, the batch of a session whose Subscribe never returns is %s (%q)", d.State, d.Detail)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// latePort subscribes to s1 at once but lets its first event through only
// after delay: a slow session that does come back inside the window.
type latePort struct {
	agentport.Port
	delay time.Duration
}

func (p latePort) Subscribe(id agentport.SessionID, fn func(agentport.Event)) (func(), error) {
	if id != s1 {
		return p.Port.Subscribe(id, fn)
	}
	var mu sync.Mutex
	cancel := func() {}
	stopped := false
	time.AfterFunc(p.delay, func() {
		mu.Lock()
		defer mu.Unlock()
		if stopped {
			return
		}
		cancel, _ = p.Port.Subscribe(id, fn)
	})
	return func() {
		mu.Lock()
		defer mu.Unlock()
		stopped = true
		cancel()
	}, nil
}

// Class: fault line (shown, then lost). The editor shows Outbox.Fault as
// "outbox: <error> (see the terminal)". A panic the Outbox recovers on its
// own goroutines must therefore be on the terminal (the log) with what is
// needed to find it; safego.Call only returns it, and the Outbox keeps it
// without logging, so the terminal the line points to holds nothing.
func TestZZReview1cOutboxFaultIsOnTheTerminal(t *testing.T) {
	var buf bytes.Buffer
	var mu sync.Mutex
	prev := log.Writer()
	log.SetOutput(writerFunc(func(p []byte) (int, error) { mu.Lock(); defer mu.Unlock(); return buf.Write(p) }))
	defer log.SetOutput(prev)

	r := newRig(t, agentport.StateIdle, agentport.Caps{})
	r.out.Close()
	out := agentport.NewOutbox(r.agent, r.book, agentport.OutboxOptions{OnChange: func(agentport.Delivery) { panic("review1c-boom") }})
	defer out.Close()
	b := r.seal(1)
	if err := out.Send(b, s1); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for out.Fault() == nil {
		if time.Now().After(deadline) {
			t.Fatalf("no Fault after a panic in OnChange")
		}
		time.Sleep(5 * time.Millisecond)
	}
	mu.Lock()
	logged := buf.String()
	mu.Unlock()
	if !strings.Contains(logged, "review1c-boom") {
		t.Errorf("Fault() = %q, but the log (the terminal the editor's line points to) has nothing of it: %q", out.Fault(), logged)
	}
}

type writerFunc func([]byte) (int, error)

func (f writerFunc) Write(p []byte) (int, error) { return f(p) }
