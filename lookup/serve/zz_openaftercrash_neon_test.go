package serve

// Reviewer tests (Neon, t3/open-after-crash b40314569): failing tests only.
// Attacks R124's widened openFunc gate (serve.go) against StopNow, memory
// stops, ModeStopped, two editors on one worktree, and a dead front.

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

// neonInitHoldGopls is initHoldGopls that also logs "exit" when the LSP exit
// notification ends it, so tests can wait deterministically for reap.
const neonInitHoldGopls = `#!/bin/sh
exec python3 -c '
import sys, json, time, os
d = sys.argv[1]
def log(s):
    with open(os.path.join(d, "log"), "a") as f:
        f.write(s + "\n")
def read_msg():
    n = 0
    while True:
        line = sys.stdin.buffer.readline()
        if not line:
            return None
        s = line.strip()
        if not s:
            break
        if s.lower().startswith(b"content-length:"):
            n = int(s.split(b":", 1)[1].strip())
    return json.loads(sys.stdin.buffer.read(n))
def send(obj):
    raw = json.dumps(obj).encode()
    sys.stdout.buffer.write(b"Content-Length: %d\r\n\r\n" % len(raw) + raw)
    sys.stdout.buffer.flush()
log("start")
while True:
    msg = read_msg()
    if msg is None:
        break
    m = msg.get("method", "")
    if m == "initialize":
        if os.path.exists(os.path.join(d, "hold_init")):
            open(os.path.join(d, "init_held"), "w").close()
            while os.path.exists(os.path.join(d, "hold_init")):
                time.sleep(0.01)
        send({"jsonrpc": "2.0", "id": msg["id"], "result": {"capabilities": {}}})
    elif m == "textDocument/definition":
        p = msg["params"]
        log("def %d:%d %s" % (p["position"]["line"], p["position"]["character"], os.path.basename(p["textDocument"]["uri"])))
        send({"jsonrpc": "2.0", "id": msg["id"], "result": []})
    elif m == "shutdown":
        send({"jsonrpc": "2.0", "id": msg["id"], "result": None})
    elif m == "exit":
        log("exit")
        break
    elif "id" in msg:
        send({"jsonrpc": "2.0", "id": msg["id"], "result": None})
' "$KGZ_OPEN_DIR"
`

// neonCrash kills the gopls holding the click it starts (dir/hold held) so
// this test file compiles on both t3/open-after-crash and editor a0a50f895.
func neonCrash(r *openRigT) {
	r.t.Helper()
	cl := r.h.Gopls()
	if cl == nil || cl.PID() <= 0 {
		r.t.Fatal("no gopls to crash")
	}
	_ = os.Remove(filepath.Join(r.dir, "held"))
	if err := os.WriteFile(filepath.Join(r.dir, "hold"), nil, 0o644); err != nil {
		r.t.Fatal(err)
	}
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

// BIG (new on b40314569; passes on editor a0a50f895): when gopls is already
// down with StatusFailed, StatusCap, or StatusElsewhere (r.cl == nil, r.up == nil),
// Handle.StopNow returns early from stopRepo without pushing StatusStopped.
// Because b40314569's openFunc gate now starts gopls on failed/cap/elsewhere,
// the person's next open of a .go file starts gopls after the host's StopNow.
func TestZZOpenAfterCrashNeonStopNowAfterFailedCapOrElsewhereStillStartsGopls(t *testing.T) {
	t.Run("failed", func(t *testing.T) {
		r := openRig(t, front.ModeGopls, front.Options{}, "")
		r.open(r.abs("a.go"))
		r.statusSeq(front.StatusReady)
		r.warmEnded()
		neonCrash(r) // crash 1: StatusFailed, r.cl == nil, crashWait == 0
		_ = os.Remove(filepath.Join(r.dir, "hold"))

		// Host explicitly calls StopNow while status is failed.
		r.h.StopNow()

		// Person opens b.go after StopNow: must NOT start gopls.
		r.open(r.abs("b.go"))
		time.Sleep(400 * time.Millisecond)
		if n := r.count("start"); n != 1 || r.h.Gopls() != nil || r.spy.count() != 1 {
			t.Fatalf("after StopNow at StatusFailed, open started gopls: starts=%d (want 1), DefAt=%d (want 1), status=%q, live=%v (log %q)",
				n, r.spy.count(), r.h.Status(), r.h.Gopls() != nil, r.log())
		}
	})

	t.Run("cap", func(t *testing.T) {
		lockDir, binDir := t.TempDir(), t.TempDir()
		bin := filepath.Join(binDir, "gopls")
		if err := os.WriteFile(bin, []byte(openGopls), 0o755); err != nil {
			t.Fatal(err)
		}
		fr := front.New(front.Options{
			Binary:  bin,
			LockDir: lockDir,
			Owner:   "test",
			Cap:     3,
			Idle:    time.Minute,
			Env:     append(os.Environ(), "KGZ_OPEN_DIR="+binDir),
		})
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
			time.Sleep(30 * time.Millisecond)
		}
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
		// Repo 3 meets the cap -> StatusCap, evicts repo 0.
		rs[3].open(rs[3].abs("a.go"))
		rs[3].statusSeq(front.StatusCap)
		rs[3].warmEnded()
		rs[0].statusSeq(front.StatusCap)
		for endWait := time.Now().Add(15 * time.Second); live() != 2; time.Sleep(5 * time.Millisecond) {
			if time.Now().After(endWait) {
				t.Fatalf("evicted repo 0 did not release its lock: live=%d", live())
			}
		}
		// Host explicitly calls StopNow on repo 3 while it is at StatusCap.
		rs[3].h.StopNow()

		// Person opens b.go in repo 3 after StopNow: must NOT start gopls.
		rs[3].open(rs[3].abs("b.go"))
		time.Sleep(400 * time.Millisecond)
		if n := rs[3].count("start"); n != 3 || rs[3].h.Gopls() != nil || rs[3].spy.count() != 1 {
			t.Fatalf("after StopNow at StatusCap, open started gopls: starts=%d (want 3), DefAt=%d (want 1), status=%q, live=%v (log %q)",
				n, rs[3].spy.count(), rs[3].h.Status(), rs[3].h.Gopls() != nil, rs[3].log())
		}
	})

	t.Run("elsewhere", func(t *testing.T) {
		lockDir := t.TempDir()
		r := openRig(t, front.ModeGopls, front.Options{LockDir: lockDir}, "")
		other := front.New(front.Options{
			LockDir: lockDir,
			Binary:  filepath.Join(r.dir, "gopls"),
			Env:     append(os.Environ(), "KGZ_OPEN_DIR="+r.dir),
		})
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
			t.Fatalf("other window's gopls did not start: %v", err)
		}

		r.open(r.abs("a.go"))
		r.statusSeq(front.StatusElsewhere)
		r.warmEnded()

		// Host explicitly calls StopNow on this editor while status is elsewhere.
		r.h.StopNow()
		// Other window closes, freeing the lock.
		sctx, scancel := context.WithTimeout(context.Background(), 10*time.Second)
		_ = other.Shutdown(sctx)
		scancel()

		// Person opens b.go after StopNow: must NOT start gopls.
		r.open(r.abs("b.go"))
		time.Sleep(400 * time.Millisecond)
		if n := r.count("start"); n != 1 || r.h.Gopls() != nil || r.spy.count() != 1 {
			t.Fatalf("after StopNow at StatusElsewhere, open started gopls: starts=%d (want 1), DefAt=%d (want 1), status=%q, live=%v (log %q)",
				n, r.spy.count(), r.h.Status(), r.h.Gopls() != nil, r.log())
		}
	})
}

// BIG (fails on both b40314569 and editor a0a50f895): same mechanism at
// StatusIdle — Handle.StopNow leaves status at StatusIdle, so the next open
// starts gopls after StopNow.
func TestZZOpenAfterCrashNeonStopNowAfterIdleStillStartsGopls(t *testing.T) {
	r := openRig(t, front.ModeGopls, front.Options{Idle: 200 * time.Millisecond}, "")
	r.open(r.abs("a.go"))
	r.statusSeq(front.StatusReady)
	r.warmEnded()
	r.statusSeq(front.StatusIdle)

	r.h.StopNow()

	r.open(r.abs("b.go"))
	time.Sleep(400 * time.Millisecond)
	if n := r.count("start"); n != 1 || r.h.Gopls() != nil || r.spy.count() != 1 {
		t.Fatalf("after StopNow at StatusIdle, open started gopls: starts=%d (want 1), DefAt=%d (want 1), status=%q, live=%v (log %q)",
			n, r.spy.count(), r.h.Status(), r.h.Gopls() != nil, r.log())
	}
}

// BIG (Attack 1 — TOCTOU race between openFunc's status read and l.DefAt
// entering Front.queryFor): StopNow lands while the open's goroutine is in
// inside() / ws.Refresh() (simulated deterministically with gateDefSpy).
// queryFor then reads the post-StopNow stopGen and starts gopls even though
// h.Status() is already StatusStopped with !h.ModeStopped().
//   - from_failed: new on b40314569 (passes on editor a0a50f895).
//   - from_mode_stopped: fails on both b40314569 and editor a0a50f895.
func TestZZOpenAfterCrashNeonOpenRacingStopNowStartsGopls(t *testing.T) {
	t.Run("from_failed", func(t *testing.T) {
		r := openRig(t, front.ModeGopls, front.Options{}, "")
		r.open(r.abs("a.go"))
		r.statusSeq(front.StatusReady)
		r.warmEnded()
		neonCrash(r) // crash 1: StatusFailed, starts == 1
		_ = os.Remove(filepath.Join(r.dir, "hold"))

		gate := &gateDefSpy{
			Lookups: r.lk,
			entered: make(chan struct{}),
			release: make(chan struct{}),
			ended:   make(chan error, 4),
		}
		open := openFunc(gate, r.h, r.top, r.life)
		open(r.abs("b.go"))
		select {
		case <-gate.entered:
		case <-time.After(300 * time.Millisecond):
			return // skipped at StatusFailed (e.g. editor a0a50f895): no start
		}

		// Before the open's DefAt enters queryFor, a click starts gopls and the
		// host stops it with StopNow (status becomes StatusStopped, !ModeStopped).
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		_, err := r.lk.DefAt(ctx, "a.go", 1, 1, "")
		cancel()
		if err != nil {
			t.Fatal(err)
		}
		r.statusSeq(front.StatusReady)
		r.h.StopNow()
		r.statusSeq(front.StatusStopped)
		for endWait := time.Now().Add(15 * time.Second); r.h.Gopls() != nil; time.Sleep(5 * time.Millisecond) {
			if time.Now().After(endWait) {
				t.Fatal("gopls did not stop after StopNow")
			}
		}

		// Now the in-flight open resumes and enters DefAt -> queryFor.
		close(gate.release)
		select {
		case <-gate.ended:
		case <-time.After(15 * time.Second):
			t.Fatal("gated open did not finish")
		}

		if n := r.count("start"); n != 2 || r.h.Gopls() != nil {
			t.Fatalf("open racing StopNow from StatusFailed started gopls: starts=%d (want 2), status=%q, live=%v",
				n, r.h.Status(), r.h.Gopls() != nil)
		}
	})

	t.Run("from_mode_stopped", func(t *testing.T) {
		r := openRig(t, front.ModeIndex, front.Options{}, "")
		r.h.SetMode(front.ModeGopls)
		if r.h.Status() != front.StatusStopped || !r.h.ModeStopped() {
			t.Fatalf("premise: status=%q ModeStopped=%v", r.h.Status(), r.h.ModeStopped())
		}

		gate := &gateDefSpy{
			Lookups: r.lk,
			entered: make(chan struct{}),
			release: make(chan struct{}),
			ended:   make(chan error, 4),
		}
		open := openFunc(gate, r.h, r.top, r.life)
		open(r.abs("a.go"))
		select {
		case <-gate.entered:
		case <-time.After(5 * time.Second):
			t.Fatal("open at ModeStopped did not reach gate")
		}

		// Host calls StopNow after openFunc read StatusStopped/ModeStopped.
		r.h.StopNow()
		if r.h.ModeStopped() {
			t.Fatalf("premise: ModeStopped stayed true after StopNow")
		}

		close(gate.release)
		select {
		case <-gate.ended:
		case <-time.After(15 * time.Second):
			t.Fatal("gated open did not finish")
		}

		if n := r.count("start"); n != 0 || r.h.Gopls() != nil {
			t.Fatalf("open racing StopNow from ModeStopped started gopls: starts=%d (want 0), status=%q, live=%v",
				n, r.h.Status(), r.h.Gopls() != nil)
		}
	})
}

// BIG (Attack 2 — open racing a memory stop, and a second editor created on
// the same worktree after a memory stop):
//   - from_failed: open passes gate at StatusFailed, paused before DefAt; a
//     click starts gopls and MemLimit stops it (StatusMemory); open resumes
//     and starts a fresh gopls (which becomes memExempt). New on b40314569
//     (passes on editor a0a50f895).
//   - new_handle_after_memory_stop: no race needed; after h1 gets StatusMemory,
//     a new handle h2 on the same worktree reads h2.Status() == "" and its open
//     immediately starts gopls after the memory stop. Fails on both b40314569
//     and editor a0a50f895.
func TestZZOpenAfterCrashNeonOpenRacingMemoryStopStartsGopls(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("the footprint is read on macOS only")
	}

	t.Run("from_failed", func(t *testing.T) {
		r := openRig(t, front.ModeGopls, front.Options{MemLimit: 1}, "")
		// Hold the first open's definition so inflight > 0 prevents the ticker
		// from memory-stopping gopls before we SIGKILL it (crash 1).
		if err := os.WriteFile(filepath.Join(r.dir, "hold"), nil, 0o644); err != nil {
			t.Fatal(err)
		}
		r.open(r.abs("a.go"))
		waitFile(t, filepath.Join(r.dir, "held"))
		cl := r.h.Gopls()
		if cl == nil || cl.PID() <= 0 {
			t.Fatal("no gopls to crash")
		}
		_ = syscall.Kill(cl.PID(), syscall.SIGKILL)
		r.statusSeq(front.StatusFailed)
		_ = r.warmEnded()
		_ = os.Remove(filepath.Join(r.dir, "hold"))
		_ = os.Remove(filepath.Join(r.dir, "held"))

		gate := &gateDefSpy{
			Lookups: r.lk,
			entered: make(chan struct{}),
			release: make(chan struct{}),
			ended:   make(chan error, 4),
		}
		open := openFunc(gate, r.h, r.top, r.life)
		open(r.abs("b.go"))
		select {
		case <-gate.entered:
		case <-time.After(300 * time.Millisecond):
			return // skipped at StatusFailed (e.g. editor a0a50f895): no start
		}

		// Click starts gopls #2, then MemLimit: 1 stops it with StatusMemory.
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		_, err := r.lk.DefAt(ctx, "a.go", 1, 1, "")
		cancel()
		if err != nil {
			t.Fatal(err)
		}
		r.statusSeq(front.StatusMemory)
		for endWait := time.Now().Add(15 * time.Second); r.h.Gopls() != nil; time.Sleep(5 * time.Millisecond) {
			if time.Now().After(endWait) {
				t.Fatal("gopls did not stop after StatusMemory")
			}
		}

		// Now the in-flight open resumes after StatusMemory.
		close(gate.release)
		select {
		case <-gate.ended:
		case <-time.After(15 * time.Second):
			t.Fatal("gated open did not finish")
		}

		if n := r.count("start"); n != 2 || r.h.Gopls() != nil {
			t.Fatalf("open racing StatusMemory from StatusFailed started gopls: starts=%d (want 2), status=%q, live=%v",
				n, r.h.Status(), r.h.Gopls() != nil)
		}
	})

	t.Run("new_handle_after_memory_stop", func(t *testing.T) {
		top := gwr3Repo(t, openFiles)
		dir := t.TempDir()
		bin := filepath.Join(dir, "gopls")
		if err := os.WriteFile(bin, []byte(openGopls), 0o755); err != nil {
			t.Fatal(err)
		}
		ws, err := workspace.Open(context.Background(), top)
		if err != nil {
			t.Fatal(err)
		}
		fr := front.New(front.Options{
			Binary:   bin,
			MemLimit: 1,
			Env:      append(os.Environ(), "KGZ_OPEN_DIR="+dir),
		})
		t.Cleanup(func() {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			_ = fr.Shutdown(ctx)
		})
		st1 := make(chan front.Status, 64)
		h1 := fr.Handle(ws.ID().Root, front.ModeGopls, func(s front.Status) { st1 <- s })
		t.Cleanup(h1.Release)
		lk1 := lookupwire.NewFedTracked(offGate{lookup.New(ws, h1), h1}, &lookupwire.FedTracker{}, nil)
		spy1 := &defSpy{Lookups: lk1, ended: make(chan error, 8)}
		life, end := context.WithCancel(context.Background())
		t.Cleanup(end)
		r1 := &openRigT{t: t, top: top, dir: dir, h: h1, lk: lk1, spy: spy1, statuses: st1, life: life}
		r1.open = openFunc(spy1, h1, top, life)

		r1.open(r1.abs("a.go"))
		r1.statusSeq(front.StatusMemory)
		r1.warmEnded()
		for endWait := time.Now().Add(15 * time.Second); h1.Gopls() != nil; time.Sleep(5 * time.Millisecond) {
			if time.Now().After(endWait) {
				t.Fatal("gopls did not stop after StatusMemory")
			}
		}

		// A second editor opens on the same worktree after the memory stop.
		h2 := fr.Handle(ws.ID().Root, front.ModeGopls, nil)
		t.Cleanup(h2.Release)
		lk2 := lookupwire.NewFedTracked(offGate{lookup.New(ws, h2), h2}, &lookupwire.FedTracker{}, nil)
		spy2 := &defSpy{Lookups: lk2, ended: make(chan error, 8)}
		open2 := openFunc(spy2, h2, top, life)

		open2(filepath.Join(top, "b.go"))
		time.Sleep(300 * time.Millisecond)
		if n := r1.count("start"); n != 1 || h2.Gopls() != nil {
			t.Fatalf("new handle on same worktree after StatusMemory started gopls on open: starts=%d (want 1), h1.Status=%q, h2.Status=%q, live=%v",
				n, h1.Status(), h2.Status(), h2.Gopls() != nil)
		}
	})
}

// BIG (Attack 3 — ModeStopped + other editor's StopNow when r.cl == nil;
// fails on both b40314569 and editor a0a50f895): h2 returns to ModeGopls
// (ModeStopped == true) while no gopls runs (e.g. after h1 crashed). h1 then
// calls StopNow; stopRepo returns early on r.cl == nil without telling h2, so
// h2.ModeStopped() stays true and h2's next open starts gopls after StopNow.
func TestZZOpenAfterCrashNeonOtherEditorStopNowLeavesModeStoppedAndStartsGopls(t *testing.T) {
	top := gwr3Repo(t, openFiles)
	dir := t.TempDir()
	bin := filepath.Join(dir, "gopls")
	if err := os.WriteFile(bin, []byte(openGopls), 0o755); err != nil {
		t.Fatal(err)
	}
	ws, err := workspace.Open(context.Background(), top)
	if err != nil {
		t.Fatal(err)
	}
	fr := front.New(front.Options{Binary: bin, Env: append(os.Environ(), "KGZ_OPEN_DIR="+dir)})
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = fr.Shutdown(ctx)
	})
	st1 := make(chan front.Status, 64)
	h1 := fr.Handle(ws.ID().Root, front.ModeGopls, func(s front.Status) { st1 <- s })
	h2 := fr.Handle(ws.ID().Root, front.ModeIndex, nil)
	t.Cleanup(h1.Release)
	t.Cleanup(h2.Release)
	lk1 := lookupwire.NewFedTracked(offGate{lookup.New(ws, h1), h1}, &lookupwire.FedTracker{}, nil)
	lk2 := lookupwire.NewFedTracked(offGate{lookup.New(ws, h2), h2}, &lookupwire.FedTracker{}, nil)
	spy1 := &defSpy{Lookups: lk1, ended: make(chan error, 8)}
	spy2 := &defSpy{Lookups: lk2, ended: make(chan error, 8)}
	life, end := context.WithCancel(context.Background())
	t.Cleanup(end)
	r1 := &openRigT{t: t, top: top, dir: dir, h: h1, lk: lk1, spy: spy1, statuses: st1, life: life}
	r1.open = openFunc(spy1, h1, top, life)
	open2 := openFunc(spy2, h2, top, life)

	r1.open(r1.abs("a.go"))
	r1.statusSeq(front.StatusReady)
	r1.warmEnded()
	neonCrash(r1) // r.cl == nil, f.in == false
	_ = os.Remove(filepath.Join(dir, "hold"))

	h2.SetMode(front.ModeGopls)
	if !h2.ModeStopped() {
		t.Fatalf("premise: h2.ModeStopped=%v status=%q", h2.ModeStopped(), h2.Status())
	}

	// h1 explicitly stops the repo's lookups.
	h1.StopNow()

	// h2 opens b.go after h1.StopNow: must NOT start gopls.
	open2(filepath.Join(top, "b.go"))
	time.Sleep(300 * time.Millisecond)
	if n := r1.count("start"); n != 1 || h2.Gopls() != nil {
		t.Fatalf("after h1.StopNow (with r.cl==nil), h2 open started gopls: starts=%d (want 1), h2.ModeStopped=%v, h2.Status=%q",
			n, h2.ModeStopped(), h2.Status())
	}
}

// BIG (Attacks 4 & 5 — two editors on one worktree; fails on both b40314569
// and editor a0a50f895):
//   - close_during_starting_sticks_other_at_starting: h1 starts gopls
//     (StatusStarting pushed to both h1 and h2), then h1 closes before
//     initialize finishes; start() stops the orphan gopls, but tell() skips
//     the folder because !f.in && f.inflight == 0, leaving h2 permanently
//     stuck at StatusStarting with no gopls running so h2's opens never start it.
//   - other_leaves_gopls_mode_sticks_remaining_at_stopped: h1 reaches
//     StatusReady (h2 never queried, so f.users == 1), then h1 switches to
//     ModeIndex; dropOrphan stops gopls and pushes StatusStopped (!ModeStopped)
//     to h2 even though nobody called StopNow, so h2's opens never start gopls.
func TestZZOpenAfterCrashNeonTwoEditorsStuckAfterOtherClosesOrLeavesGopls(t *testing.T) {
	t.Run("close_during_starting_sticks_other_at_starting", func(t *testing.T) {
		top := gwr3Repo(t, openFiles)
		dir := t.TempDir()
		bin := filepath.Join(dir, "gopls")
		if err := os.WriteFile(bin, []byte(neonInitHoldGopls), 0o755); err != nil {
			t.Fatal(err)
		}
		holdInit := filepath.Join(dir, "hold_init")
		if err := os.WriteFile(holdInit, nil, 0o644); err != nil {
			t.Fatal(err)
		}
		ws, err := workspace.Open(context.Background(), top)
		if err != nil {
			t.Fatal(err)
		}
		fr := front.New(front.Options{Binary: bin, Env: append(os.Environ(), "KGZ_OPEN_DIR="+dir)})
		t.Cleanup(func() {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			_ = fr.Shutdown(ctx)
		})
		h1 := fr.Handle(ws.ID().Root, front.ModeGopls, nil)
		h2 := fr.Handle(ws.ID().Root, front.ModeGopls, nil)
		t.Cleanup(h1.Release)
		t.Cleanup(h2.Release)
		lk1 := lookupwire.NewFedTracked(offGate{lookup.New(ws, h1), h1}, &lookupwire.FedTracker{}, nil)
		lk2 := lookupwire.NewFedTracked(offGate{lookup.New(ws, h2), h2}, &lookupwire.FedTracker{}, nil)
		spy1 := &defSpy{Lookups: lk1, ended: make(chan error, 8)}
		spy2 := &defSpy{Lookups: lk2, ended: make(chan error, 8)}
		life1, end1 := context.WithCancel(context.Background())
		life2, end2 := context.WithCancel(context.Background())
		t.Cleanup(end1)
		t.Cleanup(end2)
		open1 := openFunc(spy1, h1, top, life1)
		open2 := openFunc(spy2, h2, top, life2)
		rig := &openRigT{t: t, top: top, dir: dir}

		open1(filepath.Join(top, "a.go"))
		waitFile(t, filepath.Join(dir, "init_held"))
		if h2.Status() != front.StatusStarting {
			t.Fatalf("premise: h2.Status=%q, want starting", h2.Status())
		}

		// Editor 1 closes while gopls is still starting.
		end1()
		h1.Release()
		<-spy1.ended

		// Release initialize: start() sees no users left and stops the orphan gopls.
		_ = os.Remove(holdInit)
		for endWait := time.Now().Add(15 * time.Second); rig.count("exit") < 1; time.Sleep(10 * time.Millisecond) {
			if time.Now().After(endWait) {
				t.Fatalf("orphan gopls did not exit after h1 closed (log %q)", rig.log())
			}
		}

		// Editor 2 is still alive in ModeGopls with no gopls running; its open must start gopls.
		open2(filepath.Join(top, "b.go"))
		for endWait := time.Now().Add(3 * time.Second); rig.count("start") < 2; time.Sleep(10 * time.Millisecond) {
			if time.Now().After(endWait) {
				t.Fatalf("h2 open never started gopls after h1 closed during start: starts=%d, h2.Status=%q, live=%v",
					rig.count("start"), h2.Status(), h2.Gopls() != nil)
			}
		}
	})

	t.Run("other_leaves_gopls_mode_sticks_remaining_at_stopped", func(t *testing.T) {
		top := gwr3Repo(t, openFiles)
		dir := t.TempDir()
		bin := filepath.Join(dir, "gopls")
		if err := os.WriteFile(bin, []byte(openGopls), 0o755); err != nil {
			t.Fatal(err)
		}
		ws, err := workspace.Open(context.Background(), top)
		if err != nil {
			t.Fatal(err)
		}
		fr := front.New(front.Options{Binary: bin, Env: append(os.Environ(), "KGZ_OPEN_DIR="+dir)})
		t.Cleanup(func() {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			_ = fr.Shutdown(ctx)
		})
		st1 := make(chan front.Status, 64)
		st2 := make(chan front.Status, 64)
		h1 := fr.Handle(ws.ID().Root, front.ModeGopls, func(s front.Status) { st1 <- s })
		h2 := fr.Handle(ws.ID().Root, front.ModeGopls, func(s front.Status) { st2 <- s })
		t.Cleanup(h1.Release)
		t.Cleanup(h2.Release)
		lk1 := lookupwire.NewFedTracked(offGate{lookup.New(ws, h1), h1}, &lookupwire.FedTracker{}, nil)
		lk2 := lookupwire.NewFedTracked(offGate{lookup.New(ws, h2), h2}, &lookupwire.FedTracker{}, nil)
		spy1 := &defSpy{Lookups: lk1, ended: make(chan error, 8)}
		spy2 := &defSpy{Lookups: lk2, ended: make(chan error, 8)}
		life, end := context.WithCancel(context.Background())
		t.Cleanup(end)
		r1 := &openRigT{t: t, top: top, dir: dir, h: h1, lk: lk1, spy: spy1, statuses: st1, life: life}
		r2 := &openRigT{t: t, top: top, dir: dir, h: h2, lk: lk2, spy: spy2, statuses: st2, life: life}
		r1.open = openFunc(spy1, h1, top, life)
		r2.open = openFunc(spy2, h2, top, life)

		r1.open(r1.abs("a.go"))
		r1.statusSeq(front.StatusReady)
		r2.statusSeq(front.StatusReady)
		r1.warmEnded()

		// h2 opens while ready (skipped, so h2 never queried and f.users stays 1).
		r2.open(r2.abs("b.go"))
		r2.quiet("h2 open while ready", 0)

		// h1 switches to ModeIndex (nobody called StopNow!).
		h1.SetMode(front.ModeIndex)
		r2.statusSeq(front.StatusStopped)
		for endWait := time.Now().Add(15 * time.Second); h2.Gopls() != nil; time.Sleep(5 * time.Millisecond) {
			if time.Now().After(endWait) {
				t.Fatal("gopls did not stop after h1 left gopls mode")
			}
		}

		// h2 is still in ModeGopls and nobody called StopNow: its next open must start gopls.
		r2.open(r2.abs("b.go"))
		for endWait := time.Now().Add(3 * time.Second); r2.count("start") < 2; time.Sleep(10 * time.Millisecond) {
			if time.Now().After(endWait) {
				t.Fatalf("h2 open never started gopls after h1 switched to ModeIndex: starts=%d, h2.Status=%q, h2.ModeStopped=%v",
					r2.count("start"), h2.Status(), h2.ModeStopped())
			}
		}
	})
}

// SMALL (Attack 10 — dead front; fails on both b40314569 and editor a0a50f895):
// SetMode(ModeGopls) on a dead front overwrites StatusDead with StatusStopped
// (ModeStopped == true), so subsequent opens pass openFunc's gate and call
// DefAt (running a workspace walk) on a dead front instead of skipping.
// No gopls starts because Front.usable() refuses with ErrDead.
func TestZZOpenAfterCrashNeonSetModeOnDeadFrontClearsStatusDead(t *testing.T) {
	r := openRig(t, front.ModeGopls, front.Options{}, "")
	r.open(r.abs("a.go"))
	r.statusSeq(front.StatusReady)
	r.warmEnded()
	close(r.statuses) // next push panics in handle's send goroutine -> front dies (R100)
	r.h.StopNow()
	for endWait := time.Now().Add(15 * time.Second); r.h.Status() != front.StatusDead; time.Sleep(5 * time.Millisecond) {
		if time.Now().After(endWait) {
			t.Fatalf("no dead front: status %q", r.h.Status())
		}
	}

	r.h.SetMode(front.ModeIndex)
	r.h.SetMode(front.ModeGopls)

	r.open(r.abs("b.go"))
	r.quiet("open on a dead front after SetMode", 1)
	if r.h.Status() != front.StatusDead {
		t.Fatalf("dead front status overwritten by SetMode: got %q, want %q", r.h.Status(), front.StatusDead)
	}
}
