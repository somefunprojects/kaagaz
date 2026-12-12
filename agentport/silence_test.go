package agentport_test

import (
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/agentport"
	"github.com/somefunprojects/kaagaz/agentport/fake"
	"github.com/somefunprojects/kaagaz/comments"
)

// silentPort subscribes to s1 without error and never reports from it: a
// session that went away without the Port noticing. asked receives once
// the Outbox has asked to subscribe to s1, which is when its silence starts.
type silentPort struct {
	agentport.Port
	asked chan struct{}
}

func newSilentPort() silentPort {
	return silentPort{fake.New(agentport.SessionInfo{ID: s2, State: agentport.StateIdle, Active: true}), make(chan struct{}, 1)}
}

func (p silentPort) Subscribe(id agentport.SessionID, fn func(agentport.Event)) (func(), error) {
	if id == s1 {
		select {
		case p.asked <- struct{}{}:
		default:
		}
		return func() {}, nil
	}
	return p.Port.Subscribe(id, fn)
}

// A batch the agent had when the editor stopped, whose session is gone after
// the restart, becomes Uncertain by the Silence timer alone: nobody Kicks.
// The timer runs on a fake clock: the batch must still be Delivered one
// nanosecond before the silence is up and Uncertain at it.
func TestSilenceMakesAVanishedSessionsBatchUncertain(t *testing.T) {
	r := newRig(t, agentport.StateIdle, agentport.Caps{})
	b := r.seal(1)
	r.send(b, s1)
	r.is(b, comments.Delivered)
	r.out.Close()

	clock := agentport.UseFakeSilence(t)
	const silence = 40 * time.Millisecond
	agent2 := newSilentPort()
	out2 := agentport.NewOutbox(agent2, r.book, agentport.OutboxOptions{Silence: silence})
	defer out2.Close()
	<-agent2.asked // a hang here ends with the test binary's own timeout
	clock.Advance(silence - time.Nanosecond)
	if d, _ := out2.Delivery(b.ID); d.State != comments.Delivered {
		t.Fatalf("before the silence was up the batch is %s (%q)", d.State, d.Detail)
	}
	clock.Advance(time.Nanosecond)
	if d, _ := out2.Delivery(b.ID); d.State != comments.Uncertain {
		t.Fatalf("after %v of silence the batch of vanished session %s is %s (%q)", silence, s1, d.State, d.Detail)
	}
	if err := out2.Abandon(b.ID); err != nil {
		t.Fatalf("Abandon of the uncertain batch: %v", err)
	}
}

// With the timer off, nothing changes without Kick (the old behaviour): no
// silence timer is started at all, and the settled Outbox leaves the batch.
func TestSilenceOffLeavesItToKick(t *testing.T) {
	r := newRig(t, agentport.StateIdle, agentport.Caps{})
	b := r.seal(1)
	r.send(b, s1)
	r.is(b, comments.Delivered)
	r.out.Close()

	clock := agentport.UseFakeSilence(t)
	agent2 := newSilentPort()
	out2 := agentport.NewOutbox(agent2, r.book, agentport.OutboxOptions{Silence: -1})
	defer out2.Close()
	<-agent2.asked // a hang here ends with the test binary's own timeout
	if n := clock.Asked(); n != 0 {
		t.Fatalf("with Silence off %d silence timers were started", n)
	}
	if d, _ := out2.Delivery(b.ID); d.State != comments.Delivered {
		t.Fatalf("with Silence off the batch moved by itself: %s", d.State)
	}
	out2.Kick()
	if d, _ := out2.Delivery(b.ID); d.State != comments.Uncertain {
		t.Fatalf("after Kick: %s", d.State)
	}
}
