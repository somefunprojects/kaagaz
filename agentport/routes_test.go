package agentport_test

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/agentport"
	"github.com/somefunprojects/kaagaz/agentport/acp"
	"github.com/somefunprojects/kaagaz/agentport/acp/acptest"
	"github.com/somefunprojects/kaagaz/agentport/harness/fakeharness"
	"github.com/somefunprojects/kaagaz/agentport/textsink"
	"github.com/somefunprojects/kaagaz/comments"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/rope"
)

var (
	_ textsink.Typist = (*fakeharness.Harness)(nil)
	_ agentport.Port  = (*textsink.Port)(nil)
)

const (
	held agentport.SessionID = "h1" // a session the harness holds
	term agentport.SessionID = "t1" // a terminal session the harness can type into
)

// The text route's sessions as the editor has them (wire.TextRoute is a
// textsink.Port, put under the Outbox as is): the sink's own ids.
const (
	viaTerm = term
	viaClip = textsink.ClipboardSession
)

// routeRig is a Book, an Outbox over a text sink (or over the Port given),
// a fake harness (held sessions and terminals) and a fake clipboard. Every
// Delivery the Outbox reports is kept in seen.
type routeRig struct {
	t    *testing.T
	j    *comments.MemJournal
	book *comments.Book
	buf  *buffer.Buffer
	h    *fakeharness.Harness
	clip *fakeharness.Clipboard
	text *textsink.Port
	port agentport.Port // under the Outbox: text unless the rig was given another
	out  *agentport.Outbox
	n    int

	mu   sync.Mutex
	seen []agentport.Delivery
}

func newRouteRig(t *testing.T, port agentport.Port) *routeRig {
	t.Helper()
	r := &routeRig{t: t, j: &comments.MemJournal{}}
	r.openBook()
	r.h = fakeharness.New(
		[]agentport.SessionInfo{{ID: held, State: agentport.StateIdle, Caps: agentport.Caps{Queue: true}, Root: "/w"}},
		[]agentport.SessionInfo{{ID: term, Title: "claude in tmux", Root: "/w"}})
	r.clip = &fakeharness.Clipboard{}
	r.text = textsink.New(r.h, r.clip, "/w")
	r.port = port
	if r.port == nil {
		r.port = r.text
	}
	r.startOutbox()
	return r
}

func (r *routeRig) openBook() {
	r.t.Helper()
	ids := 0
	book, err := comments.OpenBook(r.j, comments.Options{
		NewID: func(p string) string { ids++; return fmt.Sprintf("%s%02d", p, ids) },
		Now:   func() time.Time { return time.Date(2026, 11, 20, 12, 0, 0, 0, time.UTC) }})
	if err != nil {
		r.t.Fatal(err)
	}
	r.book = book
	if r.buf == nil {
		r.buf = buffer.New(rope.FromString(strings.Repeat("line of code\n", 200)), buffer.Options{})
	}
	if _, err := book.Attach("a.go", r.buf); err != nil {
		r.t.Fatal(err)
	}
}

func (r *routeRig) startOutbox() {
	r.out = agentport.NewOutbox(r.port, r.book, agentport.OutboxOptions{OnChange: func(d agentport.Delivery) {
		r.mu.Lock()
		r.seen = append(r.seen, d)
		r.mu.Unlock()
	}})
	r.t.Cleanup(r.out.Close)
}

func (r *routeRig) seal(n int) comments.Batch {
	r.t.Helper()
	for range n {
		at := r.n * 13
		r.n++
		if _, err := r.book.Add("a.go", comments.Selection{Start: at, End: at + 4}, fmt.Sprintf("comment %d", r.n), comments.Human); err != nil {
			r.t.Fatal(err)
		}
	}
	b, err := r.book.Seal(comments.SealOptions{})
	if err != nil {
		r.t.Fatal(err)
	}
	return b
}

func (r *routeRig) send(b comments.Batch, to agentport.SessionID) {
	r.t.Helper()
	if err := r.out.Send(b, to); err != nil {
		r.t.Fatal(err)
	}
	r.flush()
}

func (r *routeRig) flush() {
	r.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := r.out.Flush(ctx); err != nil {
		r.t.Fatal("outbox did not settle: ", err)
	}
}

func (r *routeRig) is(b comments.Batch, want comments.DeliveryState) agentport.Delivery {
	r.t.Helper()
	d, _ := r.out.Delivery(b.ID)
	stored, _ := r.book.Batch(b.ID)
	if d.State != want || stored.Delivery != want {
		r.t.Fatalf("batch %s: outbox %s (%s), book %s; want %s", b.ID, d.State, d.Detail, stored.Delivery, want)
	}
	return d
}

// rendered is what the one renderer makes of the batch now, for a session
// rooted at /w.
func (r *routeRig) rendered(b comments.Batch) string {
	r.t.Helper()
	now, err := r.book.BatchNow(b.ID)
	if err != nil {
		r.t.Fatal(err)
	}
	return agentport.Render(now, agentport.RenderOptions{Root: "/w"}).Text
}

// renderedCompact is the compact form the text route types (DECISIONS 16).
func (r *routeRig) renderedCompact(b comments.Batch) string {
	r.t.Helper()
	now, err := r.book.BatchNow(b.ID)
	if err != nil {
		r.t.Fatal(err)
	}
	return agentport.Render(now, agentport.RenderOptions{Root: "/w"}).Compact
}

func (r *routeRig) everSeen(b comments.Batch, st comments.DeliveryState) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, d := range r.seen {
		if d.Batch == b.ID && d.State == st {
			return true
		}
	}
	return false
}

// --- the text sink ---

func TestTextSinkEndsHandedOverNeverDelivered(t *testing.T) {
	r := newRouteRig(t, nil)
	b1, b2 := r.seal(2), r.seal(1)
	want1 := r.renderedCompact(b1)
	r.send(b1, viaTerm)
	d := r.is(b1, comments.HandedOver)
	if !strings.Contains(d.Detail, "typed into the terminal") {
		t.Fatalf("delivery %+v", d)
	}
	if got := r.h.Typed(term); len(got) != 1 || got[0] != want1 {
		t.Fatalf("typed %d texts, or not the rendered batch", len(got))
	}
	// Its comments stay Sent: nobody knows they were acted on.
	for _, it := range b1.Items {
		if v, _ := r.book.Get(it.Comment); v.State != comments.Sent || v.Outcome != comments.OutcomeNone {
			t.Fatalf("comment %s is %s/%s", it.Comment, v.State, v.Outcome)
		}
	}
	// One at a time: the next waits for the human to say the first was taken.
	r.send(b2, viaTerm)
	if d := r.is(b2, comments.Held); !strings.Contains(d.Detail, "previous batch was taken") {
		t.Fatalf("second batch: %q", d.Detail)
	}
	r.out.Kick()
	r.flush()
	r.is(b2, comments.Held)
	if len(r.h.Typed(term)) != 1 {
		t.Fatal("typed a second batch before the first was taken")
	}
	r.text.Taken(term)
	r.flush()
	r.is(b2, comments.HandedOver)
	if got := r.h.Typed(term); len(got) != 2 {
		t.Fatalf("typed %d", len(got))
	}
	// No answer can arrive on this route, and nothing can make it Delivered.
	if r.everSeen(b1, comments.Delivered) || r.everSeen(b2, comments.Delivered) || r.everSeen(b1, comments.Done) {
		t.Fatal("a text-sink batch was reported delivered or done")
	}
	if err := r.out.Retry(b1.ID); !errors.Is(err, agentport.ErrTooLate) {
		t.Fatalf("retry of a handed-over batch: %v", err)
	}
	if err := r.out.Abandon(b1.ID); !errors.Is(err, agentport.ErrTooLate) {
		t.Fatalf("abandon of a handed-over batch: %v", err)
	}
}

func TestClipboardEndsHandedOver(t *testing.T) {
	r := newRouteRig(t, nil)
	b := r.seal(1)
	want := r.renderedCompact(b)
	r.send(b, viaClip)
	d := r.is(b, comments.HandedOver)
	if !strings.Contains(d.Detail, "clipboard") {
		t.Fatalf("delivery %+v", d)
	}
	if got := r.clip.Texts(); len(got) != 1 || got[0] != want {
		t.Fatalf("clipboard %d texts, or not the rendered batch", len(got))
	}
	if len(r.h.Typed(term)) != 0 {
		t.Fatal("clipboard batch was also typed")
	}
}

func TestTextSinkFailures(t *testing.T) {
	r := newRouteRig(t, nil)
	// The clipboard refused: nothing was handed over, the batch is held.
	r.clip.Err = errors.New("pasteboard unavailable")
	b1 := r.seal(1)
	r.send(b1, viaClip)
	r.is(b1, comments.Held)
	r.clip.Err = nil
	r.out.Kick()
	r.flush()
	r.is(b1, comments.HandedOver)
	if len(r.clip.Texts()) != 1 {
		t.Fatal("clipboard")
	}

	// The typist said nothing was typed: held, sent once the human looks again.
	r.h.FailType(false, agentport.ErrDisconnected)
	b2 := r.seal(1)
	r.send(b2, viaTerm)
	r.is(b2, comments.Held)
	r.out.Kick()
	r.flush()
	r.is(b2, comments.HandedOver)
	r.text.Taken(term)
	r.flush()

	// The typist failed part way: uncertain, never typed again by itself.
	r.h.FailType(true, errors.New("pty closed"))
	b3 := r.seal(1)
	r.send(b3, viaTerm)
	r.is(b3, comments.Uncertain)
	before := len(r.h.Typed(term))
	for range 3 {
		r.out.Kick()
		r.flush()
	}
	r.is(b3, comments.Uncertain)
	if len(r.h.Typed(term)) != before {
		t.Fatal("an uncertain text batch was typed again without the human")
	}
	// Half of it may be in the terminal: the session is not free until the
	// human says it is clear (Taken); then their Retry types it again, and
	// it ends handed over.
	r.text.Taken(term)
	r.flush()
	if err := r.out.Retry(b3.ID); err != nil {
		t.Fatal(err)
	}
	r.flush()
	r.is(b3, comments.HandedOver)
}

func TestTextSinkRestartAfterHandOver(t *testing.T) {
	r := newRouteRig(t, nil)
	b := r.seal(1)
	r.send(b, viaTerm)
	r.is(b, comments.HandedOver)

	// Restart: a new Book over the same journal, a new Outbox, a new sink.
	r.out.Close()
	r.openBook()
	r.text = textsink.New(r.h, r.clip, "/w")
	r.port = r.text
	r.startOutbox()
	r.flush()
	if got, _ := r.book.Batch(b.ID); got.Delivery != comments.HandedOver || got.Target != string(viaTerm) {
		t.Fatalf("after restart: %s to %q", got.Delivery, got.Target)
	}
	if len(r.out.Deliveries()) != 0 {
		t.Fatalf("a handed-over batch was adopted: %+v", r.out.Deliveries())
	}
	if err := r.out.Send(b, viaTerm); err == nil {
		t.Fatal("a handed-over batch could be sent again")
	}
	r.out.Kick()
	r.flush()
	if len(r.h.Typed(term)) != 1 {
		t.Fatalf("typed %d times", len(r.h.Typed(term)))
	}
}

func TestTextSinkCrashWhileTypingIsUncertain(t *testing.T) {
	r := newRouteRig(t, nil)
	b := r.seal(1)
	// The editor recorded Sending, began typing and died: that is what the
	// journal holds.
	r.out.Close()
	if err := r.book.SetDelivery(b.ID, comments.DeliveryUpdate{State: comments.Held, Target: string(viaTerm)}); err != nil {
		t.Fatal(err)
	}
	if err := r.book.SetDelivery(b.ID, comments.DeliveryUpdate{State: comments.Sending}); err != nil {
		t.Fatal(err)
	}
	r.openBook()
	r.startOutbox()
	r.flush()
	r.is(b, comments.Uncertain)
	r.out.Kick()
	r.flush()
	r.is(b, comments.Uncertain)
	if len(r.h.Typed(term)) != 0 {
		t.Fatal("typed after a crash mid-send")
	}
}

// --- session ids ---

func TestRouteOf(t *testing.T) {
	if agentport.RouteOf(agentport.Routed(agentport.RouteHarness, "h1")) != agentport.RouteHarness ||
		agentport.RouteOf(agentport.Routed(agentport.RouteText, term)) != agentport.RouteText ||
		agentport.RouteOf("s1") != "" || agentport.RouteOf("x:s1") != "" {
		t.Fatal("RouteOf")
	}
}

// --- one renderer, every route ---

// pipeRWC joins two pipe ends into the connection acp.Dial wants.
type pipeRWC struct {
	io.Reader
	io.Writer
	closers []io.Closer
}

func (p pipeRWC) Close() error {
	for _, c := range p.closers {
		c.Close()
	}
	return nil
}

// acpRoute starts an ACP client against the scripted ACP peer, rooted at /w.
func acpRoute(t *testing.T) (*acp.Client, *acptest.Peer) {
	t.Helper()
	toPeerR, toPeerW := io.Pipe()
	toClientR, toClientW := io.Pipe()
	peer := acptest.New(toPeerR, toClientW)
	served := make(chan struct{})
	go func() { peer.Serve(); toClientW.Close(); close(served) }()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	c, err := acp.Dial(ctx, pipeRWC{toClientR, toPeerW, []io.Closer{toPeerW, toClientR}}, acp.Options{Cwd: "/w"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close(); toPeerR.Close(); <-served })
	return c, peer
}

func TestRenderingIdenticalAcrossRoutes(t *testing.T) {
	var texts []string
	for _, route := range []string{"acp", "terminal", "clipboard"} {
		client, peer := acpRoute(t)
		var port agentport.Port
		if route == "acp" {
			port = client
		}
		r := newRouteRig(t, port)
		b := r.seal(3) // the same comments, ids and time in every rig
		var to agentport.SessionID
		switch route {
		case "acp":
			list, err := client.Sessions(context.Background())
			if err != nil || len(list) != 1 {
				t.Fatal(list, err)
			}
			to = list[0].ID
		case "terminal":
			to = viaTerm
		case "clipboard":
			to = viaClip
		}
		r.send(b, to)
		var got string
		want := r.rendered(b)
		switch route {
		case "acp":
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			if !peer.WaitPrompts(ctx, 1) {
				t.Fatal("acp peer got no prompt")
			}
			cancel()
			got = peer.Prompts()[0].Text
			// The peer ends each turn at once. Wait for it with no clock: a
			// turn that never ends shows as the test binary's timeout.
			for {
				r.flush()
				if d, _ := r.out.Delivery(b.ID); d.State == comments.Done {
					break
				}
				time.Sleep(time.Millisecond)
			}
			r.is(b, comments.Done)
		case "terminal":
			got = r.h.Typed(term)[0]
			r.is(b, comments.HandedOver)
			want = r.renderedCompact(b) // DECISIONS 16
		case "clipboard":
			got = r.clip.Texts()[0]
			r.is(b, comments.HandedOver)
			want = r.renderedCompact(b)
		}
		if got != want {
			t.Fatalf("%s: the text is not the renderer's output", route)
		}
		texts = append(texts, got)
	}
	// One renderer: the rich form on acp, its compact form on both text
	// sessions.
	if texts[2] != texts[1] || texts[1] == texts[0] {
		t.Fatal("terminal and clipboard sent different texts, or the text route the rich form")
	}
}
