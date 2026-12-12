// Package acptest is a small fake ACP agent for tests: it speaks the agent
// side of protocol version 1 over any reader and writer, and does with each
// prompt what the test's Handler says.
package acptest

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"strconv"
	"sync"
)

// Prompt is a session/prompt request as the peer received it.
type Prompt struct {
	SessionID string
	Text      string   // the text blocks, joined
	Links     []string // the resource_link URIs
}

// Peer is a fake agent. Set its fields before Serve.
type Peer struct {
	// Handler plays one prompt turn, on its own goroutine. Nil ends each
	// turn at once with "end_turn".
	Handler func(t *Turn)
	// ProtocolVersion is what initialize answers. Zero means 1.
	ProtocolVersion int
	// LoadSession advertises and serves session/load.
	LoadSession bool
	// OnLoad, if set, runs during session/load, before its response.
	OnLoad func(p *Peer, sessionID string)

	r io.Reader
	w io.Writer

	wmu sync.Mutex

	mu       sync.Mutex
	prompts  []Prompt
	requests []string // every method received, in order
	sessions int
	nextID   int
	waiting  map[string]chan message
	arrived  []chan struct{} // closed when the next prompt arrives
	turns    sync.WaitGroup
}

// New returns a peer that reads requests from r and writes to w.
func New(r io.Reader, w io.Writer) *Peer {
	return &Peer{r: r, w: w, waiting: map[string]chan message{}}
}

type message struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method,omitempty"`
	Params  json.RawMessage `json:"params,omitempty"`
	Result  json.RawMessage `json:"result,omitempty"`
	Error   json.RawMessage `json:"error,omitempty"`
}

// Raw writes one line as it is.
func (p *Peer) Raw(line string) {
	p.wmu.Lock()
	defer p.wmu.Unlock()
	io.WriteString(p.w, line+"\n")
}

func (p *Peer) send(m message) {
	m.JSONRPC = "2.0"
	line, err := json.Marshal(m)
	if err != nil {
		panic(err)
	}
	p.Raw(string(line))
}

func raw(v any) json.RawMessage {
	out, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	return out
}

// Respond answers the request with id.
func (p *Peer) Respond(id json.RawMessage, result any) { p.send(message{ID: id, Result: raw(result)}) }

// Notify sends a notification.
func (p *Peer) Notify(method string, params any) {
	p.send(message{Method: method, Params: raw(params)})
}

// Update sends a session/update.
func (p *Peer) Update(sessionID string, update map[string]any) {
	p.Notify("session/update", map[string]any{"sessionId": sessionID, "update": update})
}

// Say sends a piece of agent message for a session, in or out of a turn.
func (p *Peer) Say(sessionID, text string) {
	p.Update(sessionID, map[string]any{"sessionUpdate": "agent_message_chunk",
		"content": map[string]any{"type": "text", "text": text}})
}

// Prompts returns the prompts received so far.
func (p *Peer) Prompts() []Prompt {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]Prompt(nil), p.prompts...)
}

// WaitPrompts returns once the peer has received n prompts, or reports
// false when ctx ends first. A client's write returning does not mean the
// peer has read and parsed the prompt yet; this does.
func (p *Peer) WaitPrompts(ctx context.Context, n int) bool {
	for {
		p.mu.Lock()
		if len(p.prompts) >= n {
			p.mu.Unlock()
			return true
		}
		ch := make(chan struct{})
		p.arrived = append(p.arrived, ch)
		p.mu.Unlock()
		select {
		case <-ch:
		case <-ctx.Done():
			return false
		}
	}
}

// Requests returns the methods of every message received so far.
func (p *Peer) Requests() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]string(nil), p.requests...)
}

// Serve handles messages until the reader ends, then waits for the turns.
func (p *Peer) Serve() error {
	sc := bufio.NewScanner(p.r)
	sc.Buffer(make([]byte, 0, 64<<10), 64<<20)
	for sc.Scan() {
		var m message
		if err := json.Unmarshal(sc.Bytes(), &m); err != nil {
			continue
		}
		if m.Method == "" { // a response to one of our requests
			p.mu.Lock()
			ch := p.waiting[string(m.ID)]
			delete(p.waiting, string(m.ID))
			p.mu.Unlock()
			if ch != nil {
				ch <- m
			}
			continue
		}
		p.mu.Lock()
		p.requests = append(p.requests, m.Method)
		p.mu.Unlock()
		switch m.Method {
		case "initialize":
			v := p.ProtocolVersion
			if v == 0 {
				v = 1
			}
			p.Respond(m.ID, map[string]any{"protocolVersion": v,
				"agentCapabilities": map[string]any{"loadSession": p.LoadSession},
				"agentInfo":         map[string]any{"name": "fake-acp", "version": "0"}})
		case "session/new":
			p.mu.Lock()
			p.sessions++
			id := "sess-" + strconv.Itoa(p.sessions)
			p.mu.Unlock()
			p.Respond(m.ID, map[string]any{"sessionId": id})
		case "session/load":
			var req struct {
				SessionID string `json:"sessionId"`
			}
			json.Unmarshal(m.Params, &req)
			if p.OnLoad != nil {
				p.OnLoad(p, req.SessionID)
			}
			p.Respond(m.ID, map[string]any{})
		case "session/prompt":
			var req struct {
				SessionID string `json:"sessionId"`
				Prompt    []struct {
					Type, Text, URI string
				} `json:"prompt"`
			}
			json.Unmarshal(m.Params, &req)
			pr := Prompt{SessionID: req.SessionID}
			for _, b := range req.Prompt {
				switch b.Type {
				case "text":
					pr.Text += b.Text
				case "resource_link":
					pr.Links = append(pr.Links, b.URI)
				}
			}
			p.mu.Lock()
			p.prompts = append(p.prompts, pr)
			for _, ch := range p.arrived {
				close(ch)
			}
			p.arrived = nil
			p.mu.Unlock()
			t := &Turn{Peer: p, ID: m.ID, Prompt: pr}
			p.turns.Add(1)
			go func() {
				defer p.turns.Done()
				if p.Handler == nil {
					t.End("end_turn")
					return
				}
				p.Handler(t)
			}()
		default:
			if len(m.ID) > 0 {
				p.send(message{ID: m.ID, Error: raw(map[string]any{"code": -32601, "message": "method not found"})})
			}
		}
	}
	// Let turns blocked on an answer see that none will come.
	p.mu.Lock()
	for id, ch := range p.waiting {
		close(ch)
		delete(p.waiting, id)
	}
	p.mu.Unlock()
	p.turns.Wait()
	return sc.Err()
}

// Call sends a request to the client and waits for its result. ok is false
// if the connection ended first.
func (p *Peer) Call(method string, params any) (result json.RawMessage, ok bool) {
	result, _, ok = p.CallErr(method, params)
	return result, ok
}

// CallErr is Call that also returns the error the client answered with, as
// it came (nil for a result).
func (p *Peer) CallErr(method string, params any) (result, rpcErr json.RawMessage, ok bool) {
	p.mu.Lock()
	p.nextID++
	id := fmt.Sprintf("\"agent-%d\"", p.nextID)
	ch := make(chan message, 1)
	p.waiting[id] = ch
	p.mu.Unlock()
	p.send(message{ID: json.RawMessage(id), Method: method, Params: raw(params)})
	m, ok := <-ch
	return m.Result, m.Error, ok
}

// Turn is one prompt being handled.
type Turn struct {
	Peer   *Peer
	ID     json.RawMessage
	Prompt Prompt
}

// Say sends a piece of the agent's message.
func (t *Turn) Say(text string) { t.Peer.Say(t.Prompt.SessionID, text) }

// ToolCall reports a tool call at a location.
func (t *Turn) ToolCall(title, kind, status, path string, line int) {
	t.Peer.Update(t.Prompt.SessionID, map[string]any{"sessionUpdate": "tool_call", "toolCallId": "tc-1",
		"title": title, "kind": kind, "status": status,
		"locations": []map[string]any{{"path": path, "line": line}}})
}

// Location is one entry of a tool call's locations. Line 0 is sent with no
// line.
type Location struct {
	Path string
	Line int
}

// Locations is the wire form of locs, for a "locations" field.
func Locations(locs ...Location) []map[string]any {
	out := []map[string]any{}
	for _, l := range locs {
		m := map[string]any{"path": l.Path}
		if l.Line != 0 {
			m["line"] = l.Line
		}
		out = append(out, m)
	}
	return out
}

// ToolCallAt reports a tool call with id at the given locations (none: the
// field is left out).
func (t *Turn) ToolCallAt(id, title, kind, status string, locs ...Location) {
	u := map[string]any{"sessionUpdate": "tool_call", "toolCallId": id, "title": title, "kind": kind, "status": status}
	if len(locs) > 0 {
		u["locations"] = Locations(locs...)
	}
	t.Peer.Update(t.Prompt.SessionID, u)
}

// ToolCallUpdate sends a tool_call_update for id carrying fields as they are
// given ("status", "locations", ...; any shape, malformed included).
func (t *Turn) ToolCallUpdate(id string, fields map[string]any) {
	u := map[string]any{"sessionUpdate": "tool_call_update", "toolCallId": id}
	for k, v := range fields {
		u[k] = v
	}
	t.Peer.Update(t.Prompt.SessionID, u)
}

// AskPermission sends session/request_permission and waits. It returns the
// chosen option id, or "" if the client answered "cancelled" or went away.
func (t *Turn) AskPermission(title string, optionIDs ...string) string {
	return t.AskPermissionFor(map[string]any{"toolCallId": "tc-1", "title": title}, optionIDs...)
}

// AskPermissionFor is AskPermission with the request's toolCall given whole
// ("toolCallId", "title", "locations", ...; any shape, malformed included).
func (t *Turn) AskPermissionFor(toolCall map[string]any, optionIDs ...string) string {
	var opts []map[string]any
	for _, id := range optionIDs {
		opts = append(opts, map[string]any{"optionId": id, "name": id, "kind": "allow_once"})
	}
	res, ok := t.Peer.Call("session/request_permission", map[string]any{"sessionId": t.Prompt.SessionID,
		"toolCall": toolCall, "options": opts})
	if !ok {
		return ""
	}
	var out struct {
		Outcome struct {
			Outcome, OptionID string
		} `json:"outcome"`
	}
	json.Unmarshal(res, &out)
	if out.Outcome.Outcome != "selected" {
		return ""
	}
	return out.Outcome.OptionID
}

// End answers the prompt with a stop reason. Calling it twice answers twice.
func (t *Turn) End(stopReason string) {
	t.Peer.Respond(t.ID, map[string]any{"stopReason": stopReason})
}

// Fail answers the prompt with a JSON-RPC error.
func (t *Turn) Fail(code int, msg string) {
	t.Peer.send(message{ID: t.ID, Error: raw(map[string]any{"code": code, "message": msg})})
}
