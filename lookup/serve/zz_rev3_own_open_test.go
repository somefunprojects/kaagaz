package serve

import (
	"context"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/index/lookup"
	"github.com/somefunprojects/kaagaz/index/lookup/lookupwire"
	"github.com/somefunprojects/kaagaz/index/workspace"
	"github.com/somefunprojects/kaagaz/lookup/front"
	"github.com/somefunprojects/kaagaz/ui"
)

// initHoldGopls is openGopls that blocks initialize while dir/hold_init exists
// (creating dir/init_held once inside initialize) so tests can hold a start in
// StatusStarting (f.in == false) deterministically.
const initHoldGopls = `#!/bin/sh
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
        break
    elif "id" in msg:
        send({"jsonrpc": "2.0", "id": msg["id"], "result": None})
' "$KGZ_OPEN_DIR"
`

// Attack 1 (BIG): Handle.ModeStopped stays true after StopNow() by the person
// or another editor, because StopNow does not clear h.modeStop and push()
// returns early on s == h.last (StatusStopped == StatusStopped) before clearing
// h.modeStop. A subsequent own open of a .go file therefore starts gopls after
// an explicit StopNow.
func TestZZRev3OwnOpenStopNowAfterModeBackDoesNotStartGopls(t *testing.T) {
	t.Run("own_stopnow_after_index_to_gopls", func(t *testing.T) {
		r := openRig(t, front.ModeIndex, front.Options{}, "")
		r.h.SetMode(front.ModeGopls)
		if !r.h.ModeStopped() {
			t.Fatalf("premise: after ModeIndex->ModeGopls, ModeStopped=%v status=%q", r.h.ModeStopped(), r.h.Status())
		}
		// Person explicitly stops gopls after returning to ModeGopls.
		r.h.StopNow()
		r.open(r.abs("a.go"))
		r.quiet("own open after StopNow following mode-back", 0)
		if n := r.count("start"); n != 0 {
			t.Fatalf("gopls started %d times after StopNow (ModeStopped=%v, status=%q)", n, r.h.ModeStopped(), r.h.Status())
		}
	})

	t.Run("own_stopnow_after_gopls_ran_then_mode_toggle", func(t *testing.T) {
		r := openRig(t, front.ModeGopls, front.Options{}, "")
		r.open(r.abs("a.go"))
		r.statusSeq(front.StatusReady)
		if err := r.warmEnded(); err != nil {
			t.Fatal(err)
		}
		r.h.SetMode(front.ModeIndex)
		for end := time.Now().Add(5 * time.Second); r.h.Gopls() != nil; time.Sleep(10 * time.Millisecond) {
			if time.Now().After(end) {
				t.Fatal("gopls did not stop after ModeIndex")
			}
		}
		r.h.SetMode(front.ModeGopls)
		if !r.h.ModeStopped() {
			t.Fatalf("premise: ModeStopped=%v status=%q", r.h.ModeStopped(), r.h.Status())
		}
		r.h.StopNow()
		r.open(r.abs("b.go"))
		r.quiet("own open after StopNow following mode toggle", 1)
		if n := r.count("start"); n != 1 {
			t.Fatalf("gopls started %d times (want 1) after StopNow (ModeStopped=%v)", n, r.h.ModeStopped())
		}
	})

	t.Run("other_editor_stopnow_cuts_start_after_mode_back", func(t *testing.T) {
		top := gwr3Repo(t, openFiles)
		dir := t.TempDir()
		bin := filepath.Join(dir, "gopls")
		if err := os.WriteFile(bin, []byte(initHoldGopls), 0o755); err != nil {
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
		h2 := fr.Handle(ws.ID().Root, front.ModeIndex, nil)
		t.Cleanup(h1.Release)
		t.Cleanup(h2.Release)

		lk1 := lookupwire.NewFedTracked(offGate{lookup.New(ws, h1), h1}, &lookupwire.FedTracker{}, nil)
		lk2 := lookupwire.NewFedTracked(offGate{lookup.New(ws, h2), h2}, &lookupwire.FedTracker{}, nil)
		spy2 := &defSpy{Lookups: lk2, ended: make(chan error, 8)}
		life, end := context.WithCancel(context.Background())
		t.Cleanup(end)
		open2 := openFunc(spy2, h2, top, life)

		// h1 starts gopls and blocks inside initialize (StatusStarting, f.in == false).
		done1 := make(chan error, 1)
		go func() {
			_, err := lk1.DefAt(context.Background(), "a.go", 1, 1, "")
			done1 <- err
		}()
		waitFile(t, filepath.Join(dir, "init_held"))

		// While h1's start is in flight (!f.in), h2 switches back to ModeGopls:
		// SetMode sees !f.in, pushes StatusStopped, sets h2.modeStop = true.
		h2.SetMode(front.ModeGopls)
		if !h2.ModeStopped() {
			t.Fatalf("premise: h2.ModeStopped=%v status=%q", h2.ModeStopped(), h2.Status())
		}

		// h1 calls StopNow, cutting the start and telling the worktree StatusStopped.
		// h2.push(StatusStopped, true) sees s == h2.last and returns early,
		// leaving h2.modeStop == true!
		h1.StopNow()
		_ = os.Remove(holdInit)
		<-done1

		// Now h2 opens b.go: after StopNow, it MUST NOT start gopls.
		open2(filepath.Join(top, "b.go"))
		time.Sleep(300 * time.Millisecond)
		if n := spy2.count(); n != 0 {
			t.Fatalf("after h1.StopNow cut start, h2 open still called DefAt %d times (h2.ModeStopped=%v, status=%q)", n, h2.ModeStopped(), h2.Status())
		}
	})
}

// Attack 3 (BIG): Close / stop() cancelling life before or during openFunc's
// stat goroutine still spawns warm() and calls l.DefAt (and through real
// lookupwire, spawns another goroutine and calls ctl.Unsaved/feed.update)
// after Close has already cancelled life.
func TestZZRev3OwnOpenCloseDuringStatCallsNothing(t *testing.T) {
	t.Run("life_cancelled_before_open_runs", func(t *testing.T) {
		r := openRig(t, front.ModeGopls, front.Options{}, "")
		var unsavedAfter atomic.Int32
		var closed atomic.Bool
		ws, err := workspace.Open(context.Background(), r.top)
		if err != nil {
			t.Fatal(err)
		}
		f := &feed{
			bufs: func() []ui.Unsaved {
				if closed.Load() {
					unsavedAfter.Add(1)
				}
				return nil
			},
			ov:   r.h,
			mode: r.h.ModeNow,
			root: ws.ID().Root,
		}
		lk := lookupwire.NewFedTracked(offGate{lookup.New(ws, r.h), r.h}, &lookupwire.FedTracker{}, f.update)
		spy := &defSpy{Lookups: lk, ended: make(chan error, 8)}
		open := openFunc(spy, r.h, r.top, r.life)

		// Simulate Late's stop() cancelling life and releasing h just as UI
		// invokes a previously loaded openedFn callback.
		closed.Store(true)
		r.end()
		r.h.Release()

		open(r.abs("a.go"))
		time.Sleep(250 * time.Millisecond)
		if n, u := spy.count(), unsavedAfter.Load(); n != 0 || u != 0 {
			t.Fatalf("after Close/life cancel: DefAt called %d times, unsaved() called %d times; want 0, 0", n, u)
		}
	})
}

// Attack 3 (BIG): a symlink inside root pointing outside root (or a path with
// .. through a symlink, or a directory named *.go) passes filepath.IsLocal and
// os.Stat, so it takes openFunc's warm slot and calls l.DefAt, violating
// "a missing or outside file asks nothing and holds nothing" and dropping a
// concurrent valid .go open.
func TestZZRev3OwnOpenSymlinkOutsideRootAsksNothingAndHoldsNothing(t *testing.T) {
	t.Run("symlink_outside_root", func(t *testing.T) {
		r := openRig(t, front.ModeGopls, front.Options{}, "")
		outside := t.TempDir()
		ext := filepath.Join(outside, "ext.go")
		if err := os.WriteFile(ext, []byte("package ext\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		link := r.abs("link.go")
		if err := os.Symlink(ext, link); err != nil {
			t.Fatal(err)
		}
		r.open(link)
		r.quiet("symlink pointing outside root", 0)
	})

	t.Run("symlink_outside_root_drops_concurrent_valid_open", func(t *testing.T) {
		r := openRig(t, front.ModeGopls, front.Options{}, "")
		outside := t.TempDir()
		ext := filepath.Join(outside, "ext.go")
		if err := os.WriteFile(ext, []byte("package ext\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		link := r.abs("link.go")
		if err := os.Symlink(ext, link); err != nil {
			t.Fatal(err)
		}
		gate := &gateDefSpy{
			Lookups: r.lk,
			entered: make(chan struct{}),
			release: make(chan struct{}),
			ended:   make(chan error, 8),
		}
		open := openFunc(gate, r.h, r.top, r.life)
		open(link)
		select {
		case <-gate.entered:
			// link.go grabbed the warm slot! Now open valid a.go while link.go holds it.
			open(r.abs("a.go"))
			time.Sleep(100 * time.Millisecond)
			close(gate.release)
			<-gate.ended
			time.Sleep(200 * time.Millisecond)
			if r.h.Status() != front.StatusReady {
				t.Fatalf("outside symlink held warm slot and dropped valid a.go open (status=%q, starts=%d)", r.h.Status(), r.count("start"))
			}
		case <-time.After(300 * time.Millisecond):
			// Fixed behavior: symlink outside root never entered DefAt!
		}
	})

	t.Run("dotdot_through_symlink", func(t *testing.T) {
		r := openRig(t, front.ModeGopls, front.Options{}, "")
		outside := t.TempDir()
		sub := filepath.Join(outside, "sub")
		if err := os.Mkdir(sub, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(outside, "escape.go"), []byte("package ext\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(sub, r.abs("dir")); err != nil {
			t.Fatal(err)
		}
		// r.top/escape.go does NOT exist, but filepath.Rel cleans dir/../escape.go
		// to "escape.go" (IsLocal == true) while os.Stat resolves dir/.. to outside/escape.go.
		r.open(r.top + string(filepath.Separator) + "dir" + string(filepath.Separator) + ".." + string(filepath.Separator) + "escape.go")
		r.quiet(".. path escaping through symlink", 0)
	})

	t.Run("directory_named_go", func(t *testing.T) {
		r := openRig(t, front.ModeGopls, front.Options{}, "")
		if err := os.Mkdir(r.abs("dir.go"), 0o755); err != nil {
			t.Fatal(err)
		}
		r.open(r.abs("dir.go"))
		r.quiet("directory named dir.go", 0)
	})
}
