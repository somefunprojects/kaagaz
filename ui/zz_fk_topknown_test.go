package ui

import (
	"context"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/agentport"
	"github.com/somefunprojects/kaagaz/agentport/fake"
	"github.com/somefunprojects/kaagaz/comments"
	"github.com/somefunprojects/kaagaz/internal/diskguard"
	"github.com/somefunprojects/kaagaz/review/reviewdoc"
)

func hungTopConfig(t *testing.T, files map[string]string) (Config, <-chan struct{}, func()) {
	t.Helper()
	root := t.TempDir()
	m := newMemStore(map[string]string{})
	for k, v := range files {
		p := filepath.Join(root, filepath.FromSlash(k))
		m.files[p] = []byte(v)
		m.n++
		m.ver[p] = m.n
	}
	m.noWatch = true

	book, err := comments.OpenBook(&comments.MemJournal{}, comments.Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { book.Close() })

	entered := make(chan struct{})
	releaseCh := make(chan struct{})
	var enteredOnce, releaseOnce sync.Once
	release := func() { releaseOnce.Do(func() { close(releaseCh) }) }
	wantStat := filepath.Join(filepath.Clean(root), ".git")
	stop := diskguard.Observe(func(op, path string) {
		if op == "stat" && path == wantStat {
			enteredOnce.Do(func() { close(entered) })
			<-releaseCh
		}
	})
	t.Cleanup(func() {
		stop()
		release()
	})

	agent := fake.New(agentport.SessionInfo{ID: "s1", Title: "terminal 1", Active: true, State: agentport.StateIdle})
	cfg := Config{
		Root:   root,
		Store:  m,
		Font:   testFont(),
		Book:   book,
		Marks:  reviewdoc.NewMemStore(),
		Port:   agent,
		Strict: true,
	}
	return cfg, entered, release
}

// Attack: when gitTop hangs and topKnown never closes, Close returns promptly
// and quit (MayClose) does not block, yet Busy() stays true forever after Close.
func TestZZFK_TopKnownHungBusyStaysTrueAfterClose(t *testing.T) {
	cfg, entered, release := hungTopConfig(t, nil)
	w, err := NewEmpty(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		release()
		w.loaders.Wait()
	}()

	select {
	case <-entered:
	case <-time.After(2 * time.Second):
		t.Fatal("premise: gitTop never reached diskguard.Stat")
	}

	if !w.Busy() {
		t.Fatal("premise: Busy() should be true while topKnown is open")
	}
	if !w.MayClose() {
		t.Fatal("MayClose() blocked with no open tabs while topKnown is open")
	}

	closed := make(chan struct{})
	go func() {
		w.Close()
		close(closed)
	}()
	select {
	case <-closed:
	case <-time.After(2 * time.Second):
		t.Fatal("Close() hung while topKnown was open")
	}

	if w.Busy() {
		t.Fatal("Busy() remained true after Close() while topKnown was still open")
	}
}

// Attack: readFile blocks unconditionally on <-w.topKnown without selecting on
// ctx.Done(), so NewContext hangs forever even after ctx is cancelled.
func TestZZFK_TopKnownHungBlocksNewContextPastCancel(t *testing.T) {
	cfg, entered, release := hungTopConfig(t, map[string]string{"a.go": "package a\n"})
	ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
	defer cancel()

	type res struct {
		w   *Workspace
		err error
	}
	done := make(chan res, 1)
	go func() {
		w, err := NewContext(ctx, cfg, "a.go")
		done <- res{w, err}
	}()
	gotDone := false
	defer func() {
		release()
		if !gotDone {
			if r := <-done; r.w != nil {
				r.w.Close()
				r.w.loaders.Wait()
			}
		}
	}()

	select {
	case <-entered:
	case <-time.After(2 * time.Second):
		t.Fatal("premise: gitTop never reached diskguard.Stat")
	}

	select {
	case r := <-done:
		gotDone = true
		if r.w != nil {
			r.w.Close()
			r.w.loaders.Wait()
		}
		if r.err == nil {
			t.Fatal("NewContext succeeded while ctx was cancelled and topKnown was hung")
		}
	case <-time.After(1500 * time.Millisecond):
		t.Fatal("NewContext hung past ctx cancellation because readFile blocked on <-w.topKnown")
	}
}

// Attack: Load/Open launched while topKnown is hung blocks on <-w.topKnown in
// readFile and is never unblocked by Close() / cancelLoads().
func TestZZFK_TopKnownHungBlocksLoadPastClose(t *testing.T) {
	cfg, entered, release := hungTopConfig(t, map[string]string{"a.go": "package a\n"})
	w, err := NewEmpty(cfg)
	if err != nil {
		t.Fatal(err)
	}

	select {
	case <-entered:
	case <-time.After(2 * time.Second):
		t.Fatal("premise: gitTop never reached diskguard.Stat")
	}

	loadDone := make(chan error, 1)
	go func() {
		loadDone <- w.Load(context.Background(), "a.go")
	}()
	gotLoad := false
	defer func() {
		release()
		if !gotLoad {
			<-loadDone
		}
		w.Close()
		w.loaders.Wait()
	}()

	for end := time.Now().Add(2 * time.Second); ; time.Sleep(time.Millisecond) {
		w.mu.Lock()
		inFlight := len(w.flights) > 0
		w.mu.Unlock()
		if inFlight {
			break
		}
		if time.Now().After(end) {
			t.Fatal("premise: Load never registered flight")
		}
	}
	w.Close()

	select {
	case <-loadDone:
		gotLoad = true
	case <-time.After(time.Second):
		t.Fatal("Load hung after Workspace.Close() because readFile blocked on <-w.topKnown")
	}
}
