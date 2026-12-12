package embed

import (
	"context"
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/view"
)

// a Deliver that blocks until let go (or the editor's context ends)
type revHiddenGate struct {
	once    sync.Once
	go_     chan struct{}
	started chan struct{}
	err     error
	h       *host
}

func newRevHiddenGate(h *host) *revHiddenGate {
	return &revHiddenGate{go_: make(chan struct{}), started: make(chan struct{}, 8), h: h}
}

func (g *revHiddenGate) deliver(ctx context.Context, b Batch) (Reach, error) {
	g.started <- struct{}{}
	select {
	case <-g.go_:
	case <-ctx.Done():
		return 0, ctx.Err()
	}
	if g.err != nil {
		return 0, g.err
	}
	return g.h.deliver(ctx, b)
}

func (g *revHiddenGate) open() { g.once.Do(func() { close(g.go_) }) }

func revHiddenDoc(r *rig, path string) *view.Document {
	var d *view.Document
	r.sf.on(func(port.Client, port.Host) { d = r.ed.cl.ws.Load().DocumentOf(path) })
	return d
}

func revHiddenSendHeld(t *testing.T, o Options) (*rig, *revHiddenGate) {
	t.Helper()
	g := newRevHiddenGate(nil)
	o.Deliver = g.deliver
	r := newRig(t, o)
	g.h = r.h
	t.Cleanup(g.open)
	r.open("a.go", Lines{})
	r.comment("b.go", Lines{From: 3, To: 3}, "about B")
	revHiddenCloseB(t, r)
	if err := r.ed.Run(CmdSend); err != nil {
		t.Fatal(err)
	}
	<-g.started // the outbox has the batch: the send's files are held
	if revHiddenDoc(r, "b.go") == nil {
		t.Fatal("the test is wrong: b.go not held while the outbox has the batch")
	}
	return r, g
}

// The person opens the file the send holds while the outbox still has the
// batch, and types. One document; it stays their tab, edits and all, after
// the send lets go.
func TestRev2HiddenRevReopenWhileSendHolds(t *testing.T) {
	r, g := revHiddenSendHeld(t, Options{Root: localRoot(t)})
	held := revHiddenDoc(r, "b.go")
	r.open("b.go", Lines{From: 1, To: 1})
	if d := revHiddenDoc(r, "b.go"); d != held {
		t.Fatal("two documents for b.go: the tab opened is not the one the send holds")
	}
	r.typeOK("XYZ")
	waitFor(t, "the typing", func() bool { return strings.Contains(r.text(), "XYZ") })
	g.open()
	waitFor(t, "the delivery", func() bool { return len(r.h.delivered()) == 1 })
	waitFor(t, "idle", func() bool {
		busy := true
		r.sf.on(func(port.Client, port.Host) { busy = r.ed.cl.ws.Load().Busy() })
		return !busy
	})
	r.settle()
	if !slices.Contains(tabPaths(r.tabs()), "b.go") {
		t.Fatalf("b.go's tab went when the send let go: %v", tabPaths(r.tabs()))
	}
	d := revHiddenDoc(r, "b.go")
	if d != held || !strings.Contains(d.Buf.Snapshot().Text().String(), "XYZ") {
		t.Fatal("the person's typing in b.go is gone after the send let go")
	}
}

// Close while the send holds a file it read for itself: the file is clean,
// Close does not refuse for it, and ends.
func TestRev2HiddenRevCloseWhileSendHolds(t *testing.T) {
	r, _ := revHiddenSendHeld(t, Options{Root: localRoot(t)})
	if err := r.ed.Close(); err != nil {
		t.Fatalf("Close refused while the send held b.go (clean): %v", err)
	}
}

// Sleep while the send holds the file: nothing at risk (a durable Book);
// it sleeps, and the session it writes has no tab the send opened.
func TestRev2HiddenRevSleepWhileSendHolds(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "state")
	r, _ := revHiddenSendHeld(t, Options{Root: localRoot(t), StateDir: dir})
	if err := r.ed.Sleep(); err != nil {
		t.Fatalf("Sleep refused while the send held b.go (clean): %v", err)
	}
	<-r.ed.Done()
	if got := tabPaths(sessionOf(t, dir)); !slices.Equal(got, []string{"a.go"}) {
		t.Fatalf("the session after Sleep has tabs %v: the send's read became a tab", got)
	}
}

// The outbox fails the batch after the send read the file: the hold goes.
func TestRev2HiddenRevDeliverFailsReleases(t *testing.T) {
	g := newRevHiddenGate(nil)
	g.err = errors.New("the host is down")
	r := newRig(t, Options{Root: localRoot(t), Deliver: g.deliver})
	g.h = r.h
	t.Cleanup(g.open)
	r.open("a.go", Lines{})
	r.comment("b.go", Lines{From: 3, To: 3}, "about B")
	revHiddenCloseB(t, r)
	if err := r.ed.Run(CmdSend); err != nil {
		t.Fatal(err)
	}
	<-g.started
	g.open()
	waitFor(t, "the send's file let go after the outbox failed the batch", func() bool {
		r.settle()
		return revHiddenDoc(r, "b.go") == nil
	})
}
