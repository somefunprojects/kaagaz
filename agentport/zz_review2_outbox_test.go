package agentport_test

// Independent review, round 2. Every test here FAILS on the code as reviewed
// and names the written promise it holds the package to.

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode"

	"github.com/somefunprojects/kaagaz/agentport"
	"github.com/somefunprojects/kaagaz/agentport/fake"
	"github.com/somefunprojects/kaagaz/comments"
)

// review2Port is a one-session Port whose Send blocks on a gate and counts
// calls per key. State changes are broadcast to every subscriber.
type review2Port struct {
	mu    sync.Mutex
	state agentport.State
	subs  []func(agentport.Event)
	sends map[string]int
	gate  chan struct{}
	panic bool
}

func (p *review2Port) info() agentport.SessionInfo {
	return agentport.SessionInfo{ID: s1, State: p.state, Active: true}
}

func (p *review2Port) Sessions(context.Context) ([]agentport.SessionInfo, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return []agentport.SessionInfo{p.info()}, nil
}

func (p *review2Port) Subscribe(id agentport.SessionID, fn func(agentport.Event)) (func(), error) {
	if id != s1 {
		return nil, agentport.ErrNoSession
	}
	p.mu.Lock()
	p.subs = append(p.subs, fn)
	ev := agentport.Event{Kind: agentport.EvSession, Session: p.info()}
	p.mu.Unlock()
	go fn(ev)
	return func() {}, nil
}

func (p *review2Port) setState(st agentport.State) {
	p.mu.Lock()
	p.state = st
	subs := append([]func(agentport.Event){}, p.subs...)
	ev := agentport.Event{Kind: agentport.EvSession, Session: p.info()}
	p.mu.Unlock()
	for _, fn := range subs {
		fn(ev)
	}
}

func (p *review2Port) Send(ctx context.Context, id agentport.SessionID, pr agentport.Prompt) (agentport.Acceptance, error) {
	p.mu.Lock()
	if p.panic {
		p.mu.Unlock()
		var m map[string]int
		m["agentport worker has no recover"]++ // nil map write: a plain runtime panic
	}
	p.sends[pr.Key]++
	gate := p.gate
	p.mu.Unlock()
	select {
	case <-gate:
	case <-ctx.Done():
		return agentport.Acceptance{}, ctx.Err()
	}
	return agentport.Acceptance{}, nil
}

func (p *review2Port) count(key string) int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.sends[key]
}

// Promise broken: doc.go 8 ("Port.Send is called at most once per batch
// unless the agent side said that it definitely does not have it ... or a
// human called Retry"), R1, and DECISIONS F7 ("Any number of Outboxes,
// windows or restarts go through it [the Sink]"). The Book's transition
// table allows Sending -> Sending, so "recorded first" is no lock: two
// Outboxes over one Book that both adopted a Held batch both record Sending
// and both call Port.Send.
// Repro: batch Held for busy s1 in Outbox A; Outbox B opened on the same Book
// (second window) adopts it; s1 goes idle; the agent receives the batch twice.
func TestReview2_TwoOutboxesOverOneBookSendABatchTwice(t *testing.T) {
	r := newRig(t, agentport.StateIdle, agentport.Caps{})
	r.out.Close() // the rig's own Outbox is not used
	b := r.seal(1)
	p := &review2Port{state: agentport.StateRunning, sends: map[string]int{}, gate: make(chan struct{})}
	outA := agentport.NewOutbox(p, r.book, agentport.OutboxOptions{})
	if err := outA.Send(b, s1); err != nil {
		t.Fatal(err)
	}
	review1Flush(t, outA)
	outB := agentport.NewOutbox(p, r.book, agentport.OutboxOptions{}) // a second window
	review1Flush(t, outB)
	defer func() { close(p.gate); outA.Close(); outB.Close() }()

	p.setState(agentport.StateIdle)
	deadline := time.Now().Add(2 * time.Second)
	for p.count(string(b.ID)) < 2 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if n := p.count(string(b.ID)); n > 1 {
		stored, _ := r.book.Batch(b.ID)
		t.Fatalf("batch %s handed to the agent %d times with no Retry (book: %s)", b.ID, n, stored.Delivery)
	}
}

// Promise broken: doc.go 9a ("After a restart a batch the agent had
// (Queued, Delivered) becomes Uncertain") and R1 (a visible "uncertain" the human can Retry or
// Abandon). The check runs only once the session reports in; a session that
// no longer exists (a new ACP connection makes a new session id) never does,
// so the batch stays Delivered ("agent working") for ever, its comments stay
// Sent, and Abandon refuses it (ErrTooLate): the human has no way out.
// Repro: batch Delivered to s1, restart with a Port that has only s2.
func TestReview2_DeliveredBatchOfAVanishedSessionNeverBecomesUncertain(t *testing.T) {
	r := newRig(t, agentport.StateIdle, agentport.Caps{})
	b := r.seal(1)
	r.send(b, s1)
	r.is(b, comments.Delivered)
	r.out.Close() // the editor stops while the agent works

	agent2 := fake.New(agentport.SessionInfo{ID: s2, State: agentport.StateIdle, Active: true})
	out2 := agentport.NewOutbox(agent2, r.book, agentport.OutboxOptions{})
	defer out2.Close()
	review1Flush(t, out2)
	out2.Kick()
	review1Flush(t, out2)
	d, _ := out2.Delivery(b.ID)
	abandon := out2.Abandon(b.ID)
	if d.State != comments.Uncertain && abandon != nil {
		t.Fatalf("after restart, batch of vanished session %s is %s (%q); Abandon: %v", s1, d.State, d.Detail, abandon)
	}
}

// review2Unsafe reports runes that move or repaint a terminal or reorder a
// line on screen: C0/C1 controls other than \n and \t, and bidi controls.
func review2Unsafe(s string) []rune {
	var out []rune
	for _, r := range s {
		switch {
		case r == '\n' || r == '\t':
		case unicode.IsControl(r), unicode.Is(unicode.Bidi_Control, r):
			out = append(out, r)
		}
	}
	return out
}

// Promise broken: none written; the brief's attack "control characters that
// reach the screen". comments 14a cleans only invalid UTF-8 from agent text.
// An agent's answer note goes, ESC sequences and a right-to-left override
// intact, into the Book (sidecar) and the comment's thread that the editor
// shows; the same holds for Delivery.Detail from an agent error (ACP test).
// Repro: agent ends its message with "c_01: reply | \x1b]0;pwned\x07ok
// ‮exe.txt"; the stored note holds ESC, BEL and U+202E.
func TestReview2_AgentControlCharactersReachTheStoredNote(t *testing.T) {
	r := newRig(t, agentport.StateIdle, agentport.Caps{})
	b := r.seal(1)
	r.send(b, s1)
	id := b.Items[0].Comment
	r.agent.Say(s1, string(b.ID), "Done.\n"+string(id)+": reply | \x1b]0;pwned\x07ok \x1b[2J‮exe.txt\n")
	r.agent.EndTurn(s1, string(b.ID), agentport.StopEndTurn)
	r.flush()
	v, _ := r.book.Get(id)
	for _, n := range v.Notes {
		if bad := review2Unsafe(n.Text); len(bad) > 0 {
			t.Fatalf("agent note stored and shown with control runes %q: %q", bad, n.Text)
		}
	}
	if len(v.Notes) == 0 {
		t.Fatalf("no note recorded (outcome %s)", v.Outcome)
	}
}

const review2PanicEnv = "KAAGAZ_REVIEW2_PANIC_CHILD"

// Promise broken: ui DECISIONS doubt ("a panic in agentport's own outbox
// code ... still ends the process") and ui's promise that a panic does not
// take the text down on any goroutine. The Outbox's worker and notifier,
// and acp's reader and emitter goroutines, have no recover; any panic on
// them (here raised under Port.Send, which ui guards, but equally in
// Render, ParseReplies, handle or the acp reader, which nothing guards)
// exits the process with the user's unsaved buffers.
// Repro: a child test process whose Port panics during the Outbox's send;
// the child dies with exit status 2 instead of recording Uncertain.
func TestReview2_PanicOnTheOutboxWorkerKillsTheProcess(t *testing.T) {
	if os.Getenv(review2PanicEnv) != "" {
		r := newRig(t, agentport.StateIdle, agentport.Caps{})
		r.out.Close()
		p := &review2Port{state: agentport.StateIdle, sends: map[string]int{}, gate: make(chan struct{}), panic: true}
		out := agentport.NewOutbox(p, r.book, agentport.OutboxOptions{})
		defer out.Close()
		b := r.seal(1)
		if err := out.Send(b, s1); err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		out.Flush(ctx)
		d, _ := out.Delivery(b.ID)
		if d.State != comments.Uncertain {
			t.Fatalf("state %s", d.State)
		}
		return
	}
	cmd := exec.Command(os.Args[0], "-test.run=^TestReview2_PanicOnTheOutboxWorkerKillsTheProcess$", "-test.count=1")
	cmd.Env = append(os.Environ(), review2PanicEnv+"=1")
	out, err := cmd.CombinedOutput()
	var ee *exec.ExitError
	if errors.As(err, &ee) && strings.Contains(string(out), "panic:") {
		first := strings.SplitN(string(out), "\n", 2)[0]
		t.Fatalf("a panic on the Outbox's goroutine ended the whole process (exit %d): %s", ee.ExitCode(), first)
	}
	if err != nil {
		t.Fatalf("child failed without a panic: %v\n%s", err, out)
	}
}
