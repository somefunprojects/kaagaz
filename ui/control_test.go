package ui

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/comments"
	"github.com/somefunprojects/kaagaz/wire"
	"github.com/somefunprojects/kaagaz/wire/inproc"
)

// controlled is a loop whose way to the agent is the text-sink route over
// the control channel, with a host's client on an in-process stream.
type controlled struct {
	l    *Loop
	s    *surface
	c    *wire.Client
	root string
}

func newControlled(t *testing.T) *controlled {
	t.Helper()
	dir := t.TempDir()
	root := filepath.Join(dir, "ws")
	files := ScratchFiles("")
	files["pkg/a.go"] = "package pkg\n\n// three\n// four\n\nfunc A() {}\n"
	if _, err := NewScratchWorkspace(root, files); err != nil {
		t.Fatal(err)
	}
	hub := wire.NewHub(nil)
	o := LoopOptions{Root: root, StateDir: filepath.Join(dir, "state"), Open: Sample, Font: testFont(), Strict: true, Port: wire.TextRoute(hub)}
	l, err := OpenLoop(o)
	if err != nil {
		t.Fatal(err)
	}
	s := newSurface(t, l.W)
	ctl := NewControl(l.W, hub)
	a, b := inproc.Pipe()
	ctx, cancel := context.WithCancel(context.Background())
	served := make(chan struct{})
	go func() { wire.Serve(ctx, b, ctl, wire.Options{Peer: "dt"}); close(served) }()
	c, err := wire.NewClient(ctx, a, wire.Options{Peer: "test host"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		c.Close()
		cancel()
		<-served
		l.Close()
	})
	real, _ := filepath.EvalSymlinks(root)
	return &controlled{l: l, s: s, c: c, root: real}
}

// pump runs fn on another goroutine and draws frames until it returns, as
// the window would.
func (x *controlled) pump(t *testing.T, fn func() error) error {
	t.Helper()
	done := make(chan error, 1)
	go func() { done <- fn() }()
	for end := time.Now().Add(10 * time.Second); time.Now().Before(end); {
		select {
		case err := <-done:
			x.s.frame()
			return err
		default:
		}
		x.s.frame()
		time.Sleep(time.Millisecond)
	}
	t.Fatal("the request did not end")
	return nil
}

func (x *controlled) show(t *testing.T, r wire.ShowRequest) (wire.ViewInfo, error) {
	var v wire.ViewInfo
	err := x.pump(t, func() (err error) {
		v, err = x.c.Show(context.Background(), r)
		return err
	})
	return v, err
}

func ref(t *testing.T, s string) wire.Ref {
	r, err := wire.ParseRef(s)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func TestControlShowFileAtLines(t *testing.T) {
	x := newControlled(t)
	v, err := x.show(t, wire.ShowRequest{ID: "a", Kind: wire.ShowFile, Ref: ref(t, "pkg/a.go:3-4"), From: wire.Origin{Session: "t1", Program: "dt open"}})
	if err != nil {
		t.Fatal(err)
	}
	if v.Path != "pkg/a.go" || v.Lines.From != 3 || v.Lines.To != 4 {
		t.Fatalf("%+v", v)
	}
	if x.l.W.Summary().File != "pkg/a.go" || x.l.W.Focus() != "file" {
		t.Fatalf("file pane shows %s, focus %s", x.l.W.Summary().File, x.l.W.Focus())
	}
	data, _ := os.ReadFile(filepath.Join(x.root, "pkg", "a.go"))
	lines := strings.Split(string(data), "\n")
	if got, want := x.l.W.SelectedText(), lines[2]+"\n"+lines[3]; got != want {
		t.Fatalf("selected %q, want lines 3-4 %q", got, want)
	}
	if !strings.Contains(x.l.W.Message(), "session t1") {
		t.Errorf("the strip does not say who asked: %q", x.l.W.Message())
	}
	// An absolute path inside the workspace is the same file.
	v, err = x.show(t, wire.ShowRequest{Kind: wire.ShowFile, Ref: wire.Ref{Path: filepath.Join(x.root, Sample)}})
	if err != nil || v.Path != Sample || x.l.W.Summary().File != Sample {
		t.Fatal(v, err)
	}
	// The same ID focuses the view it named before, whatever the new ref.
	v, err = x.show(t, wire.ShowRequest{ID: "a", Kind: wire.ShowFile, Ref: ref(t, Sample+":1")})
	if err != nil || v.Path != "pkg/a.go" || x.l.W.Summary().File != "pkg/a.go" {
		t.Fatal(v, err)
	}
}

func TestControlRefusesWhatIsNotInTheWorkspace(t *testing.T) {
	x := newControlled(t)
	outside := t.TempDir()
	os.WriteFile(filepath.Join(outside, "secret.txt"), []byte("x\n"), 0o600)
	os.Symlink(filepath.Join(outside, "secret.txt"), filepath.Join(x.root, "link.txt"))
	for in, want := range map[string]error{
		filepath.Join(outside, "secret.txt"): wire.ErrOutside,
		"../../etc/passwd":                   wire.ErrOutside,
		"link.txt":                           wire.ErrOutside, // through a symlink
		"nope.go":                            wire.ErrNotFound,
		Sample + ":9999":                     wire.ErrNotFound, // out of range
		"pkg":                                wire.ErrBadRequest,
	} {
		_, err := x.show(t, wire.ShowRequest{Kind: wire.ShowFile, Ref: ref(t, in)})
		if !errors.Is(err, want) {
			t.Errorf("%s: %v, want %v", in, err, want)
		}
	}
	if x.l.W.Summary().File != Sample {
		t.Fatal("a refused request changed the view")
	}
}

func TestControlResolve(t *testing.T) {
	x := newControlled(t)
	res, err := x.c.Resolve(context.Background(), wire.ResolveRequest{
		Refs: []wire.Ref{{Symbol: "Dist"}},
		Text: "I changed geometry.go:3-5 and geometry.go:2-9999, not nope.go:1; see geometry.go:9999.",
	})
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, it := range res.Items {
		got = append(got, string(it.State))
	}
	if strings.Join(got, " ") != "unsupported found found missing out-of-range" {
		t.Fatalf("%v", got)
	}
	if clamped := res.Items[2]; clamped.Lines.To != clamped.Total || !strings.Contains(clamped.Detail, "cut") {
		t.Fatalf("%+v", clamped)
	}
	if x.l.W.Summary().File != Sample || x.l.W.Message() != "" && strings.Contains(x.l.W.Message(), "shown") {
		t.Fatal("Resolve touched the view")
	}
}

func TestControlShowRefsAndReview(t *testing.T) {
	x := newControlled(t)
	// one reference: its file, as dt open (several: control_refs_test.go)
	v, err := x.show(t, wire.ShowRequest{Kind: wire.ShowRefs, Text: "see pkg/a.go:2 here"})
	if err != nil || len(v.Refs) != 1 || v.Path != "pkg/a.go" || x.l.W.Multibuffer() != nil {
		t.Fatal(v, err)
	}
	if x.l.W.Summary().File != "pkg/a.go" {
		t.Fatal("the reference is not shown")
	}
	if _, err := x.show(t, wire.ShowRequest{Kind: wire.ShowReview}); err != nil || x.l.W.Focus() != "review" {
		t.Fatal(err, x.l.W.Focus())
	}
	if _, err := x.show(t, wire.ShowRequest{Kind: "slides"}); !errors.Is(err, wire.ErrUnsupported) { // was "tour", built since (tours-1)
		t.Fatal(err)
	}
}

func TestControlCommentAddsADraft(t *testing.T) {
	x := newControlled(t)
	var ci wire.CommentInfo
	err := x.pump(t, func() (err error) {
		ci, err = x.c.Comment(context.Background(), wire.CommentRequest{Ref: ref(t, Sample+":5-6"), Body: "why \x1b[31mred?"})
		return err
	})
	if err != nil || ci.Drafts != 1 || x.l.W.Summary().Drafts != 1 {
		t.Fatal(ci, err, x.l.W.Summary())
	}
	if err := x.pump(t, func() error {
		_, err := x.c.Comment(context.Background(), wire.CommentRequest{Ref: ref(t, Sample), Body: "x"})
		return err
	}); !errors.Is(err, wire.ErrBadRequest) {
		t.Fatalf("a comment without lines: %v", err)
	}
	// The body is shown escaped.
	x.s.c.keep = true
	x.s.frame()
	for _, s := range x.s.c.texts {
		if strings.Contains(s, "\x1b") {
			t.Fatalf("raw escape painted: %q", s)
		}
	}
}

// The batch, sealed and sent in the window, reaches the host's terminal as
// the text-sink route's text, and ends HandedOver.
func TestControlBatchReachesTheHostTerminal(t *testing.T) {
	x := newControlled(t)
	var mu sync.Mutex
	var typed []string
	cancel, err := x.c.Subscribe(context.Background(), wire.SubscribeRequest{Terminals: []wire.Terminal{{Session: "t1", Title: "zsh", Root: x.root}}}, func(e wire.Event) {
		if e.Kind != wire.EvBatch {
			return
		}
		mu.Lock()
		typed = append(typed, e.Batch.Text)
		mu.Unlock()
		go x.c.Ack(context.Background(), wire.Ack{Key: e.Batch.Key, Outcome: wire.Typed, Submitted: true})
	})
	if err != nil {
		t.Fatal(err)
	}
	defer cancel()
	if err := x.pump(t, func() error {
		_, err := x.c.Comment(context.Background(), wire.CommentRequest{Ref: ref(t, Sample+":5"), Body: "rename this please"})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	d := x.s.driver()
	d.Press("ctrl-alt-enter") // send
	var handed bool
	for end := time.Now().Add(10 * time.Second); time.Now().Before(end) && !handed; {
		x.s.frame()
		for _, b := range x.l.Book.Batches() {
			handed = handed || b.Delivery == comments.HandedOver
		}
		time.Sleep(2 * time.Millisecond)
	}
	if !handed {
		t.Fatalf("the batch did not end handed over: %q", x.l.W.Message())
	}
	mu.Lock()
	defer mu.Unlock()
	if len(typed) != 1 || !strings.Contains(typed[0], "rename this please") || !strings.Contains(typed[0], Sample) {
		t.Fatalf("typed %q", typed)
	}
}

// A request waiting for the window when it closes is told so.
func TestControlRequestWhenWindowCloses(t *testing.T) {
	x := newControlled(t)
	done := make(chan error, 1)
	go func() {
		_, err := x.c.Show(context.Background(), wire.ShowRequest{Kind: wire.ShowReview})
		done <- err
	}()
	time.Sleep(50 * time.Millisecond) // no frame runs: it waits
	x.l.W.Close()
	select {
	case err := <-done:
		if !errors.Is(err, wire.ErrClosed) {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the request was not ended")
	}
}
