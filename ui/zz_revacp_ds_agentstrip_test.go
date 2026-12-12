package ui

import (
	"context"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/agentport"
	"github.com/somefunprojects/kaagaz/agentport/fake"
)

// Found by an independent reviewer (rev-btn-acp), re-run and kept.
// zz_ds: Feature 2 (dt -acp, strip). While a permission request is open the
// agent process is in phase "asking". The person answers with cmd-alt-Y; the
// answer is carried to the agent off the UI goroutine (a slow agent holds it
// for a while). During that wait the question is skipped by pendingQuestion
// (it is busy), and AgentLine's ready branch treats every phase other than
// starting/working as idle: the strip says "ready" although the agent is
// still waiting on the request. A send made then is refused as busy.
type dsAskingPort struct {
	agentport.Port
	phase string
	block chan struct{}
}

func (p *dsAskingPort) AgentStatus() (string, string) { return p.phase, "pid 1" }
func (p *dsAskingPort) Answer(ctx context.Context, id agentport.SessionID, question, option string) error {
	<-p.block
	return nil
}

func TestZZDSAgentStripNotReadyWhileAsking(t *testing.T) {
	block := make(chan struct{})
	sid := agentport.SessionID("s1")
	base := fake.New(agentport.SessionInfo{ID: sid, Title: "fake", Active: true, State: agentport.StateIdle})
	p := &dsAskingPort{Port: base, phase: "asking", block: block}
	w, _, _ := newMemWorkspace(t, map[string]string{"a.go": "package a\n"}, "a.go", func(c *Config) { c.Port = p })
	t.Cleanup(func() { close(block) }) // after the workspace's own Close (LIFO)
	w.ag.sid = sid
	w.agentEvent(agentport.Event{Kind: agentport.EvSession, Session: agentport.SessionInfo{ID: sid, Active: true, State: agentport.StateRequiresAction}})
	w.agentEvent(agentport.Event{Kind: agentport.EvQuestion, Question: &agentport.Question{
		ID: "q1", Title: "Edit a.go",
		Options: []agentport.Option{{ID: "once", Name: "Allow once", Kind: "allow_once"}},
	}})
	if q := w.AgentQuestion(); !strings.Contains(q, "asks") {
		t.Fatalf("before the answer the strip's question is %q", q)
	}
	if !w.answerKey(true) {
		t.Fatal("cmd-alt-Y did not take the question")
	}
	// The answer is on its way (the agent has not taken it yet). The agent
	// is still in "asking"; the strip must not call it ready.
	line, _ := w.AgentLine()
	if strings.Contains(line, "ready") {
		t.Errorf("the strip says %q while the agent still waits on the permission request", line)
	}
}
