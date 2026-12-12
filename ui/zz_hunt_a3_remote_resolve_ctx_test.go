package ui

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/agentport"
	"github.com/somefunprojects/kaagaz/agentport/fake"
	"github.com/somefunprojects/kaagaz/comments"
	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/view/filestore"
	"github.com/somefunprojects/kaagaz/wire"
)

type huntA3BlockingStatStore struct {
	filestore.Store
	blockSuffix string
	enteredOnce sync.Once
	entered     chan struct{}
	unblock     chan struct{}
}

func (s *huntA3BlockingStatStore) Stat(ctx context.Context, name string) (filestore.Identity, error) {
	if strings.HasSuffix(filepath.ToSlash(name), s.blockSuffix) {
		s.enteredOnce.Do(func() { close(s.entered) })
		select {
		case <-ctx.Done():
			return filestore.Identity{}, ctx.Err()
		case <-s.unblock:
			return filestore.Identity{}, errors.New("test cleanup unblock")
		}
	}
	return s.Store.Stat(ctx, name)
}

// BIG: ui/control.go Control.Resolve discards its ctx argument and
// resolveRemote hardcodes context.Background() for Store.Stat and Store.Read.
// When a remote link stalls during a `dt resolve` (or `dt open`/`dt comment`/
// remote defAsk) call, cancelling or timing out the request context never
// cancels the in-flight remote RPC and the handler hangs indefinitely.
func TestZZHuntA3RemoteControlResolveHonorsContextCancel(t *testing.T) {
	virtualRoot := "/remote/ctrl-cancel"
	base := newMemStore(map[string]string{
		filepath.Join(virtualRoot, "open.go"): "package main\nfunc main() {}\n",
	})
	st := &huntA3BlockingStatStore{
		Store:       base,
		blockSuffix: "/stalled.go",
		entered:     make(chan struct{}),
		unblock:     make(chan struct{}),
	}
	defer close(st.unblock)

	book, err := comments.OpenBook(&comments.MemJournal{}, comments.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer book.Close()

	w, err := New(Config{
		Root:   virtualRoot,
		Remote: true,
		Store:  st,
		Font:   testFont(),
		Book:   book,
		Marks:  reviewdoc.NewMemStore(),
		Port:   fake.New(agentport.SessionInfo{ID: "s1", Title: "terminal 1", Active: true, State: agentport.StateIdle}),
		Strict: true,
	}, "open.go")
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()

	ctl := NewControl(w, wire.NewHub(nil))

	ctx, cancel := context.WithTimeout(context.Background(), 150*time.Millisecond)
	defer cancel()

	done := make(chan struct{})
	go func() {
		defer close(done)
		_, _ = ctl.Resolve(ctx, wire.ResolveRequest{
			Refs: []wire.Ref{{Path: "stalled.go"}},
		})
	}()

	select {
	case <-st.entered:
	case <-time.After(2 * time.Second):
		t.Fatal("Control.Resolve never reached Store.Stat for stalled.go")
	}

	select {
	case <-done:
		// Honored ctx timeout/cancellation.
	case <-time.After(800 * time.Millisecond):
		t.Fatal("Control.Resolve ignored cancelled ctx and hung in resolveRemote(context.Background())")
	}
}
