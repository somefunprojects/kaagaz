package serve

// Two editors on one checkout (t3/open-two-editors): no order of their
// opens, closes, mode changes and the host's stop leaves one editor's opens
// silent for good. Its next open starts gopls unless the host's StopNow, a
// memory stop or a dead front says not. Whether gopls runs is read as a
// fact (front Handle.Holds) just before the ask, never from a status that
// another editor's close can leave stale; Holds is never true with nothing
// running and no start under way.

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/index/lookup"
	"github.com/somefunprojects/kaagaz/index/lookup/lookupwire"
	"github.com/somefunprojects/kaagaz/index/workspace"
	"github.com/somefunprojects/kaagaz/internal/testgit"
	"github.com/somefunprojects/kaagaz/lookup/front"
)

// twoGopls is openGopls that also holds initialize while dir/hold_init
// exists (making dir/init_held) and logs "exit" at the exit notification.
var twoGopls = func() string {
	s := strings.Replace(openGopls, `    if m == "initialize":
        send(`, `    if m == "initialize":
        if os.path.exists(os.path.join(d, "hold_init")):
            open(os.path.join(d, "init_held"), "w").close()
            while os.path.exists(os.path.join(d, "hold_init")):
                time.sleep(0.01)
        send(`, 1)
	s2 := strings.Replace(s, `    elif m == "exit":
        break`, `    elif m == "exit":
        log("exit")
        break`, 1)
	if s == openGopls || s2 == s {
		panic("twoGopls: openGopls changed shape")
	}
	return s2
}()

// twoEditors is one front running twoGopls and two editors on one worktree,
// each with its own handle, lookups, life and openFunc.
func twoEditors(t *testing.T, o front.Options) (r1, r2 *openRigT, fr *front.Front) {
	t.Helper()
	top, dir := gwr3Repo(t, openFiles), t.TempDir()
	o.Binary = filepath.Join(dir, "gopls")
	if err := os.WriteFile(o.Binary, []byte(twoGopls), 0o755); err != nil {
		t.Fatal(err)
	}
	o.Env = append(os.Environ(), "KGZ_OPEN_DIR="+dir)
	fr = front.New(o)
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = fr.Shutdown(ctx)
	})
	return twoEditor(t, fr, top, dir), twoEditor(t, fr, top, dir), fr
}

// twoEditor is one more editor in gopls mode on top, on fr.
func twoEditor(t *testing.T, fr *front.Front, top, dir string) *openRigT {
	t.Helper()
	ws, err := workspace.Open(context.Background(), top)
	if err != nil {
		t.Fatal(err)
	}
	r := &openRigT{t: t, top: top, dir: dir, statuses: make(chan front.Status, 64)}
	r.h = fr.Handle(ws.ID().Root, front.ModeGopls, func(s front.Status) { r.statuses <- s })
	t.Cleanup(r.h.Release)
	r.lk = lookupwire.NewFedTracked(offGate{lookup.New(ws, r.h), r.h}, &lookupwire.FedTracker{}, nil)
	r.spy = &defSpy{Lookups: r.lk, ended: make(chan error, 16)}
	r.life, r.end = context.WithCancel(context.Background())
	t.Cleanup(r.end)
	r.open = openFunc(r.spy, r.h, r.top, r.life)
	return r
}

// close is the editor closing: its life ends and its handle is released.
func (r *openRigT) close() {
	r.end()
	r.h.Release()
}

// waitLog waits until dir/log has n lines starting with prefix.
func (r *openRigT) waitLog(prefix string, n int) {
	r.t.Helper()
	for end := time.Now().Add(15 * time.Second); r.count(prefix) < n; time.Sleep(5 * time.Millisecond) {
		if time.Now().After(end) {
			r.t.Fatalf("no %d %q in the log (log %q, status %q)", n, prefix, r.log(), r.h.Status())
		}
	}
}

// stays: the log keeps n lines starting with prefix for a while.
func (r *openRigT) stays(prefix string, n int, what string) {
	r.t.Helper()
	time.Sleep(300 * time.Millisecond)
	if got := r.count(prefix); got != n {
		r.t.Fatalf("%s: %d %q, want %d (log %q, status %q)", what, got, prefix, n, r.log(), r.h.Status())
	}
}

// heldStart starts gopls by r's open with initialize held; both editors say "starting".
func heldStart(r1, r2 *openRigT) {
	r1.t.Helper()
	if err := os.WriteFile(filepath.Join(r1.dir, "hold_init"), nil, 0o644); err != nil {
		r1.t.Fatal(err)
	}
	r1.open(r1.abs("a.go"))
	waitFile(r1.t, filepath.Join(r1.dir, "init_held"))
	r1.statusSeq(front.StatusStarting)
	r2.statusSeq(front.StatusStarting)
	if !r1.h.Holds() || !r2.h.Holds() {
		r1.t.Fatal("Holds false while a start is under way")
	}
}

func (r *openRigT) letInit() { _ = os.Remove(filepath.Join(r.dir, "hold_init")) }

// One editor closes while gopls starts: the start ends with nobody, its
// gopls stops, and the other editor, still told "starting", opens and
// starts gopls; an open of its during the start asked nothing.
func TestOpenTwoEditorsCloseDuringStart(t *testing.T) {
	r1, r2, _ := twoEditors(t, front.Options{})
	heldStart(r1, r2)
	r2.open(r2.abs("b.go")) // a start is under way: nothing to ask
	r2.quiet("the other's open during the start", 0)
	r1.close()
	r1.warmEnded()
	r1.letInit()
	r1.waitLog("exit", 1)
	for end := time.Now().Add(15 * time.Second); r2.h.Holds(); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("Holds true after the start ended with nobody")
		}
	}
	if st := r2.h.Status(); st != front.StatusStarting {
		t.Fatalf("premise: the other is told %q, want the stale starting", st)
	}
	r2.open(r2.abs("b.go"))
	r2.waitLog("start", 2)
	r2.statusSeq(front.StatusReady)
}

// The host's StopNow in either editor while the other's open starts gopls:
// the start is cut and no open of either starts it again; a click does.
func TestOpenTwoEditorsStopWhileOtherStarts(t *testing.T) {
	for _, by := range []string{"the other", "the opener"} {
		t.Run(by, func(t *testing.T) {
			r1, r2, _ := twoEditors(t, front.Options{})
			heldStart(r1, r2)
			stopper := r2
			if by == "the opener" {
				stopper = r1
			}
			stopper.h.StopNow()
			r1.letInit()
			r1.warmEnded()
			r1.statusSeq(front.StatusStopped)
			r2.statusSeq(front.StatusStopped)
			if r1.h.Holds() || r2.h.Holds() {
				t.Fatal("Holds true after StopNow cut the start")
			}
			r1.open(r1.abs("b.go"))
			r2.open(r2.abs("a.go"))
			r1.stays("start", 1, "opens after StopNow")
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			defer cancel()
			if _, err := r2.lk.DefAt(ctx, "a.go", 1, 1, ""); err != nil {
				t.Fatal(err)
			}
			r1.waitLog("start", 2)
			r1.statusSeq(front.StatusReady)
			r2.statusSeq(front.StatusReady)
		})
	}
}

// Both editors close while gopls is ready: the folder stays for the idle
// time. A third editor on the checkout within it asks nothing (gopls holds
// the worktree); after the idle drop, its open starts gopls again.
func TestOpenTwoEditorsBothCloseThenReopen(t *testing.T) {
	r1, r2, fr := twoEditors(t, front.Options{Idle: 2 * time.Second})
	r1.open(r1.abs("a.go"))
	r1.statusSeq(front.StatusReady)
	r1.warmEnded()
	r2.open(r2.abs("b.go")) // ready: nothing asked
	r2.quiet("the other's open at ready", 0)
	r1.close()
	r2.close()
	r3 := twoEditor(t, fr, r1.top, r1.dir)
	if !r3.h.Holds() {
		t.Fatal("Holds false while gopls still holds the closed editors' worktree")
	}
	r3.open(r3.abs("a.go"))
	r3.quiet("a third editor's open while gopls holds the worktree", 0)
	r3.waitLog("exit", 1) // the idle drop: no folder left, gopls stops
	if r3.h.Holds() {
		t.Fatal("Holds true after the last folder dropped")
	}
	r3.open(r3.abs("b.go"))
	r3.waitLog("start", 2)
	r3.statusSeq(front.StatusReady)
}

// Holds is false with nothing running and no start under way: after a
// crash under a question, after a gopls that died while idle, after
// StopNow, after a memory stop and after the last folder drops; true while
// a start is under way and while a live gopls holds the worktree.
func TestOpenHoldsOnlyWhileSomethingComes(t *testing.T) {
	ready := func(t *testing.T, o front.Options) *openRigT {
		r := openRig(t, front.ModeGopls, o, twoGopls)
		r.open(r.abs("a.go"))
		r.statusSeq(front.StatusReady)
		r.warmEnded()
		if !r.h.Holds() {
			t.Fatal("Holds false while gopls holds the worktree")
		}
		return r
	}
	gone := func(t *testing.T, r *openRigT, what string) {
		t.Helper()
		for end := time.Now().Add(15 * time.Second); r.h.Holds(); time.Sleep(5 * time.Millisecond) {
			if time.Now().After(end) {
				t.Fatalf("Holds true %s (status %q)", what, r.h.Status())
			}
		}
	}
	t.Run("crash under a question", func(t *testing.T) {
		r := ready(t, front.Options{})
		if err := os.WriteFile(filepath.Join(r.dir, "hold"), nil, 0o644); err != nil {
			t.Fatal(err)
		}
		done := make(chan struct{})
		go func() {
			defer close(done)
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			defer cancel()
			_, _ = r.lk.DefAt(ctx, "a.go", 1, 1, "")
		}()
		waitFile(t, filepath.Join(r.dir, "held"))
		_ = syscall.Kill(r.h.Gopls().PID(), syscall.SIGKILL)
		r.statusSeq(front.StatusFailed)
		<-done
		gone(t, r, "after a crash")
	})
	t.Run("died while idle", func(t *testing.T) {
		r := ready(t, front.Options{})
		_ = syscall.Kill(r.h.Gopls().PID(), syscall.SIGKILL)
		gone(t, r, "after gopls died with no question") // the status still says ready
		r.open(r.abs("b.go"))                           // asks: the front finds the exit
		r.warmEnded()
		r.statusSeq(front.StatusFailed)
		r.open(r.abs("b.go")) // the first crash has no wait: this one starts
		r.waitLog("start", 2)
		r.statusSeq(front.StatusReady)
	})
	t.Run("StopNow", func(t *testing.T) {
		r := ready(t, front.Options{})
		r.h.StopNow()
		gone(t, r, "after StopNow")
	})
	t.Run("memory", func(t *testing.T) {
		if runtime.GOOS != "darwin" {
			t.Skip("the footprint is read on macOS only")
		}
		r := openRig(t, front.ModeGopls, front.Options{MemLimit: 1}, twoGopls)
		r.open(r.abs("a.go"))
		r.statusSeq(front.StatusMemory)
		gone(t, r, "after a memory stop")
	})
	t.Run("last folder drops", func(t *testing.T) {
		r := ready(t, front.Options{Idle: 300 * time.Millisecond})
		r.statusSeq(front.StatusIdle)
		gone(t, r, "after the idle drop")
	})
	t.Run("start under way", func(t *testing.T) {
		r1, r2, _ := twoEditors(t, front.Options{})
		heldStart(r1, r2) // fails unless both say true
		r1.letInit()
		r1.statusSeq(front.StatusReady)
	})
}

// An open at ready whose walk is still running when the host's StopNow
// lands asks nothing (Holds: gopls holds the worktree), so gopls is not
// started again after the stop (origin wip/host/open-always-size
// TestZZProbeOpenAtReadyRacingStopNow: red under "always ask").
func TestOpenAtReadyRacingStopNowStartsNothing(t *testing.T) {
	r := openRig(t, front.ModeGopls, front.Options{}, "")
	r.open(r.abs("a.go"))
	r.statusSeq(front.StatusReady)
	r.warmEnded()
	gate := &gateDefSpy{Lookups: r.lk, entered: make(chan struct{}), release: make(chan struct{}), ended: make(chan error, 4)}
	open := openFunc(gate, r.h, r.top, r.life)
	open(r.abs("b.go")) // at ready
	select {
	case <-gate.entered: // the open asks: its walk would run now
	case <-time.After(500 * time.Millisecond):
		return // the open asked nothing at ready: no race
	}
	r.h.StopNow()
	r.statusSeq(front.StatusStopped)
	for end := time.Now().Add(10 * time.Second); r.h.Gopls() != nil; time.Sleep(5 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("gopls did not stop")
		}
	}
	close(gate.release)
	select {
	case <-gate.ended:
	case <-time.After(15 * time.Second):
		t.Fatal("open did not finish")
	}
	if n := r.count("start"); n != 1 || r.h.Gopls() != nil {
		t.Fatalf("an open at ready racing StopNow started gopls after it: starts=%d (want 1), status=%q, live=%v", n, r.h.Status(), r.h.Gopls() != nil)
	}
}

// Two worktrees of one repository share its gopls. A start under way for
// one worktree's open does not load the other: the other's open during it
// asks (and joins the start), so both end ready. Both were loaded, then
// gopls crashed under a question.
func TestOpenOtherWorktreeDuringStartAsks(t *testing.T) {
	r1, _, fr := twoEditors(t, front.Options{})
	for _, args := range [][]string{{"add", "."}, {"-c", "user.name=t", "-c", "user.email=t@t", "commit", "-qm", "x"}} {
		if out, err := testgit.Command(r1.top, args...).CombinedOutput(); err != nil {
			t.Fatal(string(out), err)
		}
	}
	wt := filepath.Join(filepath.Dir(r1.top), filepath.Base(r1.top)+"-wt")
	if out, err := testgit.Command(r1.top, "worktree", "add", "-q", wt).CombinedOutput(); err != nil {
		t.Fatal(string(out), err)
	}
	r2 := twoEditor(t, fr, wt, r1.dir)
	r1.open(r1.abs("a.go"))
	r1.statusSeq(front.StatusReady)
	r1.warmEnded()
	r2.open(r2.abs("a.go")) // the running gopls has not this worktree: asks, loads it
	r2.statusSeq(front.StatusReady)
	r2.warmEnded()
	if err := os.WriteFile(filepath.Join(r1.dir, "hold"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		_, _ = r1.lk.DefAt(ctx, "a.go", 1, 1, "")
	}()
	waitFile(t, filepath.Join(r1.dir, "held"))
	_ = syscall.Kill(r1.h.Gopls().PID(), syscall.SIGKILL)
	r1.statusSeq(front.StatusFailed)
	r2.statusSeq(front.StatusFailed)
	<-done
	_ = os.Remove(filepath.Join(r1.dir, "hold"))
	if err := os.WriteFile(filepath.Join(r1.dir, "hold_init"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	r1.open(r1.abs("b.go")) // the first crash has no wait: starts
	waitFile(t, filepath.Join(r1.dir, "init_held"))
	r1.statusSeq(front.StatusStarting)
	if r2.h.Holds() {
		t.Fatal("Holds true for a worktree the start under way will not load")
	}
	r2.open(r2.abs("b.go"))
	for end := time.Now().Add(5 * time.Second); r2.spy.count() < 2; time.Sleep(5 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("the other worktree's open during the start asked nothing (status %q)", r2.h.Status())
		}
	}
	r1.letInit()
	r1.statusSeq(front.StatusReady)
	r2.statusSeq(front.StatusReady)
	r2.stays("start", 2, "both worktrees after the restart")
}
