package front

// Round-4 review failing tests for hover hash send (25fd34b12) in lookup/front.
//
// Findings:
//  1. TestZZRev4HoverLeg1OverlayOpenedDuringCallTriggersLeg2Walk (SMALL; does
//     not fail on editor, which has no leg 2): when another editor opens an
//     overlay during leg 1's Hover and keeps it open, query.go:142-143
//     overwrites fr.asIs's NotAsIs{"unsaved buffer"} with NotAsIs{"other"},
//     causing LookupHover to enter leg 2 and walk the tree before HoverSend
//     refuses "unsaved buffer".
//  2. TestZZRev4HoverStaleRestWithOpenOverlayWalksBeforeRefusal (SMALL; does
//     not fail on editor, which has no leg 2): when an overlay is open in f.ov
//     (another editor's, or this editor's after a save before the next
//     cmd-click), a rest on a saved/reloaded file passes HoverReady() == ""
//     and walks the whole tree before send() refuses "unsaved buffer".
//  3. TestZZRev4HoverReadyAfterShutdownSaysLoading (SMALL; does not fail on
//     editor, which has no HoverReady): after Front.Shutdown, f.status remains
//     StatusReady while r.cl is nil, so HoverReady() reports "gopls loading"
//     instead of "gopls not running" / "gopls off".
//  4. TestZZRev4HoverWalkedThenGitignoredOtherFileCausesWalkStormOnEveryRest
//     (SMALL, carried known limit; on editor leg 1 refuses "other" with 0
//     walks): in a worktree where a previously walked Go file is later
//     gitignored while remaining on disk, recheckCtx marks it resend after
//     every Deleted send, so every rest on a normal tracked file walks and
//     sends (5 rests = 5 walks, 5 sends).
//  5. TestZZRev4HoverReadyDataRaceOnLoaded (BIG under -race; does not fail on
//     editor, which has no HoverReady): Handle.HoverReady() calls f.live()
//     without holding f.mu, reading f.loaded under r.mu while send() writes
//     f.loaded under f.mu only (no shared lock). Passes without -race; fails
//     under -race on the lead's race machine.

import (
	"context"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/index/lookup"
)

// TestZZRev4HoverLeg1OverlayOpenedDuringCallTriggersLeg2Walk (SMALL; passes on
// editor): an overlay opened during leg 1's Hover and kept open must refuse
// "unsaved buffer" without falling through to leg 2 and walking the tree.
func TestZZRev4HoverLeg1OverlayOpenedDuringCallTriggersLeg2Walk(t *testing.T) {
	r := newSendRig(t)
	h2 := r.fr.Handle(r.root, ModeGopls, nil)
	seenA := r.seen(t, "a.go")

	r.fk.set("hold", "")
	c0 := r.counts()
	type out struct {
		text, why string
		err       error
	}
	ch := make(chan out, 1)
	go func() {
		tx, why, err := r.svc.(lookup.Hovers).LookupHover(context.Background(), lookup.Request{
			Pos:  &lookup.Pos{Path: "a.go", Line: 5, Col: 9},
			Seen: seenA,
		})
		ch <- out{tx, why, err}
	}()
	r.waitInflight(t, 1)

	// Second handle opens an unsaved buffer and keeps it open.
	// Open synchronously updates f.ov, f.owners, and f.churn before returning
	// (the fake gopls is single-threaded while "hold" is set, so do not wait
	// on its log before releasing "hold").
	if err := h2.Open(filepath.Join(r.root, "b.go"), 1, "package a\n\nvar B = 1\n"); err != nil {
		r.fk.unset("hold")
		<-ch
		t.Fatal(err)
	}
	r.fk.unset("hold")

	got := <-ch
	c := r.counts()
	walks := c.walks - c0.walks
	sends := c.sends - c0.sends
	if got.err != nil || got.text != "" || got.why != "unsaved buffer" {
		t.Fatalf("got %+v, want silent %q", got, "unsaved buffer")
	}
	if walks != 0 || sends != 0 {
		t.Fatalf("SMALL (leg 1 post-asIs overwrote 'unsaved buffer' with 'other' and walked on leg 2): walks=%d sends=%d; want 0, 0", walks, sends)
	}
}

// TestZZRev4HoverStaleRestWithOpenOverlayWalksBeforeRefusal (SMALL; passes on
// editor): with an overlay open in f.ov (e.g., another editor's unsaved buffer
// or a saved buffer whose overlay has not been closed by a cmd-click yet), a
// rest on a reloaded file must refuse "unsaved buffer" with 0 walks, 0 sends.
func TestZZRev4HoverStaleRestWithOpenOverlayWalksBeforeRefusal(t *testing.T) {
	r := newSendRig(t)
	h2 := r.fr.Handle(r.root, ModeGopls, nil)
	if err := h2.Open(filepath.Join(r.root, "b.go"), 1, "package a\n\nvar B = 1\n"); err != nil {
		t.Fatal(err)
	}
	waitFake(t, r.fk, "textDocument/didOpen", 1)

	// a.go changes on disk and the clean tab reloads it (neither held nor same).
	r.edit(t, 0)
	seenA := r.seen(t, "a.go")
	c0 := r.counts()

	text, why, err := r.svc.(lookup.Hovers).LookupHover(context.Background(), lookup.Request{
		Pos:  &lookup.Pos{Path: "a.go", Line: 5, Col: 9},
		Seen: seenA,
	})
	c := r.counts()
	walks, sends := c.walks-c0.walks, c.sends-c0.sends
	if err != nil || text != "" || why != "unsaved buffer" {
		t.Fatalf("got text=%q why=%q err=%v, want silent %q", text, why, err, "unsaved buffer")
	}
	if walks != 0 || sends != 0 {
		t.Fatalf("SMALL (HoverReady ignores open overlays so leg 2 walks before refusing 'unsaved buffer'): walks=%d sends=%d; want 0, 0", walks, sends)
	}
}

// TestZZRev4HoverReadyAfterShutdownSaysLoading (SMALL; passes on editor):
// after Front.Shutdown, HoverReady must not claim "gopls loading".
func TestZZRev4HoverReadyAfterShutdownSaysLoading(t *testing.T) {
	r := newSendRig(t)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := r.fr.Shutdown(ctx); err != nil {
		t.Fatal(err)
	}
	if got := r.h.HoverReady(); got == "" || got == "gopls loading" {
		t.Fatalf("SMALL (HoverReady after Front.Shutdown): got %q, must not be ready or %q", got, "gopls loading")
	}
}

// TestZZRev4HoverReadyDataRaceOnLoaded (BIG under -race; passes without -race;
// passes on editor): Handle.HoverReady() calls f.live() without holding f.mu
// while send() writes f.loaded under f.mu only (no shared lock). Run under
// -race to detect the concurrent read/write on folder.loaded.
func TestZZRev4HoverReadyDataRaceOnLoaded(t *testing.T) {
	r := newSendRig(t)
	stop := make(chan struct{})
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for {
			select {
			case <-stop:
				return
			default:
				_ = r.h.HoverReady()
			}
		}
	}()
	for range 3 {
		r.h.StopNow()
		eventually(t, "stopped gopls exits", func() bool { return alive(r.fk) == 0 })
		if _, err := r.click(context.Background()); err != nil {
			close(stop)
			wg.Wait()
			t.Fatal(err)
		}
		if _, err := r.click(context.Background()); err != nil {
			close(stop)
			wg.Wait()
			t.Fatal(err)
		}
		waitStatus(t, r.h, StatusReady)
	}
	close(stop)
	wg.Wait()
}
