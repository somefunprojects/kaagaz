package serve

// Review tests for hoverFunc's slot (cfc6703bd).
//
// Finding 6 (SMALL, MADE): lookup/serve/serve.go:hoverFunc checks dirty()
// before waiting on slot, then acquires slot and calls hv.HoverAt without
// re-checking dirty(). If a Go buffer becomes unsaved while hover 2 waits on
// slot behind hover 1, hover 2 still enters HoverAt (walking/sending/asking
// gopls) while the editor is already dirty, only to drop the answer after.

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/index/lookup/lookupwire"
	"github.com/somefunprojects/kaagaz/ui"
)

type spyHoverLookups struct {
	lookupwire.Lookups
	calls            atomic.Int32
	calledWhileDirty atomic.Int32
	isDirty          func() bool
	entered          chan struct{}
	release          chan struct{}
}

func (s *spyHoverLookups) HoverAt(ctx context.Context, path string, line, col int, seen [32]byte) (string, string, error) {
	if err := ctx.Err(); err != nil {
		return "", "", err
	}
	if s.isDirty() {
		s.calledWhileDirty.Add(1)
	}
	if n := s.calls.Add(1); n == 1 {
		close(s.entered)
		<-s.release
	}
	return "func Hello() int", "", nil
}

// TestZZRevHoverSlotRechecksDirtyAfterAcquire proves that a second hover
// waiting for hoverFunc's slot still enters HoverAt after a Go buffer became
// unsaved during its wait.
func TestZZRevHoverSlotRechecksDirtyAfterAcquire(t *testing.T) {
	var mu sync.Mutex
	var bufs []ui.Unsaved
	unsaved := func() []ui.Unsaved {
		mu.Lock()
		defer mu.Unlock()
		return bufs
	}
	spy := &spyHoverLookups{
		isDirty: func() bool { return len(unsaved()) > 0 },
		entered: make(chan struct{}),
		release: make(chan struct{}),
	}
	hover := hoverFunc(spy, unsaved)
	at := ui.DefRequest{Path: "a.go", Line: 6, Col: 9, Name: "Hello"}

	// Hover 1 takes the slot and blocks in HoverAt.
	done1 := make(chan struct{})
	go func() {
		defer close(done1)
		_, _, _ = hover(context.Background(), at)
	}()
	<-spy.entered

	// Hover 2 arrives while clean, passes the pre-slot dirty() check, and waits
	// on the slot.
	done2 := make(chan struct{})
	go func() {
		defer close(done2)
		_, _, _ = hover(context.Background(), at)
	}()
	// Give hover 2 time to block on the slot.
	time.Sleep(30 * time.Millisecond)

	// User types in a Go buffer while hover 2 is waiting on the slot.
	mu.Lock()
	bufs = []ui.Unsaved{{Path: "b.go", Text: snap("package p\n// unsaved\n")}}
	mu.Unlock()

	close(spy.release)
	<-done1
	<-done2
	if n := spy.calledWhileDirty.Load(); n != 0 {
		t.Fatalf("SMALL (slot did not re-check dirty): HoverAt entered %d times while a Go buffer was already unsaved; want 0", n)
	}
}
