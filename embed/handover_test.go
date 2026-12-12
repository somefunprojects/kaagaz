package embed

import (
	"context"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/internal/loadbudget"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/wire/inproc"
)

// No hand-over of StateDir or the Book waits on the old view's teardown
// (2026-11-26, the owner's freeze: New after Sleep on the main thread held
// it 1 s at every base move). Here the old view's Close never completes
// until the test ends (its thread busy, as the host's main thread is while
// it makes the next editor): Close and Sleep still let go of StateDir and
// the host's Book at once, and a New on both is quick.

// stuckView is a view whose Close is never applied until release.
type stuckView struct {
	*fakeSurface
	release chan struct{}
}

func (v stuckView) Close() {
	go func() {
		<-v.release
		v.fakeSurface.Close()
	}()
}

func TestHandOverDoesNotWaitForTheOldView(t *testing.T) {
	for _, how := range []string{"Close", "Sleep"} {
		t.Run(how, func(t *testing.T) {
			loadbudget.Watch(t)
			root, dir := stateRoot(t)
			book := h11DiskBook(t, root) // on disk: Sleep keeps it all
			release := make(chan struct{})
			defer close(release)
			m := &fakeMaker{}
			mk := func(c port.Client, so surfaceOptions) (surface, error) {
				s, err := m.make(c, so)
				if err != nil {
					return nil, err
				}
				return stuckView{s.(*fakeSurface), release}, nil
			}
			o := Options{Root: root, StateDir: dir, Book: book}
			ed, err := newEditor(o, mk)
			if err != nil {
				t.Fatal(err)
			}
			if err := ed.Attach(1); err != nil {
				t.Fatal(err)
			}
			if err := ed.Open("a.go", Lines{}); err != nil {
				t.Fatal(err)
			}
			waitFor(t, "a.go shown", func() bool { return ed.State().Path == "a.go" })
			if how == "Close" {
				if err := ed.Close(); err != nil {
					t.Fatalf("Close: %v", err)
				}
			} else if err := ed.Sleep(); err != nil {
				t.Fatalf("Sleep: %v", err)
			}
			select {
			case <-ed.Done():
			case <-time.After(5 * time.Second):
				t.Fatalf("Done waited for the old view's end after %s", how)
			}
			start := time.Now()
			ed2, err := newEditor(o, m.make)
			took := time.Since(start)
			if err != nil {
				t.Fatalf("New on the same StateDir and Book: %v", err)
			}
			defer func() {
				ed2.CloseDiscard()
				<-ed2.Done()
			}()
			if took > loadbudget.Budget(200*time.Millisecond) {
				t.Errorf("New took %v after %s: it waited for StateDir behind the old view's teardown", took, how)
			}
			waitFor(t, "the host's Book handed over", func() bool {
				bookHolders.Lock()
				defer bookHolders.Unlock()
				h := bookHolders.m[book]
				return h != nil && h != ed.bookHold
			})
			if !ed.cl.retired.Load() {
				t.Error("the old view's calls still reach the closed editor")
			}
		})
	}
}

// TestServeAfterTheSessionReopened: a StateDir's session reopens its tabs
// right after New, on a goroutine, and so may make the workspace before the
// host calls Serve (with the hand-over no longer waiting on the old view,
// it does at once). That is not the host's first Open: Serve is taken, its
// control is made on the workspace's UI goroutine, and the listener serves.
// Serve after the host's own Open is still refused (TestServeOrderAndClose).
func TestServeAfterTheSessionReopened(t *testing.T) {
	root, dir := stateRoot(t)
	first := newRig(t, Options{Root: root, StateDir: dir})
	first.open("b.go", Lines{})
	if err := first.ed.Close(); err != nil {
		t.Fatal(err)
	}
	<-first.ed.Done()
	m := &fakeMaker{}
	ed, err := newEditor(Options{Root: root, StateDir: dir}, m.make)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ed.CloseDiscard(); <-ed.Done() })
	if err := ed.Attach(1); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the session's reopen made the workspace", func() bool { return ed.cl.ws.Load() != nil })
	l := inproc.Listen("served-after-reopen")
	if err := ed.Serve(context.Background(), l, ServeOptions{}); err != nil {
		t.Fatalf("Serve after the session's reopen made the workspace: %v", err)
	}
	waitFor(t, "the control made", func() bool { return ed.control() != nil })
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	rw, err := l.Dial(ctx)
	if err != nil {
		t.Fatalf("the listener does not serve: %v", err)
	}
	rw.Close()
	if err := ed.Open("a.go", Lines{}); err != nil {
		t.Fatal(err)
	}
	if err := ed.Serve(context.Background(), inproc.Listen("served-twice"), ServeOptions{}); err == nil {
		t.Error("a second Serve was taken")
	}
}
