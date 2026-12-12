package embed

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/view"
	"github.com/somefunprojects/kaagaz/view/filestore"
)

// BIG: SetLook posts EvLook outside lookMu, after queueLook unlocks lookMu.
// Two concurrent SetLook calls can therefore deliver EvLook events to OnEvent
// in the opposite order of the looks accepted into the view queue (and opposite
// to the final Editor.Look / Workspace.Theme).
func TestZZHyd2LookbgConcurrentSetLookEvLookOrder(t *testing.T) {
	bad := view.Theme{Canvas: 0x202020ff, Text: 0x303030ff}
	good := view.DefaultTheme(false)
	if len(bad.Check()) == 0 || len(good.Check()) != 0 {
		t.Fatalf("precondition failed: bad issues=%d good issues=%d", len(bad.Check()), len(good.Check()))
	}

	r := newRig(t, Options{Root: localRoot(t), Look: &good})
	r.open("a.go", Lines{})

	for round := 0; round < 200; round++ {
		start := make(chan struct{})
		var wg sync.WaitGroup
		wg.Add(2)
		go func() {
			defer wg.Done()
			<-start
			_ = r.ed.SetLook(bad)
		}()
		go func() {
			defer wg.Done()
			<-start
			_ = r.ed.SetLook(good)
		}()
		close(start)
		wg.Wait()

		wantLook, _ := r.ed.Look()
		var wsTheme view.Theme
		waitFor(t, "workspace settles to Editor.Look", func() bool {
			r.sf.on(func(port.Client, port.Host) { wsTheme = r.ed.cl.ws.Load().Theme() })
			return wsTheme.Canvas == wantLook.Canvas
		})
		wantIssues := len(wantLook.Check())
		// Wait for the two EvLook events from this round to reach OnEvent.
		wantCount := 1 + (round+1)*2
		waitFor(t, "all EvLook events delivered", func() bool {
			return len(r.h.seen(EvLook)) >= wantCount
		})
		evs := r.h.seen(EvLook)
		last := evs[len(evs)-1]
		if len(last.Contrast) != wantIssues {
			t.Fatalf("round %d: last EvLook had %d contrast issues while final Look (%08x) has %d (EvLook delivered out of order)",
				round, len(last.Contrast), uint32(wantLook.Canvas), wantIssues)
		}
	}
}

type blockReadStore struct {
	inRead  chan struct{}
	release chan struct{}
	once    sync.Once
}

func (s *blockReadStore) Read(_ context.Context, _ string) ([]byte, filestore.Identity, error) {
	s.once.Do(func() { close(s.inRead) })
	<-s.release
	return []byte("package a\n"), filestore.Identity{Exists: true, Size: 10}, nil
}

func (s *blockReadStore) Stat(_ context.Context, _ string) (filestore.Identity, error) {
	return filestore.Identity{Exists: true, Size: 10}, nil
}

func (s *blockReadStore) Replace(context.Context, string, filestore.Expect, filestore.Hash, []byte, filestore.Options) (filestore.Result, error) {
	return filestore.Result{}, nil
}

func (s *blockReadStore) RemoveLeftovers(context.Context, string) error { return nil }

func (s *blockReadStore) Watch(string, func(filestore.Identity)) (func(), error) {
	return func() {}, nil
}

// BIG: client.queue checks only c.dropped (not c.retired / e.closed), and
// e.cl.drop() runs in finishWork after e.create.Lock() and <-e.ready. Once
// CloseDiscard returns (Closing() == true, stopAdmitting() called, e.ev closed),
// a concurrent SetLook that passed e.isClosed() before CloseDiscard is still
// accepted by client.queue, advances Editor.Look() to a look whose job never
// runs and whose EvLook is dropped, and leaves Editor.Look() at the unrun look
// while finishWork waits on e.create.Lock().
func TestZZHyd2LookbgSetLookAcceptedAfterStopAdmitting(t *testing.T) {
	first := view.Theme{Canvas: 0x112233ff}
	second := view.Theme{Light: true, Canvas: 0xaabbccff}
	st := &blockReadStore{
		inRead:  make(chan struct{}),
		release: make(chan struct{}),
	}
	defer func() {
		select {
		case <-st.release:
		default:
			close(st.release)
		}
	}()

	r := newRig(t, Options{
		Root:      localRoot(t),
		Store:     st,
		Look:      &first,
		CloseWait: 20 * time.Millisecond,
	})
	if err := r.ed.Open("a.go", Lines{}); err != nil {
		t.Fatal(err)
	}
	select {
	case <-st.inRead:
	case <-time.After(5 * time.Second):
		t.Fatal("Store.Read did not start")
	}

	// Simulate SetLook passing e.isClosed() before CloseDiscard, then calling
	// queueLook after e.close() set stopAdmitting() and closed e.ev.
	r.ed.CloseDiscard()
	if !r.ed.Closing() || !r.ed.cl.decided() {
		t.Fatal("expected Closing and decided after CloseDiscard")
	}
	if r.ed.queueLook(second) {
		t.Fatalf("queueLook accepted %08x after stopAdmitting() decided (Look=%08x)", uint32(second.Canvas), func() uint32 { l, _ := r.ed.Look(); return uint32(l.Canvas) }())
	}
}
