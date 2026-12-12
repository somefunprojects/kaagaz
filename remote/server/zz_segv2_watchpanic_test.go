package server

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/remote"
	"github.com/somefunprojects/kaagaz/view/filestore"
	"github.com/somefunprojects/kaagaz/wire"
)

// panicStatStore answers the first Stat (handleSubscribe's own look) and
// panics on every later one (the watch poller's).
type panicStatStore struct {
	filestore.Local
	calls    atomic.Int32
	panicked chan struct{}
}

func (p *panicStatStore) Stat(ctx context.Context, name string) (filestore.Identity, error) {
	if p.calls.Add(1) == 1 {
		return p.Local.Stat(ctx, name)
	}
	select {
	case <-p.panicked:
	default:
		close(p.panicked)
	}
	panic("zz_segv2: Stat panics in the watch poller")
}

// TestZZSegv2WatchPollerPanicDoneOnce: a panic in a watch poller
// (remote/server/fs.go handleSubscribe's safego.Go) releases the session's
// WaitGroup once, not twice. Twice either drives the counter negative (one
// watch: sync panics, the process ends) or lets sess.close's wg.Wait return
// while another poller still runs (several watches). The test holds one
// count of its own in place of a second poller, so a double Done shows as
// Wait returning while the test still holds it.
func TestZZSegv2WatchPollerPanicDoneOnce(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "a.txt"), []byte("x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	st := &panicStatStore{panicked: make(chan struct{})}
	srv, err := New(Options{Root: root, Store: st, PollInterval: 5 * time.Millisecond, PingInterval: -1})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	sess := &streamSession{s: srv, ctx: ctx, cancel: cancel, peerReady: make(chan struct{}), subs: map[string]*subEntry{}}

	sess.wg.Add(1) // the test's own holder: stands for a second live poller
	args, _ := json.Marshal(remote.SubscribeReq{Path: "a.txt"})
	if _, err := sess.handleSubscribe(ctx, &wire.Request{Op: "fs.subscribe", Args: args}); err != nil {
		t.Fatalf("subscribe: %v", err)
	}
	select {
	case <-st.panicked:
	case <-time.After(5 * time.Second):
		t.Fatal("the watch poller never called Stat")
	}

	waited := make(chan struct{})
	go func() { sess.wg.Wait(); close(waited) }()
	select {
	case <-waited:
		t.Fatal("the session's WaitGroup reached zero while the test still holds a count: the panicking poller called Done twice (its deferred Done and its onPanic)")
	case <-time.After(300 * time.Millisecond):
	}
	sess.wg.Done()
	<-waited
}
