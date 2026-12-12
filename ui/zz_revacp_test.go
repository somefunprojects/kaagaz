package ui

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/agentport"
	"github.com/somefunprojects/kaagaz/agentport/fake"
	"github.com/somefunprojects/kaagaz/port"
)

// revAnswerPort is a fake Port that can carry answers and records them.
type revAnswerPort struct {
	*fake.Agent
	mu  sync.Mutex
	got []string // "question=option"
}

func (p *revAnswerPort) Answer(_ context.Context, _ agentport.SessionID, q, opt string) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.got = append(p.got, q+"="+opt)
	return nil
}

func (p *revAnswerPort) answers() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]string(nil), p.got...)
}

func revQuestion(id, title string) agentport.Event {
	return agentport.Event{Kind: agentport.EvQuestion, Key: "k1", Question: &agentport.Question{ID: id, Title: title,
		Options: []agentport.Option{{ID: "once", Kind: "allow_once"}, {ID: "always", Kind: "allow_always"}, {ID: "no", Kind: "reject_once"}}}}
}

func revSession(st agentport.State) agentport.Event {
	return agentport.Event{Kind: agentport.EvSession, Session: agentport.SessionInfo{ID: "s1", State: st, Active: true}}
}

// Reviewer (rev-btn-acp): cmd-alt-Y answers whatever question is
// oldest when the key arrives, not the one the strip showed. The agent's
// questions arrive off the UI goroutine at any time; when the request the
// person is reading is withdrawn (its tool call cancelled, the session left
// requires-action) and another arrives before the next frame, the key
// allows a request the person never saw. (R38 set the rule for save: keys
// act on what the strip painted, by identity.) What the person sees: the
// strip says "agent asks: Edit a.go", they press cmd-alt-Y, and the agent
// is allowed "Run rm -rf build" instead.
func TestZZRevACPKeyAllowsOnlyTheQuestionShown(t *testing.T) {
	var p *revAnswerPort
	w, _, s := newMemWorkspace(t, map[string]string{"a.go": "package a\n"}, "a.go", func(c *Config) {
		p = &revAnswerPort{Agent: c.Port.(*fake.Agent)}
		c.Port = p
	})
	if !w.ag.on {
		t.Fatal("the workspace does not watch the agent")
	}
	s.frame()
	w.agentEvent(revSession(agentport.StateRequiresAction))
	w.agentEvent(revQuestion("q1", "Edit a.go"))
	s.frame()
	if q := w.AgentQuestion(); !strings.Contains(q, "Edit a.go") {
		t.Fatalf("strip shows %q, want the question about a.go", q)
	}
	// q1 is withdrawn and q2 arrives between two frames
	w.agentEvent(revSession(agentport.StateRunning))
	w.agentEvent(revSession(agentport.StateRequiresAction))
	w.agentEvent(revQuestion("q2", "Run rm -rf build"))
	w.Event(s.h, port.KeyEvent{Key: port.KeyRune, Rune: 'y', Mods: port.ModCtrl | port.ModAlt})
	deadline := time.Now().Add(2 * time.Second)
	for len(p.answers()) == 0 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	for _, a := range p.answers() {
		if strings.HasPrefix(a, "q2=") && a != "q2=" {
			t.Fatalf("the key answered %q: allowed a request the strip never showed (it showed q1 \"Edit a.go\")", a)
		}
	}
}
