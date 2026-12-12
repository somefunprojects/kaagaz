package wire

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/agentport"
	"github.com/somefunprojects/kaagaz/wire/inproc"
	"github.com/somefunprojects/kaagaz/wire/sock"
)

// ---------------------------------------------------------------- framing

func TestFrameRoundTrip(t *testing.T) {
	var b bytes.Buffer
	for i, body := range [][]byte{nil, []byte("x"), bytes.Repeat([]byte("y"), 70000)} {
		if err := WriteFrame(&b, MaxFrame, KindReq, uint64(i)<<40, body); err != nil {
			t.Fatal(err)
		}
	}
	r := bufio.NewReader(&b)
	for i, want := range []int{0, 1, 70000} {
		k, id, body, err := ReadFrame(r, MaxFrame)
		if err != nil || k != KindReq || id != uint64(i)<<40 || len(body) != want {
			t.Fatalf("frame %d: %v %v %v %d", i, k, id, err, len(body))
		}
	}
	if _, _, _, err := ReadFrame(r, MaxFrame); err != io.EOF {
		t.Fatalf("clean end: %v", err)
	}
}

func TestFramePartialIsTruncated(t *testing.T) {
	var b bytes.Buffer
	WriteFrame(&b, MaxFrame, KindReq, 7, []byte(`{"op":"show"}`))
	full := b.Bytes()
	for cut := 1; cut < len(full); cut++ {
		_, _, _, err := ReadFrame(bufio.NewReader(bytes.NewReader(full[:cut])), MaxFrame)
		if !errors.Is(err, ErrTruncated) {
			t.Fatalf("cut at %d: %v, want ErrTruncated", cut, err)
		}
	}
}

// A frame that arrives a byte at a time is read whole.
func TestFrameArrivingInPieces(t *testing.T) {
	var b bytes.Buffer
	WriteFrame(&b, MaxFrame, KindEvent, 3, []byte("hello"))
	pr, pw := io.Pipe()
	go func() {
		for _, c := range b.Bytes() {
			pw.Write([]byte{c})
			time.Sleep(time.Millisecond)
		}
		pw.Close()
	}()
	k, id, body, err := ReadFrame(bufio.NewReader(pr), MaxFrame)
	if err != nil || k != KindEvent || id != 3 || string(body) != "hello" {
		t.Fatal(k, id, string(body), err)
	}
}

func TestFrameOversized(t *testing.T) {
	if err := WriteFrame(io.Discard, 100, KindReq, 1, make([]byte, 100)); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("write: %v", err)
	}
	// A stated length over the bound is refused before any body is read.
	hdr := []byte{0xff, 0xff, 0xff, 0x7f, byte(KindReq), 1}
	_, _, _, err := ReadFrame(bufio.NewReader(bytes.NewReader(hdr)), MaxFrame)
	if !errors.Is(err, ErrTooLarge) {
		t.Fatalf("read: %v", err)
	}
}

func TestFrameMalformedHeader(t *testing.T) {
	for name, raw := range map[string][]byte{
		"too short":    {1, 0, 0, 0, byte(KindReq)},
		"unknown kind": {2, 0, 0, 0, 99, 1},
		"bad varint":   {3, 0, 0, 0, byte(KindReq), 0xff, 0xff},
	} {
		_, _, _, err := ReadFrame(bufio.NewReader(bytes.NewReader(raw)), MaxFrame)
		if !errors.Is(err, ErrProtocol) && !errors.Is(err, ErrTruncated) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// ---------------------------------------------------------------- a fake editor

type fakeEditor struct {
	*Hub
	mu     sync.Mutex
	shown  []ShowRequest
	block  chan struct{} // Show waits on it when set
	cmts   int
	inShow chan struct{}
}

func newFake() *fakeEditor {
	f := &fakeEditor{}
	f.Hub = NewHub(func() []Event {
		return []Event{{Kind: EvFocus, View: &ViewInfo{ID: "main", Kind: ShowFile, Path: "a.go"}}}
	})
	return f
}

func (f *fakeEditor) Show(ctx context.Context, r ShowRequest) (ViewInfo, error) {
	if f.inShow != nil {
		f.inShow <- struct{}{}
	}
	if f.block != nil {
		select {
		case <-f.block:
		case <-ctx.Done():
			return ViewInfo{}, ctx.Err()
		}
	}
	if r.Ref.Path == "missing.go" {
		return ViewInfo{}, Errorf(CodeNotFound, "missing.go: no such file")
	}
	f.mu.Lock()
	f.shown = append(f.shown, r)
	f.mu.Unlock()
	v := ViewInfo{ID: r.ID, Kind: r.Kind, Path: r.Ref.Path, Lines: r.Ref.Lines}
	f.Publish(Event{Kind: EvFocus, View: &v})
	return v, nil
}

func (f *fakeEditor) Resolve(_ context.Context, r ResolveRequest) (Resolution, error) {
	var out Resolution
	refs := r.Refs
	more, _ := ExtractRefs(r.Text)
	for _, x := range append(refs, more...) {
		st := Found
		if x.Path == "missing.go" {
			st = Missing
		}
		out.Items = append(out.Items, Resolved{Ref: x, State: st, Path: x.Path, Lines: x.Lines})
	}
	return out, nil
}

func (f *fakeEditor) Files(context.Context, FilesRequest) ([]FileResult, error) {
	return nil, nil
}

func (f *fakeEditor) Comment(_ context.Context, r CommentRequest) (CommentInfo, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.cmts++
	return CommentInfo{ID: fmt.Sprint(f.cmts), Drafts: f.cmts}, nil
}

// ---------------------------------------------------------------- transports

type transport struct {
	name string
	// pair serves ed on a fresh stream and returns a client on its other end.
	pair func(t *testing.T, ed Editor, so, co Options) (*Client, error)
}

func transports() []transport {
	return []transport{
		{"inproc", func(t *testing.T, ed Editor, so, co Options) (*Client, error) {
			l := inproc.Listen(t.Name())
			ctx, cancel := context.WithCancel(context.Background())
			done := make(chan struct{})
			go func() { ServeListener(ctx, l, ed, so); close(done) }()
			t.Cleanup(func() { cancel(); <-done })
			rw, err := l.Dial(ctx)
			if err != nil {
				return nil, err
			}
			return NewClient(ctx, rw, co)
		}},
		{"sock", func(t *testing.T, ed Editor, so, co Options) (*Client, error) {
			dir, err := os.MkdirTemp("", "dtw")
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { os.RemoveAll(dir) })
			path := filepath.Join(dir, "e.sock")
			l, err := sock.Listen(path)
			if err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithCancel(context.Background())
			done := make(chan struct{})
			go func() { ServeListener(ctx, l, ed, so); close(done) }()
			t.Cleanup(func() { cancel(); <-done })
			rw, err := sock.Dial(ctx, path)
			if err != nil {
				return nil, err
			}
			return NewClient(ctx, rw, co)
		}},
	}
}

func each(t *testing.T, fn func(t *testing.T, tr transport)) {
	for _, tr := range transports() {
		t.Run(tr.name, func(t *testing.T) { fn(t, tr) })
	}
}

func dial(t *testing.T, tr transport, ed Editor) *Client {
	c, err := tr.pair(t, ed, Options{Peer: "editor"}, Options{Peer: "test"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	return c
}

func ctx5(t *testing.T) context.Context {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	t.Cleanup(cancel)
	return ctx
}

// ---------------------------------------------------------------- operations

func TestShowOverEachTransport(t *testing.T) {
	each(t, func(t *testing.T, tr transport) {
		f := newFake()
		c := dial(t, tr, f)
		if c.Peer() != "editor" {
			t.Errorf("peer %q", c.Peer())
		}
		v, err := c.Show(ctx5(t), ShowRequest{ID: "x", Kind: ShowFile, Ref: Ref{Path: "a.go", Lines: &LineRange{3, 5}}, From: Origin{Session: "s1"}})
		if err != nil || v.Path != "a.go" || v.Lines == nil || v.Lines.To != 5 {
			t.Fatal(v, err)
		}
		if f.shown[0].From.Session != "s1" {
			t.Error("origin lost")
		}
		_, err = c.Show(ctx5(t), ShowRequest{Kind: ShowFile, Ref: Ref{Path: "missing.go"}})
		if !errors.Is(err, ErrNotFound) || !strings.Contains(err.Error(), "no such file") {
			t.Fatalf("error lost its code or words: %v", err)
		}
	})
}

func TestResolveOverEachTransport(t *testing.T) {
	each(t, func(t *testing.T, tr transport) {
		c := dial(t, tr, newFake())
		res, err := c.Resolve(ctx5(t), ResolveRequest{Refs: []Ref{{Path: "missing.go"}}, Text: "see wire/frame.go:12-20 and (b.go:3)"})
		if err != nil || len(res.Items) != 3 {
			t.Fatal(res, err)
		}
		if res.Items[0].State != Missing || res.Items[1].Ref.String() != "wire/frame.go:12-20" || res.Items[2].Ref.String() != "b.go:3" {
			t.Fatalf("%+v", res.Items)
		}
	})
}

func TestCommentOverEachTransport(t *testing.T) {
	each(t, func(t *testing.T, tr transport) {
		c := dial(t, tr, newFake())
		ci, err := c.Comment(ctx5(t), CommentRequest{Ref: Ref{Path: "a.go", Lines: &LineRange{1, 1}}, Body: "why?"})
		if err != nil || ci.Drafts != 1 {
			t.Fatal(ci, err)
		}
	})
}

func TestSubscribeReplaysThenStreams(t *testing.T) {
	each(t, func(t *testing.T, tr transport) {
		f := newFake()
		c := dial(t, tr, f)
		got := make(chan Event, 10)
		cancel, err := c.Subscribe(ctx5(t), SubscribeRequest{}, func(e Event) { got <- e })
		if err != nil {
			t.Fatal(err)
		}
		e := next(t, got)
		if e.Kind != EvFocus || e.View.Path != "a.go" {
			t.Fatalf("first event is not the current state: %+v", e)
		}
		if _, err := c.Show(ctx5(t), ShowRequest{Kind: ShowFile, Ref: Ref{Path: "b.go"}}); err != nil {
			t.Fatal(err)
		}
		if e := next(t, got); e.View == nil || e.View.Path != "b.go" {
			t.Fatalf("%+v", e)
		}
		cancel()
		waitFor(t, func() bool { return len(f.Hub.Terminals()) == 0 && f.subCount() == 0 })
		c.Show(ctx5(t), ShowRequest{Kind: ShowFile, Ref: Ref{Path: "c.go"}})
		select {
		case e := <-got:
			t.Fatalf("event after cancel: %+v", e)
		case <-time.After(50 * time.Millisecond):
		}
	})
}

func (f *fakeEditor) subCount() int {
	f.Hub.mu.Lock()
	defer f.Hub.mu.Unlock()
	return len(f.Hub.subs)
}

// The text-sink route end to end over a stream: the editor's Port hands a
// batch to the host, which "types" it into a fake terminal and acks.
func TestBatchReachesFakeTerminal(t *testing.T) {
	each(t, func(t *testing.T, tr transport) {
		f := newFake()
		c := dial(t, tr, f)
		var term fakeTerminal
		cancel, err := c.Subscribe(ctx5(t), SubscribeRequest{Terminals: []Terminal{{Session: "t1", Title: "zsh"}}}, func(e Event) {
			if e.Kind == EvBatch {
				term.write(e.Batch.Text + "\r")
				go c.Ack(context.Background(), Ack{Key: e.Batch.Key, Outcome: Typed, Submitted: true})
			}
		})
		if err != nil {
			t.Fatal(err)
		}
		defer cancel()
		route := TextRoute(f.Hub)
		waitFor(t, func() bool { return len(f.Hub.Terminals()) == 1 })
		s, err := agentport.Active(ctx5(t), route)
		if err != nil || s.ID != "t1" {
			t.Fatal(s, err)
		}
		acc, err := route.Send(ctx5(t), "t1", agentport.Prompt{Key: "b1", Text: "fix line 3\nplease"})
		if err != nil || !acc.HandedOver {
			t.Fatal(acc, err)
		}
		if got := term.text(); got != "fix line 3\nplease\r" {
			t.Fatalf("terminal got %q", got)
		}
		// Submitted: the session is free for the next batch.
		if _, err := route.Send(ctx5(t), "t1", agentport.Prompt{Key: "b2", Text: "two"}); err != nil {
			t.Fatalf("second batch: %v", err)
		}
	})
}

// Without submit the next batch waits until the host says Taken.
func TestBatchWaitsForTaken(t *testing.T) {
	f := newFake()
	c := dial(t, transports()[0], f)
	cancel, _ := c.Subscribe(ctx5(t), SubscribeRequest{Terminals: []Terminal{{Session: "t1"}}}, func(e Event) {
		if e.Kind == EvBatch {
			go c.Ack(context.Background(), Ack{Key: e.Batch.Key, Outcome: Typed})
		}
	})
	defer cancel()
	route := TextRoute(f.Hub)
	waitFor(t, func() bool { return len(f.Hub.Terminals()) == 1 })
	if _, err := route.Send(ctx5(t), "t1", agentport.Prompt{Text: "one"}); err != nil {
		t.Fatal(err)
	}
	if _, err := route.Send(ctx5(t), "t1", agentport.Prompt{Text: "two"}); !errors.Is(err, agentport.ErrBusy) {
		t.Fatalf("second batch before Taken: %v", err)
	}
	if err := c.Taken(ctx5(t), TakenRequest{Session: "t1"}); err != nil {
		t.Fatal(err)
	}
	if _, err := route.Send(ctx5(t), "t1", agentport.Prompt{Text: "two"}); err != nil {
		t.Fatalf("after Taken: %v", err)
	}
}

// What the route says when the host does not type, or goes away.
func TestBatchOutcomesAreHonest(t *testing.T) {
	f := newFake()
	route := TextRoute(f.Hub)
	if _, err := route.Send(ctx5(t), "t1", agentport.Prompt{Text: "x"}); !errors.Is(err, agentport.ErrNoSession) {
		t.Fatalf("no host: %v", err)
	}
	c := dial(t, transports()[0], f)
	mode := make(chan string, 1)
	cancel, _ := c.Subscribe(ctx5(t), SubscribeRequest{Terminals: []Terminal{{Session: "t1"}}}, func(e Event) {
		if e.Kind != EvBatch {
			return
		}
		switch <-mode {
		case "not":
			go c.Ack(context.Background(), Ack{Key: e.Batch.Key, Outcome: NotTyped, Detail: "terminal closed"})
		case "vanish":
			go c.Close()
		}
	})
	defer cancel()
	waitFor(t, func() bool { return len(f.Hub.Terminals()) == 1 })
	mode <- "not"
	if _, err := route.Send(ctx5(t), "t1", agentport.Prompt{Text: "x"}); !errors.Is(err, agentport.ErrDisconnected) {
		t.Fatalf("not typed: %v", err)
	}
	mode <- "vanish"
	_, err := route.Send(ctx5(t), "t1", agentport.Prompt{Text: "x"})
	if err == nil || errors.Is(err, agentport.ErrDisconnected) || errors.Is(err, agentport.ErrNoSession) {
		t.Fatalf("host vanished after the batch went out: %v, want uncertain", err)
	}
}

// ---------------------------------------------------------------- protocol failures

func TestConcurrentRequests(t *testing.T) {
	each(t, func(t *testing.T, tr transport) {
		f := newFake()
		f.block = make(chan struct{})
		f.inShow = make(chan struct{}, 100)
		c := dial(t, tr, f)
		const n = 20
		var wg sync.WaitGroup
		errs := make(chan error, n)
		for i := range n {
			wg.Add(1)
			go func() {
				defer wg.Done()
				v, err := c.Show(ctx5(t), ShowRequest{ID: fmt.Sprint(i), Kind: ShowFile, Ref: Ref{Path: fmt.Sprintf("f%d.go", i)}})
				if err == nil && v.Path != fmt.Sprintf("f%d.go", i) {
					err = fmt.Errorf("answer for %d carried %s", i, v.Path)
				}
				errs <- err
			}()
		}
		for range n { // all n are in the editor at once: none waits for another
			select {
			case <-f.inShow:
			case <-time.After(5 * time.Second):
				t.Fatal("requests were not run concurrently")
			}
		}
		// Resolve is not stuck behind them.
		if _, err := c.Resolve(ctx5(t), ResolveRequest{Text: "a.go:1"}); err != nil {
			t.Fatal(err)
		}
		close(f.block)
		wg.Wait()
		close(errs)
		for err := range errs {
			if err != nil {
				t.Fatal(err)
			}
		}
	})
}

func TestTooManyInFlightIsBusy(t *testing.T) {
	f := newFake()
	f.block = make(chan struct{})
	f.inShow = make(chan struct{}, 2)
	defer close(f.block)
	c, err := transports()[0].pair(t, f, Options{MaxInFlight: 2}, Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	for range 2 {
		go c.Show(context.Background(), ShowRequest{Kind: ShowFile})
	}
	<-f.inShow
	<-f.inShow
	if _, err := c.Resolve(ctx5(t), ResolveRequest{}); !errors.Is(err, ErrBusy) {
		t.Fatalf("a third request at once: %v, want ErrBusy", err)
	}
}

func TestCancelReachesTheEditor(t *testing.T) {
	f := newFake()
	f.block = make(chan struct{})
	f.inShow = make(chan struct{}, 1)
	c := dial(t, transports()[1], f)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error)
	go func() { _, err := c.Show(ctx, ShowRequest{Kind: ShowFile}); done <- err }()
	<-f.inShow
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	// The editor's Show saw its context end (it returns without f.block).
	waitFor(t, func() bool {
		_, err := c.Resolve(ctx5(t), ResolveRequest{})
		return err == nil
	})
}

func TestVersionMismatch(t *testing.T) {
	each(t, func(t *testing.T, tr transport) {
		_, err := tr.pair(t, newFake(), Options{Peer: "editor"}, Options{Peer: "dt open", version: Version + 1})
		if !errors.Is(err, ErrVersion) {
			t.Fatalf("%v", err)
		}
		for _, w := range []string{"speaks 2", "speaks 1", "dt open", "editor"} {
			if !strings.Contains(err.Error(), w) {
				t.Errorf("message %q lacks %q", err, w)
			}
		}
	})
}

// Raw streams against Serve.
func rawServe(t *testing.T, ed Editor, o Options) (io.ReadWriteCloser, chan error) {
	a, b := inproc.Pipe()
	done := make(chan error, 1)
	go func() { done <- Serve(context.Background(), b, ed, o) }()
	t.Cleanup(func() { a.Close() })
	return a, done
}

func TestGarbageIsRefused(t *testing.T) {
	a, done := rawServe(t, newFake(), Options{})
	go io.Copy(io.Discard, a)
	a.Write([]byte("GET / HTTP/1.1\r\nHost: x\r\n\r\n"))
	select {
	case err := <-done:
		if !errors.Is(err, ErrNotDT) {
			t.Fatalf("%v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("garbage did not end the stream")
	}
}

// After the handshake: a frame over the bound, garbage frames, and a frame
// kind a server does not take each end the stream with a GOAWAY naming why.
func TestBadFramesAfterHandshake(t *testing.T) {
	cases := map[string]func(w io.Writer){
		"oversized": func(w io.Writer) { w.Write([]byte{0, 0, 0x10, 0, byte(KindReq), 1}) },
		"garbage":   func(w io.Writer) { w.Write([]byte{5, 0, 0, 0, 0xee, 1, 2, 3, 4}) },
		"res kind":  func(w io.Writer) { WriteFrame(w, MaxFrame, KindRes, 1, []byte(`{}`)) },
	}
	for name, send := range cases {
		t.Run(name, func(t *testing.T) {
			a, done := rawServe(t, newFake(), Options{MaxFrame: 4096})
			br := bufio.NewReader(a)
			hello := make(chan struct{})
			go func() {
				io.WriteString(a, Magic)
				WriteFrame(a, MaxFrame, KindHello, 0, []byte(`{"v":1}`))
				close(hello)
			}()
			if err := readMagic(br); err != nil {
				t.Fatal(err)
			}
			if k, _, _, err := ReadFrame(br, MaxFrame); err != nil || k != KindHello {
				t.Fatal(k, err)
			}
			<-hello // the bad frame must not interleave with our HELLO
			go send(a)
			k, _, body, err := ReadFrame(br, MaxFrame)
			if err != nil || k != KindGoaway {
				t.Fatalf("want GOAWAY, got %v %v", k, err)
			}
			var e Error
			json.Unmarshal(body, &e)
			if e.Code != CodeProtocol {
				t.Fatalf("%+v", e)
			}
			select {
			case <-done:
			case <-time.After(5 * time.Second):
				t.Fatal("stream not closed")
			}
		})
	}
}

// A malformed body of a known kind is answered, and the stream goes on.
func TestMalformedRequestBodyIsAnswered(t *testing.T) {
	a, _ := rawServe(t, newFake(), Options{})
	br := bufio.NewReader(a)
	go func() {
		io.WriteString(a, Magic)
		WriteFrame(a, MaxFrame, KindHello, 0, []byte(`{"v":1}`))
		WriteFrame(a, MaxFrame, KindReq, 1, []byte(`{not json`))
		WriteFrame(a, MaxFrame, KindReq, 2, []byte(`{"op":"show","args":{"kind":5}}`))
		WriteFrame(a, MaxFrame, KindReq, 3, []byte(`{"op":"fly"}`))
		WriteFrame(a, MaxFrame, KindReq, 4, []byte(`{"op":"resolve","args":{}}`))
	}()
	readMagic(br)
	ReadFrame(br, MaxFrame)
	codes := map[uint64]Code{}
	for range 4 {
		_, id, body, err := ReadFrame(br, MaxFrame)
		if err != nil {
			t.Fatal(err)
		}
		var ans answer
		json.Unmarshal(body, &ans)
		if ans.Err != nil {
			codes[id] = ans.Err.Code
		} else {
			codes[id] = "ok"
		}
	}
	want := map[uint64]Code{1: CodeBadRequest, 2: CodeBadRequest, 3: CodeUnsupported, 4: "ok"}
	if fmt.Sprint(codes) != fmt.Sprint(want) {
		t.Fatalf("%v, want %v", codes, want)
	}
}

// When the editor's end goes away, calls fail with ErrClosed and a
// subscription ends with EvEnd.
func TestEditorGoneEndsEverything(t *testing.T) {
	a, b := inproc.Pipe()
	f := newFake()
	go Serve(context.Background(), b, f, Options{})
	c, err := NewClient(ctx5(t), a, Options{})
	if err != nil {
		t.Fatal(err)
	}
	got := make(chan Event, 4)
	c.Subscribe(ctx5(t), SubscribeRequest{}, func(e Event) { got <- e })
	next(t, got) // the state
	b.Close()
	if e := next(t, got); e.Kind != EvEnd {
		t.Fatalf("%+v", e)
	}
	if _, err := c.Show(ctx5(t), ShowRequest{}); !errors.Is(err, ErrClosed) {
		t.Fatal(err)
	}
}

func TestParseRef(t *testing.T) {
	for in, want := range map[string]string{
		"a.go": "a.go", "a.go:3": "a.go:3", "dir/a.go:3-9": "dir/a.go:3-9", "a.go:3-3": "a.go:3",
		"c:weird": "c:weird",
	} {
		r, err := ParseRef(in)
		if err != nil || r.String() != want {
			t.Errorf("%q: %v %v", in, r, err)
		}
	}
	for _, bad := range []string{"", "a.go:0", "a.go:9-3", "a.go:3-x"} {
		if _, err := ParseRef(bad); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}

func next(t *testing.T, ch chan Event) Event {
	t.Helper()
	select {
	case e := <-ch:
		return e
	case <-time.After(5 * time.Second):
		t.Fatal("no event")
	}
	return Event{}
}

func waitFor(t *testing.T, cond func() bool) {
	t.Helper()
	for end := time.Now().Add(5 * time.Second); !cond(); {
		if time.Now().After(end) {
			t.Fatal("condition not reached")
		}
		time.Sleep(5 * time.Millisecond)
	}
}

type fakeTerminal struct {
	mu  sync.Mutex
	buf strings.Builder
}

func (f *fakeTerminal) write(s string) {
	f.mu.Lock()
	f.buf.WriteString(s)
	f.mu.Unlock()
}

func (f *fakeTerminal) text() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.buf.String()
}
