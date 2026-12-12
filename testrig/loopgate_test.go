package testrig

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/agentport"
	"github.com/somefunprojects/kaagaz/internal/testgit"
	"github.com/somefunprojects/kaagaz/ui/agentproc"
)

// TestLoopGate plays scripts/loopgate/loopgate.txt against a real agent
// over ACP, on a scratch copy of this repository (git archive of HEAD), with
// no display: the text surface and the control socket. It needs the agent,
// its login and the network, so it runs only when KAAGAZ_LOOPGATE_AGENT
// names the agent's command, e.g. "opencode acp" (scripts/loopgate/run).
//
// Layer (R30): B, the scenario runner; the agent is the only real outside
// part. What it prints: every step's time from the send, and the three
// timings of the gate (send to first event, to the file on disk, to the
// review showing the change).
func TestLoopGate(t *testing.T) {
	cmdline := os.Getenv("KAAGAZ_LOOPGATE_AGENT")
	if cmdline == "" {
		t.Skip("set KAAGAZ_LOOPGATE_AGENT to an ACP agent's command (e.g. \"opencode acp\"); see scripts/loopgate/README.md")
	}
	argv := strings.Fields(cmdline)
	top, err := testgit.Command("", "rev-parse", "--show-toplevel").Output()
	if err != nil {
		t.Fatalf("git rev-parse: %v", err)
	}
	repo := strings.TrimSpace(string(top))

	// The scratch copy: the committed tree of HEAD, as a repository of its
	// own (the agent may look at git), never the checkout itself.
	root := filepath.Join(t.TempDir(), "ws")
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	arch := testgit.Command(repo, "archive", "--format=tar", "HEAD")
	var tarball bytes.Buffer
	arch.Stdout = &tarball
	if err := arch.Run(); err != nil {
		t.Fatalf("git archive: %v", err)
	}
	untar := exec.Command("tar", "-x", "-C", root)
	untar.Stdin = &tarball
	if out, err := untar.CombinedOutput(); err != nil {
		t.Fatalf("tar: %v\n%s", err, out)
	}
	// No automatic gc or maintenance in the copy: after the commit git
	// would pack its loose objects in the background, and the session
	// snapshot (which hashes .git whole) then fails or shows .git as
	// unreadable (a product defect the gate found: see the README).
	for _, args := range [][]string{
		{"init", "-q"}, {"config", "gc.auto", "0"}, {"config", "maintenance.auto", "false"}, {"add", "-A"},
		{"-c", "user.name=loopgate", "-c", "user.email=loopgate@localhost", "commit", "-q", "-m", "scratch copy"},
	} {
		if out, err := testgit.Command(root, args...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}

	tm := &gateTimes{}
	var pids []int
	agent := func(root string) (agentport.Port, func(), error) {
		// the agent as `dt -acp` runs it (ui/agentproc): a child process
		// in a group of its own, the handshake in the background
		start := time.Now()
		a, err := agentproc.Start(agentproc.Options{Argv: argv, Dir: root, Title: "loop gate",
			Stderr: &tailWriter{t: t, prefix: "agent stderr: "}})
		if err != nil {
			return nil, nil, err
		}
		pid := a.PID()
		pids = append(pids, pid)
		for end := time.Now().Add(60 * time.Second); time.Now().Before(end); time.Sleep(50 * time.Millisecond) {
			if ph, _ := a.Status(); ph != agentproc.Starting {
				break
			}
		}
		ph, detail := a.Status()
		t.Logf("agent %q started (pid %d): %s %s after %v", cmdline, pid, ph, detail, time.Since(start).Round(time.Millisecond))
		p := &gatePort{Agent: a, t: t, times: tm}
		// Close ends the agent's process group (what it started for itself:
		// language servers, shells), by the leader's recorded pid
		return p, func() { a.Close() }, nil
	}

	steps := map[string]time.Time{}
	var order []string
	sc, err := Parse(filepath.Join("..", "scripts", "loopgate", "loopgate.txt"))
	if err != nil {
		t.Fatal(err)
	}
	wait := 5 * time.Minute
	if s := os.Getenv("KAAGAZ_LOOPGATE_WAIT"); s != "" {
		if d, err := time.ParseDuration(s); err == nil {
			wait = d
		}
	}
	defer func() {
		tm.report(t, steps, order)
		for _, pid := range pids {
			if syscall.Kill(pid, 0) == nil {
				t.Errorf("agent pid %d is still running after its loop closed", pid)
			}
		}
	}()
	RunScenario(t, sc, Options{WaitFor: wait, Root: root, Agent: agent, Step: func(l Line, probe func(string, ...string) (string, error)) {
		steps[l.Raw] = time.Now()
		order = append(order, l.Raw)
		// What the review says beside the change, once it is shown and
		// again after the save: a known defect is logged where it shows.
		if strings.HasPrefix(l.Raw, "wait review ~") || strings.HasPrefix(l.Raw, "wait review !~") {
			rv, _ := probe("review")
			states, _ := probe("item-states")
			t.Logf("review after %q: items %s", l.Raw, states)
			for _, s := range strings.Split(rv, "\n") {
				if strings.Contains(s, "unreadable") || strings.Contains(s, "Check failed") {
					t.Logf("DEFECT? review line: %s", strings.TrimSpace(s))
				}
			}
		}
	}})
}

// gatePort is the agent with the gate's clock on it: when the first
// prompt went out, and the first event of the agent after it.
type gatePort struct {
	*agentproc.Agent
	t     testing.TB
	times *gateTimes
}

type gateTimes struct {
	mu                  sync.Mutex
	send, first, ended  time.Time
	events              []string
	questions, answered int
}

func (p *gatePort) Send(ctx context.Context, id agentport.SessionID, pr agentport.Prompt) (agentport.Acceptance, error) {
	p.times.mu.Lock()
	if p.times.send.IsZero() {
		p.times.send = time.Now()
	}
	p.times.mu.Unlock()
	p.t.Logf("prompt sent to the agent:\n%s", pr.Text)
	return p.Agent.Send(ctx, id, pr)
}

func (p *gatePort) Subscribe(id agentport.SessionID, fn func(agentport.Event)) (func(), error) {
	return p.Agent.Subscribe(id, func(ev agentport.Event) {
		p.times.note(ev)
		if ev.Kind == agentport.EvQuestion && ev.Question != nil {
			// The workspace shows the question (cmd-alt-Y / cmd-alt-N),
			// but whether a real agent asks at all is its choice, so the
			// script cannot press a key for it: the gate answers "allow
			// once" through the Port so the turn can go on, and says so.
			q := *ev.Question
			go func() {
				opt := ""
				for _, o := range q.Options {
					if o.Kind == "allow_once" {
						opt = o.ID
						break
					}
				}
				p.t.Logf("agent asked %q; the gate answers %q", q.Title, opt)
				_ = p.Agent.Answer(context.Background(), id, q.ID, opt)
				p.times.mu.Lock()
				p.times.answered++
				p.times.mu.Unlock()
			}()
		}
		fn(ev)
	})
}

func (g *gateTimes) note(ev agentport.Event) {
	g.mu.Lock()
	defer g.mu.Unlock()
	now := time.Now()
	if ev.Kind != agentport.EvSession && !g.send.IsZero() && g.first.IsZero() {
		g.first = now
	}
	if ev.Kind == agentport.EvTurnEnd && g.ended.IsZero() && !g.send.IsZero() {
		g.ended = now
	}
	if ev.Kind == agentport.EvQuestion {
		g.questions++
	}
	if len(g.events) < 400 {
		s := string(ev.Kind)
		switch {
		case ev.Activity != nil:
			s += fmt.Sprintf(" %s %s %s", ev.Activity.Kind, ev.Activity.Status, ev.Activity.Path)
		case ev.Kind == agentport.EvTurnEnd:
			s += " " + string(ev.Stop) + " " + ev.Detail
		case ev.Kind == agentport.EvSession:
			s += " " + string(ev.Session.State)
		}
		if !g.send.IsZero() {
			s = fmt.Sprintf("+%v %s", now.Sub(g.send).Round(time.Millisecond), s)
		}
		g.events = append(g.events, s)
	}
}

func (g *gateTimes) report(t testing.TB, steps map[string]time.Time, order []string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.send.IsZero() {
		t.Log("loop gate: nothing was sent")
		return
	}
	since := func(at time.Time) string {
		if at.IsZero() {
			return "never"
		}
		return at.Sub(g.send).Round(time.Millisecond).String()
	}
	var msgs int
	var b strings.Builder
	for _, e := range g.events {
		if strings.Contains(e, " message") {
			msgs++
			continue // message pieces: counted, not listed
		}
		b.WriteString("  " + e + "\n")
	}
	t.Logf("agent events (%d message pieces not listed):\n%s", msgs, b.String())
	var sb strings.Builder
	for _, raw := range order {
		if at := steps[raw]; at.After(g.send) {
			fmt.Fprintf(&sb, "  %9s  %s\n", since(at), raw)
		}
	}
	t.Logf("steps after the send:\n%s", sb.String())
	find := func(prefix string) time.Time {
		for _, raw := range order {
			if strings.HasPrefix(raw, prefix) {
				return steps[raw]
			}
		}
		return time.Time{}
	}
	t.Logf("LOOPGATE TIMINGS send->first event %s | send->file on disk %s | send->in buffer %s | send->turn end %s | send->review shown %s | questions %d (gate answered %d)",
		since(g.first), since(find("wait disk text/rope/chunk.go ~")), since(find("wait text ~ \"width")),
		since(g.ended), since(find("wait review ~")), g.questions, g.answered)
}

// tailWriter logs what the agent writes on stderr, line by line, up to a bound.
type tailWriter struct {
	t      testing.TB
	prefix string
	mu     sync.Mutex
	n      int
	buf    []byte
}

func (w *tailWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.buf = append(w.buf, p...)
	for {
		i := bytes.IndexByte(w.buf, '\n')
		if i < 0 {
			break
		}
		if w.n < 50 {
			w.t.Log(w.prefix + string(w.buf[:i]))
		}
		w.n++
		w.buf = w.buf[i+1:]
	}
	return len(p), nil
}
