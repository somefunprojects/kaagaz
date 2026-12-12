package acp_test

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/agentport"
	"github.com/somefunprojects/kaagaz/agentport/acp"
	"github.com/somefunprojects/kaagaz/agentport/acp/acptest"
	"github.com/somefunprojects/kaagaz/comments"
	"github.com/somefunprojects/kaagaz/internal/testgit"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/rope"
)

const peerEnv = "KAAGAZ_ACP_FAKE_PEER"

// TestMain lets the test binary be the agent: run with peerEnv set, it
// serves the fake peer on stdin and stdout, as a real adapter would.
func TestMain(m *testing.M) {
	testgit.ClearInherited()
	if os.Getenv(peerEnv) != "" {
		p := acptest.New(os.Stdin, os.Stdout)
		p.Handler = func(t *acptest.Turn) {
			t.Say("child got " + fmt.Sprint(len(t.Prompt.Text)) + " bytes\n")
			t.End("end_turn")
		}
		p.Serve()
		os.Exit(0)
	}
	os.Exit(m.Run())
}

// wire is the client's end of two pipes, with faults a test can arm.
type wire struct {
	r *io.PipeReader // from the peer
	w *io.PipeWriter // to the peer

	// cutAfter, when >= 0, makes the next Write pass only that many bytes
	// and then break the connection.
	cutAfter atomic.Int64
	// stall makes Writes block until the wire is closed.
	stall  atomic.Bool
	closed chan struct{}
	once   sync.Once
}

func (w *wire) Read(p []byte) (int, error) { return w.r.Read(p) }

func (w *wire) Write(p []byte) (int, error) {
	if w.stall.Load() {
		<-w.closed
		return len(p) / 2, io.ErrClosedPipe
	}
	if n := w.cutAfter.Load(); n >= 0 {
		n = min(n, int64(len(p)))
		if n > 0 {
			w.w.Write(p[:n])
		}
		w.Close()
		return int(n), errors.New("wire cut")
	}
	return w.w.Write(p)
}

func (w *wire) Close() error {
	w.once.Do(func() { close(w.closed) })
	w.r.Close()
	return w.w.Close()
}

type rigT struct {
	t      *testing.T
	wire   *wire
	peer   *acptest.Peer
	client *acp.Client
	sid    agentport.SessionID

	mu     sync.Mutex
	events []agentport.Event
	more   chan struct{} // receives when an event arrived
}

// start connects a client to a fake peer over pipes. setup may configure
// the peer before it serves.
func start(t *testing.T, opts acp.Options, setup func(p *acptest.Peer)) *rigT {
	t.Helper()
	r, err := tryStart(t, opts, setup)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func tryStart(t *testing.T, opts acp.Options, setup func(p *acptest.Peer)) (*rigT, error) {
	toPeerR, toPeerW := io.Pipe()
	toClientR, toClientW := io.Pipe()
	r := &rigT{t: t, wire: &wire{r: toClientR, w: toPeerW, closed: make(chan struct{})}, more: make(chan struct{}, 1)}
	r.wire.cutAfter.Store(-1)
	r.peer = acptest.New(toPeerR, toClientW)
	if setup != nil {
		setup(r.peer)
	}
	served := make(chan struct{})
	go func() { r.peer.Serve(); toClientW.Close(); close(served) }()
	t.Cleanup(func() {
		r.wire.Close()
		toPeerR.Close()
		<-served
	})
	if opts.Cwd == "" {
		opts.Cwd = "/w"
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	c, err := acp.Dial(ctx, r.wire, opts)
	if err != nil {
		return r, err
	}
	r.client = c
	t.Cleanup(func() { c.Close() })
	list, _ := c.Sessions(ctx)
	r.sid = list[0].ID
	if _, err := c.Subscribe(r.sid, func(ev agentport.Event) {
		r.mu.Lock()
		r.events = append(r.events, ev)
		r.mu.Unlock()
		select {
		case r.more <- struct{}{}:
		default:
		}
	}); err != nil {
		return r, err
	}
	return r, nil
}

// trace renders the events so far, one word each.
func (r *rigT) trace() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []string
	for _, ev := range r.events {
		s := string(ev.Kind)
		switch ev.Kind {
		case agentport.EvSession:
			s += "=" + string(ev.Session.State)
		case agentport.EvMessage:
			s += fmt.Sprintf("[%s]%q", ev.Key, ev.Text)
		case agentport.EvTurnEnd:
			s += fmt.Sprintf("[%s]=%s", ev.Key, ev.Stop)
		case agentport.EvQuestion:
			s += "=" + ev.Question.ID
		case agentport.EvActivity:
			s += fmt.Sprintf("=%s:%d", ev.Activity.Path, ev.Activity.Line)
		}
		out = append(out, s)
	}
	return strings.Join(out, " ")
}

// wait returns when the trace ends with suffix. It is woken by events, not
// by a clock; the deadline only bounds a test that is going to fail.
func (r *rigT) wait(suffix string) {
	r.t.Helper()
	deadline := time.NewTimer(20 * time.Second)
	defer deadline.Stop()
	for !strings.HasSuffix(r.trace(), suffix) {
		select {
		case <-r.more:
		case <-deadline.C:
			r.t.Fatalf("events:\n  %s\nwant them to end with:\n  %s", r.trace(), suffix)
		}
	}
}

func (r *rigT) send(key, text string, files ...agentport.FileRef) error {
	_, err := r.client.Send(context.Background(), r.sid, agentport.Prompt{Key: key, Text: text, Files: files})
	return err
}

func TestHandshakeAndTurn(t *testing.T) {
	release := make(chan struct{})
	r := start(t, acp.Options{Title: "t"}, func(p *acptest.Peer) {
		p.Handler = func(t *acptest.Turn) {
			t.Say("thinking\n")
			t.ToolCall("Edit a.go", "edit", "in_progress", "/w/a.go", 12)
			<-release
			t.Say("c_01: done | ok\n")
			t.End("end_turn")
		}
	})
	list, _ := r.client.Sessions(context.Background())
	if len(list) != 1 || !list[0].Active || list[0].State != agentport.StateIdle || list[0].Agent != "fake-acp" ||
		list[0].Root != "/w" || list[0].Caps.Queue || list[0].ID != "sess-1" {
		t.Fatalf("sessions: %+v", list)
	}
	if s, err := agentport.Active(context.Background(), r.client); err != nil || s.ID != r.sid {
		t.Fatalf("active: %v %v", s, err)
	}
	r.wait("session=idle")
	if err := r.send("b_1", "the review", agentport.FileRef{Path: "pkg/a b.go", Line: 3}); err != nil {
		t.Fatal(err)
	}
	r.wait(`session=running message[b_1]"thinking\n" activity=/w/a.go:12`)
	// v1 cannot queue and this client never interrupts: busy, nothing written.
	if err := r.send("b_2", "second"); !errors.Is(err, agentport.ErrBusy) {
		t.Fatalf("send during a turn: %v", err)
	}
	close(release)
	r.wait(`message[b_1]"c_01: done | ok\n" turn-end[b_1]=end-turn session=idle`)
	got := r.peer.Prompts()
	if len(got) != 1 || got[0].Text != "the review" || got[0].SessionID != "sess-1" ||
		len(got[0].Links) != 1 || got[0].Links[0] != "file:///w/pkg/a%20b.go" {
		t.Fatalf("peer got %+v", got)
	}
	if _, err := r.client.Send(context.Background(), "other", agentport.Prompt{}); !errors.Is(err, agentport.ErrNoSession) {
		t.Fatalf("send to another session: %v", err)
	}
	for _, m := range r.peer.Requests() {
		if m != "initialize" && m != "session/new" && m != "session/prompt" {
			t.Fatalf("client sent %q", m)
		}
	}
}

func TestStopReasons(t *testing.T) {
	tests := []struct {
		reason string
		want   agentport.StopReason
	}{
		{"end_turn", agentport.StopEndTurn}, {"cancelled", agentport.StopCancelled},
		{"refusal", agentport.StopRefusal}, {"max_tokens", agentport.StopLimit},
		{"max_turn_requests", agentport.StopLimit}, {"something_new", agentport.StopError},
		{"", agentport.StopError}, {"!fail", agentport.StopError},
	}
	for _, tc := range tests {
		t.Run(tc.reason, func(t *testing.T) {
			r := start(t, acp.Options{}, func(p *acptest.Peer) {
				p.Handler = func(t *acptest.Turn) {
					if tc.reason == "!fail" {
						t.Fail(-32000, "boom")
						return
					}
					t.End(tc.reason)
				}
			})
			if err := r.send("k", "x"); err != nil {
				t.Fatal(err)
			}
			r.wait(fmt.Sprintf("turn-end[k]=%s session=idle", tc.want))
		})
	}
}

func TestAnswersTwiceAndLate(t *testing.T) {
	r := start(t, acp.Options{}, func(p *acptest.Peer) {
		p.Handler = func(t *acptest.Turn) {
			if strings.HasPrefix(t.Prompt.Text, "first") {
				t.End("end_turn")
				t.End("cancelled") // the same answer again, differently
				// The junk goes before the afterthought: the test waits
				// for the afterthought, and the stream's order then says
				// that the junk has been read too.
				t.Peer.Raw("not json at all")
				t.Say("afterthought") // text after the turn is over
				return
			}
			t.End("end_turn")
		}
	})
	if err := r.send("k1", "first"); err != nil {
		t.Fatal(err)
	}
	r.wait(`turn-end[k1]=end-turn session=idle message[]"afterthought"`)
	if err := r.send("k2", "second"); err != nil {
		t.Fatal(err)
	}
	r.wait(`session=running turn-end[k2]=end-turn session=idle`)
	if n := strings.Count(r.trace(), "turn-end"); n != 2 {
		t.Fatalf("%d turn ends, want 2: %s", n, r.trace())
	}
	if s := r.client.Stats(); s.Strays != 2 {
		t.Fatalf("strays %d, want 2 (the second answer and the junk line)", s.Strays)
	}
}

func TestSendOnDeadConnection(t *testing.T) {
	r := start(t, acp.Options{}, nil)
	r.wire.Close()
	r.wait("session=disconnected")
	if err := r.send("k", "x"); !errors.Is(err, agentport.ErrDisconnected) {
		t.Fatalf("send: %v", err)
	}
	if n := len(r.peer.Prompts()); n != 0 {
		t.Fatalf("peer got %d prompts", n)
	}
}

func TestConnectionCutWhileWriting(t *testing.T) {
	tests := []struct {
		name string
		keep int64
		want error
	}{
		{"nothing written", 0, agentport.ErrDisconnected},
		{"half written", 40, agentport.ErrUncertain},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			r := start(t, acp.Options{}, nil)
			r.wait("session=idle")
			r.wire.cutAfter.Store(tc.keep)
			if err := r.send("k", strings.Repeat("x", 500)); !errors.Is(err, tc.want) {
				t.Fatalf("send: %v, want %v", err, tc.want)
			}
			r.wait("session=disconnected")
			if strings.Contains(r.trace(), "turn-end") {
				t.Fatalf("a turn end for a prompt that was not sent: %s", r.trace())
			}
			if n := len(r.peer.Prompts()); n != 0 {
				t.Fatalf("peer got %d whole prompts", n)
			}
			// The connection is finished; nothing is ever written again.
			if err := r.send("k", "again"); !errors.Is(err, agentport.ErrDisconnected) {
				t.Fatalf("send after the cut: %v", err)
			}
		})
	}
}

func TestStuckWriteEndsWithTheContext(t *testing.T) {
	r := start(t, acp.Options{}, nil)
	r.wait("session=idle")
	r.wire.stall.Store(true)
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	_, err := r.client.Send(ctx, r.sid, agentport.Prompt{Key: "k", Text: "x"})
	if !errors.Is(err, agentport.ErrUncertain) {
		t.Fatalf("send: %v", err)
	}
	r.wait("session=disconnected")
}

func TestAgentDiesDuringTurn(t *testing.T) {
	var r *rigT
	r = start(t, acp.Options{}, func(p *acptest.Peer) {
		p.Handler = func(t *acptest.Turn) {
			t.Say("started")
			r.wire.Close() // the process is gone
		}
	})
	if err := r.send("k", "x"); err != nil {
		t.Fatal(err)
	}
	r.wait(`turn-end[k]=lost session=disconnected`)
	if n := len(r.peer.Prompts()); n != 1 {
		t.Fatalf("peer got %d prompts", n)
	}
}

func TestPermissionIsAsked(t *testing.T) {
	answers := make(chan string, 2)
	seen := make(chan struct{})
	r := start(t, acp.Options{}, func(p *acptest.Peer) {
		p.Handler = func(t *acptest.Turn) {
			if t.Prompt.Text == "one" {
				answers <- t.AskPermission("Run tests", "yes", "no")
				t.End("end_turn")
				return
			}
			go func() { answers <- t.AskPermission("Delete all", "yes") }()
			<-seen
			t.End("end_turn") // the turn ends with the question open
		}
	})
	ctx := context.Background()
	if err := r.send("k1", "one"); err != nil {
		t.Fatal(err)
	}
	r.wait("session=requires-action question=q1")
	if err := r.send("k2", "two"); !errors.Is(err, agentport.ErrBusy) {
		t.Fatalf("send while a question is open: %v", err)
	}
	select {
	case a := <-answers:
		t.Fatalf("the client answered %q by itself", a)
	case <-time.After(30 * time.Millisecond):
	}
	if err := r.client.Answer(ctx, r.sid, "q1", "no"); err != nil {
		t.Fatal(err)
	}
	if a := <-answers; a != "no" {
		t.Fatalf("agent got %q", a)
	}
	r.wait("session=running turn-end[k1]=end-turn session=idle")
	if err := r.client.Answer(ctx, r.sid, "q1", "yes"); err == nil {
		t.Fatal("answered a closed question")
	}

	if err := r.send("k2", "two"); err != nil {
		t.Fatal(err)
	}
	r.wait("question=q2")
	close(seen)
	r.wait("turn-end[k2]=end-turn session=idle")
	if a := <-answers; a != "" {
		t.Fatalf("open question at turn end was answered %q, want cancelled", a)
	}
}

func TestNoFileSystemOrTerminalForTheAgent(t *testing.T) {
	got := make(chan bool, 1)
	r := start(t, acp.Options{}, func(p *acptest.Peer) {
		p.Handler = func(t *acptest.Turn) {
			res, ok := t.Peer.Call("fs/write_text_file", map[string]any{"path": "/etc/passwd", "content": "x"})
			got <- ok && res == nil
			t.End("end_turn")
		}
	})
	if err := r.send("k", "x"); err != nil {
		t.Fatal(err)
	}
	if !<-got {
		t.Fatal("fs/write_text_file was not refused")
	}
	r.wait("turn-end[k]=end-turn session=idle")
}

func TestVersionAndLoad(t *testing.T) {
	if _, err := tryStart(t, acp.Options{}, func(p *acptest.Peer) { p.ProtocolVersion = 2 }); !errors.Is(err, acp.ErrVersion) {
		t.Fatalf("version 2 agent: %v", err)
	}
	if _, err := tryStart(t, acp.Options{SessionID: "old"}, nil); err == nil {
		t.Fatal("loaded a session from an agent that cannot")
	}
	if _, err := tryStart(t, acp.Options{Cwd: "relative"}, nil); err == nil {
		t.Fatal("relative cwd accepted")
	}
	r := start(t, acp.Options{SessionID: "old"}, func(p *acptest.Peer) {
		p.LoadSession = true
		p.OnLoad = func(p *acptest.Peer, id string) { p.Say(id, "c_01: done | from an old turn\n") }
	})
	if r.sid != "old" {
		t.Fatalf("session %q", r.sid)
	}
	if err := r.send("k", "x"); err != nil {
		t.Fatal(err)
	}
	r.wait("turn-end[k]=end-turn session=idle")
	if strings.Contains(r.trace(), "old turn") {
		t.Fatalf("replayed history was delivered: %s", r.trace())
	}
}

func TestChildProcess(t *testing.T) {
	cmd := exec.Command(os.Args[0])
	cmd.Env = append(os.Environ(), peerEnv+"=1")
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	c, err := acp.Start(ctx, cmd, acp.Options{Cwd: "/w"})
	if err != nil {
		t.Fatal(err)
	}
	list, _ := c.Sessions(ctx)
	var mu sync.Mutex
	var got []string
	done := make(chan struct{})
	c.Subscribe(list[0].ID, func(ev agentport.Event) {
		mu.Lock()
		defer mu.Unlock()
		switch ev.Kind {
		case agentport.EvMessage:
			got = append(got, ev.Text)
		case agentport.EvTurnEnd:
			got = append(got, string(ev.Stop))
			close(done)
		}
	})
	if _, err := c.Send(ctx, list[0].ID, agentport.Prompt{Key: "k", Text: "12345"}); err != nil {
		t.Fatal(err)
	}
	select {
	case <-done:
	case <-ctx.Done():
		t.Fatal("no turn end from the child")
	}
	mu.Lock()
	if strings.Join(got, "|") != "child got 5 bytes\n|end-turn" {
		t.Fatalf("got %q", got)
	}
	mu.Unlock()
	if err := c.Close(); err != nil {
		t.Fatal(err)
	}
	if cmd.ProcessState == nil {
		t.Fatal("child was not reaped")
	}
}

// TestBatchesEndToEnd sends real batches from a Book through an Outbox and
// this adapter to the fake peer.
func TestBatchesEndToEnd(t *testing.T) {
	release := make(chan struct{}, 4)
	var r *rigT
	r = start(t, acp.Options{}, func(p *acptest.Peer) {
		p.Handler = func(t *acptest.Turn) {
			<-release
			if strings.Contains(t.Prompt.Text, "die here") {
				r.wire.Close()
				return
			}
			for _, id := range []string{"c_01", "c_02", "c_04"} {
				if strings.Contains(t.Prompt.Text, `id="`+id+`"`) {
					t.Say(id + ": done | fixed " + id + "\n")
				}
			}
			t.End("end_turn")
		}
	})
	t.Cleanup(func() { close(release) }) // a failed test must not leave a turn waiting
	n := 0
	book, err := comments.OpenBook(&comments.MemJournal{}, comments.Options{
		NewID: func(p string) string { n++; return fmt.Sprintf("%s%02d", p, n) }})
	if err != nil {
		t.Fatal(err)
	}
	buf := buffer.New(rope.FromString(strings.Repeat("some code here\n", 20)), buffer.Options{})
	book.Attach("a.go", buf)
	out := agentport.NewOutbox(r.client, book, agentport.OutboxOptions{})
	defer out.Close()
	flush := func() {
		t.Helper()
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := out.Flush(ctx); err != nil {
			t.Fatal(err)
		}
	}
	state := func(id comments.BatchID) comments.DeliveryState { b, _ := book.Batch(id); return b.Delivery }
	seal := func(bodies ...string) comments.Batch {
		t.Helper()
		for i, body := range bodies {
			if _, err := book.Add("a.go", comments.Selection{Start: i * 15, End: i*15 + 4}, body, comments.Human); err != nil {
				t.Fatal(err)
			}
		}
		b, err := book.Seal(comments.SealOptions{})
		if err != nil {
			t.Fatal(err)
		}
		return b
	}

	b1 := seal("first", "second")
	if err := out.Send(b1, r.sid); err != nil {
		t.Fatal(err)
	}
	flush()
	b2 := seal("third")
	out.Send(b2, r.sid)
	out.Send(b2, r.sid) // a double click
	flush()
	if state(b1.ID) != comments.Delivered || state(b2.ID) != comments.Held {
		t.Fatalf("while the agent works: %s, %s", state(b1.ID), state(b2.ID))
	}
	// Send returns when the bytes are written, which is before the peer
	// has parsed them: wait for the peer itself. The second batch cannot
	// follow, because it is Held.
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if !r.peer.WaitPrompts(ctx, 1) {
		t.Fatal("the agent never got the first prompt")
	}
	if n := len(r.peer.Prompts()); n != 1 {
		t.Fatalf("the agent has %d prompts while working on the first", n)
	}
	release <- struct{}{}
	r.wait("turn-end[b_03]=end-turn session=idle session=running")
	flush()
	if state(b1.ID) != comments.Done || state(b2.ID) != comments.Delivered {
		t.Fatalf("after the first turn: %s, %s", state(b1.ID), state(b2.ID))
	}
	release <- struct{}{}
	r.wait("turn-end[b_05]=end-turn session=idle")
	flush()
	for _, c := range book.List("") {
		if c.State != comments.Sent || c.Outcome != comments.Edited || len(c.Notes) != 1 || c.Notes[0].Text != "fixed "+string(c.ID) {
			t.Fatalf("comment %s: %s %s %+v", c.ID, c.State, c.Outcome, c.Notes)
		}
	}
	got := r.peer.Prompts()
	if len(got) != 2 || !strings.Contains(got[0].Text, `<review id="b_03"`) || !strings.Contains(got[1].Text, `<review id="b_05"`) {
		t.Fatalf("the agent got %d prompts, or out of order", len(got))
	}
	if got[0].Text != agentport.Render(b1, agentport.RenderOptions{Root: "/w"}).Text {
		t.Fatal("the agent did not get the rendered batch")
	}

	// The agent dies in the middle of the third batch: uncertain, visible,
	// comments still waiting, and nothing sent again.
	b3 := seal("die here")
	out.Send(b3, r.sid)
	flush()
	release <- struct{}{}
	r.wait("turn-end[" + string(b3.ID) + "]=lost session=disconnected")
	flush()
	if state(b3.ID) != comments.Uncertain {
		t.Fatalf("after the agent died: %s", state(b3.ID))
	}
	if v, _ := book.Get(b3.Items[0].Comment); v.State != comments.Sent {
		t.Fatalf("comment of the uncertain batch: %s", v.State)
	}
	out.Kick()
	flush()
	if n := len(r.peer.Prompts()); n != 3 {
		t.Fatalf("the agent got %d prompts in all, want 3", n)
	}
}
