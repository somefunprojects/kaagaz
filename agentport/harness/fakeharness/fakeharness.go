// Package fakeharness is a harness for tests. It holds agent sessions
// (agentport/fake's scriptable agent) and terminal sessions it can type into (a
// textsink.Typist, recording what was typed). It also offers a fake
// clipboard. Script the held sessions with the embedded *fake.Agent's
// Script, Say, Reply, EndTurn, StartTurn.
package fakeharness

import (
	"context"
	"sync"

	"github.com/somefunprojects/kaagaz/agentport"
	"github.com/somefunprojects/kaagaz/agentport/fake"
)

// Harness is a fake harness. Make it with New.
type Harness struct {
	*fake.Agent

	mu        sync.Mutex
	terminals []agentport.SessionInfo
	typed     map[agentport.SessionID][]string
	typeErrs  []error // returned by the next Type calls, in order; nil types
	partial   bool    // a failing Type still typed the text
}

// New returns a harness holding the agent sessions held and the terminal
// sessions terminals.
func New(held []agentport.SessionInfo, terminals []agentport.SessionInfo) *Harness {
	return &Harness{Agent: fake.New(held...), terminals: terminals,
		typed: map[agentport.SessionID][]string{}}
}

// FailType makes the next Type calls return errs in order (nil: succeed).
// With typed, a failing call still typed the text, as a link that broke
// after the keystrokes went out would.
func (h *Harness) FailType(typed bool, errs ...error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.typeErrs = append(h.typeErrs, errs...)
	h.partial = typed
}

// Terminals implements textsink.Typist.
func (h *Harness) Terminals(context.Context) ([]agentport.SessionInfo, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]agentport.SessionInfo(nil), h.terminals...), nil
}

// Type implements textsink.Typist.
func (h *Harness) Type(_ context.Context, id agentport.SessionID, text string) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	known := false
	for _, t := range h.terminals {
		known = known || t.ID == id
	}
	if !known {
		return agentport.ErrNoSession
	}
	var err error
	if len(h.typeErrs) > 0 {
		err, h.typeErrs = h.typeErrs[0], h.typeErrs[1:]
	}
	if err == nil || h.partial {
		h.typed[id] = append(h.typed[id], text)
	}
	return err
}

// Typed returns what was typed into a terminal session, in order.
func (h *Harness) Typed(id agentport.SessionID) []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]string(nil), h.typed[id]...)
}

// Clipboard is a fake clipboard: it keeps every text set, in order.
type Clipboard struct {
	mu    sync.Mutex
	texts []string
	Err   error // returned by SetText when set; nothing is kept then
}

// SetText implements textsink.Clipboard.
func (c *Clipboard) SetText(text string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.Err != nil {
		return c.Err
	}
	c.texts = append(c.texts, text)
	return nil
}

// Texts returns every text the clipboard held, in order.
func (c *Clipboard) Texts() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]string(nil), c.texts...)
}
