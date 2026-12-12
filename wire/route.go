package wire

import (
	"context"
	"errors"
	"fmt"

	"github.com/somefunprojects/kaagaz/agentport"
	"github.com/somefunprojects/kaagaz/agentport/textsink"
	"github.com/somefunprojects/kaagaz/internal/display"
)

// Typist is the text-sink route's Typist (agentport/textsink) over a hub:
// the terminals are those the hub's subscribers offered, and typing is an
// EvBatch to the subscriber that owns the terminal, answered by its Ack.
type Typist struct{ H *Hub }

var _ textsink.Typist = Typist{}

// Terminals implements textsink.Typist.
func (t Typist) Terminals(context.Context) ([]agentport.SessionInfo, error) {
	var out []agentport.SessionInfo
	for _, ti := range t.H.Terminals() {
		title := ti.Title
		if title == "" {
			title = "terminal " + ti.Session
		}
		out = append(out, agentport.SessionInfo{
			ID: agentport.SessionID(ti.Session), Title: display.Safe(title), Agent: "terminal",
			Root: ti.Root, State: agentport.StateIdle, Active: ti.Active,
		})
	}
	return out, nil
}

// Type implements textsink.Typist, keeping its promise on errors: a missing
// terminal or a host's NotTyped is ErrNoSession or ErrDisconnected (nothing
// was typed); anything else may have typed part of it.
func (t Typist) Type(ctx context.Context, id agentport.SessionID, text string) error {
	a, err := t.H.HandOver(ctx, string(id), text)
	switch {
	case errors.Is(err, ErrNoTerminal):
		return agentport.ErrNoSession
	case err != nil:
		return err
	}
	switch a.Outcome {
	case Typed:
		return nil
	case NotTyped:
		return fmt.Errorf("%w: %s", agentport.ErrDisconnected, display.Safe(a.Detail))
	}
	return fmt.Errorf("the host typed part of it or cannot tell: %s", display.Safe(a.Detail))
}

// TextRoute is the agentport.Port of the text-sink route over the hub: a
// textsink.Port on Typist{h}. When the host says it submitted the text
// (Ack.Submitted) or later calls Taken, the session is released for the
// next batch; otherwise the next waits (textsink promise 3).
func TextRoute(h *Hub) *Route {
	r := &Route{Port: textsink.New(Typist{H: h}, nil, ""), h: h}
	h.OnTaken(func(s string) { r.Port.Taken(agentport.SessionID(s)) })
	return r
}

// Route is TextRoute's Port.
type Route struct {
	*textsink.Port
	h *Hub
}

// Send implements agentport.Port.
func (r *Route) Send(ctx context.Context, id agentport.SessionID, p agentport.Prompt) (agentport.Acceptance, error) {
	acc, err := r.Port.Send(ctx, id, p)
	if err == nil && acc.HandedOver && r.h.Submitted(string(id)) {
		acc.Detail = "typed into the terminal session and submitted"
		r.Port.Taken(id)
	}
	return acc, err
}
