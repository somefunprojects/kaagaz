package front

// Round-5 re-check passing guard tests for the round-1 fix pass (6edd95db5)
// in lookup/front:
//   - Question 1: every NotAsIs reason from lookup/front on leg 1 (gopls not
//     running, gopls crashed, gopls loading [starting/loading/unswept],
//     unsaved buffer, other [!asSent]) produces the promised walks/starts/sends.
//   - Question 2: a panic inside HoverReady while f.mu is held releases f.mu
//     before safego.Catch recovers (LIFO defer order).
//   - Question 4: when a walk advances ws.Last to v2 without sending v2 to
//     gopls (as after a ctx cancel right as Refresh returns), the next rest's
//     leg 1 asIs refuses via asSent (no stale v1 answer without a send), and
//     leg 2 walks, sends v2, and answers v2.

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/index/lookup"
)

// TestZZRev5HoverNotAsIsReasonsOnLeg1 guards Question 1 against the real
// *front.Handle for every NotAsIs Why lookup/front can return on leg 1.
func TestZZRev5HoverNotAsIsReasonsOnLeg1(t *testing.T) {
	t.Run("gopls_not_running", func(t *testing.T) {
		r := newSendRig(t)
		seenA := r.seen(t, "a.go")
		r.h.StopNow()
		eventually(t, "stopped", func() bool { return alive(r.fk) == 0 })

		starts0 := fakeCount(r.fk, "start")
		c0 := r.counts()
		text, why, err := r.svc.(lookup.Hovers).LookupHover(context.Background(), lookup.Request{
			Pos:  &lookup.Pos{Path: "a.go", Line: 5, Col: 9},
			Seen: seenA,
		})
		if err != nil || text != "" || why != "gopls not running" {
			t.Fatalf("got text=%q why=%q err=%v, want silent %q", text, why, err, "gopls not running")
		}
		if got := fakeCount(r.fk, "start") - starts0; got != 0 {
			t.Fatalf("starts = %d, want 0", got)
		}
		r.since(t, c0, counts{})
	})

	t.Run("gopls_crashed_backoff", func(t *testing.T) {
		r := newSendRig(t)
		seenA := r.seen(t, "a.go")
		r.h.StopNow()
		eventually(t, "stopped", func() bool { return alive(r.fk) == 0 })
		var f *folder
		withLock(&r.fr.mu, func() { f = r.fr.folders[r.root] })
		withLock(&f.r.mu, func() { f.r.failedAt = time.Now() })
		r.fr.setStatus(f, StatusFailed)

		starts0 := fakeCount(r.fk, "start")
		c0 := r.counts()
		text, why, err := r.svc.(lookup.Hovers).LookupHover(context.Background(), lookup.Request{
			Pos:  &lookup.Pos{Path: "a.go", Line: 5, Col: 9},
			Seen: seenA,
		})
		if err != nil || text != "" || why != "gopls not running" {
			t.Fatalf("got text=%q why=%q err=%v, want silent %q", text, why, err, "gopls not running")
		}
		if got := fakeCount(r.fk, "start") - starts0; got != 0 {
			t.Fatalf("starts = %d, want 0", got)
		}
		r.since(t, c0, counts{})
	})

	t.Run("gopls_loading_unswept_load", func(t *testing.T) {
		r := newSendRig(t)
		seenA := r.seen(t, "a.go")
		var f *folder
		withLock(&r.fr.mu, func() { f = r.fr.folders[r.root] })
		var cl = r.h.Gopls()
		f.load.Store(&loadRec{cl: cl})
		defer f.load.Store(nil)

		starts0 := fakeCount(r.fk, "start")
		c0 := r.counts()
		text, why, err := r.svc.(lookup.Hovers).LookupHover(context.Background(), lookup.Request{
			Pos:  &lookup.Pos{Path: "a.go", Line: 5, Col: 9},
			Seen: seenA,
		})
		if err != nil || text != "" || why != "gopls loading" {
			t.Fatalf("got text=%q why=%q err=%v, want silent %q", text, why, err, "gopls loading")
		}
		if got := fakeCount(r.fk, "start") - starts0; got != 0 {
			t.Fatalf("starts = %d, want 0", got)
		}
		r.since(t, c0, counts{})
	})

	t.Run("unsaved_buffer", func(t *testing.T) {
		r := newSendRig(t)
		seenA := r.seen(t, "a.go")
		h2 := r.fr.Handle(r.root, ModeGopls, nil)
		if err := h2.Open(filepath.Join(r.root, "b.go"), 1, "package a\n\nvar B = 1\n"); err != nil {
			t.Fatal(err)
		}
		waitFake(t, r.fk, "textDocument/didOpen", 1)

		starts0 := fakeCount(r.fk, "start")
		c0 := r.counts()
		text, why, err := r.svc.(lookup.Hovers).LookupHover(context.Background(), lookup.Request{
			Pos:  &lookup.Pos{Path: "a.go", Line: 5, Col: 9},
			Seen: seenA,
		})
		if err != nil || text != "" || why != "unsaved buffer" {
			t.Fatalf("got text=%q why=%q err=%v, want silent %q", text, why, err, "unsaved buffer")
		}
		if got := fakeCount(r.fk, "start") - starts0; got != 0 {
			t.Fatalf("starts = %d, want 0", got)
		}
		r.since(t, c0, counts{})
	})

	t.Run("other_asSent_stale_walks_and_sends_once", func(t *testing.T) {
		r := newSendRig(t, "b.go", "package a\n\nvar B = 1\n")
		seenA := r.seen(t, "a.go")
		// b.go changes on disk and ws.Refresh advances Last without sending to gopls.
		write(t, filepath.Join(r.root, "b.go"), "package a\n\nvar B = 2\n")
		if _, err := r.ws.Refresh(context.Background()); err != nil {
			t.Fatal(err)
		}

		starts0 := fakeCount(r.fk, "start")
		c0 := r.counts()
		text, why, err := r.svc.(lookup.Hovers).LookupHover(context.Background(), lookup.Request{
			Pos:  &lookup.Pos{Path: "a.go", Line: 5, Col: 9},
			Seen: seenA,
		})
		if err != nil || text != "func Hello() int" || why != "" {
			t.Fatalf("got text=%q why=%q err=%v, want %q", text, why, err, "func Hello() int")
		}
		if got := fakeCount(r.fk, "start") - starts0; got != 0 {
			t.Fatalf("starts = %d, want 0", got)
		}
		r.since(t, c0, counts{walks: 1, sends: 1, hovers: 1})
	})
}

// TestZZRev5HoverReadyPanicReleasesFolderLock guards Question 2's defer order:
// if HoverReady panics while holding f.mu (f.r == nil -> f.live() panics),
// defer f.mu.Unlock() runs before defer safego.Catch, leaving f.mu unlocked.
func TestZZRev5HoverReadyPanicReleasesFolderLock(t *testing.T) {
	r := newSendRig(t)
	var f *folder
	withLock(&r.fr.mu, func() { f = r.fr.folders[r.root] })
	origR := f.r
	f.r = nil
	t.Cleanup(func() { f.r = origR })

	_ = r.h.HoverReady()
	if !f.mu.TryLock() {
		t.Fatalf("f.mu still locked after panic in HoverReady")
	}
	f.mu.Unlock()
	if r.fr.dead.Load() == nil {
		t.Fatalf("expected front to be marked dead after panic in HoverReady")
	}
}

// TestZZRev5HoverCancelledWalkAdvancesLastNextRestSends guards Question 4:
// if a walk advanced ws.Last to v2 without sending v2 to gopls (as when ctx
// cancels right as Refresh returns), the next rest for v2 must NOT answer as
// is on leg 1 without a send; asSent refuses, and leg 2 walks, sends v2, and
// answers v2.
func TestZZRev5HoverCancelledWalkAdvancesLastNextRestSends(t *testing.T) {
	r := newSendRig(t)
	r.edit(t, 0)
	seenV2 := r.seen(t, "a.go")

	// Simulate a walk that succeeded just as ctx cancelled: Last advances to v2,
	// while f.sent still holds v1 and gopls has not received didChangeWatchedFiles.
	if _, err := r.ws.Refresh(context.Background()); err != nil {
		t.Fatal(err)
	}
	r.fk.set("hover.json", `{"contents":{"kind":"plaintext","value":"func Hello() int // v2"}}`)

	c0 := r.counts()
	text, why, err := r.svc.(lookup.Hovers).LookupHover(context.Background(), lookup.Request{
		Pos:  &lookup.Pos{Path: "a.go", Line: 5, Col: 9},
		Seen: seenV2,
	})
	if err != nil || text != "func Hello() int // v2" || why != "" {
		t.Fatalf("got text=%q why=%q err=%v, want v2 hover", text, why, err)
	}
	// Leg 1's asIs (asSent) must have refused (0 leg-1 hover calls); leg 2
	// walked once, sent didChangeWatchedFiles once, and asked hover once.
	r.since(t, c0, counts{walks: 1, sends: 1, hovers: 1})
}
