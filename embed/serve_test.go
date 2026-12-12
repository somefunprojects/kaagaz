package embed

import (
	"context"
	"errors"
	"os/exec"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/internal/testgit"
	"github.com/somefunprojects/kaagaz/wire"
	"github.com/somefunprojects/kaagaz/wire/inproc"
)

// dial is a dt reaching the editor's listener, stating workspace id,
// waiting at most wait.
func dial(t *testing.T, l *inproc.Listener, id string, wait time.Duration) (*wire.Client, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), wait)
	defer cancel()
	rw, err := l.Dial(ctx)
	if err != nil {
		return nil, err
	}
	c, err := wire.NewClient(ctx, rw, wire.Options{Peer: "dt test", Workspace: wire.Workspace{ID: id}})
	if err != nil {
		rw.Close()
		return nil, err
	}
	t.Cleanup(func() { c.Close() })
	return c, nil
}

// A dt in the host's terminal reaches the embedded editor through Serve:
// answered with or without a file open (noopen_serve_test.go), the workspace the host named (HELLO), a
// file shown on request without taking the keyboard (R46), and the
// lookups; a dt of another workspace is refused.
func TestServeAnswersDt(t *testing.T) {
	root := localRoot(t)
	if git, err := exec.LookPath("git"); err == nil {
		if out, err := testgit.CommandPath(git, root, "init", "-q").CombinedOutput(); err != nil {
			t.Fatalf("git init: %v %s", err, out)
		}
	}
	r := newRig(t, Options{Root: root})
	l := inproc.Listen("embed-test")
	ctx := context.Background()
	if err := r.ed.Serve(ctx, l, ServeOptions{Workspace: "ws-1"}); err != nil {
		t.Fatal(err)
	}
	if err := r.ed.Serve(ctx, inproc.Listen("again"), ServeOptions{}); err == nil {
		t.Fatal("a second Serve was taken")
	}
	if _, err := dial(t, l, "ws-1", 3*time.Second); err != nil {
		t.Fatalf("dial before any Open: %v, want an answer (no file open is served too)", err)
	}

	r.open("a.go", Lines{})
	// Wait for Open's own FocusEvent to land before Blur, so "blurred" cannot
	// pass on the initial !Focused state while Open's focus is still in flight.
	r.state("focused", func(s State) bool { return s.Focused })
	r.ed.Blur() // the person went to the terminal to type dt show
	r.state("blurred", func(s State) bool { return !s.Focused })
	asked := r.sf.asked.Load()
	c2, err := dial(t, l, "ws-1", 10*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if ws := c2.Workspace(); ws.ID != "ws-1" || ws.Worktree == "" {
		t.Fatalf("HELLO after the workspace exists states %v, want ws-1 and the worktree", ws)
	}
	v, err := c2.Show(ctx, wire.ShowRequest{Kind: wire.ShowFile, Ref: wire.Ref{Path: "b.go", Lines: &wire.LineRange{From: 3, To: 3}}})
	if err != nil || v.Path != "b.go" {
		t.Fatalf("Show: %+v %v", v, err)
	}
	r.state("b.go shown", func(s State) bool { return s.Path == "b.go" && s.Selection == Lines{3, 3} })
	time.Sleep(50 * time.Millisecond) // frames after the show
	if r.sf.Focused() || r.ed.State().Focused || r.sf.asked.Load() != asked {
		t.Fatal("dt show took the window's keyboard")
	}

	if _, err := dial(t, l, "ws-other", 10*time.Second); !errors.Is(err, wire.ErrWorkspace) {
		t.Fatalf("a dt of another workspace: %v, want refused", err)
	}

	// Lookups: served in a git worktree (the search finds the text), else
	// unsupported; busy only while they start.
	var res wire.LookupResult
	waitFor(t, "lookups started", func() bool {
		res, err = c2.Search(ctx, wire.SearchRequest{Pattern: "func Two"})
		return !errors.Is(err, wire.ErrBusy)
	})
	if _, gerr := exec.LookPath("git"); gerr != nil {
		if !errors.Is(err, wire.ErrUnsupported) {
			t.Fatalf("Search without git: %v", err)
		}
		return
	}
	if err != nil || len(res.Groups) == 0 {
		t.Fatalf("Search: %+v %v", res, err)
	}
}

// Serve after the workspace exists is refused (its control must be made
// before any other goroutine sees the workspace), and Close ends serving.
func TestServeOrderAndClose(t *testing.T) {
	r := newRig(t, Options{Root: localRoot(t)})
	r.open("a.go", Lines{})
	if err := r.ed.Serve(context.Background(), inproc.Listen("late"), ServeOptions{}); err == nil {
		t.Fatal("Serve after Open was taken")
	}

	r2 := newRig(t, Options{Root: localRoot(t)})
	l := inproc.Listen("closing")
	if err := r2.ed.Serve(context.Background(), l, ServeOptions{}); err != nil {
		t.Fatal(err)
	}
	r2.ed.Close()
	select {
	case <-r2.ed.Done():
	case <-time.After(10 * time.Second):
		t.Fatal("Close did not finish")
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if _, err := l.Dial(ctx); err == nil {
		t.Fatal("the listener still accepts after Close")
	}
}

// The embedded editor's unsaved buffers reach its lookups (the buffer
// feed): a search after typing says the file is unsaved.
func TestServeFeedsUnsaved(t *testing.T) {
	git, err := exec.LookPath("git")
	if err != nil {
		t.Skip("no git")
	}
	root := localRoot(t)
	if out, err := testgit.CommandPath(git, root, "init", "-q").CombinedOutput(); err != nil {
		t.Fatalf("git init: %v %s", err, out)
	}
	r := newRig(t, Options{Root: root})
	l := inproc.Listen("embed-feed")
	ctx := context.Background()
	if err := r.ed.Serve(ctx, l, ServeOptions{Workspace: "ws-1"}); err != nil {
		t.Fatal(err)
	}
	r.open("a.go", Lines{})
	c, err := dial(t, l, "ws-1", 10*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	search := func() (res wire.LookupResult) {
		waitFor(t, "lookups started", func() bool {
			res, err = c.Search(ctx, wire.SearchRequest{Pattern: "func Two"})
			return !errors.Is(err, wire.ErrBusy)
		})
		if err != nil {
			t.Fatal(err)
		}
		return res
	}
	if res := search(); slices.ContainsFunc(res.Notes, func(n string) bool { return strings.Contains(n, "unsaved") }) {
		t.Fatalf("before typing: %q", res.Notes)
	}
	r.typeOK("// typed\n")
	r.state("dirty", func(s State) bool { return s.Dirty })
	if res := search(); !slices.Contains(res.Notes, "1 unsaved files not searched (the index reads disk)") {
		t.Fatalf("after typing: %q", res.Notes)
	}
}
