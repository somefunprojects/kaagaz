package embed

// R96 (simpler opens) embed-level attacks:
// - Close while three reads are in flight: Close finishes, no goroutine
//   outlives it, no event after Close begins.
// - A late Open that lands in the background never steals focus from the host.
// - A hung first Open holds nothing back: later Opens report EvOpened and
//   show; when the hung one lands it reports EvOpened with Background.

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/internal/loadbudget"
	"github.com/somefunprojects/kaagaz/view/filestore"
)

type r96GateStore struct {
	*memStore
	mu      sync.Mutex
	gates   map[string]chan struct{}
	entered map[string]int
}

func (s *r96GateStore) Read(ctx context.Context, name string) ([]byte, filestore.Identity, error) {
	s.mu.Lock()
	g := s.gates[name]
	if s.entered == nil {
		s.entered = map[string]int{}
	}
	s.entered[name]++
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

func (s *r96GateStore) count(name string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.entered[name]
}

// Close while three reads are in flight: Close finishes cleanly, every
// Open goroutine exits, and no event arrives after Close.
func TestR96EmbedCloseWithThreeReadsInFlight(t *testing.T) {
	st := &r96GateStore{
		memStore: newMemStore(map[string]string{
			"/mem/ws/a.go": sample,
			"/mem/ws/b.go": "package b\n",
			"/mem/ws/c.go": "package c\n",
			"/mem/ws/d.go": "package d\n",
		}),
		gates: map[string]chan struct{}{
			"/mem/ws/b.go": make(chan struct{}),
			"/mem/ws/c.go": make(chan struct{}),
			"/mem/ws/d.go": make(chan struct{}),
		},
	}
	r := newRig(t, Options{Root: "/mem/ws", Store: st})
	r.open("a.go", Lines{})
	for _, p := range []string{"b.go", "c.go", "d.go"} {
		if err := r.ed.Open(p, Lines{}); err != nil {
			t.Fatal(err)
		}
	}
	waitFor(t, "three reads entered", func() bool {
		return st.count("/mem/ws/b.go") == 1 && st.count("/mem/ws/c.go") == 1 && st.count("/mem/ws/d.go") == 1
	})
	closeOK(t, r.ed)
	select {
	case <-r.ed.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("Close did not finish with three reads in flight")
	}
	if err := r.ed.Open("b.go", Lines{}); err != ErrClosed {
		t.Fatalf("Open after Close: %v, want ErrClosed", err)
	}
	openedBefore := len(r.h.seen(EvOpened))
	failedBefore := len(r.h.seen(EvOpenFailed))
	for _, g := range st.gates {
		close(g)
	}
	time.Sleep(30 * time.Millisecond)
	if len(r.h.seen(EvOpened)) != openedBefore || len(r.h.seen(EvOpenFailed)) != failedBefore {
		t.Fatalf("events arrived after Close: opened %d->%d, failed %d->%d",
			openedBefore, len(r.h.seen(EvOpened)), failedBefore, len(r.h.seen(EvOpenFailed)))
	}
}

// A late Open that lands in the background never steals keyboard focus
// from the host (Reveal landed first without taking focus).
func TestR96EmbedBackgroundOpenDoesNotStealFocus(t *testing.T) {
	gb := make(chan struct{})
	st := &r96GateStore{
		memStore: newMemStore(map[string]string{
			"/mem/ws/a.go": sample,
			"/mem/ws/b.go": "package b\n",
			"/mem/ws/c.go": "package c\n",
		}),
		gates: map[string]chan struct{}{"/mem/ws/b.go": gb},
	}
	r := newRig(t, Options{Root: "/mem/ws", Store: st})
	if err := r.ed.Reveal("a.go", Lines{}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "a.go revealed", func() bool { return len(r.h.seen(EvOpened)) == 1 })
	if r.sf.Focused() || r.ed.Focused() {
		t.Fatal("Reveal took focus")
	}
	if err := r.ed.Open("b.go", Lines{}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "b.go reading", func() bool { return st.count("/mem/ws/b.go") == 1 })
	if err := r.ed.Reveal("c.go", Lines{}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "c.go revealed", func() bool { return r.shown() == "c.go" })
	close(gb)
	waitFor(t, "b.go EvOpened in background", func() bool {
		for _, ev := range r.h.seen(EvOpened) {
			if ev.Path == "b.go" && ev.Background {
				return true
			}
		}
		return false
	})
	r.settle()
	if r.shown() != "c.go" {
		t.Fatalf("shown %q, want c.go kept", r.shown())
	}
	if r.sf.Focused() || r.ed.Focused() {
		t.Fatal("background Open stole keyboard focus from the host")
	}
}

// Host opens b, c, d with b's read hung: c and d report EvOpened and d is
// shown; when b lands it reports EvOpened with Background and d stays shown.
func TestR96EmbedHungFirstHoldsNothing(t *testing.T) {
	gb, gc, gd := make(chan struct{}), make(chan struct{}), make(chan struct{})
	st := &r96GateStore{
		memStore: newMemStore(map[string]string{
			"/mem/ws/a.go": sample,
			"/mem/ws/b.go": "package b\n",
			"/mem/ws/c.go": "package c\n",
			"/mem/ws/d.go": "package d\n",
		}),
		gates: map[string]chan struct{}{
			"/mem/ws/b.go": gb,
			"/mem/ws/c.go": gc,
			"/mem/ws/d.go": gd,
		},
	}
	r := newRig(t, Options{Root: "/mem/ws", Store: st})
	r.open("a.go", Lines{})
	for _, p := range []string{"b.go", "c.go", "d.go"} {
		if err := r.ed.Open(p, Lines{}); err != nil {
			t.Fatal(err)
		}
	}
	hasOpened := func(path string, bg bool) bool {
		for _, ev := range r.h.seen(EvOpened) {
			if ev.Path == path && ev.Background == bg {
				return true
			}
		}
		return false
	}
	waitFor(t, "b.go, c.go, d.go reading", func() bool {
		return st.count("/mem/ws/b.go") == 1 && st.count("/mem/ws/c.go") == 1 && st.count("/mem/ws/d.go") == 1
	})
	close(gc)
	waitFor(t, "c.go EvOpened while b.go hangs", func() bool { return hasOpened("c.go", false) })
	close(gd)
	waitFor(t, "d.go EvOpened and shown while b.go hangs", func() bool {
		return r.shown() == "d.go" && hasOpened("d.go", false)
	})
	close(gb)
	waitFor(t, "b.go EvOpened in background", func() bool { return hasOpened("b.go", true) })
	r.settle()
	if r.shown() != "d.go" {
		t.Fatalf("shown %q, want d.go kept", r.shown())
	}
	if m := r.message(); !strings.Contains(m, "b.go ready") {
		t.Fatalf("strip %q: want b.go ready", m)
	}
}

// Attack (fix1): Three early embed.Open calls before workspace exists
// finishing in reverse order (3, 2, 1), and with one failing.
func TestR96AttackEarlyOpensReverseAndFailure(t *testing.T) {
	t.Run("reverse order 3, 2, 1", func(t *testing.T) {
		gb, gc := make(chan struct{}), make(chan struct{})
		st := &revStatGateStore{
			memStore: newMemStore(map[string]string{
				"/mem/ws/b.go": "package b\n",
				"/mem/ws/c.go": "package c\n",
				"/mem/ws/d.go": "package d\n",
			}),
			statGates: map[string]chan struct{}{
				"/mem/ws/b.go": gb,
				"/mem/ws/c.go": gc,
			},
		}
		r := newRig(t, Options{Root: "/mem/ws", Store: st})
		for _, p := range []string{"b.go", "c.go", "d.go"} {
			if err := r.ed.Open(p, Lines{}); err != nil {
				t.Fatal(err)
			}
		}
		waitFor(t, "d.go opened first", func() bool {
			for _, ev := range r.h.seen(EvOpened) {
				if ev.Path == "d.go" {
					return true
				}
			}
			return false
		})
		close(gc)
		waitFor(t, "c.go opened second", func() bool {
			for _, ev := range r.h.seen(EvOpened) {
				if ev.Path == "c.go" && ev.Background {
					return true
				}
			}
			return false
		})
		close(gb)
		waitFor(t, "b.go opened third", func() bool {
			for _, ev := range r.h.seen(EvOpened) {
				if ev.Path == "b.go" && ev.Background {
					return true
				}
			}
			return false
		})
		r.settle()
		tabs := tabPaths(r.tabs())
		if len(tabs) != 3 || tabs[0] != "b.go" || tabs[1] != "c.go" || tabs[2] != "d.go" {
			t.Fatalf("tab order = %v, want [b.go c.go d.go]", tabs)
		}
	})
	t.Run("middle early open fails", func(t *testing.T) {
		gb, gmiss := make(chan struct{}), make(chan struct{})
		st := &revStatGateStore{
			memStore: newMemStore(map[string]string{
				"/mem/ws/b.go": "package b\n",
				"/mem/ws/d.go": "package d\n",
			}),
			statGates: map[string]chan struct{}{
				"/mem/ws/b.go":    gb,
				"/mem/ws/miss.go": gmiss,
			},
		}
		r := newRig(t, Options{Root: "/mem/ws", Store: st})
		for _, p := range []string{"b.go", "miss.go", "d.go"} {
			if err := r.ed.Open(p, Lines{}); err != nil {
				t.Fatal(err)
			}
		}
		waitFor(t, "d.go opened first", func() bool {
			for _, ev := range r.h.seen(EvOpened) {
				if ev.Path == "d.go" {
					return true
				}
			}
			return false
		})
		close(gmiss)
		waitFor(t, "miss.go failed", func() bool {
			for _, ev := range r.h.seen(EvOpenFailed) {
				if ev.Path == "miss.go" {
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
		if len(tabs) != 2 || tabs[0] != "b.go" || tabs[1] != "d.go" {
			t.Fatalf("tab order = %v, want [b.go d.go]", tabs)
		}
	})
}

// Attack (fix1): Close during first embed.Open with a slow read AND a second
// embed.Open after it. (Once the second was queued behind the first on the
// workspace's making, e.create; the workspace is there before any file now,
// mailbox #1, so the second opens while the first's read hangs, R96: no
// Open waits for another.) Close is prompt, and a.go has no outcome but it.
func TestR96AttackCloseDuringFirstOpenWithQueuedSecond(t *testing.T) {
	loadbudget.Watch(t)
	ga := make(chan struct{})
	defer close(ga)
	st := &revStatGateStore{
		memStore: newMemStore(map[string]string{
			"/mem/ws/a.go": sample,
			"/mem/ws/b.go": "package b\n",
		}),
		readGates: map[string]chan struct{}{"/mem/ws/a.go": ga},
	}
	r := newRig(t, Options{Root: "/mem/ws", Store: st, CloseWait: 800 * time.Millisecond})
	if err := r.ed.Open("a.go", Lines{}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "first Open entered Read", func() bool { return st.reads("/mem/ws/a.go") == 1 })
	if err := r.ed.Open("b.go", Lines{}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "second Open passed Stat", func() bool { return st.stats("/mem/ws/b.go") == 1 })
	waitFor(t, "b.go opened behind a hung a.go", func() bool { return len(r.h.seen(EvOpened)) == 1 })
	start := time.Now()
	closeOK(t, r.ed)
	select {
	case <-r.ed.Done():
	case <-time.After(3 * time.Second):
		t.Fatal("Close did not finish")
	}
	if elapsed := time.Since(start); elapsed >= loadbudget.Budget(500*time.Millisecond) {
		t.Fatalf("Close stalled %v with second Open queued behind first", elapsed)
	}
	if o, f := r.h.seen(EvOpened), r.h.seen(EvOpenFailed); len(o) != 1 || o[0].Path != "b.go" || len(f) != 0 {
		t.Fatalf("want b.go's EvOpened alone (a.go's outcome is the Close), got %+v %+v", o, f)
	}
}

// Attack (fix2): early embed.Open whose Stat finishes normally right as
// e.placeEarly runs has no race with AfterFunc / cancel.
func TestR96AttackEarlyStatFinishesNormallyDuringPlaceEarly(t *testing.T) {
	for i := 0; i < 10; i++ {
		st := newMemStore(map[string]string{
			"/mem/ws/b.go": "package b\n",
			"/mem/ws/c.go": "package c\n",
		})
		r := newRig(t, Options{Root: "/mem/ws", Store: st})
		if err := r.ed.Open("b.go", Lines{}); err != nil {
			t.Fatal(err)
		}
		if err := r.ed.Open("c.go", Lines{}); err != nil {
			t.Fatal(err)
		}
		waitFor(t, "both opened", func() bool {
			return len(r.h.seen(EvOpened)) == 2
		})
		if fails := r.h.seen(EvOpenFailed); len(fails) != 0 {
			t.Fatalf("iter %d: unexpected EvOpenFailed: %+v", i, fails)
		}
		r.settle()
		tabs := tabPaths(r.tabs())
		if len(tabs) != 2 || tabs[0] != "b.go" || tabs[1] != "c.go" {
			t.Fatalf("iter %d: tab order = %v, want [b.go c.go]", i, tabs)
		}
	}
}
