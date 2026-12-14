package serve

import (
	"context"
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/index/workspace"
	"github.com/somefunprojects/kaagaz/lookup/front"
	"github.com/somefunprojects/kaagaz/ui"
	"github.com/somefunprojects/kaagaz/view/filestore"
)

// Guard (Attack 1): a rest never sends didOpen or didChange for edge-case
// unsaved buffers: over workspace.MaxFile (both never-fed and previously-fed),
// unresolvable paths (f.names.Name error), two unsaved buffers resolving to
// one path, and a Save-As renamed buffer followed immediately by a rest.
func TestZZRevHoverClosesSavedGuardSendsNothingEdgeCases(t *testing.T) {
	t.Run("over-maxfile", func(t *testing.T) {
		r := newCsRig(t, false)
		e := r.editor()
		e.warm()

		// Feed a.go small, then grow it over workspace.MaxFile while still unsaved;
		// also add a never-fed over-MaxFile buffer b.go, and a saved overlay c.go.
		e.edit("a.go", csT1)
		e.edit("c.go", csFiles["c.go"]+"// saved-c\n")
		e.click("a.go", 6)
		e.cleanOnly("c.go", csFiles["c.go"]+"// saved-c\n")

		huge := hoverSrc + "// " + strings.Repeat("x", workspace.MaxFile+1) + "\n"
		e.edit("a.go", huge)
		e.edit("b.go", huge)

		g0 := func() uint64 { e.f.mu.Lock(); defer e.f.mu.Unlock(); return e.f.gen }()
		mark, c0 := len(r.logLines()), r.counts()
		e.restStep()
		closed := r.closedSince(mark)
		d := r.counts().sub(c0)
		g1 := func() uint64 { e.f.mu.Lock(); defer e.f.mu.Unlock(); return e.f.gen }()
		if d[3] != 0 || d[6] != 0 {
			t.Fatalf("restStep sent text for >MaxFile buffers: %v", d)
		}
		if len(closed) != 0 || d[4] != 0 || g1 != g0 {
			t.Fatalf("restStep closed %v (didClose=%d, gen +%d); want none and generation unmoved while >MaxFile buffers are unsaved (form S)", closed, d[4], g1-g0)
		}
		if rest := e.rest("a.go", 6); rest.why != "unsaved buffer" || rest.d != (csCounts{}) {
			t.Fatalf("rest with >MaxFile unsaved buffers: %v; want silent unsaved buffer", rest)
		}
	})

	t.Run("unresolvable-name-error", func(t *testing.T) {
		r := newCsRig(t, false)
		e := r.editor()
		e.warm()
		e.staleA()

		// Buffer paths outside the root cause f.names.Name to return ErrOutside.
		e.edit("../outside.go", "package p\n")
		e.edit("/outside/abs.go", "package p\n")

		g0 := func() uint64 { e.f.mu.Lock(); defer e.f.mu.Unlock(); return e.f.gen }()
		mark, c0 := len(r.logLines()), r.counts()
		e.restStep()
		closed := r.closedSince(mark)
		d := r.counts().sub(c0)
		g1 := func() uint64 { e.f.mu.Lock(); defer e.f.mu.Unlock(); return e.f.gen }()
		if d[3] != 0 || d[6] != 0 {
			t.Fatalf("restStep sent text for unresolvable paths: %v", d)
		}
		if len(closed) != 0 || d[4] != 0 || g1 != g0 {
			t.Fatalf("restStep closed %v (didClose=%d, gen +%d); want none and generation unmoved while unresolvable buffers are unsaved (form S)", closed, d[4], g1-g0)
		}
	})

	t.Run("two-buffers-one-path", func(t *testing.T) {
		r := newCsRig(t, false)
		e := r.editor()
		e.warm()

		link := filepath.Join(r.root, "alias.go")
		if err := os.Symlink(filepath.Join(r.root, "a.go"), link); err != nil {
			t.Skipf("symlink unavailable: %v", err)
		}

		// Two unsaved buffers resolving to the same file a.go.
		e.edit("a.go", csT1)
		e.edit("alias.go", csT1+"// alias\n")
		e.click("a.go", 6)

		// Save/remove alias.go only; a.go stays unsaved.
		e.cleanOnly("alias.go", csT1)
		mark, c0 := len(r.logLines()), r.counts()
		e.restStep()
		closed := r.closedSince(mark)
		d := r.counts().sub(c0)
		if d[3] != 0 || d[6] != 0 || len(closed) != 0 {
			t.Fatalf("with a.go still unsaved after alias.go cleaned: closed %v, counts %v; want none", closed, d)
		}

		// Once a.go is also saved, restStep closes a.go and sends nothing.
		e.clean("a.go", csT1)
		mark, c0 = len(r.logLines()), r.counts()
		e.restStep()
		closed = r.closedSince(mark)
		d = r.counts().sub(c0)
		if d[3] != 0 || d[6] != 0 || len(closed) != 1 || closed[0] != "a.go" {
			t.Fatalf("after both saved: closed %v, counts %v; want [a.go] and no sends", closed, d)
		}
	})

	t.Run("save-as-then-rest-first", func(t *testing.T) {
		r := newCsRig(t, false)
		e := r.editor()
		e.warm()

		e.edit("a.go", csT1)
		e.click("a.go", 6)
		// Save As c.go: a.go is no longer unsaved, c.go written to disk.
		e.clean("c.go", "package p\n\nvar Z = Hello()\n// saved-as\n")

		rest := e.rest("a.go", 6)
		if rest.text == "" || rest.d[3] != 0 || rest.d[6] != 0 || rest.d[4] != 1 {
			t.Fatalf("rest after Save-As: %v; want answer, 1 didClose, 0 didOpen, 0 didChange", rest)
		}
	})
}

// Guard (Attack 2): a buffer unsaved again with newer text T2 after T1 was
// sent is left open at T1 by run(true), and the next cmd-click's update()
// sees T1 != T2 and sends T2 (didChange) to gopls. Also verifies editor 1's
// rest never closes editor 2's overlay on the same file.
func TestZZRevHoverClosesSavedGuardUnsavedAgainAndOtherEditorSameFile(t *testing.T) {
	t.Run("unsaved-again-next-click-sends-T2", func(t *testing.T) {
		csBoth(t, func(t *testing.T, real bool) {
			r := newCsRig(t, real)
			e := r.editor()
			e.warm()

			// Edit a.go to T1 and b.go to B1, feed both.
			e.edit("a.go", csT1)
			bT := csB + "// saved-b\n"
			e.edit("b.go", bT)
			e.click("a.go", 6)

			// Save b.go, and edit a.go again to T2 (different from sent T1).
			e.cleanOnly("b.go", bT)
			t2 := strings.Replace(hoverSrc, "hi.", "t2.", 1)
			e.edit("a.go", t2)

			g0 := func() uint64 { e.f.mu.Lock(); defer e.f.mu.Unlock(); return e.f.gen }()
			mark, c0 := len(r.logLines()), r.counts()
			e.restStep()
			closed := r.closedSince(mark)
			d := r.counts().sub(c0)
			g1 := func() uint64 { e.f.mu.Lock(); defer e.f.mu.Unlock(); return e.f.gen }()
			if len(closed) != 0 || d[4] != 0 || d[3] != 0 || d[6] != 0 || g1 != g0 {
				t.Fatalf("restStep closed %v, counts %v, gen +%d; want 0 closes, 0 didOpen/didChange, and generation unmoved while a.go is unsaved (form S)", closed, d, g1-g0)
			}

			// Next cmd-click must send T2 via didChange (not wrongly think T2 was already sent).
			c1 := r.counts()
			e.click("a.go", 6)
			d1 := r.counts().sub(c1)
			if d1[6] != 1 {
				t.Fatalf("next click after restStep: %v; want 1 didChange sending T2", d1)
			}
		})
	})

	t.Run("other-editor-same-file-overlay-untouched", func(t *testing.T) {
		r := newCsRig(t, false)
		e1, e2 := r.editor(), r.editor()
		e1.warm()

		// Editor 1 feeds a.go, then editor 2 replaces a.go's overlay in gopls.
		e1.edit("a.go", csT1)
		e1.click("a.go", 6)
		e2.edit("a.go", strings.Replace(hoverSrc, "hi.", "e2.", 1))
		e2.click("a.go", 6)

		// Editor 1 saves a.go and rests; editor 2 still holds a.go unsaved.
		e1.clean("a.go", csT1)
		rest := e1.rest("a.go", 6)
		if rest.d[4] != 0 {
			t.Fatalf("editor 1's rest closed editor 2's overlay on a.go: %v", rest)
		}
		if rest.text != "" || rest.why != "unsaved buffer" {
			t.Fatalf("editor 1's rest while editor 2 holds a.go overlay: %v; want silent unsaved buffer", rest)
		}
	})
}

// Guard (Attack 3): run(true) returns an empty dirty map, but FedTracker only
// records gen; an in-flight click is dropped when a close happens (gen rises),
// an in-flight click is NOT dropped when restStep closes nothing (gen unchanged),
// and the next cmd-click still marks hits in remaining unsaved files Stale.
func TestZZRevHoverClosesSavedGuardDirtyReturnAndGen(t *testing.T) {
	r := newCsRig(t, false)
	e := r.editor()
	e.warm()

	// 1. No saved overlays: restStep closes nothing, gen stays flat, in-flight click lands.
	got1 := e.heldClick("a.go", 6)
	e.restStep()
	r.setHold(false)
	c1 := <-got1
	if !c1.jumped() {
		t.Fatalf("in-flight click with nothing to close: %v; want it to land", c1)
	}

	// 2. a.go and b.go unsaved -> click in flight -> save b.go only (a.go still unsaved):
	//    under form S restStep closes nothing, returns nil dirty/notes, leaves gen flat,
	//    so the in-flight click is NOT dropped; next click still marks hit in unsaved a.go Stale.
	e.edit("a.go", csT1)
	bT := csB + "// saved-b\n"
	e.edit("b.go", bT)
	got2 := e.heldClick("a.go", 6)
	e.cleanOnly("b.go", bT)
	g0 := func() uint64 { e.f.mu.Lock(); defer e.f.mu.Unlock(); return e.f.gen }()
	mark, c0 := len(r.logLines()), r.counts()
	dirty, gRet, notes := e.tr.Feed(func() (map[string]int64, uint64, []string) { return e.f.run(true) })
	closed := r.closedSince(mark)
	d := r.counts().sub(c0)
	g1 := func() uint64 { e.f.mu.Lock(); defer e.f.mu.Unlock(); return e.f.gen }()
	r.setHold(false)
	c2 := <-got2
	if len(closed) != 0 || d[4] != 0 || d[3] != 0 || d[6] != 0 || dirty != nil || notes != nil || gRet != g0 || g1 != g0 {
		t.Fatalf("restStep with a.go still unsaved: closed=%v counts=%v dirty=%v notes=%v gen=%d->%d (ret=%d); want no-op (form S)", closed, d, dirty, notes, g0, g1, gRet)
	}
	if c2.err != nil || c2.v.Changed || c2.v.Fallback != "" {
		t.Fatalf("in-flight click when form-S restStep closed nothing: %v; want it not dropped", c2)
	}

	// Next click while a.go is still unsaved must NOT mark hit in a.go fresh.
	c3 := e.click("a.go", 6)
	if c3.err != nil || c3.v.Changed || c3.v.Fallback != "" {
		t.Fatalf("next click with a.go unsaved: %v; want gopls answer with stale hit", c3)
	}
	hits, stale := 0, 0
	for _, g := range c3.v.Groups {
		for _, h := range g.Hits {
			hits++
			if h.Stale {
				stale++
			}
		}
	}
	if hits == 0 || stale != hits {
		t.Fatalf("next click after restStep with a.go still unsaved: hits=%d stale=%d (%v); want every hit in unsaved a.go marked Stale", hits, stale, c3)
	}

	// 3. Once a.go is also saved (nothing unsaved), restStep closes a.go, gen rises,
	//    and an in-flight click IS dropped ("ask again").
	got4 := e.heldClick("a.go", 6)
	e.clean("a.go", csT1)
	g2 := func() uint64 { e.f.mu.Lock(); defer e.f.mu.Unlock(); return e.f.gen }()
	e.restStep()
	g3 := func() uint64 { e.f.mu.Lock(); defer e.f.mu.Unlock(); return e.f.gen }()
	r.setHold(false)
	c4 := <-got4
	if g3 != g2+1 {
		t.Fatalf("restStep after all buffers saved: gen %d -> %d; want +1", g2, g3)
	}
	if !c4.v.Changed || !strings.Contains(c4.v.Fallback, "ask again") {
		t.Fatalf("in-flight click when restStep closed a.go: %v; want dropped ask again", c4)
	}
}

// Guard (Attack 4): after a rest closes a saved overlay, hover never answers
// for text the tab does not show (stale Seen when disk moved ahead, reload in
// flight), handles a walk that already ran between save and rest (f.unsend
// forces Leg 2), and handles discard-new on real gopls v0.24.0.
func TestZZRevHoverClosesSavedGuardTabTextAndDiscardNew(t *testing.T) {
	t.Run("disk-rewritten-before-reload-refused", func(t *testing.T) {
		csBoth(t, func(t *testing.T, real bool) {
			r := newCsRig(t, real)
			e := r.editor()
			e.warm()
			e.staleA() // disk is csT1, overlay is csT1

			// Another program rewrites a.go on disk to T2 while tab still shows csT1.
			t2 := strings.Replace(hoverSrc, "hi.", "ext.", 1)
			if err := os.WriteFile(filepath.Join(r.root, "a.go"), []byte(t2), 0o644); err != nil {
				t.Fatal(err)
			}

			at := ui.DefRequest{Path: "a.go", Line: 6, Col: 9, Name: "Hello", Seen: filestore.Hash(sha256.Sum256([]byte(csT1)))}
			text, why, err := e.hover(context.Background(), at)
			if err != nil || text != "" || why != "not the text shown" {
				t.Fatalf("hover with tab showing csT1 while disk has T2: text=%q why=%q err=%v; want silent not the text shown", text, why, err)
			}
		})
	})

	t.Run("walk-between-save-and-rest", func(t *testing.T) {
		csBoth(t, func(t *testing.T, real bool) {
			r := newCsRig(t, real)
			e := r.editor()
			e.warm()
			e.staleA()

			// Quick open / symbols walk runs between save and rest: ws.Last()
			// already has csT1 == Seen while the overlay is still open in gopls.
			if _, err := r.ws.Refresh(context.Background()); err != nil {
				t.Fatal(err)
			}

			r1, r2 := e.rest("a.go", 6), e.rest("a.go", 6)
			if r1.text == "" || r1.d[4] != 1 || r1.d[1] != 1 || r1.d[3] != 0 || r1.d[6] != 0 {
				t.Fatalf("rest 1 after pre-walk: %v; want answer, 1 didClose, 1 send, no didOpen/didChange", r1)
			}
			if real && !strings.Contains(r1.text, "Hello says yo.") {
				t.Fatalf("rest 1 text %q; want saved doc", r1.text)
			}
			if r2.text == "" || r2.d[0] != 0 || r2.d[1] != 0 || r2.d[4] != 0 {
				t.Fatalf("rest 2 after pre-walk: %v; want answer as is", r2)
			}
		})
	})

	t.Run("discard-new-then-rest-first", func(t *testing.T) {
		csBoth(t, func(t *testing.T, real bool) {
			r := newCsRig(t, real)
			e := r.editor()
			e.warm()

			// Unsaved new file n.go (never on disk) fed to gopls, then discarded.
			e.edit("n.go", "package p\n\nfunc OnlyInNew() int { return 9 }\n")
			e.click("a.go", 6)
			e.clean("a.go", "") // drops n.go from unsaved; n.go does not exist on disk

			rest := e.rest("a.go", 6)
			if rest.text == "" || rest.d[4] != 1 || rest.d[3] != 0 || rest.d[6] != 0 {
				t.Fatalf("rest after discard-new: %v; want answer, 1 didClose, 0 didOpen, 0 didChange", rest)
			}
		})
	})
}

// Guard (Attack 5): concurrent rest, cmd-click, save, StopNow, and short idle
// expiry never deadlock and all goroutines return cleanly.
func TestZZRevHoverClosesSavedGuardConcurrentStopIdleAndClick(t *testing.T) {
	r := newCsRig(t, false)
	// Replace front with a short-idle front to exercise dropFolder concurrently.
	c, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	_ = r.fr.Shutdown(c)
	cancel()
	r.fr = front.New(front.Options{Binary: filepath.Join(filepath.Dir(r.log), "gopls.sh"), Idle: 30 * time.Millisecond})
	e := r.editor()
	e.warm()

	var wg sync.WaitGroup
	for i := range 20 {
		text := strings.Replace(hoverSrc, "hi.", fmt.Sprintf("r%02d.", i), 1)
		e.edit("a.go", text)
		wg.Add(4)
		go func() { defer wg.Done(); e.rest("a.go", 6) }()
		go func() { defer wg.Done(); e.click("a.go", 6) }()
		go func() { defer wg.Done(); e.clean("a.go", text) }()
		go func() {
			defer wg.Done()
			if i%3 == 0 {
				e.h.StopNow()
			}
		}()
		done := make(chan struct{})
		go func() { wg.Wait(); close(done) }()
		select {
		case <-done:
		case <-time.After(15 * time.Second):
			t.Fatalf("round %d: concurrent rest/click/save/StopNow/idle deadlocked", i)
		}
	}
}

// Guard (Attack 6): a close of a saved overlay after StopNow (before the next
// gopls starts) never writes a didClose to the new gopls and prevents the new
// gopls from replaying the saved overlay's didOpen.
func TestZZRevHoverClosesSavedGuardCloseBeforeRestartNeverReachesNewGopls(t *testing.T) {
	r := newCsRig(t, false)
	e := r.editor()
	e.warm()

	e.edit("a.go", csT1)
	e.click("a.go", 6)
	e.h.StopNow()
	for end := time.Now().Add(10 * time.Second); e.h.Gopls() != nil; time.Sleep(5 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("gopls still running after StopNow")
		}
	}

	// Save a.go while gopls is stopped, then rest: overlay removed from front,
	// no didClose written, gopls not started.
	e.clean("a.go", csT1)
	r1 := e.rest("a.go", 6)
	if r1.d[4] != 0 || r1.d[3] != 0 || e.h.Gopls() != nil {
		t.Fatalf("rest while stopped: %v (gopls=%v); want no didClose, no didOpen, gopls not started", r1, e.h.Gopls())
	}

	// Now start a fresh gopls via click: it must receive neither didOpen nor didClose for a.go.
	c0 := r.counts()
	e.click("a.go", 6)
	d := r.counts().sub(c0)
	if d[3] != 0 || d[4] != 0 {
		t.Fatalf("fresh gopls after stop+save+rest: %v; want 0 didOpen and 0 didClose", d)
	}
	if r2 := e.rest("a.go", 6); r2.text == "" {
		t.Fatalf("rest on fresh gopls: %v; want an answer", r2)
	}
}
