package serve

// A person's own open of a Go file starts gopls as a click does (R124) at
// failed, elsewhere and cap too; the front's back-off holds (a crash wait,
// a failed start's wait), and an open never starts after StopNow, a memory
// stop or on a dead front (openFunc's gate). Starts are counted in the
// fake gopls's log, not read from the status.

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"syscall"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/index/lookup"
	"github.com/somefunprojects/kaagaz/index/lookup/lookupwire"
	"github.com/somefunprojects/kaagaz/index/workspace"
	"github.com/somefunprojects/kaagaz/lookup/front"
)

// backoff is the front's failBackoff (3 s), the crash wait after a second
// crash and a failed start's wait.
const backoff = 3 * time.Second

// inWait makes a check only while the wait that began at t lasts by the
// clock; past it (a loaded machine) the check is logged, not failed.
func inWait(t *testing.T, at time.Time, ok bool, f string, a ...any) {
	t.Helper()
	switch {
	case ok:
	case time.Since(at) < backoff:
		t.Errorf(f, a...)
	default:
		t.Logf("past the wait (load), not checked: "+f, a...)
	}
}

// crash kills the gopls holding the click it starts (dir/hold held): a
// crash under a question; it returns once the click has.
func (r *openRigT) crash() {
	r.t.Helper()
	cl := r.h.Gopls()
	if cl == nil || cl.PID() <= 0 {
		r.t.Fatal("no gopls to crash")
	}
	os.Remove(filepath.Join(r.dir, "held"))
	os.WriteFile(filepath.Join(r.dir, "hold"), nil, 0o644)
	done := make(chan struct{})
	go func() {
		defer close(done)
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		_, _ = r.lk.DefAt(ctx, "a.go", 1, 1, "")
	}()
	waitFile(r.t, filepath.Join(r.dir, "held"))
	_ = syscall.Kill(cl.PID(), syscall.SIGKILL)
	r.statusSeq(front.StatusFailed)
	<-done
}

// Two crashes with no answer between: for the crash wait no open starts
// gopls, however many; each asks (the front refuses at once); after the
// wait the next open starts one.
func TestOpenInCrashWaitStartsNoMore(t *testing.T) {
	r := openRig(t, front.ModeGopls, front.Options{}, "")
	r.open(r.abs("a.go"))
	r.statusSeq(front.StatusReady)
	r.warmEnded()
	r.crash()                               // crash 1: the next start is at once
	os.Remove(filepath.Join(r.dir, "held")) // hold stays: the open's own question is held
	r.open(r.abs("b.go"))
	waitFile(t, filepath.Join(r.dir, "held"))
	cl := r.h.Gopls()
	if cl == nil || r.count("start") != 2 {
		t.Fatalf("the open after one crash started no fresh gopls (log %q)", r.log())
	}
	t2 := time.Now() // before crash 2: the wait lasts at least until t2 + 3 s
	_ = syscall.Kill(cl.PID(), syscall.SIGKILL)
	r.statusSeq(front.StatusFailed)
	r.warmEnded()
	t3 := time.Now() // crash 2 heard: the wait ends by t3 + 3 s
	os.Remove(filepath.Join(r.dir, "hold"))

	asked := r.spy.count()
	for i := range 10 {
		r.open(r.abs([]string{"a.go", "b.go"}[i%2]))
		r.warmEnded()
	}
	inWait(t, t2, r.count("start") == 2, "ten opens in the crash wait: %d starts, want 2 (log %q)", r.count("start"), r.log())
	inWait(t, t2, r.spy.count() == asked+10, "ten opens in the crash wait asked %d times, want 10", r.spy.count()-asked)

	time.Sleep(time.Until(t3.Add(backoff + 100*time.Millisecond)))
	r.open(r.abs("a.go"))
	r.statusSeq(front.StatusReady)
	r.warmEnded()
	if n := r.count("start"); n != 3 {
		t.Fatalf("after the crash wait: %d starts, want 3 (log %q)", n, r.log())
	}
}

// A gopls that cannot run (the binary it execs is missing): opens stay
// cheap, at most one failed start per wait; after the wait one more.
func TestOpenMissingGoplsOneStartPerWait(t *testing.T) {
	missing := "#!/bin/sh\necho start >> \"$KGZ_OPEN_DIR/log\"\nexec \"$KGZ_OPEN_DIR/no-such-gopls\"\n"
	r := openRig(t, front.ModeGopls, front.Options{}, missing)
	t1 := time.Now() // before the failed start: its wait lasts at least until t1 + 3 s
	r.open(r.abs("a.go"))
	r.statusSeq(front.StatusFailed)
	r.warmEnded()
	t2 := time.Now() // the failure heard: its wait ends by t2 + 3 s
	for i := range 10 {
		r.open(r.abs([]string{"a.go", "b.go"}[i%2]))
		r.warmEnded()
	}
	inWait(t, t1, r.count("start") == 1, "ten opens after a failed start: %d starts, want 1 (log %q)", r.count("start"), r.log())
	time.Sleep(time.Until(t2.Add(backoff + 100*time.Millisecond)))
	r.open(r.abs("b.go"))
	r.warmEnded()
	if n := r.count("start"); n != 2 {
		t.Fatalf("after the wait: %d starts, want 2 (log %q)", n, r.log())
	}
	if s := r.h.Status(); s != front.StatusFailed {
		t.Fatalf("status %q, want failed", s)
	}

	// No binary at all: the front is off for it (no start is tried); each
	// open asks once and hears so, and no status is told.
	r2 := openRig(t, front.ModeGopls, front.Options{Binary: filepath.Join(t.TempDir(), "gopls")}, "")
	for i := range 10 {
		r2.open(r2.abs([]string{"a.go", "b.go"}[i%2]))
		r2.warmEnded()
	}
	if n, s := len(r2.statuses), r2.h.Status(); n != 0 || s != "" {
		t.Fatalf("no binary: %d statuses told, status %q; want none", n, s)
	}
}

// After StopNow, after a memory stop, and on a dead front, an open starts
// nothing and asks nothing.
func TestOpenStartsNothingAfterStopMemoryOrDeath(t *testing.T) {
	t.Run("stop now", func(t *testing.T) {
		r := openRig(t, front.ModeGopls, front.Options{}, "")
		r.open(r.abs("a.go"))
		r.statusSeq(front.StatusReady)
		r.warmEnded()
		r.h.StopNow()
		r.statusSeq(front.StatusStopped)
		r.open(r.abs("b.go"))
		r.quiet("an open after stop now", 1)
		if n := r.count("start"); n != 1 {
			t.Fatalf("%d starts, want 1 (log %q)", n, r.log())
		}
	})
	t.Run("memory", func(t *testing.T) {
		if runtime.GOOS != "darwin" {
			t.Skip("the footprint is read on macOS only")
		}
		r := openRig(t, front.ModeGopls, front.Options{MemLimit: 1}, "")
		r.open(r.abs("a.go"))
		r.statusSeq(front.StatusMemory)
		r.warmEnded()
		r.open(r.abs("b.go"))
		r.quiet("an open after a memory stop", 1)
		if n := r.count("start"); n != 1 {
			t.Fatalf("%d starts, want 1 (log %q)", n, r.log())
		}
	})
	t.Run("dead", func(t *testing.T) {
		r := openRig(t, front.ModeGopls, front.Options{}, "")
		r.open(r.abs("a.go"))
		r.statusSeq(front.StatusReady)
		r.warmEnded()
		close(r.statuses) // the next status told panics in the front's goroutine: the front dies (R100)
		r.h.StopNow()
		for end := time.Now().Add(15 * time.Second); r.h.Status() != front.StatusDead; time.Sleep(5 * time.Millisecond) {
			if time.Now().After(end) {
				t.Fatalf("no dead front: status %q", r.h.Status())
			}
		}
		r.open(r.abs("b.go"))
		r.quiet("an open on a dead front", 1)
		if n := r.count("start"); n != 1 {
			t.Fatalf("%d starts, want 1 (log %q)", n, r.log())
		}
	})
}

// While another window holds the repo's gopls, an open here hears
// elsewhere again and starts no process.
func TestOpenElsewhereWhileHeldStartsNothing(t *testing.T) {
	lockDir := t.TempDir()
	r := openRig(t, front.ModeGopls, front.Options{LockDir: lockDir}, "")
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
	r.open(r.abs("a.go"))
	r.statusSeq(front.StatusElsewhere)
	r.warmEnded()
	r.open(r.abs("b.go")) // at elsewhere: asks, as a click does
	r.warmEnded()
	if n := r.count("start"); n != 1 || r.h.Gopls() != nil || r.h.Status() != front.StatusElsewhere {
		t.Fatalf("an open while the other window holds gopls: %d starts (want the other's 1), status %q", n, r.h.Status())
	}
}

// Four repositories at cap 3: the fourth's first open meets the cap and
// asks the least recently asked gopls to stop; its second open starts its
// own. Repo 0 is asked again after repo 1, so repo 1 is the one that goes.
func TestOpenAtCapStartsAndTheLeastAskedGoes(t *testing.T) {
	lockDir, binDir := t.TempDir(), t.TempDir()
	bin := filepath.Join(binDir, "gopls")
	if err := os.WriteFile(bin, []byte(openGopls), 0o755); err != nil {
		t.Fatal(err)
	}
	fr := front.New(front.Options{Binary: bin, LockDir: lockDir, Owner: "test", Cap: 3, Idle: time.Minute,
		Env: append(os.Environ(), "KGZ_OPEN_DIR="+binDir)})
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = fr.Shutdown(ctx)
	})
	life, end := context.WithCancel(context.Background())
	t.Cleanup(end)
	rs := make([]*openRigT, 4)
	for i := range rs {
		r := &openRigT{t: t, top: gwr3Repo(t, openFiles), dir: binDir, statuses: make(chan front.Status, 64), life: life}
		ws, err := workspace.Open(context.Background(), r.top)
		if err != nil {
			t.Fatal(err)
		}
		r.h = fr.Handle(ws.ID().Root, front.ModeGopls, func(s front.Status) { r.statuses <- s })
		t.Cleanup(r.h.Release)
		r.lk = lookupwire.NewFedTracked(offGate{lookup.New(ws, r.h), r.h}, &lookupwire.FedTracker{}, nil)
		r.spy = &defSpy{Lookups: r.lk, ended: make(chan error, 16)}
		r.open = openFunc(r.spy, r.h, r.top, life)
		rs[i] = r
	}
	for _, r := range rs[:3] {
		r.open(r.abs("a.go"))
		r.statusSeq(front.StatusReady)
		r.warmEnded()
		time.Sleep(30 * time.Millisecond) // the locks' times apart
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	_, err := rs[0].lk.DefAt(ctx, "a.go", 1, 1, "") // repo 0 asked last but one: repo 1 is the least recently asked
	cancel()
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(30 * time.Millisecond)
	live := func() int {
		n := 0
		ps, _ := filepath.Glob(filepath.Join(lockDir, "lookup-*.lock"))
		for _, p := range ps {
			if f, err := os.Open(p); err == nil {
				if syscall.Flock(int(f.Fd()), syscall.LOCK_SH|syscall.LOCK_NB) != nil {
					n++
				}
				f.Close()
			}
		}
		return n
	}

	rs[3].open(rs[3].abs("a.go")) // the first open meets the cap
	rs[3].statusSeq(front.StatusCap)
	rs[3].warmEnded()
	rs[1].statusSeq(front.StatusCap)
	for end := time.Now().Add(15 * time.Second); live() != 2; time.Sleep(5 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("%d gopls locks held, want 2 after repo 1's stop", live())
		}
	}
	if s0, s2 := rs[0].h.Status(), rs[2].h.Status(); s0 != front.StatusReady || s2 != front.StatusReady {
		t.Fatalf("repos 0 and 2: %q %q, want ready (repo 1 is the least recently asked)", s0, s2)
	}

	rs[3].open(rs[3].abs("b.go")) // the second open finishes what the first began
	rs[3].statusSeq(front.StatusReady)
	rs[3].warmEnded()
	if n := rs[3].count("start"); n != 4 || rs[3].h.Gopls() == nil {
		t.Fatalf("%d starts, want 4 (log %q)", n, rs[3].log())
	}
	if s := rs[1].h.Status(); s != front.StatusCap {
		t.Fatalf("repo 1: %q, want stopped: cap", s)
	}
}
