package serve

// Reviewer tests (Neon, t3/open-two-editors 73848ce55): failing tests only.
// Attacks Handle.Holds(), Client.Exited(), dropFolder's ModeStopped mark,
// StopNow after forget(r), and SetMode(ModeGopls) after StopNow/memory stop
// across two and three editors on one worktree and two worktrees of one repo.

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/index/lookup"
	"github.com/somefunprojects/kaagaz/index/lookup/lookupwire"
	"github.com/somefunprojects/kaagaz/index/workspace"
	"github.com/somefunprojects/kaagaz/internal/testgit"
	"github.com/somefunprojects/kaagaz/lookup/front"
	"github.com/somefunprojects/kaagaz/lookup/goplsclient"
)

// neonTwoGopls is openGopls extended with hold_init (for deterministic starts),
// exit logging, and a break_stdin trigger that closes fd 0 and sends a
// workspace/configuration server request while keeping stdout open until
// exit_now appears (for testing Client.Exited() after a writeLoop failure).
var neonTwoGopls = func() string {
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
	s3 := strings.Replace(s2, `    elif m == "textDocument/definition":`, `    elif m == "textDocument/definition":
        if os.path.exists(os.path.join(d, "break_stdin")):
            send({"jsonrpc": "2.0", "id": msg["id"], "result": []})
            os.close(0)
            send({"jsonrpc": "2.0", "id": 999, "method": "workspace/configuration", "params": {"items": []}})
            open(os.path.join(d, "broke_stdin"), "w").close()
            while not os.path.exists(os.path.join(d, "exit_now")):
                time.sleep(0.01)
            break`, 1)
	if s == openGopls || s2 == s || s3 == s2 {
		panic("neonTwoGopls: openGopls changed shape")
	}
	return s3
}()

// neonTwoEditors builds a front running neonTwoGopls and two editors on one
// worktree (self-contained so tests that do not call Holds also compile on
// 65e3500a0).
func neonTwoEditors(t *testing.T, o front.Options) (r1, r2 *openRigT, fr *front.Front) {
	t.Helper()
	top, dir := gwr3Repo(t, openFiles), t.TempDir()
	o.Binary = filepath.Join(dir, "gopls")
	if err := os.WriteFile(o.Binary, []byte(neonTwoGopls), 0o755); err != nil {
		t.Fatal(err)
	}
	o.Env = append(os.Environ(), "KGZ_OPEN_DIR="+dir)
	fr = front.New(o)
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = fr.Shutdown(ctx)
	})
	return neonEditor(t, fr, top, dir, front.ModeGopls), neonEditor(t, fr, top, dir, front.ModeGopls), fr
}

func neonEditor(t *testing.T, fr *front.Front, top, dir string, mode front.Mode) *openRigT {
	t.Helper()
	ws, err := workspace.Open(context.Background(), top)
	if err != nil {
		t.Fatal(err)
	}
	r := &openRigT{t: t, top: top, dir: dir, statuses: make(chan front.Status, 64)}
	r.h = fr.Handle(ws.ID().Root, mode, func(s front.Status) { r.statuses <- s })
	t.Cleanup(r.h.Release)
	r.lk = lookupwire.NewFedTracked(offGate{lookup.New(ws, r.h), r.h}, &lookupwire.FedTracker{}, nil)
	r.spy = &defSpy{Lookups: r.lk, ended: make(chan error, 16)}
	r.life, r.end = context.WithCancel(context.Background())
	t.Cleanup(r.end)
	r.open = openFunc(r.spy, r.h, r.top, r.life)
	return r
}

func neonAddWorktree(t *testing.T, top string) string {
	t.Helper()
	for _, args := range [][]string{{"add", "."}, {"-c", "user.name=t", "-c", "user.email=t@t", "commit", "-qm", "x"}} {
		if out, err := testgit.Command(top, args...).CombinedOutput(); err != nil {
			t.Fatal(string(out), err)
		}
	}
	wt := filepath.Join(filepath.Dir(top), filepath.Base(top)+"-wt")
	if out, err := testgit.Command(top, "worktree", "add", "-q", wt).CombinedOutput(); err != nil {
		t.Fatal(string(out), err)
	}
	return wt
}

func neonWaitLog(r *openRigT, prefix string, n int) {
	r.t.Helper()
	for end := time.Now().Add(15 * time.Second); r.count(prefix) < n; time.Sleep(5 * time.Millisecond) {
		if time.Now().After(end) {
			r.t.Fatalf("no %d %q in the log (log %q, status %q)", n, prefix, r.log(), r.h.Status())
		}
	}
}

func neonWaitDeadGopls(t *testing.T, h *front.Handle) {
	t.Helper()
	for end := time.Now().Add(15 * time.Second); h.Gopls() != nil; time.Sleep(5 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("gopls did not stop (status %q)", h.Status())
		}
	}
}

// BIG (NEW on 73848ce55; passes on 65e3500a0): dropFolder's ModeStopped mark
// survives a later StopNow because dropOrphan calls forget(r), which deletes f
// from fr.folders and r.folders. Handle.StopNow() then finds fr.folders[root]
// == nil (or misses the forgotten worktree folder in r.folders) and never
// clears ModeStopped on the other editor, so its next open starts gopls after
// the host's explicit StopNow.
func TestZZTwoEditorsNeonDropMarkSurvivesStopNow(t *testing.T) {
	t.Run("same_worktree", func(t *testing.T) {
		r1, r2, _ := neonTwoEditors(t, front.Options{})
		r1.open(r1.abs("a.go"))
		r1.statusSeq(front.StatusReady)
		r2.statusSeq(front.StatusReady)
		r1.warmEnded()
		r2.open(r2.abs("b.go"))
		r2.quiet("r2 open at ready", 0)

		// r1 leaves gopls mode: dropOrphan sets StatusStopped + ModeStopped on
		// r2, stops gopls, and forget(r) removes f from fr.folders.
		r1.h.SetMode(front.ModeIndex)
		r2.statusSeq(front.StatusStopped)
		neonWaitLog(r1, "exit", 1)
		neonWaitDeadGopls(t, r2.h)

		// Host explicitly calls StopNow via r1: must turn r2's mark into
		// StopNow's "stopped".
		r1.h.StopNow()

		// r2 opens b.go after StopNow: must NOT start gopls.
		r2.open(r2.abs("b.go"))
		time.Sleep(400 * time.Millisecond)
		if n := r2.count("start"); n != 1 || r2.h.Gopls() != nil || r2.h.ModeStopped() {
			t.Fatalf("after r1.StopNow following dropOrphan, r2 open started gopls: starts=%d (want 1), ModeStopped=%v, status=%q, live=%v (log %q)",
				n, r2.h.ModeStopped(), r2.h.Status(), r2.h.Gopls() != nil, r2.log())
		}
	})

	t.Run("two_worktrees", func(t *testing.T) {
		r1, _, fr := neonTwoEditors(t, front.Options{})
		wt := neonAddWorktree(t, r1.top)
		r2 := neonEditor(t, fr, wt, r1.dir, front.ModeGopls)
		r3 := neonEditor(t, fr, wt, r1.dir, front.ModeGopls)

		r1.open(r1.abs("a.go"))
		r1.statusSeq(front.StatusReady)
		r1.warmEnded()
		r2.open(r2.abs("a.go"))
		r2.statusSeq(front.StatusReady)
		r3.statusSeq(front.StatusReady)
		r2.warmEnded()
		r3.open(r3.abs("b.go"))
		r3.quiet("r3 open at ready", 0)

		// r2 leaves gopls mode on worktree B: dropOrphan removes fB from gopls,
		// marks r3 with ModeStopped, and forget(r) deletes fB from r.folders
		// while the repo's gopls keeps running for worktree A.
		r2.h.SetMode(front.ModeIndex)
		r3.statusSeq(front.StatusStopped)
		time.Sleep(150 * time.Millisecond) // let forget(r) finish deleting fB

		// Host stops the repo's gopls via r1 on worktree A.
		r1.h.StopNow()
		r1.statusSeq(front.StatusStopped)
		neonWaitLog(r1, "exit", 1)
		neonWaitDeadGopls(t, r1.h)

		// r3 on worktree B opens b.go after StopNow: must NOT restart gopls.
		r3.open(r3.abs("b.go"))
		time.Sleep(400 * time.Millisecond)
		if n := r3.count("start"); n != 1 || r3.h.Gopls() != nil || r3.h.ModeStopped() {
			t.Fatalf("after r1.StopNow on worktree A, r3 on worktree B started gopls: starts=%d (want 1), ModeStopped=%v, status=%q, live=%v (log %q)",
				n, r3.h.ModeStopped(), r3.h.Status(), r3.h.Gopls() != nil, r3.log())
		}
	})

	t.Run("three_editors_other_stops", func(t *testing.T) {
		r1, r2, fr := neonTwoEditors(t, front.Options{})
		r3 := neonEditor(t, fr, r1.top, r1.dir, front.ModeGopls)

		r1.open(r1.abs("a.go"))
		r1.statusSeq(front.StatusReady)
		r2.statusSeq(front.StatusReady)
		r3.statusSeq(front.StatusReady)
		r1.warmEnded()

		r1.h.SetMode(front.ModeIndex)
		r2.statusSeq(front.StatusStopped)
		r3.statusSeq(front.StatusStopped)
		neonWaitLog(r1, "exit", 1)
		neonWaitDeadGopls(t, r3.h)

		// Editor 2 calls StopNow on the worktree: must clear Editor 3's mark too.
		r2.h.StopNow()

		r3.open(r3.abs("b.go"))
		time.Sleep(400 * time.Millisecond)
		if n := r3.count("start"); n != 1 || r3.h.Gopls() != nil || r3.h.ModeStopped() {
			t.Fatalf("after r2.StopNow following dropOrphan, r3 open started gopls: starts=%d (want 1), ModeStopped=%v, status=%q, live=%v (log %q)",
				n, r3.h.ModeStopped(), r3.h.Status(), r3.h.Gopls() != nil, r3.log())
		}
	})
}

// BIG (NEW on 73848ce55; answers Open Question (2) YES): Handle.Holds() returns
// true with nothing coming whenever the starting editor leaves gopls mode
// (SetMode) or is released (Release without cancelling ctx) while gopls is
// starting. Its acquire goroutine stays blocked on rec.done with f.inflight > 0
// while r.up != nil, even though gate() will refuse it and start() will kill
// gopls without loading the worktree. Another editor's open during that start
// sees Holds() == true, asks nothing, and ends with no gopls holding its
// worktree.
func TestZZTwoEditorsNeonHoldsTrueWithNothingComingDuringDoomedStart(t *testing.T) {
	t.Run("mode_change_same_worktree", func(t *testing.T) {
		r1, r2, _ := neonTwoEditors(t, front.Options{})
		if err := os.WriteFile(filepath.Join(r1.dir, "hold_init"), nil, 0o644); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Remove(filepath.Join(r1.dir, "hold_init")) })

		r1.open(r1.abs("a.go"))
		waitFile(t, filepath.Join(r1.dir, "init_held"))
		r1.statusSeq(front.StatusStarting)
		r2.statusSeq(front.StatusStarting)

		// r1 leaves gopls mode during the start: f.users becomes 0, r1 will
		// fail gate() with ErrIndexOnly, and start() will kill gopls without
		// loading the worktree.
		r1.h.SetMode(front.ModeIndex)

		// Nothing is coming to load this worktree: Holds() must be false.
		holdsAfterLeave := r2.h.Holds()

		// r2 opens b.go now: because r1 left gopls mode, r2 must join the
		// start and load the worktree instead of being dropped.
		r2.open(r2.abs("b.go"))
		time.Sleep(150 * time.Millisecond)

		_ = os.Remove(filepath.Join(r1.dir, "hold_init"))
		r1.warmEnded()

		if holdsAfterLeave {
			neonWaitLog(r1, "exit", 1)
			t.Fatalf("after r1.SetMode(ModeIndex) during start: r2.h.Holds() was true with nothing coming, r2's open was dropped (DefAt=%d), and gopls exited without loading the worktree (log %q)",
				r2.spy.count(), r2.log())
		}
		r2.statusSeq(front.StatusReady)
	})

	t.Run("mode_change_two_worktrees", func(t *testing.T) {
		r1, _, fr := neonTwoEditors(t, front.Options{})
		wt := neonAddWorktree(t, r1.top)
		r2 := neonEditor(t, fr, wt, r1.dir, front.ModeGopls)
		r3 := neonEditor(t, fr, wt, r1.dir, front.ModeGopls)

		if err := os.WriteFile(filepath.Join(r1.dir, "hold_init"), nil, 0o644); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Remove(filepath.Join(r1.dir, "hold_init")) })

		// Worktree A starts gopls; worktree B's r2 joins the start.
		r1.open(r1.abs("a.go"))
		waitFile(t, filepath.Join(r1.dir, "init_held"))
		r1.statusSeq(front.StatusStarting)
		r2.open(r2.abs("a.go"))
		r2.statusSeq(front.StatusStarting)
		r3.statusSeq(front.StatusStarting)

		// r2 leaves gopls mode: worktree B now has no live waiter that will
		// load it (worktree A's start will only load A).
		r2.h.SetMode(front.ModeIndex)
		holdsAfterLeave := r3.h.Holds()

		// r3 on worktree B opens b.go during the start.
		r3.open(r3.abs("b.go"))
		time.Sleep(150 * time.Millisecond)

		_ = os.Remove(filepath.Join(r1.dir, "hold_init"))
		r1.statusSeq(front.StatusReady)
		r1.warmEnded()
		r2.warmEnded()

		if holdsAfterLeave || !r3.h.Holds() {
			t.Fatalf("after r2.SetMode(ModeIndex) on worktree B during A's start: r3.h.Holds() during start=%v (want false), after start=%v (want true), r3 DefAt=%d, r3 status=%q",
				holdsAfterLeave, r3.h.Holds(), r3.spy.count(), r3.h.Status())
		}
	})

	t.Run("release_uncancelled_ctx", func(t *testing.T) {
		r1, r2, _ := neonTwoEditors(t, front.Options{})
		if err := os.WriteFile(filepath.Join(r1.dir, "hold_init"), nil, 0o644); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Remove(filepath.Join(r1.dir, "hold_init")) })

		// r1 starts gopls via a query whose context is not cancelled by Release.
		clickDone := make(chan error, 1)
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			defer cancel()
			_, err := r1.lk.DefAt(ctx, "a.go", 1, 1, "")
			clickDone <- err
		}()
		waitFile(t, filepath.Join(r1.dir, "init_held"))
		r2.statusSeq(front.StatusStarting)

		// r1 is released during the start without cancelling its click context.
		r1.h.Release()
		holdsAfterRelease := r2.h.Holds()

		r2.open(r2.abs("b.go"))
		time.Sleep(150 * time.Millisecond)

		_ = os.Remove(filepath.Join(r1.dir, "hold_init"))
		<-clickDone

		if holdsAfterRelease {
			neonWaitLog(r1, "exit", 1)
			t.Fatalf("after r1.Release() during start: r2.h.Holds() was true with nothing coming, r2's open was dropped (DefAt=%d), and gopls exited without loading the worktree (log %q)",
				r2.spy.count(), r2.log())
		}
		r2.statusSeq(front.StatusReady)
	})
}

// BIG (NEW on 73848ce55; answers Open Questions (1) and (2) YES — permanent
// silence): Client.Exited() checks c.procDone instead of c.done. When gopls's
// stdin breaks on a fire-and-forget write (e.g. a server-request reply or
// $/cancelRequest) while stdout remains open, writeLoop calls c.fail(ErrExited)
// (closing c.done and c.stdin, setting c.termErr = ErrExited, and exiting
// writeLoop). The client is permanently dead locally, yet Client.Exited() stays
// false forever, Handle.Holds() stays true forever, and both editors' opens are
// silent for good.
func TestZZTwoEditorsNeonHoldsTrueForeverAfterClientWriteFailure(t *testing.T) {
	r1, r2, _ := neonTwoEditors(t, front.Options{})
	t.Cleanup(func() { _ = os.WriteFile(filepath.Join(r1.dir, "exit_now"), nil, 0o644) })

	// Trigger break_stdin on the initial definition: gopls answers the
	// definition (reaching StatusReady), closes fd 0, sends a
	// workspace/configuration server request, and keeps stdout open.
	if err := os.WriteFile(filepath.Join(r1.dir, "break_stdin"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	r1.open(r1.abs("a.go"))
	r1.statusSeq(front.StatusReady)
	r2.statusSeq(front.StatusReady)
	r1.warmEnded()
	waitFile(t, filepath.Join(r1.dir, "broke_stdin"))

	// Wait until writeLoop has failed the client (c.done closed, termErr == ErrExited).
	cl := r1.h.Gopls()
	if cl == nil {
		t.Fatal("premise: expected r.cl to remain set after fire-and-forget write failure")
	}
	for end := time.Now().Add(5 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		err := cl.DidChangeWatchedFiles(context.Background())
		if errors.Is(err, goplsclient.ErrExited) {
			break
		}
		if time.Now().After(end) {
			t.Fatalf("premise: client did not fail on broken stdin reply (err=%v)", err)
		}
	}

	// Client is permanently dead (ErrExited): Exited() must be true and Holds()
	// must be false so opens can recover instead of being silent for good.
	if !cl.Exited() || r1.h.Holds() || r2.h.Holds() {
		r1.open(r1.abs("b.go"))
		r2.open(r2.abs("b.go"))
		time.Sleep(300 * time.Millisecond)
		t.Fatalf("client failed with ErrExited (writeLoop dead), yet Exited=%v r1.Holds=%v r2.Holds=%v and opens asked nothing (r1 DefAt=%d, r2 DefAt=%d; silent for good)",
			cl.Exited(), r1.h.Holds(), r2.h.Holds(), r1.spy.count(), r2.spy.count())
	}
}

// BIG (fails on both 73848ce55 and 65e3500a0): when editor 1 opens (becoming
// the sole user of f), closes (f.orphan = true), and Idle drops f, forget(r)
// deletes f from fr.folders. Editor 2 then calls its OWN StopNow(): because
// fr.folders[root] is nil, Handle.StopNow() does nothing, leaving editor 2 at
// StatusIdle so its next open starts gopls after its own StopNow.
func TestZZTwoEditorsNeonOwnStopNowAfterOtherClosesAndIdleStillStartsGopls(t *testing.T) {
	r1, r2, _ := neonTwoEditors(t, front.Options{Idle: 200 * time.Millisecond})
	r1.open(r1.abs("a.go"))
	r1.statusSeq(front.StatusReady)
	r2.statusSeq(front.StatusReady)
	r1.warmEnded()
	r2.open(r2.abs("b.go"))
	r2.quiet("r2 open at ready", 0)

	// Editor 1 closes; Idle drops f and forget(r) deletes f from fr.folders.
	r1.end()
	r1.h.Release()
	r2.statusSeq(front.StatusIdle)
	neonWaitLog(r1, "exit", 1)
	neonWaitDeadGopls(t, r2.h)

	// Editor 2 calls its own StopNow.
	r2.h.StopNow()

	// Editor 2 opens b.go after its own StopNow: must NOT start gopls.
	r2.open(r2.abs("b.go"))
	time.Sleep(400 * time.Millisecond)
	if n := r2.count("start"); n != 1 || r2.h.Gopls() != nil {
		t.Fatalf("after r2.StopNow following idle forget, r2 open started gopls: starts=%d (want 1), status=%q, live=%v (log %q)",
			n, r2.h.Status(), r2.h.Gopls() != nil, r2.log())
	}
}

// BIG (fails on both 73848ce55 and 65e3500a0): Handle.SetMode(ModeGopls) only
// inspects f.status when f.in is true; when f.in is false it unconditionally
// pushes StatusStopped with modeStop=true, ignoring f.status == StatusStopped
// (from StopNow) and f.status == StatusMemory (from a memory stop). A second
// editor switching from ModeIndex to ModeGopls after StopNow or a memory stop
// therefore starts gopls on its next open.
func TestZZTwoEditorsNeonSetModeGoplsAfterStopNowOrMemoryStartsGopls(t *testing.T) {
	t.Run("after_stopnow", func(t *testing.T) {
		r1, _, fr := neonTwoEditors(t, front.Options{})
		r2 := neonEditor(t, fr, r1.top, r1.dir, front.ModeIndex)

		r1.open(r1.abs("a.go"))
		r1.statusSeq(front.StatusReady)
		r1.warmEnded()

		r1.h.StopNow()
		r1.statusSeq(front.StatusStopped)
		neonWaitLog(r1, "exit", 1)
		neonWaitDeadGopls(t, r1.h)

		r2.h.SetMode(front.ModeGopls)
		r2.open(r2.abs("b.go"))
		time.Sleep(400 * time.Millisecond)
		if n := r2.count("start"); n != 1 || r2.h.Gopls() != nil {
			t.Fatalf("after r1.StopNow, r2.SetMode(ModeGopls) + open started gopls: starts=%d (want 1), r2.Status=%q, r2.ModeStopped=%v, live=%v (log %q)",
				n, r2.h.Status(), r2.h.ModeStopped(), r2.h.Gopls() != nil, r2.log())
		}
	})

	t.Run("after_memory_stop", func(t *testing.T) {
		if runtime.GOOS != "darwin" {
			t.Skip("the footprint is read on macOS only")
		}
		r1, _, fr := neonTwoEditors(t, front.Options{MemLimit: 1})
		r2 := neonEditor(t, fr, r1.top, r1.dir, front.ModeIndex)

		r1.open(r1.abs("a.go"))
		r1.statusSeq(front.StatusMemory)
		r1.warmEnded()
		neonWaitDeadGopls(t, r1.h)

		r2.h.SetMode(front.ModeGopls)
		r2.open(r2.abs("b.go"))
		time.Sleep(400 * time.Millisecond)
		if n := r2.count("start"); n != 1 || r2.h.Gopls() != nil {
			t.Fatalf("after memory stop, r2.SetMode(ModeGopls) + open started gopls: starts=%d (want 1), r2.Status=%q, r2.ModeStopped=%v, live=%v (log %q)",
				n, r2.h.Status(), r2.h.ModeStopped(), r2.h.Gopls() != nil, r2.log())
		}
	})
}
