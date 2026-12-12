// Package fake is a scriptable agent for tests: an agentport.Port whose
// sessions accept, queue, refuse, are busy, lose the connection mid-send,
// answer late and answer twice, exactly as the test says.
//
// Each session has a script of Steps; every Send consumes the next one
// (Accept when the script is empty). The test then plays the agent with Say,
// Reply and EndTurn, as often and as late as it likes. Attempts and Received
// tell what was tried and what the agent really got.
package fake

import (
	"context"
	"fmt"
	"sync"

	"github.com/somefunprojects/kaagaz/agentport"
	"github.com/somefunprojects/kaagaz/comments"
)

// Step is what the agent does with one Send.
type Step struct {
	kind    stepKind
	reason  string
	arrives bool
	gate    <-chan struct{}
}

type stepKind int

const (
	accept stepKind = iota
	queue
	reject
	busy
	disconnected
	drop
)

// Accept takes the prompt and starts a turn (the session becomes running).
func Accept() Step { return Step{kind: accept} }

// Queue takes the prompt and holds it behind the running turn.
func Queue() Step { return Step{kind: queue} }

// Reject refuses the prompt for good.
func Reject(reason string) Step { return Step{kind: reject, reason: reason} }

// Busy answers that the session cannot take a prompt now.
func Busy() Step { return Step{kind: busy} }

// Disconnected answers that nothing could be sent.
func Disconnected() Step { return Step{kind: disconnected} }

// Drop loses the connection in the middle of the send. With arrives the
// agent has the prompt (and starts a turn) although Send reports a failure;
// without, it does not. The sender cannot tell the two apart.
func Drop(arrives bool) Step { return Step{kind: drop, arrives: arrives} }

// After makes a step wait until gate is closed (or the Send's context ends,
// which counts as a connection lost mid-send with nothing arrived).
func After(gate <-chan struct{}, s Step) Step { s.gate = gate; return s }

// Attempt is one call of Send.
type Attempt struct {
	Session  agentport.SessionID
	Prompt   agentport.Prompt
	Received bool // the agent has the prompt
	Err      error
	// Info is the session as it was when Send was called.
	Info agentport.SessionInfo
}

type session struct {
	info   agentport.SessionInfo
	script []Step
	subs   map[int]func(agentport.Event)
	open   []string // keys of prompts the agent has and has not finished, in order
}

// Agent is a fake agentport.Port. The zero value is not usable; call New.
type Agent struct {
	mu       sync.Mutex
	emit     sync.Mutex // serialises event delivery
	sessions map[agentport.SessionID]*session
	order    []agentport.SessionID
	attempts []Attempt
	nextSub  int
}

// New returns an agent with the given sessions.
func New(sessions ...agentport.SessionInfo) *Agent {
	a := &Agent{sessions: map[agentport.SessionID]*session{}}
	for _, s := range sessions {
		a.sessions[s.ID] = &session{info: s, subs: map[int]func(agentport.Event){}}
		a.order = append(a.order, s.ID)
	}
	return a
}

// Script appends steps to a session's script.
func (a *Agent) Script(id agentport.SessionID, steps ...Step) {
	a.mu.Lock()
	defer a.mu.Unlock()
	s := a.sessions[id]
	s.script = append(s.script, steps...)
}

// Attempts returns every Send so far.
func (a *Agent) Attempts() []Attempt {
	a.mu.Lock()
	defer a.mu.Unlock()
	return append([]Attempt(nil), a.attempts...)
}

// Received returns the prompts the agent really has, in order, duplicates
// included.
func (a *Agent) Received(id agentport.SessionID) []agentport.Prompt {
	a.mu.Lock()
	defer a.mu.Unlock()
	var out []agentport.Prompt
	for _, at := range a.attempts {
		if at.Received && at.Session == id {
			out = append(out, at.Prompt)
		}
	}
	return out
}

// send delivers ev to the session's subscribers, in order, outside a.mu.
func (a *Agent) send(id agentport.SessionID, ev agentport.Event) {
	a.emit.Lock()
	defer a.emit.Unlock()
	a.mu.Lock()
	s := a.sessions[id]
	if ev.Kind == agentport.EvSession {
		ev.Session = s.info
	}
	var fns []func(agentport.Event)
	for i := range a.nextSub {
		if fn := s.subs[i]; fn != nil {
			fns = append(fns, fn)
		}
	}
	a.mu.Unlock()
	for _, fn := range fns {
		fn(ev)
	}
}

// SetState changes a session's state and reports it.
func (a *Agent) SetState(id agentport.SessionID, st agentport.State) {
	a.mu.Lock()
	a.sessions[id].info.State = st
	a.mu.Unlock()
	a.send(id, agentport.Event{Kind: agentport.EvSession})
}

// SetCaps changes a session's capabilities and reports them.
func (a *Agent) SetCaps(id agentport.SessionID, c agentport.Caps) {
	a.mu.Lock()
	a.sessions[id].info.Caps = c
	a.mu.Unlock()
	a.send(id, agentport.Event{Kind: agentport.EvSession})
}

// Say emits a piece of the agent's message. An empty key leaves the event
// unattributed, as a Port that cannot tell would.
func (a *Agent) Say(id agentport.SessionID, key, text string) {
	a.send(id, agentport.Event{Kind: agentport.EvMessage, Key: key, Text: text})
}

// Reply emits a structured answer to one comment.
func (a *Agent) Reply(id agentport.SessionID, key string, c comments.ID, o comments.Outcome, note string) {
	a.send(id, agentport.Event{Kind: agentport.EvReply, Key: key,
		Reply: agentport.Reply{Comment: c, Outcome: o, Note: note}})
}

// EndTurn ends the turn of the prompt with key (the oldest open one if key
// is empty and the event then carries no key). If that was the last open
// prompt the session becomes idle. Calling it again for the same key emits
// the turn end again: an agent answering twice.
func (a *Agent) EndTurn(id agentport.SessionID, key string, stop agentport.StopReason) {
	a.mu.Lock()
	s := a.sessions[id]
	target := key
	if target == "" && len(s.open) > 0 {
		target = s.open[0]
	}
	was := len(s.open)
	for i, k := range s.open {
		if k == target {
			s.open = append(s.open[:i:i], s.open[i+1:]...)
			break
		}
	}
	idle := was > 0 && len(s.open) == 0 && s.info.State == agentport.StateRunning
	if idle {
		s.info.State = agentport.StateIdle
	}
	a.mu.Unlock()
	a.send(id, agentport.Event{Kind: agentport.EvTurnEnd, Key: key, Stop: stop})
	if idle {
		a.send(id, agentport.Event{Kind: agentport.EvSession})
	}
}

// StartTurn reports that the agent began the turn of a prompt it had queued.
func (a *Agent) StartTurn(id agentport.SessionID, key string) {
	a.send(id, agentport.Event{Kind: agentport.EvTurnStart, Key: key})
}

// Sessions implements agentport.Port.
func (a *Agent) Sessions(context.Context) ([]agentport.SessionInfo, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	var out []agentport.SessionInfo
	for _, id := range a.order {
		out = append(out, a.sessions[id].info)
	}
	return out, nil
}

// Subscribe implements agentport.Port.
func (a *Agent) Subscribe(id agentport.SessionID, fn func(agentport.Event)) (func(), error) {
	a.emit.Lock()
	a.mu.Lock()
	s := a.sessions[id]
	if s == nil {
		a.mu.Unlock()
		a.emit.Unlock()
		return nil, agentport.ErrNoSession
	}
	n := a.nextSub
	a.nextSub++
	s.subs[n] = fn
	info := s.info
	a.mu.Unlock()
	fn(agentport.Event{Kind: agentport.EvSession, Session: info})
	a.emit.Unlock()
	return func() {
		a.mu.Lock()
		delete(s.subs, n)
		a.mu.Unlock()
	}, nil
}

// Send implements agentport.Port by playing the session's next step.
func (a *Agent) Send(ctx context.Context, id agentport.SessionID, p agentport.Prompt) (agentport.Acceptance, error) {
	a.mu.Lock()
	s := a.sessions[id]
	if s == nil {
		a.attempts = append(a.attempts, Attempt{Session: id, Prompt: p, Err: agentport.ErrNoSession})
		a.mu.Unlock()
		return agentport.Acceptance{}, agentport.ErrNoSession
	}
	at := s.info
	step := Accept()
	if len(s.script) > 0 {
		step, s.script = s.script[0], s.script[1:]
	}
	a.mu.Unlock()

	if step.gate != nil {
		select {
		case <-step.gate:
		case <-ctx.Done():
			step = Step{kind: drop}
		}
	}

	var acc agentport.Acceptance
	var err error
	received, started := false, false
	a.mu.Lock()
	switch step.kind {
	case accept:
		received, started = true, true
	case queue:
		received, acc.Queued = true, true
	case reject:
		err = fmt.Errorf("%w: %s", agentport.ErrRejected, step.reason)
	case busy:
		err = agentport.ErrBusy
	case disconnected:
		err = agentport.ErrDisconnected
	case drop:
		received, started = step.arrives, step.arrives
		err = fmt.Errorf("%w (fake)", agentport.ErrUncertain)
	}
	if received {
		s.open = append(s.open, p.Key)
	}
	if started {
		s.info.State = agentport.StateRunning
	}
	a.attempts = append(a.attempts, Attempt{Session: id, Prompt: p, Received: received, Err: err, Info: at})
	a.mu.Unlock()
	if started {
		a.send(id, agentport.Event{Kind: agentport.EvSession})
	}
	return acc, err
}
