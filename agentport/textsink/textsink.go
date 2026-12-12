// Package textsink is the route for terminal agents (R26, agentport.RouteText):
// a batch, rendered by agentport.Render like on every other route, is handed
// as plain text to something that types it into the session's terminal
// (a Typist, which the harness implements) or, when nothing else exists, to
// the clipboard (a Clipboard, which the GUI side implements).
//
// Promises:
//
//  1. Never "delivered": a successful hand-over is Acceptance{HandedOver},
//     which the Outbox records as comments.HandedOver, a final state. No
//     Port method of this package reports a turn, a reply or a message, so
//     no answer comes back on this route.
//  2. The text handed over is one of the renderer's two forms, unchanged:
//     Prompt.Compact (agentport DECISIONS 16) by default, Prompt.Text (the
//     rich form every other route carries) when the Port is set to rich
//     (SetRich) or the Prompt has no compact form (not made by Render).
//     Prompt.Files are not passed (the text names every file).
//  3. One at a time, by a claim: Send checks that the session is free and
//     claims it in one step under one lock, so of any number of callers
//     (Outboxes, windows) one types and the rest get agentport.ErrBusy
//     without anything being typed. The claim is held while typing, after
//     a hand-over (until a human calls Taken: the clipboard is not
//     overwritten before it was pasted, a second batch is not typed over
//     the first) and after a hand-over that failed part way (until a human
//     calls Taken to say the terminal is clear: the next batch is never
//     typed onto a half-typed one). While claimed the session reports
//     agentport.StateHandedOver, never idle.
//  4. Errors say what is known: a Clipboard error means the clipboard does
//     not hold the text (agentport.ErrDisconnected: nothing was handed over);
//     a Typist's ErrNoSession or ErrDisconnected means nothing was typed;
//     any other Typist error may have typed part of it (agentport.ErrUncertain),
//     and the session stays claimed (3). Only a whole hand-over is reported
//     as Acceptance{HandedOver}.
//  5. Only sessions this route lists are acted on: the clipboard when there
//     is one, and the terminals the Typist lists (looked up at every Send).
//     An empty id, "clipboard" without a clipboard, or an unlisted terminal
//     is agentport.ErrNoSession, and nothing is handed to the Typist.
//  6. Taken emits agentport.EvTaken keyed with the batch it releases, or
//     unkeyed when this Port has no hand-over on record for the session
//     (it started after the hand-over), so an Outbox can release a hold it
//     kept across a restart. Taken while text is being typed does nothing.
//
// Nothing here imports Gio or any UI package.
package textsink

import (
	"context"
	"errors"
	"fmt"
	"sync"

	"github.com/somefunprojects/kaagaz/agentport"
)

// Typist types text into terminal agents' sessions. The harness implements
// it; it owns the terminals.
type Typist interface {
	// Terminals lists the terminal sessions text can be typed into. Their
	// State is used only when it is StateDisconnected; Caps are ignored.
	Terminals(ctx context.Context) ([]agentport.SessionInfo, error)
	// Type types text into the session's terminal as if a human did, and
	// submits it. The text holds line breaks and tabs, so it must reach the
	// agent as one paste (bracketed paste, or the agent's own multi-line
	// input), not as key presses that would submit at the first line break.
	// It holds no other control character (agentport DECISIONS 13), so
	// nothing in it can end a bracketed paste early. It returns when the
	// text has been typed. ErrNoSession and ErrDisconnected must mean that
	// nothing was typed; any other error means some or all of it may have
	// been.
	Type(ctx context.Context, id agentport.SessionID, text string) error
}

// Clipboard holds text for a human to paste.
type Clipboard interface {
	// SetText replaces the clipboard's text. An error means the clipboard
	// does not hold text.
	SetText(text string) error
}

// ClipboardSession is the one session of the clipboard: the human pastes it
// wherever they mean.
const ClipboardSession agentport.SessionID = "clipboard"

// Port is an agentport.Port over a Typist, a Clipboard or both. Either may
// be nil.
type Port struct {
	typist Typist
	clip   Clipboard
	root   string // the clipboard session's Root
	rich   bool   // hand over Prompt.Text, not Prompt.Compact (promise 2)

	emit sync.Mutex // serialises event delivery, in order
	mu   sync.Mutex
	// claims: who holds each session (promise 3). No entry: free.
	claims map[agentport.SessionID]claim
	subs   map[agentport.SessionID]map[int]func(agentport.Event)
	next   int
}

type claimKind int

const (
	typing  claimKind = iota + 1 // a Send is handing text over now
	waiting                      // handed over whole; not yet said taken
	partial                      // typing failed part way: text may be left in the terminal
)

type claim struct {
	kind claimKind
	key  string // the Prompt.Key of the batch that holds it
}

func (c claim) String() string {
	switch c.kind {
	case typing:
		return "another batch is being handed over to this session"
	case waiting:
		return "the previous batch has not been said taken"
	case partial:
		return "the previous batch was typed only in part; clear the terminal and say so (Taken)"
	}
	return "free"
}

// New returns a text sink over typist and clip (either may be nil). root is
// the directory the prompts put on the clipboard name as the root of their
// paths ("" for "the workspace root"); a terminal session's root is its
// SessionInfo.Root, as the Typist reports it.
func New(typist Typist, clip Clipboard, root string) *Port {
	return &Port{typist: typist, clip: clip, root: root,
		claims: map[agentport.SessionID]claim{},
		subs:   map[agentport.SessionID]map[int]func(agentport.Event){}}
}

// SetRich chooses the form handed over (promise 2): the rich form when on,
// the compact form (the default) when off. It applies to the next Send.
func (p *Port) SetRich(on bool) {
	p.mu.Lock()
	p.rich = on
	p.mu.Unlock()
}

// text returns the form of pr that this Port hands over (promise 2).
func (p *Port) text(pr agentport.Prompt) string {
	p.mu.Lock()
	rich := p.rich
	p.mu.Unlock()
	if rich || pr.Compact == "" {
		return pr.Text
	}
	return pr.Compact
}

// lookup returns the session as its holder lists it, or ErrNoSession if
// this route does not list it (promise 5). p.mu is not held.
func (p *Port) lookup(ctx context.Context, id agentport.SessionID) (agentport.SessionInfo, error) {
	var s agentport.SessionInfo
	switch {
	case id == "":
		return s, agentport.ErrNoSession
	case id == ClipboardSession:
		if p.clip == nil {
			return s, agentport.ErrNoSession
		}
		return agentport.SessionInfo{ID: id, Title: "clipboard", Agent: "paste by hand", Root: p.root}, nil
	case p.typist == nil:
		return s, agentport.ErrNoSession
	}
	list, err := p.typist.Terminals(ctx)
	if err != nil {
		return s, err
	}
	for _, t := range list {
		if t.ID == id {
			return t, nil
		}
	}
	return s, agentport.ErrNoSession
}

// info returns the session as this Port reports it. p.mu is not held.
func (p *Port) info(ctx context.Context, id agentport.SessionID) (agentport.SessionInfo, error) {
	s, err := p.lookup(ctx, id)
	if err != nil {
		return s, err
	}
	return p.state(s), nil
}

// state sets what the route can say of a session: handed over while it is
// claimed (promise 3), disconnected if its holder says so, otherwise idle
// (typing is all this route can do; whether the agent is busy is for
// whoever reads the terminal). It never claims a queue.
func (p *Port) state(s agentport.SessionInfo) agentport.SessionInfo {
	p.mu.Lock()
	defer p.mu.Unlock()
	s.Caps = agentport.Caps{}
	switch {
	case p.claims[s.ID].kind != 0:
		s.State = agentport.StateHandedOver
	case s.State != agentport.StateDisconnected:
		s.State = agentport.StateIdle
	}
	return s
}

// Sessions implements agentport.Port: the typist's terminals, then the
// clipboard.
func (p *Port) Sessions(ctx context.Context) ([]agentport.SessionInfo, error) {
	var out []agentport.SessionInfo
	if p.typist != nil {
		list, err := p.typist.Terminals(ctx)
		if err != nil {
			return nil, err
		}
		for _, t := range list {
			if t.ID != ClipboardSession && t.ID != "" {
				out = append(out, p.state(t))
			}
		}
	}
	if p.clip != nil {
		s, _ := p.info(ctx, ClipboardSession)
		out = append(out, s)
	}
	return out, nil
}

// Send implements agentport.Port: it hands the prompt's text over and, on
// success, reports Acceptance{HandedOver}. It never reports Delivered.
func (p *Port) Send(ctx context.Context, id agentport.SessionID, pr agentport.Prompt) (acc agentport.Acceptance, err error) {
	s, err := p.lookup(ctx, id)
	switch {
	case errors.Is(err, agentport.ErrNoSession):
		return acc, err
	case err != nil:
		return acc, fmt.Errorf("%w: cannot list the terminals: %v", agentport.ErrDisconnected, err)
	case s.State == agentport.StateDisconnected:
		return acc, fmt.Errorf("%w: its holder reports the terminal disconnected", agentport.ErrDisconnected)
	}
	// Check and claim in one step: nothing else hands text to the session
	// until this claim is released.
	p.mu.Lock()
	if c := p.claims[id]; c.kind != 0 {
		p.mu.Unlock()
		return acc, fmt.Errorf("%w: %s", agentport.ErrBusy, c)
	}
	p.claims[id] = claim{kind: typing, key: pr.Key}
	p.mu.Unlock()
	// What the claim becomes. Unless the hand-over is known to have done
	// nothing or all of it, part of it may be in the terminal: a panic in
	// the Typist included.
	after := partial
	defer func() {
		p.mu.Lock()
		if after == 0 {
			delete(p.claims, id)
		} else {
			p.claims[id] = claim{kind: after, key: pr.Key}
		}
		p.mu.Unlock()
		if after != 0 {
			p.report(context.WithoutCancel(ctx), id, true)
		}
	}()
	text := p.text(pr)
	if id == ClipboardSession {
		if err := p.clip.SetText(text); err != nil {
			after = 0
			return acc, fmt.Errorf("%w: the clipboard did not take the text: %v", agentport.ErrDisconnected, err)
		}
		after = waiting
		return agentport.Acceptance{HandedOver: true, Detail: "copied to the clipboard; paste it into the agent's session"}, nil
	}
	if err := p.typist.Type(ctx, id, text); err != nil {
		if errors.Is(err, agentport.ErrNoSession) || errors.Is(err, agentport.ErrDisconnected) {
			after = 0
			return acc, err
		}
		return acc, fmt.Errorf("%w: typing into the terminal failed part way or at an unknown point: %v", agentport.ErrUncertain, err)
	}
	after = waiting
	return agentport.Acceptance{HandedOver: true, Detail: "typed into the terminal session"}, nil
}

// Taken is the human saying the last batch handed to the session was taken
// (pasted, or seen in the terminal), or that a half-typed one was cleared,
// so the next may be handed over. It changes no batch's state here; it
// emits EvTaken (promise 6), on which an Outbox records the batch taken.
// While a batch is being typed it does nothing: that claim is not the
// human's to release.
func (p *Port) Taken(id agentport.SessionID) {
	p.mu.Lock()
	c := p.claims[id]
	if c.kind == typing {
		p.mu.Unlock()
		return
	}
	delete(p.claims, id)
	p.mu.Unlock()
	p.report(context.Background(), id, c.kind != 0, agentport.Event{Kind: agentport.EvTaken, Key: c.key})
}

// report sends first extra, then (if session) an EvSession with the
// session's state, to the session's subscribers.
func (p *Port) report(ctx context.Context, id agentport.SessionID, session bool, extra ...agentport.Event) {
	p.emit.Lock()
	defer p.emit.Unlock()
	evs := extra
	if session {
		s, err := p.info(ctx, id)
		if err != nil {
			s = p.state(agentport.SessionInfo{ID: id, State: agentport.StateDisconnected})
		}
		evs = append(evs, agentport.Event{Kind: agentport.EvSession, Session: s})
	}
	p.mu.Lock()
	var fns []func(agentport.Event)
	for i := range p.next {
		if fn := p.subs[id][i]; fn != nil {
			fns = append(fns, fn)
		}
	}
	p.mu.Unlock()
	for _, fn := range fns {
		for _, ev := range evs {
			fn(ev)
		}
	}
}

// Subscribe implements agentport.Port. The events are EvSession and EvTaken.
func (p *Port) Subscribe(id agentport.SessionID, fn func(agentport.Event)) (func(), error) {
	p.emit.Lock()
	defer p.emit.Unlock()
	s, err := p.info(context.Background(), id)
	if err != nil {
		return nil, err
	}
	p.mu.Lock()
	n := p.next
	p.next++
	if p.subs[id] == nil {
		p.subs[id] = map[int]func(agentport.Event){}
	}
	p.subs[id][n] = fn
	p.mu.Unlock()
	fn(agentport.Event{Kind: agentport.EvSession, Session: s})
	return func() {
		p.mu.Lock()
		delete(p.subs[id], n)
		p.mu.Unlock()
	}, nil
}
