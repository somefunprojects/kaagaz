package serve

// Reviewer tests (rev-gopls-life, 2026-12-17): the life of gopls as one
// thing — a person's own open (R124), the watchdog's kill, the restart
// guard — attacked together. Failing tests only.

import (
	"context"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/index/lookup"
	"github.com/somefunprojects/kaagaz/index/lookup/lookupwire"
	"github.com/somefunprojects/kaagaz/index/workspace"
	"github.com/somefunprojects/kaagaz/lookup/front"
)

// After one crash under a question (a kill -9 here; the watchdog's kill of
// a gopls that stopped reading is heard the same way: ErrExited, status
// "failed"), the restart guard promises the next question a fresh gopls at
// once. A person's own open of a Go file is R124's "as a click does", so
// it must start that fresh gopls too; otherwise a person who only opens
// files and rests on names is left with a silent hover ("gopls not
// running") for the rest of the session, until some lookup of theirs.
func TestZZRevGoplsLifeOpenAfterOneCrashStartsGopls(t *testing.T) {
	r := openRig(t, front.ModeGopls, front.Options{}, "")
	r.open(r.abs("a.go"))
	r.statusSeq(front.StatusReady)
	if err := r.warmEnded(); err != nil {
		t.Fatal(err)
	}
	cl := r.h.Gopls()
	if cl == nil || cl.PID() <= 0 {
		t.Fatal("no gopls after the open's warm")
	}
	// A click whose question is held in gopls, then gopls killed: one crash.
	if err := os.WriteFile(filepath.Join(r.dir, "hold"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		_, err := r.lk.DefAt(ctx, "a.go", 1, 1, "")
		done <- err
	}()
	waitFile(t, filepath.Join(r.dir, "held"))
	_ = syscall.Kill(cl.PID(), syscall.SIGKILL)
	r.statusSeq(front.StatusFailed)
	select {
	case err := <-done:
		t.Logf("the held click after the kill: %v", err)
	case <-time.After(15 * time.Second):
		t.Fatal("the held click did not return after its gopls was killed")
	}
	_ = os.Remove(filepath.Join(r.dir, "hold"))
	starts := r.count("start")

	r.open(r.abs("b.go")) // the person's next open act in a Go file
	for end := time.Now().Add(10 * time.Second); r.count("start") == starts; time.Sleep(10 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("an open after one crash started no gopls in 10 s (status %q, HoverReady %q, log %q); a click would have",
				r.h.Status(), r.h.HoverReady(), r.log())
		}
	}
	r.statusSeq(front.StatusReady)
}

// The same class from another side: two windows (two processes, here two
// Fronts on one LockDir, which R49a counts as two) on one worktree. The
// first holds gopls; the second window's open hears "elsewhere". The first
// window closes (its gopls goes, its lock is let go). The person's next
// open in the second window should start gopls there, as a click would; it
// starts nothing, and that window's hover stays silent ("gopls not
// running") until a lookup.
func TestZZRevGoplsLifeOpenAfterOtherWindowClosedStartsGopls(t *testing.T) {
	lockDir := t.TempDir()
	r := openRig(t, front.ModeGopls, front.Options{LockDir: lockDir}, "")
	// The other window: its own Front on the same LockDir, the same gopls script.
	other := front.New(front.Options{LockDir: lockDir, Binary: filepath.Join(r.dir, "gopls"), Env: append(os.Environ(), "KGZ_OPEN_DIR="+r.dir)})
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = other.Shutdown(ctx)
	})
	ws, err := workspace.Open(context.Background(), r.top)
	if err != nil {
		t.Fatal(err)
	}
	oh := other.Handle(ws.ID().Root, front.ModeGopls, nil)
	t.Cleanup(oh.Release)
	olk := lookupwire.NewFedTracked(offGate{lookup.New(ws, oh), oh}, &lookupwire.FedTracker{}, nil)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	_, err = olk.DefAt(ctx, "a.go", 1, 1, "")
	cancel()
	if err != nil || oh.Gopls() == nil {
		t.Fatalf("the other window's gopls did not start: %v", err)
	}

	r.open(r.abs("a.go")) // this window: another process holds the repo's gopls
	r.statusSeq(front.StatusElsewhere)
	r.warmEnded()

	// The other window closes: its gopls stops and its lock goes.
	sctx, scancel := context.WithTimeout(context.Background(), 10*time.Second)
	_ = other.Shutdown(sctx)
	scancel()
	starts := r.count("start")

	r.open(r.abs("b.go")) // the person's next open act here
	for end := time.Now().Add(10 * time.Second); r.count("start") == starts; time.Sleep(10 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("an open after the other window closed started no gopls in 10 s (status %q, HoverReady %q, log %q); a click would have",
				r.h.Status(), r.h.HoverReady(), r.log())
		}
	}
	r.statusSeq(front.StatusReady)
}
