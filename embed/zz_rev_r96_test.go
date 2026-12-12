package embed

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/internal/loadbudget"
	"github.com/somefunprojects/kaagaz/view/filestore"
)

type revStatGateStore struct {
	*memStore
	mu        sync.Mutex
	statGates map[string]chan struct{}
	statOnce  map[string]bool // if true, gate only the first Stat for this path
	statCount map[string]int
	readGates map[string]chan struct{}
	readCount map[string]int
}

func (s *revStatGateStore) Stat(ctx context.Context, name string) (filestore.Identity, error) {
	s.mu.Lock()
	if s.statCount == nil {
		s.statCount = map[string]int{}
	}
	s.statCount[name]++
	n := s.statCount[name]
	g := s.statGates[name]
	once := s.statOnce[name]
	s.mu.Unlock()
	if g != nil && (!once || n == 1) {
		select {
		case <-g:
		case <-ctx.Done():
			return filestore.Identity{}, ctx.Err()
		}
	}
	return s.memStore.Stat(ctx, name)
}

func (s *revStatGateStore) Read(ctx context.Context, name string) ([]byte, filestore.Identity, error) {
	s.mu.Lock()
	if s.readCount == nil {
		s.readCount = map[string]int{}
	}
	s.readCount[name]++
	g := s.readGates[name]
	s.mu.Unlock()
	if g != nil {
		select {
		case <-g:
		case <-ctx.Done():
			return nil, filestore.Identity{}, ctx.Err()
		}
	}
	return s.memStore.Read(ctx, name)
}

func (s *revStatGateStore) stats(name string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.statCount[name]
}

func (s *revStatGateStore) reads(name string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.readCount[name]
}

// Promise 2: Two early embed.Open calls made before the workspace exists
// (b.go asked first with slow Stat, c.go asked second with fast Stat) must
// still produce tabs in asked order: b.go then c.go, not c.go then b.go.
func TestZZRevR96EmbedEarlyOpensTabOrder(t *testing.T) {
	gb := make(chan struct{})
	st := &revStatGateStore{
		memStore: newMemStore(map[string]string{
			"/mem/ws/b.go": "package b\n",
			"/mem/ws/c.go": "package c\n",
		}),
		statGates: map[string]chan struct{}{"/mem/ws/b.go": gb},
	}
	r := newRig(t, Options{Root: "/mem/ws", Store: st})
	if err := r.ed.Open("b.go", Lines{}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "b.go stat entered", func() bool { return st.stats("/mem/ws/b.go") == 1 })
	if err := r.ed.Open("c.go", Lines{}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "c.go opened first", func() bool {
		for _, ev := range r.h.seen(EvOpened) {
			if ev.Path == "c.go" {
				return true
			}
		}
		return false
	})
	close(gb)
	waitFor(t, "b.go opened in background", func() bool {
		for _, ev := range r.h.seen(EvOpened) {
			if ev.Path == "b.go" && ev.Background {
				return true
			}
		}
		return false
	})
	r.settle()
	tabs := tabPaths(r.tabs())
	if len(tabs) != 2 || tabs[0] != "b.go" || tabs[1] != "c.go" {
		t.Fatalf("tab order = %v, want [b.go c.go] (asked order)", tabs)
	}
}

// Promise 7: Close while the very first embed.Open is blocked in Read on a
// ctx-respecting store must cancel that read and finish promptly without
// waiting for CloseWait or leaving the Open goroutine behind.
func TestZZRevR96EmbedCloseWhileFirstOpenReads(t *testing.T) {
	loadbudget.Watch(t)
	ga := make(chan struct{})
	defer close(ga)
	st := &revStatGateStore{
		memStore:  newMemStore(map[string]string{"/mem/ws/a.go": sample}),
		readGates: map[string]chan struct{}{"/mem/ws/a.go": ga},
	}
	r := newRig(t, Options{Root: "/mem/ws", Store: st, CloseWait: 800 * time.Millisecond})
	if err := r.ed.Open("a.go", Lines{}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "first Open entered Read", func() bool { return st.reads("/mem/ws/a.go") == 1 })
	start := time.Now()
	closeOK(t, r.ed)
	select {
	case <-r.ed.Done():
	case <-time.After(3 * time.Second):
		t.Fatal("Close did not finish")
	}
	if elapsed := time.Since(start); elapsed >= loadbudget.Budget(500*time.Millisecond) {
		t.Fatalf("Close stalled %v waiting for CloseWait because first Open's ui.New Read was not cancelled", elapsed)
	}
}

// Promise 4: An older embed.Open(b.go, line 1) whose Stat finishes AFTER a
// newer embed.Reveal(b.go, line 3) already showed b.go without focus must
// NOT steal keyboard focus from the host.
func TestZZRevR96EmbedOlderOpenAfterNewerRevealSamePathNoFocusSteal(t *testing.T) {
	gb := make(chan struct{})
	st := &revStatGateStore{
		memStore: newMemStore(map[string]string{
			"/mem/ws/a.go": sample,
			"/mem/ws/b.go": "b1\nb2\nb3\nb4\n",
		}),
		statGates: map[string]chan struct{}{"/mem/ws/b.go": gb},
		statOnce:  map[string]bool{"/mem/ws/b.go": true},
	}
	r := newRig(t, Options{Root: "/mem/ws", Store: st})
	if err := r.ed.Reveal("a.go", Lines{}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "a.go revealed", func() bool { return len(r.h.seen(EvOpened)) == 1 })
	if r.sf.Focused() || r.ed.Focused() {
		t.Fatal("precondition: Reveal took focus")
	}
	// Older Open (wants focus), gated in Stat
	if err := r.ed.Open("b.go", Lines{From: 1, To: 1}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "older Open entered Stat", func() bool { return st.stats("/mem/ws/b.go") == 1 })
	// Newer Reveal (does not want focus), passes Stat immediately and shows b.go:3
	if err := r.ed.Reveal("b.go", Lines{From: 3, To: 3}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "newer Reveal showed b.go", func() bool { return r.shown() == "b.go" })
	if r.sf.Focused() || r.ed.Focused() {
		t.Fatal("precondition: Reveal took focus")
	}
	// Now release older Open's Stat
	close(gb)
	waitFor(t, "older Open completed", func() bool { return len(r.h.seen(EvOpened)) >= 3 })
	r.settle()
	if r.sf.Focused() || r.ed.Focused() {
		t.Fatal("older Open for same path stole keyboard focus from host after newer Reveal showed it")
	}
}
