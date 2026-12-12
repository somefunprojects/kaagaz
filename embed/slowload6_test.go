package embed

import (
	"context"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/view/filestore"
)

// twoGateStore is a memStore whose reads of two files each wait for their
// own gate.
type twoGateStore struct {
	*memStore
	gates map[string]chan struct{}
}

func (s *twoGateStore) Read(ctx context.Context, name string) ([]byte, filestore.Identity, error) {
	if g, ok := s.gates[name]; ok {
		select {
		case <-g:
		case <-ctx.Done():
			return nil, filestore.Identity{}, ctx.Err()
		}
	}
	return s.memStore.Read(ctx, name)
}

// A newer Open that stalls lets the older one show; once the person used
// that file, the newer one lands in the background: EvOpened with
// Background, the older file still shown, the strip saying how to show it.
func TestSlowLoad6LateOpenAfterUseIsBackground(t *testing.T) {
	gb, gc := make(chan struct{}), make(chan struct{})
	st := &twoGateStore{
		memStore: newMemStore(map[string]string{"/mem/ws/a.go": sample, "/mem/ws/b.go": "package b\n", "/mem/ws/c.go": "package c\n"}),
		gates:    map[string]chan struct{}{"/mem/ws/b.go": gb, "/mem/ws/c.go": gc},
	}
	r := newRig(t, Options{Root: "/mem/ws", Store: st})
	r.open("a.go", Lines{})
	if err := r.ed.Open("b.go", Lines{}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "b.go's note", func() bool { return strings.Contains(r.message(), "opening b.go") })
	if err := r.ed.Open("c.go", Lines{}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "c.go's note", func() bool { return strings.Contains(r.message(), "opening c.go") })
	close(gb)
	opened := func(path string) (Event, bool) {
		for _, ev := range r.h.seen(EvOpened) {
			if ev.Path == path {
				return ev, true
			}
		}
		return Event{}, false
	}
	waitFor(t, "b.go shown after c.go's stall", func() bool { _, ok := opened("b.go"); return ok && r.shown() == "b.go" })
	r.sf.on(func(c port.Client, h port.Host) { c.Event(h, port.Stroke{Key: port.KeyRight}) })
	close(gc)
	waitFor(t, "c.go's outcome", func() bool { _, ok := opened("c.go"); return ok })
	if ev, _ := opened("c.go"); !ev.Background {
		t.Fatalf("outcome %+v: want c.go in the background", ev)
	}
	r.settle()
	if f := r.shown(); f != "b.go" {
		t.Fatalf("shown %q, want b.go kept", f)
	}
	if m := r.message(); !strings.Contains(m, "c.go ready") {
		t.Fatalf("strip %q", m)
	}
}
