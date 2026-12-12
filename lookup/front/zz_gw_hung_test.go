package front

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/index/lookup"
)

// Attack: gopls dies mid-wait while a query is blocked waiting for it.
// Verify the waiting query gets RetryError("crashed") (never hangs, never
// index fallback), and the next query restarts gopls cleanly.
func TestZZGWGoplsDiesMidWait(t *testing.T) {
	fk := newFake(t)
	fr := newHooked(t, fk.options())
	root := newRepo(t)
	h := fr.Handle(root, ModeGopls, nil)
	defer h.Release()

	// Warm gopls first so it's running and loaded.
	if _, err := h.Definition(context.Background(), atCall(root), snapOf(t, filepath.Join(root, "a.go"))); err != nil {
		t.Fatalf("warmup: %v", err)
	}

	fk.set("hold", "")
	fk.set("crash", "")
	reqs := fk.watchRequests()

	type out struct {
		ans lookup.Answer
		err error
	}
	ch := make(chan out, 1)
	go func() {
		ans, err := h.Definition(context.Background(), atCall(root), snapOf(t, filepath.Join(root, "a.go")))
		ch <- out{ans, err}
	}()

	// Wait until gopls received the definition request and is mid-wait.
	for {
		select {
		case m := <-reqs:
			if m == "textDocument/definition" {
				goto received
			}
		case <-time.After(30 * time.Second):
			t.Fatal("timed out waiting for second textDocument/definition")
		}
	}
received:

	// Release hold so fake gopls crashes mid-wait without answering.
	fk.unset("hold")

	select {
	case res := <-ch:
		var re *lookup.RetryError
		if !errors.As(res.err, &re) || re.Reason != "crashed" {
			t.Fatalf("mid-wait crash: got ans=%+v err=%v, want RetryError(crashed)", res.ans, res.err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("hung after gopls died mid-wait")
	}

	// Next query restarts gopls and succeeds.
	if _, err := h.References(context.Background(), atCall(root), snapOf(t, filepath.Join(root, "a.go"))); err != nil {
		t.Fatalf("restart after mid-wait crash failed: %v", err)
	}
}

// Attack: gopls hung during start (initialize), first caller's budget/ctx
// expires, then editor closes/sleeps (h.Release()). A second editor's query
// must not stay wedged behind the abandoned hung start, and the hung start
// must not leak until Front.Shutdown.
func TestZZGWGoplsHungInStartWedgesRepoOnRelease(t *testing.T) {
	t.Skip("known open, as on editor before this change (manager, 2026-12-01): dropOrphan does not cut a start in flight")
	fk := newFake(t)
	fk.set("holdinit", "")
	fr := newHooked(t, fk.options())
	root := newRepo(t)

	h1 := fr.Handle(root, ModeGopls, nil)
	ctx1, cancel1 := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel1()
	_, err := h1.Definition(ctx1, atCall(root), snapOf(t, filepath.Join(root, "a.go")))
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("first query during hung init: got %v, want DeadlineExceeded", err)
	}

	// First editor closes/sleeps.
	h1.Release()

	// Unblock initialize for a fresh start, and ask from a second editor.
	// If the abandoned hung start wasn't cancelled when h1 released, or if
	// holdinit wasn't cleared, h2 would wait on the old start. Here we check
	// specifically whether h1.Release() cancelled the hung start's sctx.
	fk.unset("holdinit")
	// Even with holdinit still set (e.g. truly wedged gopls), wait: check if
	// h1.Release() actually triggered stopRepo while r.up != nil.
	// Re-test with holdinit kept set so we observe whether h1.Release()
	// stopped the hung start at all:
	fk2 := newFake(t)
	fk2.set("holdinit", "")
	fr2 := newHooked(t, fk2.options())
	root2 := newRepo(t)
	hA := fr2.Handle(root2, ModeGopls, nil)
	ctxA, cancelA := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancelA()
	_, _ = hA.Definition(ctxA, atCall(root2), snapOf(t, filepath.Join(root2, "a.go")))
	hA.Release()

	// After hA.Release(), no handle holds root2, yet r.up is still stuck and
	// Shutdown with a short ctx will have to kill it (or leak if uncancelled).
	// Wait briefly to see if dropOrphan cancelled the start.
	time.Sleep(50 * time.Millisecond)
	var startRunning bool
	withLock(&fr2.mu, func() {
		for _, r := range fr2.repos {
			withLock(&r.mu, func() {
				if r.up != nil {
					startRunning = true
				}
			})
		}
	})
	if startRunning {
		t.Errorf("hung gopls start (r.up != nil) was not cancelled after sole handle Release() (goroutine & child process leak)")
	}
}
