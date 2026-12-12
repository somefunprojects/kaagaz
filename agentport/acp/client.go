// Package acp is an agentport.Port over the Agent Client Protocol, version 1:
// JSON-RPC 2.0, one message per line, to an agent on the other end of a pair
// of pipes (usually a child process's stdin and stdout).
//
// It exists for the case where the editor itself holds the agent
// connection. Nothing outside this package depends on that: package
// agentport knows only the Port interface.
//
// # Promises
//
//  1. One Client holds one session, created (session/new) or loaded
//     (session/load) by Dial. Sessions lists exactly that one.
//  2. Never interrupts: the package sends no session/cancel and has no code
//     path that could. ACP v1 cannot queue (Caps.Queue is false), so Send
//     while a turn is running or a permission request is open returns
//     agentport.ErrBusy and writes nothing.
//  3. Send writes a prompt as a single Write and returns as soon as that
//     Write has. Delivery is at most once:
//     - nothing written (the connection was already down, or the Write
//     failed with zero bytes): agentport.ErrDisconnected; the agent
//     cannot have it.
//     - the Write failed part-way, or the context ended while it was
//     blocked: agentport.ErrUncertain; the connection is closed.
//     - written, then the connection drops before the agent's answer:
//     EvTurnEnd with StopLost. The agent may have acted on all, part
//     or none of it.
//     The Client never writes a prompt twice.
//  4. A turn ends once: the first response to a prompt produces one
//     EvTurnEnd carrying the prompt's key; a second response is counted
//     (Stats.Strays) and otherwise ignored. A stop reason this package does
//     not know is reported as StopError, never as a normal end.
//  5. Events are delivered in the order of the agent's stream, and a lost
//     turn is reported before the session is reported disconnected. Text
//     that arrives outside a turn carries no key. The first EvSession of a
//     subscription is delivered from the event goroutine, not inside
//     Subscribe.
//  6. Permission requests are never answered by the Client on its own: the
//     session becomes StateRequiresAction and an EvQuestion is emitted;
//     only Answer replies. Requests still open when the turn ends are
//     answered "cancelled".
//  7. The agent is offered no terminal, and no file system unless
//     Options.Files is set; other requests are refused with JSON-RPC
//     "method not found". With Files, a write built on a revision the file
//     no longer has is refused with "stale, re-read" and writes nothing
//     (R39 (2); files.go).
//  8. Every string from the agent that an event or error carries for a
//     person to read (message text, activity title, kind and status,
//     question and option titles, error messages, stop reasons, the
//     agent's name) has passed display.Safe: no control, invisible or
//     direction-changing character reaches the screen through it. Data the
//     editor acts on (an activity's Path, option ids, tool call ids, a
//     question's Files) is passed as it came; whoever shows it escapes it.
//     Paths from the agent are untrusted: absolute or relative, possibly
//     outside the workspace. A malformed locations list is read as far as
//     it is well formed and never fails the update or the request. A
//     question's Title and Files are those of the tool call it names, as
//     last reported (see noteCall).
//  9. No panic on the Client's goroutines ends the process. A panic on the
//     reading goroutine ends the connection as if the agent had closed it
//     (a turn in progress ends with StopLost, its Detail naming the
//     internal error); one in a subscriber's callback is recovered and
//     counted (Stats.Panics), and the next subscriber is still called.
//
// ACP v2 (queueing agents, state updates) is not implemented: see
// DECISIONS.md.
package acp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/url"
	"os/exec"
	"path"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"github.com/somefunprojects/kaagaz/agentport"
	"github.com/somefunprojects/kaagaz/internal/display"
	"github.com/somefunprojects/kaagaz/internal/safego"
)

// Options configures a Client.
type Options struct {
	// Cwd is the session's working directory: an absolute path on the
	// agent's machine. Workspace paths in prompts are relative to it.
	Cwd string
	// SessionID, if set, is loaded (session/load) instead of creating a
	// session. The agent must advertise loadSession.
	SessionID string
	// Agent labels the session ("claude-code"). Default: the name the agent
	// reports, or "acp".
	Agent string
	// Title labels the session for display.
	Title string
	// Files, if set, is offered to the agent as its file system
	// (fs/read_text_file, fs/write_text_file). Nil: none.
	Files Files
}

// ErrVersion reports an agent that does not speak protocol version 1.
var ErrVersion = errors.New("acp: agent does not speak protocol version 1")

// Stats counts oddities of the stream.
type Stats struct {
	// Strays counts responses nobody waited for (an agent answering twice
	// or late) and lines that were not JSON-RPC messages.
	Strays int
	// Panics counts panics recovered on the Client's goroutines.
	Panics int
}

// turn is a prompt on its way or in progress. The connection can close
// before Send knows whether the Write succeeded; that is then kept in early
// until Send decides between "not sent" and "sent, turn lost".
type turn struct {
	key     string
	written bool
	early   *reply
}

// callState is what the agent has said so far about one tool call: the
// fields a later session/request_permission may leave out (ACP: absent means
// unchanged). Title is as it came; it passes display.Safe when shown.
type callState struct {
	title string
	locs  []agentport.Location
}

// Bounds on what the agent can make the Client hold.
const (
	maxCalls     = 256  // tool calls remembered per session; later new ids are not
	maxCallIDLen = 1024 // longer tool call ids are passed on but not remembered
	maxLocations = 64   // locations read per tool call; later entries are ignored
	maxPathLen   = 4096 // bytes; a location with a longer path is skipped
)

// Client is an agentport.Port for one ACP session.
type Client struct {
	opts Options
	conn *conn
	rwc  io.Closer
	proc *exec.Cmd
	em   *emitter

	closeOnce sync.Once
	readDone  chan struct{}

	mu        sync.Mutex
	info      agentport.SessionInfo
	turn      *turn
	questions map[string]json.RawMessage // question id -> JSON-RPC request id
	revs      map[string][32]byte        // path -> revision the agent last read or wrote (Files)
	qorder    []string
	calls     map[string]*callState // tool call id -> latest known state; see noteCall
	nextQ     int
	dead      bool
}

var _ agentport.Port = (*Client)(nil)
var _ agentport.Answerer = (*Client)(nil)

// Dial performs the ACP handshake over rwc and creates or loads the session.
// The Client owns rwc from then on.
func Dial(ctx context.Context, rwc io.ReadWriteCloser, opts Options) (*Client, error) {
	if !filepath.IsAbs(opts.Cwd) && !path.IsAbs(opts.Cwd) {
		return nil, fmt.Errorf("acp: Cwd %q is not absolute", opts.Cwd)
	}
	c := &Client{opts: opts, rwc: rwc, em: newEmitter(), questions: map[string]json.RawMessage{}, revs: map[string][32]byte{}, calls: map[string]*callState{}, readDone: make(chan struct{})}
	c.conn = newConn(rwc)
	c.conn.onNotify = c.onNotify
	c.conn.onRequest = c.onRequest
	c.conn.onClose = c.onClose
	c.conn.stop = func() { rwc.Close() }
	safego.Go("acp reader", c.panicked, func() { defer close(c.readDone); c.conn.read(rwc) })

	fail := func(err error) (*Client, error) {
		c.Close()
		return nil, err
	}
	var init initializeResponse
	err := c.call(ctx, methodInitialize, initializeRequest{
		ProtocolVersion:    ProtocolVersion,
		ClientInfo:         &implementation{Name: "kaagaz"},
		ClientCapabilities: clientCapabilities{FS: fsCapabilities{ReadTextFile: opts.Files != nil, WriteTextFile: opts.Files != nil}},
	}, &init)
	if err != nil {
		return fail(err)
	}
	if v, ok := jsonInt(init.ProtocolVersion, 0, math.MaxUint16); !ok || v != ProtocolVersion {
		return fail(fmt.Errorf("%w (it answered %s)", ErrVersion, display.Safe(string(init.ProtocolVersion))))
	}
	id := opts.SessionID
	if id != "" {
		if !init.AgentCapabilities.LoadSession {
			return fail(errors.New("acp: agent cannot load sessions"))
		}
		// History replayed during the load is not for us: the session id is
		// only set afterwards, and updates for other sessions are dropped.
		err = c.call(ctx, methodSessionLoad, loadSessionRequest{SessionID: id, Cwd: opts.Cwd, MCPServers: []json.RawMessage{}}, nil)
	} else {
		var res newSessionResponse
		err = c.call(ctx, methodSessionNew, newSessionRequest{Cwd: opts.Cwd, MCPServers: []json.RawMessage{}}, &res)
		id = res.SessionID
		if err == nil && id == "" {
			err = errors.New("acp: agent returned no session id")
		}
	}
	if err != nil {
		return fail(err)
	}
	agent := opts.Agent
	if agent == "" && init.AgentInfo != nil {
		agent = display.Safe(init.AgentInfo.Name)
	}
	if agent == "" {
		agent = "acp"
	}
	c.mu.Lock()
	c.info = agentport.SessionInfo{ID: agentport.SessionID(id), Title: opts.Title, Agent: agent,
		Root: opts.Cwd, State: agentport.StateIdle, Active: true}
	if c.dead {
		c.info.State = agentport.StateDisconnected
	}
	c.mu.Unlock()
	return c, nil
}

type procPipes struct {
	io.Reader
	io.WriteCloser
	out io.Closer
}

func (p procPipes) Close() error {
	err := p.WriteCloser.Close()
	p.out.Close()
	return err
}

// Start runs cmd as the agent, speaking ACP on its stdin and stdout, and
// dials it. Close ends the process.
func Start(ctx context.Context, cmd *exec.Cmd, opts Options) (*Client, error) {
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	c, err := Dial(ctx, procPipes{stdout, stdin, stdout}, opts)
	if err != nil {
		reap(cmd)
		return nil, err
	}
	c.proc = cmd
	return c, nil
}

// reap waits for a child whose pipes are closed, and kills it (this
// process's own child, by its handle) if it does not exit by itself.
func reap(cmd *exec.Cmd) {
	done := make(chan struct{})
	safego.Go("acp reap", nil, func() { defer close(done); cmd.Wait() })
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		cmd.Process.Kill()
		<-done
	}
}

// Close ends the connection (and the agent process, if Start made one). A
// turn in progress is reported as lost.
func (c *Client) Close() error {
	var err error
	c.closeOnce.Do(func() {
		err = c.rwc.Close()
		if c.proc != nil {
			reap(c.proc)
		}
		// Let the reader report what the closing ended (a lost turn) before
		// the event queue is told to finish.
		select {
		case <-c.readDone:
		case <-time.After(2 * time.Second):
		}
		c.em.close()
	})
	return err
}

// Stats returns counters of oddities seen on the stream.
func (c *Client) Stats() Stats {
	c.conn.mu.Lock()
	st := Stats{Strays: c.conn.strays, Panics: c.conn.panics}
	c.conn.mu.Unlock()
	c.em.mu.Lock()
	st.Panics += c.em.panics
	c.em.mu.Unlock()
	return st
}

// panicked counts a panic that reached the top of one of the Client's
// goroutines (the guards below it should have caught it first).
func (c *Client) panicked(what string, r any, stack []byte) {
	c.conn.mu.Lock()
	c.conn.panics++
	c.conn.mu.Unlock()
}

// call makes a request and waits for its answer.
func (c *Client) call(ctx context.Context, method string, params, out any) error {
	ch := make(chan reply, 1)
	if _, err := c.conn.start(method, params, func(r reply) { ch <- r }); err != nil {
		return fmt.Errorf("acp: %s: %w", method, err)
	}
	select {
	case r := <-ch:
		switch {
		case r.closed:
			return fmt.Errorf("acp: %s: %w", method, errConnClosed)
		case r.err != nil:
			return fmt.Errorf("acp: %s: agent error %d: %s", method, r.err.Code, display.Safe(r.err.Message))
		case out != nil:
			if err := json.Unmarshal(r.result, out); err != nil {
				return fmt.Errorf("acp: %s: %w", method, err)
			}
		}
		return nil
	case <-ctx.Done():
		return fmt.Errorf("acp: %s: %w", method, ctx.Err())
	}
}

// setState changes the session's state and reports it. c.mu is held, as for
// every emit, so that events and subscriptions are ordered consistently.
func (c *Client) setState() {
	st := agentport.StateIdle
	switch {
	case c.dead:
		st = agentport.StateDisconnected
	case len(c.questions) > 0:
		st = agentport.StateRequiresAction
	case c.turn != nil:
		st = agentport.StateRunning
	}
	if st == c.info.State {
		return
	}
	c.info.State = st
	c.em.emit(agentport.Event{Kind: agentport.EvSession, Session: c.info})
}

// Sessions implements agentport.Port.
func (c *Client) Sessions(context.Context) ([]agentport.SessionInfo, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return []agentport.SessionInfo{c.info}, nil
}

// Subscribe implements agentport.Port.
func (c *Client) Subscribe(id agentport.SessionID, fn func(agentport.Event)) (func(), error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if id != c.info.ID {
		return nil, agentport.ErrNoSession
	}
	return c.em.subscribe(fn, agentport.Event{Kind: agentport.EvSession, Session: c.info}), nil
}

// Send implements agentport.Port. See the package documentation (3) for
// what its errors mean.
func (c *Client) Send(ctx context.Context, id agentport.SessionID, p agentport.Prompt) (agentport.Acceptance, error) {
	c.mu.Lock()
	switch {
	case id != c.info.ID:
		c.mu.Unlock()
		return agentport.Acceptance{}, agentport.ErrNoSession
	case c.dead:
		c.mu.Unlock()
		return agentport.Acceptance{}, agentport.ErrDisconnected
	case c.turn != nil || len(c.questions) > 0:
		c.mu.Unlock()
		return agentport.Acceptance{}, agentport.ErrBusy
	}
	t := &turn{key: p.Key}
	c.turn = t
	c.setState()
	c.mu.Unlock()

	req := promptRequest{SessionID: string(id), Prompt: []contentBlock{{Type: blockText, Text: p.Text}}}
	for _, f := range p.Files {
		u := url.URL{Scheme: "file", Path: path.Join(filepath.ToSlash(c.opts.Cwd), f.Path)}
		req.Prompt = append(req.Prompt, contentBlock{Type: blockResourceLink, URI: u.String(), Name: path.Base(f.Path)})
	}

	type written struct {
		n   int
		err error
	}
	done := make(chan written, 1)
	safego.Go("acp send", nil, func() {
		var n int
		err := safego.Call("acp send", func() (err error) {
			n, err = c.conn.start(methodSessionPrompt, req, func(r reply) { c.turnEnded(t, r) })
			return err
		})
		var perr *safego.Error
		if errors.As(err, &perr) {
			n = -1 // how much went out is unknown: uncertain, never "not sent"
		}
		done <- written{n, err}
	})
	var w written
	cancelled := false
	select {
	case w = <-done:
	case <-ctx.Done():
		// The Write is stuck. The only way out is to end the connection.
		cancelled = true
		c.rwc.Close()
		w = <-done
	}
	if w.err == nil && !cancelled {
		c.mu.Lock()
		t.written = true
		if t.early != nil {
			c.finishTurn(t, *t.early)
			c.setState()
		}
		c.mu.Unlock()
		return agentport.Acceptance{}, nil
	}
	// The prompt did not go out whole, or the connection was ended under
	// it. Either way this connection is finished.
	c.rwc.Close()
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.turn == t {
		c.turn = nil
	}
	c.dead = true
	c.setState()
	if w.err != nil && w.n == 0 {
		return agentport.Acceptance{}, fmt.Errorf("%w: %v", agentport.ErrDisconnected, w.err)
	}
	if w.err == nil {
		w.err = ctx.Err()
	}
	return agentport.Acceptance{}, fmt.Errorf("%w: %v", agentport.ErrUncertain, w.err)
}

// turnEnded handles the answer to a prompt, on the reading goroutine.
func (c *Client) turnEnded(t *turn, r reply) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.turn != t {
		return // Send already reported this prompt as not or uncertainly sent
	}
	if r.closed && !t.written {
		// Only Send knows whether the prompt went out whole. (An answer
		// from the agent, by contrast, proves that it did.)
		t.early = &r
		return
	}
	c.finishTurn(t, r)
}

// finishTurn reports the end of a turn whose prompt was written. c.mu is held.
func (c *Client) finishTurn(t *turn, r reply) {
	c.turn = nil
	ev := agentport.Event{Kind: agentport.EvTurnEnd, Key: t.key}
	switch {
	case r.closed:
		c.dead = true
		ev.Stop, ev.Detail = agentport.StopLost, "the connection closed before the agent answered"
		if r.fault != nil {
			ev.Detail = "the connection was ended by " + r.fault.Error()
		}
	case r.err != nil:
		ev.Stop, ev.Detail = agentport.StopError, fmt.Sprintf("agent error %d: %s", r.err.Code, display.Safe(r.err.Message))
	default:
		var res promptResponse
		json.Unmarshal(r.result, &res)
		switch res.StopReason {
		case stopEndTurn:
			ev.Stop = agentport.StopEndTurn
		case stopCancelled:
			ev.Stop = agentport.StopCancelled
		case stopRefusal:
			ev.Stop = agentport.StopRefusal
		case stopMaxTokens, stopMaxTurnRequests:
			ev.Stop, ev.Detail = agentport.StopLimit, res.StopReason
		default:
			ev.Stop, ev.Detail = agentport.StopError, "unknown stop reason "+display.Safe(fmt.Sprintf("%q", res.StopReason))
		}
	}
	// Questions of a finished turn are moot; the requests still get answers.
	for _, q := range c.qorder {
		if id, ok := c.questions[q]; ok && !r.closed {
			c.conn.respond(id, requestPermissionResponse{Outcome: permissionOutcome{Outcome: outcomeCancelled}}, nil)
		}
	}
	c.questions, c.qorder = map[string]json.RawMessage{}, nil
	c.calls = map[string]*callState{} // a turn's tool calls end with it
	c.em.emit(ev)
	c.setState()
}

func (c *Client) onClose() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.dead = true
	c.questions, c.qorder = map[string]json.RawMessage{}, nil
	c.calls = map[string]*callState{}
	if c.turn != nil && c.turn.early != nil {
		// Send is about to say whether that prompt went out. It reports
		// the lost turn (if there was one) and then the state, in that
		// order; saying "disconnected" here would put it before.
		return
	}
	c.setState()
}

func (c *Client) onNotify(method string, params json.RawMessage) {
	if method != methodSessionUpdate {
		return
	}
	var n sessionNotification
	if json.Unmarshal(params, &n) != nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if n.SessionID == "" || agentport.SessionID(n.SessionID) != c.info.ID {
		return
	}
	key := ""
	if c.turn != nil {
		key = c.turn.key
	}
	u := n.Update
	switch u.SessionUpdate {
	case updateAgentMessageChunk:
		var block contentBlock
		if json.Unmarshal(u.Content, &block) == nil && block.Text != "" {
			c.em.emit(agentport.Event{Kind: agentport.EvMessage, Key: key, Text: display.Safe(block.Text)})
		}
	case updateToolCall, updateToolCallUpdate:
		a := &agentport.Activity{Title: display.Safe(u.Title), Kind: display.Safe(u.Kind), Status: display.Safe(u.Status),
			ToolCallID: u.ToolCallID} // data, not display
		if locs := locations(u.Locations); len(locs) > 0 {
			a.Path, a.Line = locs[0].Path, locs[0].Line // data, not display: the editor opens it
		}
		c.em.emit(agentport.Event{Kind: agentport.EvActivity, Key: key, Activity: a})
		c.noteCall(u.ToolCallID, u.SessionUpdate == updateToolCall, u.Title, u.Locations)
		if u.Status == statusCompleted || u.Status == statusFailed {
			delete(c.calls, u.ToolCallID) // no question can be about it any more
		}
	}
}

// noteCall records what a tool_call (fresh), a tool_call_update or a
// permission request's toolCall says about tool call id, and returns the
// state that results. Absent fields (empty title, absent locations) keep what
// was known; present locations, null and [] included, replace it. c.mu is
// held. The state is kept in c.calls when id can be remembered (non-empty,
// at most maxCallIDLen bytes, and known already or fewer than maxCalls
// known); c.calls is emptied when a turn ends, the connection closes, or the
// call is reported completed or failed.
func (c *Client) noteCall(id string, fresh bool, title string, locs json.RawMessage) callState {
	st := c.calls[id]
	if st == nil || fresh {
		st = &callState{}
		if id != "" && len(id) <= maxCallIDLen && (c.calls[id] != nil || len(c.calls) < maxCalls) {
			c.calls[id] = st
		}
	}
	if title != "" {
		st.title = title
	}
	if len(locs) > 0 {
		st.locs = locations(locs)
	}
	return *st
}

func (c *Client) onRequest(id json.RawMessage, method string, params json.RawMessage) {
	if c.opts.Files != nil && (method == methodReadTextFile || method == methodWriteTextFile) {
		safego.Go("acp "+method, c.panicked, func() { c.serveFile(id, method, params) })
		return
	}
	if method != methodRequestPermission {
		c.conn.respond(id, nil, &rpcError{Code: codeMethodNotFound, Message: "kaagaz does not offer " + method})
		return
	}
	var req requestPermissionRequest
	json.Unmarshal(params, &req)
	c.mu.Lock()
	defer c.mu.Unlock()
	c.nextQ++
	// The request's toolCall updates the tool call it names; the question is
	// about that call as now known.
	tc := c.noteCall(req.ToolCall.ToolCallID, false, req.ToolCall.Title, req.ToolCall.Locations)
	q := &agentport.Question{ID: fmt.Sprintf("q%d", c.nextQ), Title: display.Safe(tc.title),
		ToolCallID: req.ToolCall.ToolCallID, Files: slices.Clone(tc.locs)} // id and files: data, not display
	for _, o := range req.Options {
		// The option id goes back to the agent as it came; what is shown
		// is made safe.
		q.Options = append(q.Options, agentport.Option{ID: o.OptionID, Name: display.Safe(o.Name), Kind: display.Safe(o.Kind)})
	}
	c.questions[q.ID] = id
	c.qorder = append(c.qorder, q.ID)
	key := ""
	if c.turn != nil {
		key = c.turn.key
	}
	c.setState()
	c.em.emit(agentport.Event{Kind: agentport.EvQuestion, Key: key, Question: q})
}

// locations reads a tool call's locations leniently: the list is untrusted,
// and a malformed one must not cost the update or the question it came with.
// Anything that is not a list gives none; only the first maxLocations entries
// are read; an entry without a non-empty string path of at most maxPathLen
// bytes is skipped; a line jsonInt does not accept as an integer in 0..2^32-1
// is taken as not given (0). Paths are kept exactly as they came.
func locations(raw json.RawMessage) []agentport.Location {
	var list []json.RawMessage
	if json.Unmarshal(raw, &list) != nil {
		return nil
	}
	var out []agentport.Location
	for _, e := range list[:min(len(list), maxLocations)] {
		var l toolCallLocation
		var p string
		if json.Unmarshal(e, &l) != nil || json.Unmarshal(l.Path, &p) != nil || p == "" || len(p) > maxPathLen {
			continue
		}
		line, _ := jsonInt(l.Line, 0, math.MaxUint32) // rejected: 0, not given
		out = append(out, agentport.Location{Path: p, Line: int(line)})
	}
	return out
}

// Answer implements agentport.Answerer for permission requests.
func (c *Client) Answer(_ context.Context, id agentport.SessionID, question, option string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if id != c.info.ID {
		return agentport.ErrNoSession
	}
	rpcID, ok := c.questions[question]
	if !ok {
		return fmt.Errorf("acp: no open question %q", question)
	}
	out := permissionOutcome{Outcome: outcomeSelected, OptionID: option}
	if option == "" {
		out = permissionOutcome{Outcome: outcomeCancelled}
	}
	if err := c.conn.respond(rpcID, requestPermissionResponse{Outcome: out}, nil); err != nil {
		return err
	}
	delete(c.questions, question)
	c.setState()
	return nil
}

// emitter delivers events to subscribers from one goroutine, in order.
type emitter struct {
	mu     sync.Mutex
	cond   *sync.Cond
	q      []emitted
	subs   map[int]*subscriber
	seq    uint64
	next   int
	closed bool
	panics int
}

type emitted struct {
	seq  uint64
	only int // a subscriber's number, or -1 for all
	ev   agentport.Event
}

type subscriber struct {
	fn   func(agentport.Event)
	from uint64 // it gets broadcast events emitted after this
}

func newEmitter() *emitter {
	e := &emitter{subs: map[int]*subscriber{}}
	e.cond = sync.NewCond(&e.mu)
	safego.Go("acp emitter", nil, e.run)
	return e
}

func (e *emitter) emit(ev agentport.Event) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.seq++
	e.q = append(e.q, emitted{seq: e.seq, only: -1, ev: ev})
	e.cond.Signal()
}

// subscribe registers fn and queues hello for it alone, ahead of every later
// event.
func (e *emitter) subscribe(fn func(agentport.Event), hello agentport.Event) func() {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.seq++
	n := e.next
	e.next++
	e.subs[n] = &subscriber{fn: fn, from: e.seq}
	e.q = append(e.q, emitted{seq: e.seq, only: n, ev: hello})
	e.cond.Signal()
	return func() {
		e.mu.Lock()
		defer e.mu.Unlock()
		delete(e.subs, n)
	}
}

func (e *emitter) close() {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.closed = true
	e.cond.Signal()
}

func (e *emitter) run() {
	e.mu.Lock()
	defer e.mu.Unlock()
	for {
		for len(e.q) == 0 && !e.closed {
			e.cond.Wait()
		}
		if len(e.q) == 0 {
			return
		}
		it := e.q[0]
		e.q = e.q[1:]
		var fns []func(agentport.Event)
		for n := range e.next {
			s := e.subs[n]
			if s != nil && (it.only == n || it.only == -1 && s.from < it.seq) {
				fns = append(fns, s.fn)
			}
		}
		e.mu.Unlock()
		panics := 0
		for _, fn := range fns {
			if safego.Call("acp subscriber", func() error { fn(it.ev); return nil }) != nil {
				panics++
			}
		}
		e.mu.Lock()
		e.panics += panics
	}
}
