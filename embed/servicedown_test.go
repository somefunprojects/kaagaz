package embed

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/internal/safego"
	"github.com/somefunprojects/kaagaz/review/gitobj"
)

// R100 (front's ruling on shared services): a panic in a shared service
// marks that service dead for the process; every editor reports it once
// (EvServiceDown, one plain line) and keeps running: typing, saving and
// closing are untouched, Err stays nil. git object reads die for real
// here (a guarded read panics); lookups, the X11 focus tracking and the
// key hook report through the same call their code makes
// (safego.ServiceDown; their own tests: lookup/front, keyhook).
func TestSharedServicePanicLeavesTwoEditorsWorking(t *testing.T) {
	hcLax(t)
	t.Cleanup(gitobj.Revive)
	sta := newMemStore(map[string]string{"/ws/a.go": sample})
	stb := newMemStore(map[string]string{"/ws/a.go": sample})
	a := newRig(t, Options{Root: "/ws", Store: sta})
	b := newRig(t, Options{Root: "/ws", Store: stb})
	a.open("a.go", Lines{From: 1, To: 1})
	b.open("a.go", Lines{From: 1, To: 1})

	if _, err := gitobj.GuardValue(nil, func() (int, error) { panic("object reader bug") }); !errors.Is(err, gitobj.ErrDead) {
		t.Fatalf("the panicking read: %v", err)
	}
	for _, s := range []string{"lookups", "X11 focus tracking", "the key hook"} {
		safego.ServiceDown(s, "test: a "+s+" goroutine", s+" bug", []byte("stack"))
		safego.ServiceDown(s, "test: a "+s+" goroutine", s+" bug again", []byte("stack")) // reported once
	}
	services := []string{"git object reads", "lookups", "X11 focus tracking", "the key hook"}
	for _, r := range []*rig{a, b} {
		waitFor(t, "every EvServiceDown", func() bool { return len(r.h.seen(EvServiceDown)) >= len(services) })
	}
	time.Sleep(50 * time.Millisecond)
	for i, r := range []*rig{a, b} {
		seen := map[string]int{}
		for _, ev := range r.h.seen(EvServiceDown) {
			seen[ev.Service]++
			var pe *PanicError
			if !errors.Is(ev.Err, ErrServiceDown) || !errors.As(ev.Err, &pe) {
				t.Errorf("editor %d: EvServiceDown's Err: %v", i, ev.Err)
			}
		}
		for _, s := range services {
			if seen[s] != 1 {
				t.Errorf("editor %d: %q told %d times, want once", i, s, seen[s])
			}
		}
		if err := r.ed.Err(); err != nil || r.ed.fault.Load() != nil {
			t.Fatalf("editor %d stopped on a shared service's panic: %v", i, err)
		}
		if note := r.ed.State().Note; !strings.Contains(note, "stopped: internal error") {
			t.Errorf("editor %d: no plain line said so (note %q)", i, note)
		}
	}

	// The boring layer: typing, saving, closing.
	a.sf.typeText("AAA")
	b.sf.typeText("BBB")
	a.state("a dirty", func(s State) bool { return s.Dirty })
	b.state("b dirty", func(s State) bool { return s.Dirty })
	for i, r := range []*rig{a, b} {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		res, err := r.ed.SaveAll(ctx)
		cancel()
		if err != nil || len(res) != 1 || res[0].Outcome != FileSaved {
			t.Fatalf("editor %d: SaveAll with the services dead: %+v, %v", i, res, err)
		}
	}
	if !strings.Contains(sta.get("/ws/a.go"), "AAA") || !strings.Contains(stb.get("/ws/a.go"), "BBB") {
		t.Fatal("the typed text did not reach the files")
	}
	for i, r := range []*rig{a, b} {
		done := make(chan error, 1)
		go func() { done <- r.ed.Close() }()
		select {
		case err := <-done:
			if err != nil {
				t.Fatalf("editor %d: Close: %v", i, err)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("editor %d: Close hung with the services dead", i)
		}
		select {
		case <-r.ed.Done():
		case <-time.After(5 * time.Second):
			t.Fatalf("editor %d: Done never closed", i)
		}
	}
}
