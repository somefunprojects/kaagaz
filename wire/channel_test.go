package wire

// Tests for the writer queue (one place every outgoing frame goes through)
// and for the workspace a stream is about (DECISIONS 3, 5).

import (
	"bufio"
	"context"
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/internal/loadbudget"
	"github.com/somefunprojects/kaagaz/wire/inproc"
)

// stalledPeer completes the handshake on rw as an editor would, then never
// reads again (a multiplexer busy with other traffic, a hung peer).
func stalledPeer(t *testing.T, rw io.ReadWriteCloser) {
	t.Helper()
	go func() {
		io.WriteString(rw, Magic)
		WriteFrame(rw, MaxFrame, KindHello, 0, []byte(`{"v":1,"peer":"stalled"}`))
	}()
	br := bufio.NewReader(rw)
	if err := readMagic(br); err != nil {
		t.Fatal(err)
	}
	if k, _, _, err := ReadFrame(br, MaxFrame); err != nil || k != KindHello {
		t.Fatal(k, err)
	}
}

// A call on a stream the other end stopped reading returns at its deadline,
// and a full queue is an error at once, never a wait.
func TestStalledStreamHonoursDeadlines(t *testing.T) {
	loadbudget.Watch(t)
	a, b := inproc.Pipe()
	defer b.Close()
	done := make(chan *Client, 1)
	go func() {
		c, err := NewClient(ctx5(t), a, Options{Peer: "host", MaxQueued: 4})
		if err != nil {
			t.Error(err)
		}
		done <- c
	}()
	stalledPeer(t, b)
	c := <-done
	if c == nil {
		return
	}
	defer c.Close()

	for range 3 { // the first is taken by the writer and stays in its Write
		ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
		start := time.Now()
		_, err := c.Resolve(ctx, ResolveRequest{})
		cancel()
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("call on a stalled stream: %v", err)
		}
		if d := time.Since(start); d > loadbudget.Budget(2*time.Second) {
			t.Fatalf("a 200 ms deadline returned after %v", d)
		}
	}
	// Calls that expired before they were written were taken back: the
	// queue holds none of them, only the CANCEL of the one being written.
	c.l.mu.Lock()
	n := len(c.l.q)
	c.l.mu.Unlock()
	if n > 1 {
		t.Fatalf("%d frames wait to be written; abandoned requests were not taken back", n)
	}

	long, cancel := context.WithCancel(context.Background())
	defer cancel()
	for range 4 {
		go c.Resolve(long, ResolveRequest{})
	}
	waitFor(t, func() bool {
		c.l.mu.Lock()
		defer c.l.mu.Unlock()
		return len(c.l.q) == 4
	})
	start := time.Now()
	_, err := c.Resolve(ctx5(t), ResolveRequest{})
	if !errors.Is(err, ErrBusy) || !strings.Contains(err.Error(), "not draining") {
		t.Fatalf("a call on a full queue: %v, want ErrBusy", err)
	}
	if d := time.Since(start); d > loadbudget.Budget(time.Second) {
		t.Fatalf("a full queue made the caller wait %v", d)
	}
}

// The editor is never held up by a host that stopped reading: Publish
// returns, and the subscription ends (overflow) instead of growing.
func TestStalledHostDoesNotHoldTheEditor(t *testing.T) {
	loadbudget.Watch(t)
	f := newFake()
	a, b := inproc.Pipe()
	served := make(chan error, 1)
	go func() { served <- Serve(context.Background(), b, f, Options{MaxQueued: 4}) }()
	defer a.Close()
	// A host that subscribes, then stops reading.
	go func() {
		io.WriteString(a, Magic)
		WriteFrame(a, MaxFrame, KindHello, 0, []byte(`{"v":1}`))
		WriteFrame(a, MaxFrame, KindReq, 1, []byte(`{"op":"subscribe"}`))
	}()
	br := bufio.NewReader(a)
	readMagic(br)
	ReadFrame(br, MaxFrame)
	waitFor(t, func() bool { return f.subCount() == 1 })
	start := time.Now()
	for range 4 * QueueBound {
		f.Publish(zzFocus("x"))
	}
	if d := time.Since(start); d > loadbudget.Budget(2*time.Second) {
		t.Fatalf("publishing to a stalled host took %v", d)
	}
	waitFor(t, func() bool { return f.subCount() == 0 })
}

func wsEditor(ws Workspace) (*fakeEditor, Options) {
	return newFake(), Options{Peer: "editor " + ws.ID, Workspace: ws}
}

// Cross-session: a host that held a stream to workspace A and reattaches
// (one harness connection, many sessions) to B's editor is refused on both
// ends, and B sees nothing of it: no request, no subscriber.
func TestReattachToAnotherWorkspaceIsRefused(t *testing.T) {
	wsA := Workspace{ID: "sess-a", Worktree: "wt-a", Base: "m1"}
	wsB := Workspace{ID: "sess-b", Worktree: "wt-b", Base: "m1"}
	each(t, func(t *testing.T, tr transport) {
		fa, oa := wsEditor(wsA)
		ca, err := tr.pair(t, fa, oa, Options{Peer: "harness"})
		if err != nil {
			t.Fatal(err)
		}
		defer ca.Close()
		if ca.Workspace() != wsA {
			t.Fatalf("the editor stated %+v", ca.Workspace())
		}
		expect := ca.Workspace()

		fb, ob := wsEditor(wsB)
		_, err = tr.pair(t, fb, ob, Options{Peer: "harness", Workspace: expect})
		if !errors.Is(err, ErrWorkspace) {
			t.Fatalf("reattach to another workspace: %v, want ErrWorkspace", err)
		}
		for _, w := range []string{"sess-a", "sess-b", "harness", "editor sess-b", "differs"} {
			if !strings.Contains(err.Error(), w) {
				t.Errorf("message %q lacks %q", err, w)
			}
		}
		if fb.subCount() != 0 || len(fb.shown) != 0 {
			t.Fatal("the refused host reached the other editor")
		}

		// Same session id, the worktree recreated (machine replaced).
		fr, or := wsEditor(Workspace{ID: "sess-a", Worktree: "wt-a2", Base: "m1"})
		if _, err := tr.pair(t, fr, or, Options{Workspace: expect}); !errors.Is(err, ErrWorkspace) || !strings.Contains(err.Error(), "worktree differs") {
			t.Fatalf("recreated worktree: %v", err)
		}
		// An editor that states nothing cannot confirm what the host expects.
		fn, on := wsEditor(Workspace{})
		if _, err := tr.pair(t, fn, on, Options{Workspace: expect}); !errors.Is(err, ErrWorkspace) || !strings.Contains(err.Error(), "not stated") {
			t.Fatalf("unnamed editor: %v", err)
		}
		// The same workspace again: attached.
		fa2, oa2 := wsEditor(wsA)
		c2, err := tr.pair(t, fa2, oa2, Options{Workspace: expect})
		if err != nil {
			t.Fatal(err)
		}
		c2.Close()
	})
}

// The editor's side refuses as well: Serve returns ErrWorkspace, and an
// Editor that knows its workspace states it without Options.
func TestServeRefusesTheWrongWorkspace(t *testing.T) {
	ed := identified{newFake(), Workspace{ID: "b"}}
	a, b := inproc.Pipe()
	served := make(chan error, 1)
	go func() { served <- Serve(context.Background(), b, ed, Options{}) }()
	_, err := NewClient(ctx5(t), a, Options{Workspace: Workspace{ID: "a"}})
	if !errors.Is(err, ErrWorkspace) {
		t.Fatalf("client: %v", err)
	}
	select {
	case err := <-served:
		if !errors.Is(err, ErrWorkspace) {
			t.Fatalf("serve: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Serve did not end")
	}
}

type identified struct {
	*fakeEditor
	ws Workspace
}

func (i identified) Workspace() Workspace { return i.ws }
