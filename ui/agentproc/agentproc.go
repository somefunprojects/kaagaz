//go:build unix

// Package agentproc runs an ACP agent as a child process of the editor and
// is the agentport.Port in front of it: what `dt -acp "opencode acp"` uses
// (R26, the ACP route held by the editor itself).
//
// # Promises
//
//  1. Start returns as soon as the process runs; the ACP handshake goes on
//     in the background. Until it is done the session is reported with
//     StateUnknown (phase "starting"), so the Outbox holds batches and
//     sends nothing; once it is done the session is idle (phase "ready")
//     and they go.
//  2. The session has one id for the life of the editor's state:
//     agentport.Routed(RouteACP, NAME), NAME the command's base name. A new
//     process after a restart is the same session to the Outbox, which
//     treats batches the old process had as it treats any adopted batch:
//     Uncertain.
//  3. The process is the leader of a process group of its own (Setpgid), so
//     what it starts (language servers, shells) can be ended with it. Close
//     ends the group: its stdin closes, SIGTERM to the group, SIGKILL to the
//     group after two seconds, then waits for the leader. When the leader
//     exits by itself, the rest of its group is killed at once (its helpers
//     hold the pipes open). Only the group this package started is
//     signalled, by the leader's pid recorded at start.
//  4. A process that exits, a handshake that fails or times out, and a
//     connection the agent closes all end the session: phase "ended", with
//     the reason (exit status or signal, and the last line the agent wrote
//     on stderr). A turn in progress ends as acp reports it (StopLost).
//     Nothing restarts the agent by itself.
//  5. What is not covered: an editor killed with SIGKILL runs no code; the
//     agent then sees its stdin close (ACP agents exit on that) but helpers
//     that left the group are not ended. A helper that made a group or
//     session of its own (setsid) is outside the group.
package agentproc

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/somefunprojects/kaagaz/agentport"
	"github.com/somefunprojects/kaagaz/agentport/acp"
	"github.com/somefunprojects/kaagaz/internal/display"
	"github.com/somefunprojects/kaagaz/internal/safego"
)

// Options configure Start.
type Options struct {
	// Argv is the agent's command and arguments ("opencode", "acp").
	Argv []string
	// Dir is the workspace root: the process's working directory and the
	// session's Cwd. Absolute.
	Dir string
	// Title labels the session.
	Title string
	// Stderr, if set, gets everything the agent writes on stderr (dt: a
	// log file). The last lines are kept for the "ended" reason either way.
	Stderr io.Writer
	// Handshake bounds the ACP handshake (initialize, session/new). Zero
	// means 60 s.
	Handshake time.Duration
	// Env, if set, is the process's environment (default: the editor's).
	Env []string
}

// Phase is where the agent process is, for the strip.
type Phase string

const (
	Starting Phase = "starting" // running; the handshake is not done
	Ready    Phase = "ready"    // idle: a batch can go
	Working  Phase = "working"  // a turn is in progress
	Asking   Phase = "asking"   // waiting on a permission request
	Ended    Phase = "ended"    // the process or its connection is gone
)

// Agent is a running agent process and the Port in front of it.
type Agent struct {
	o   Options
	id  agentport.SessionID
	cmd *exec.Cmd
	pid int

	stdin  *os.File // our end of its stdin
	stdout *os.File // our end of its stdout

	exited    chan struct{} // closed when the leader has been reaped
	errDone   chan struct{} // closed when stderr has been read to its end
	dialDone  chan struct{}
	cancel    context.CancelFunc
	closeOnce sync.Once

	em *emitter

	mu      sync.Mutex
	phase   Phase
	detail  string
	client  *acp.Client
	inner   agentport.SessionID
	info    agentport.SessionInfo
	closing bool
	tail    []string // last lines of stderr
}

var (
	_ agentport.Port     = (*Agent)(nil)
	_ agentport.Answerer = (*Agent)(nil)
)

// Start runs the agent and begins the handshake. It fails only if the
// process cannot be started (no such command, no such directory).
func Start(o Options) (*Agent, error) {
	if len(o.Argv) == 0 || o.Argv[0] == "" {
		return nil, errors.New("agentproc: no agent command")
	}
	if !filepath.IsAbs(o.Dir) {
		return nil, fmt.Errorf("agentproc: directory %q is not absolute", o.Dir)
	}
	if o.Handshake <= 0 {
		o.Handshake = 60 * time.Second
	}
	name := filepath.Base(o.Argv[0])
	a := &Agent{o: o, id: agentport.Routed(agentport.RouteACP, agentport.SessionID(name)),
		exited: make(chan struct{}), errDone: make(chan struct{}), dialDone: make(chan struct{}), em: newEmitter(), phase: Starting}
	a.info = agentport.SessionInfo{ID: a.id, Title: o.Title, Agent: name, Root: o.Dir, State: agentport.StateUnknown, Active: true}
	if a.info.Title == "" {
		a.info.Title = name
	}

	inR, inW, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	outR, outW, err := os.Pipe()
	if err != nil {
		inR.Close()
		inW.Close()
		return nil, err
	}
	errR, errW, err := os.Pipe()
	if err != nil {
		inR.Close()
		inW.Close()
		outR.Close()
		outW.Close()
		return nil, err
	}
	cmd := exec.Command(o.Argv[0], o.Argv[1:]...)
	cmd.Dir, cmd.Env = o.Dir, o.Env
	cmd.Stdin, cmd.Stdout, cmd.Stderr = inR, outW, errW
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	err = cmd.Start()
	// the child's ends are the child's now
	inR.Close()
	outW.Close()
	errW.Close()
	if err != nil {
		inW.Close()
		outR.Close()
		errR.Close()
		return nil, fmt.Errorf("agentproc: starting %s: %w", name, err)
	}
	a.cmd, a.pid, a.stdin, a.stdout = cmd, cmd.Process.Pid, inW, outR

	safego.Go("agentproc stderr", nil, func() { a.readStderr(errR) })
	safego.Go("agentproc wait", nil, a.wait)
	ctx, cancel := context.WithTimeout(context.Background(), o.Handshake)
	a.cancel = cancel
	safego.Go("agentproc dial", nil, func() { defer close(a.dialDone); a.dial(ctx) })
	return a, nil
}

// PID is the process id of the agent (the leader of its group).
func (a *Agent) PID() int { return a.pid }

// Status says where the agent is and why, for display: the reason it
// ended, what it is starting, and so on. Safe for display.
func (a *Agent) Status() (Phase, string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.phase, a.detail
}

// AgentStatus implements ui.AgentProcess.
func (a *Agent) AgentStatus() (phase, detail string) {
	p, d := a.Status()
	return string(p), d
}

// Exited is closed once the agent process has exited and been reaped.
func (a *Agent) Exited() <-chan struct{} { return a.exited }

// rwc is the ACP connection: our ends of the agent's stdout and stdin.
type rwc struct{ r, w *os.File }

func (p rwc) Read(b []byte) (int, error)  { return p.r.Read(b) }
func (p rwc) Write(b []byte) (int, error) { return p.w.Write(b) }
func (p rwc) Close() error {
	err := p.w.Close()
	p.r.Close()
	return err
}

func (a *Agent) dial(ctx context.Context) {
	start := time.Now()
	c, err := acp.Dial(ctx, rwc{a.stdout, a.stdin}, acp.Options{Cwd: a.o.Dir, Title: a.info.Title})
	a.cancel()
	if err != nil {
		why := "the handshake failed: " + display.SafeLine(err.Error())
		if errors.Is(err, context.DeadlineExceeded) {
			why = fmt.Sprintf("it did not finish the handshake in %v", a.o.Handshake)
		}
		a.end(why)
		a.killGroup(syscall.SIGKILL)
		return
	}
	a.mu.Lock()
	if a.closing || a.phase == Ended {
		a.mu.Unlock()
		c.Close()
		return
	}
	a.client = c
	ss, _ := c.Sessions(context.Background())
	if len(ss) == 1 {
		a.inner = ss[0].ID
		if ss[0].Agent != "" && ss[0].Agent != "acp" {
			a.info.Agent = ss[0].Agent
		}
	}
	a.mu.Unlock()
	if _, err := c.Subscribe(a.inner, a.innerEvent); err != nil {
		a.end("could not follow the session: " + display.SafeLine(err.Error()))
		a.killGroup(syscall.SIGKILL)
		return
	}
	a.mu.Lock()
	if a.phase == Starting {
		a.detail = fmt.Sprintf("pid %d, ready in %v", a.pid, time.Since(start).Round(100*time.Millisecond))
	}
	a.mu.Unlock()
}

// innerEvent passes the ACP client's events on, under this session's id.
func (a *Agent) innerEvent(ev agentport.Event) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if ev.Kind != agentport.EvSession {
		a.em.emit(ev)
		return
	}
	if a.phase == Ended {
		return // already said, with the reason
	}
	switch ev.Session.State {
	case agentport.StateIdle:
		a.phase = Ready
	case agentport.StateRunning:
		a.phase = Working
	case agentport.StateRequiresAction:
		a.phase = Asking
	case agentport.StateDisconnected:
		// the connection ended; the waiter says why if the process exits
		a.phase, a.detail = Ended, "the agent closed the connection"
		if a.closing {
			a.detail = "stopped by dt"
		}
	}
	a.info.State = ev.Session.State
	a.emitSession()
}

// emitSession reports the session as it stands. a.mu is held.
func (a *Agent) emitSession() {
	a.em.emit(agentport.Event{Kind: agentport.EvSession, Session: a.info})
}

// end marks the session ended with a reason, unless it already is.
func (a *Agent) end(why string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.phase == Ended && a.detail != "the agent closed the connection" {
		return
	}
	if a.closing {
		why = "stopped by dt"
	}
	a.phase, a.detail = Ended, why
	a.info.State = agentport.StateDisconnected
	a.emitSession()
}

func (a *Agent) wait() {
	err := a.cmd.Wait()
	// The leader is gone; whatever it left in its group holds the pipes
	// open and would keep the connection from ending.
	a.killGroup(syscall.SIGKILL)
	// its last words on stderr, which the reader may not have yet
	select {
	case <-a.errDone:
	case <-time.After(time.Second):
	}
	why := "exited"
	if st := a.cmd.ProcessState; st != nil {
		why = "exited: " + st.String()
	} else if err != nil {
		why = "exited: " + err.Error()
	}
	a.mu.Lock()
	if n := len(a.tail); n > 0 {
		why += " (last said: " + a.tail[n-1] + ")"
	}
	a.mu.Unlock()
	close(a.exited)
	a.end(display.SafeLine(why))
}

// killGroup signals the agent's process group (by the leader's pid).
func (a *Agent) killGroup(sig syscall.Signal) {
	if a.pid > 0 {
		_ = syscall.Kill(-a.pid, sig)
	}
}

func (a *Agent) readStderr(r *os.File) {
	defer close(a.errDone)
	defer r.Close()
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 0, 4096), 1<<20)
	for sc.Scan() {
		line := sc.Text()
		if a.o.Stderr != nil {
			fmt.Fprintln(a.o.Stderr, line)
		}
		line = strings.TrimSpace(display.SafeLine(line))
		if line == "" {
			continue
		}
		if len(line) > 200 {
			line = line[:200] + "…"
		}
		a.mu.Lock()
		a.tail = append(a.tail, line)
		if len(a.tail) > 20 {
			a.tail = a.tail[len(a.tail)-20:]
		}
		a.mu.Unlock()
	}
}

// Close ends the agent and its process group and waits for it (a few
// seconds at most). A turn in progress is reported lost.
func (a *Agent) Close() error {
	a.closeOnce.Do(func() {
		a.mu.Lock()
		a.closing = true
		c := a.client
		a.mu.Unlock()
		a.cancel()
		a.killGroup(syscall.SIGTERM)
		// its stdin closes: an ACP agent ends on that. The client is
		// closed once the process is gone (its Close waits for the reader,
		// which ends only then).
		a.stdin.Close()
		if c == nil {
			a.stdout.Close() // a handshake under way fails now
		}
		select {
		case <-a.exited:
		case <-time.After(2 * time.Second):
			a.killGroup(syscall.SIGKILL)
			<-a.exited
		}
		a.killGroup(syscall.SIGKILL) // helpers that ignored SIGTERM
		<-a.dialDone
		a.mu.Lock()
		c = a.client
		a.mu.Unlock()
		if c != nil {
			c.Close()
		}
		a.end("stopped by dt")
		a.em.close()
	})
	return nil
}

// Sessions implements agentport.Port: the one session.
func (a *Agent) Sessions(context.Context) ([]agentport.SessionInfo, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	return []agentport.SessionInfo{a.info}, nil
}

// Subscribe implements agentport.Port.
func (a *Agent) Subscribe(id agentport.SessionID, fn func(agentport.Event)) (func(), error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if id != a.id {
		return nil, agentport.ErrNoSession
	}
	return a.em.subscribe(fn, agentport.Event{Kind: agentport.EvSession, Session: a.info}), nil
}

// ready returns the ACP client and its session, or an error saying why
// there is none: the agent has definitely not got anything.
func (a *Agent) ready(id agentport.SessionID) (*acp.Client, agentport.SessionID, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	switch {
	case id != a.id:
		return nil, "", agentport.ErrNoSession
	case a.client == nil || a.phase == Ended:
		return nil, "", agentport.ErrDisconnected
	}
	return a.client, a.inner, nil
}

// Send implements agentport.Port by the ACP client (see agentport/acp).
func (a *Agent) Send(ctx context.Context, id agentport.SessionID, p agentport.Prompt) (agentport.Acceptance, error) {
	c, inner, err := a.ready(id)
	if err != nil {
		return agentport.Acceptance{}, err
	}
	return c.Send(ctx, inner, p)
}

// Answer implements agentport.Answerer.
func (a *Agent) Answer(ctx context.Context, id agentport.SessionID, question, option string) error {
	c, inner, err := a.ready(id)
	if err != nil {
		return err
	}
	return c.Answer(ctx, inner, question, option)
}

// emitter delivers events to subscribers from one goroutine, in order; a
// new subscriber gets its first EvSession ahead of every later event.
type emitter struct {
	mu     sync.Mutex
	cond   *sync.Cond
	q      []emitted
	subs   map[int]func(agentport.Event)
	next   int
	closed bool
}

type emitted struct {
	only int // a subscriber, or -1 for all
	ev   agentport.Event
	subs []int // who was subscribed when it was emitted (for -1)
}

func newEmitter() *emitter {
	e := &emitter{subs: map[int]func(agentport.Event){}}
	e.cond = sync.NewCond(&e.mu)
	safego.Go("agentproc emitter", nil, e.run)
	return e
}

func (e *emitter) emit(ev agentport.Event) {
	e.mu.Lock()
	defer e.mu.Unlock()
	ids := make([]int, 0, len(e.subs))
	for n := range e.next {
		if e.subs[n] != nil {
			ids = append(ids, n)
		}
	}
	e.q = append(e.q, emitted{only: -1, ev: ev, subs: ids})
	e.cond.Signal()
}

func (e *emitter) subscribe(fn func(agentport.Event), hello agentport.Event) func() {
	e.mu.Lock()
	defer e.mu.Unlock()
	n := e.next
	e.next++
	e.subs[n] = fn
	e.q = append(e.q, emitted{only: n, ev: hello})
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
		if it.only >= 0 {
			if fn := e.subs[it.only]; fn != nil {
				fns = append(fns, fn)
			}
		} else {
			for _, n := range it.subs {
				if fn := e.subs[n]; fn != nil {
					fns = append(fns, fn)
				}
			}
		}
		e.mu.Unlock()
		for _, fn := range fns {
			_ = safego.Call("agentproc subscriber", func() error { fn(it.ev); return nil })
		}
		e.mu.Lock()
	}
}
