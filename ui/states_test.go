package ui

import (
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/agentport/fake"
	"github.com/somefunprojects/kaagaz/comments"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/ui/demoagent"
)

func (s *surface) until(what string, cond func() bool) {
	s.t.Helper()
	for end := time.Now().Add(20 * time.Second); !cond(); {
		if time.Now().After(end) {
			s.t.Fatalf("waited in vain for %s: %+v, %q", what, s.w.Summary(), s.w.Message())
		}
		s.frame()
		time.Sleep(2 * time.Millisecond)
	}
	s.frame()
}

// A connection lost during the send leaves the batch UNCERTAIN, visibly;
// nothing is sent again until the user says so.
func TestUncertainDeliveryIsShownAndRetriedOnlyByHand(t *testing.T) {
	l, _ := newLoop(t)
	defer l.Close()
	l.Agent.Fake.Script(demoagent.Session, fake.Drop(false))
	s := newSurface(t, l.W)
	d := s.driver()
	s.settle()
	d.GoTo("func Dist")
	d.Chord('K', 0)
	d.Type("say the unit")
	d.Key(port.KeyEnter, 0)
	d.Press("ctrl-alt-enter")
	id := l.W.commentsBy("say the unit")[0].ID
	s.until("the batch to become uncertain", func() bool { return strings.HasPrefix(l.W.DeliveryOf(id), "UNCERTAIN") })
	if line, _ := l.W.AgentLine(); !strings.Contains(line, "UNCERTAIN") {
		t.Fatalf("agent line %q", line)
	}
	if !strings.Contains(strings.Join(l.W.Hints(), "|"), "ctrl-alt-shift-enter") {
		t.Fatalf("the strip does not offer the retry: %v", l.W.Hints())
	}
	for range 30 {
		s.frame()
	}
	if n := len(l.Agent.Fake.Attempts()); n != 1 {
		t.Fatalf("%d sends without the user asking, want 1", n)
	}
	d.Press("ctrl-alt-shift-enter")
	s.until("the retry to arrive", func() bool { return strings.HasPrefix(l.W.DeliveryOf(id), "sent") })
	l.Agent.RunPending()
	s.until("the answer", func() bool { return strings.HasPrefix(l.W.DeliveryOf(id), "done: edited") })
	if v, _ := l.Book.Get(id); v.Outcome != comments.Edited {
		t.Fatalf("outcome %q", v.Outcome)
	}
}
