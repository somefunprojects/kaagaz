package serve

// Review findings (hover plumbing r2, lookup/serve):
//  1. hoverFunc(l, nil) (as Late(root, owner, nil, o) would pass when unsaved
//     is nil) panics on call because len(unsaved) == 1 and unsaved[0] == nil.
//  2. hoverFunc checks unsaved[0]() only before HoverAt, never after. Because
//     feed is pull-on-request, editing a Go buffer while hover is in flight
//     changes unsaved() without touching disk or calling Handle.Open, so
//     hoverFunc returns stale pre-edit disk hover text while a Go buffer is
//     unsaved (P2).

import (
	"context"
	"sync"
	"testing"

	"github.com/somefunprojects/kaagaz/index/lookup"
	"github.com/somefunprojects/kaagaz/index/lookup/lookupwire"
	"github.com/somefunprojects/kaagaz/ui"
)

func TestZZHover2NilUnsavedFuncPanics(t *testing.T) {
	svc := &blockingHoverService{started: make(chan struct{}), release: make(chan struct{})}
	close(svc.release)
	l := lookupwire.NewFedTracked(svc, &lookupwire.FedTracker{}, nil)

	// Passing an explicit nil buffer-list func (e.g. Late's unsaved when nil).
	fn := hoverFunc(l, nil)
	if fn == nil {
		return
	}
	defer func() {
		if rec := recover(); rec != nil {
			t.Fatalf("BIG (P5 panic): hoverFunc(l, nil) panicked on call: %v", rec)
		}
	}()
	text, why, err := fn(context.Background(), ui.DefRequest{Path: "a.go", Line: 6, Col: 9, Name: "Hello"})
	if err != nil || text != "" || why != "unsaved buffer" {
		t.Fatalf("hoverFunc(l, nil) = %q, %q, %v; want silent \"unsaved buffer\"", text, why, err)
	}
}

func TestZZHover2UnsavedDuringCallShownAsCurrent(t *testing.T) {
	svc := &blockingHoverService{started: make(chan struct{}), release: make(chan struct{})}
	l := lookupwire.NewFedTracked(svc, &lookupwire.FedTracker{}, nil)

	var mu sync.Mutex
	var bufs []ui.Unsaved
	unsaved := func() []ui.Unsaved {
		mu.Lock()
		defer mu.Unlock()
		return bufs
	}
	fn := hoverFunc(l, unsaved)
	if fn == nil {
		t.Fatal("hoverFunc returned nil")
	}

	type res struct {
		text, why string
		err       error
	}
	ch := make(chan res, 1)
	go func() {
		text, why, err := fn(context.Background(), ui.DefRequest{Path: "a.go", Line: 6, Col: 9, Name: "Hello"})
		ch <- res{text, why, err}
	}()

	<-svc.started
	// User types in a.go while hover is in flight. feed is pull-on-request,
	// so neither disk nor front overlays change; only unsaved() reflects it.
	mu.Lock()
	bufs = []ui.Unsaved{{Path: "a.go", Text: snap("package p\n\n// Edited unsaved.\nfunc Hello() string { return \"\" }\n")}}
	mu.Unlock()
	close(svc.release)

	got := <-ch
	if got.text != "" || got.why != "unsaved buffer" {
		t.Fatalf("BIG (P2): hoverFunc returned stale disk text %q (why=%q, err=%v) after a.go became unsaved during call; want silent \"unsaved buffer\"",
			got.text, got.why, got.err)
	}
}

var _ lookup.Hovers = (*blockingHoverService)(nil)
