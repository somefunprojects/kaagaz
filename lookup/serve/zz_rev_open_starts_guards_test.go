package serve

import (
	"context"
	"crypto/sha256"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/index/lookup"
	"github.com/somefunprojects/kaagaz/index/lookup/lookupwire"
	"github.com/somefunprojects/kaagaz/index/workspace"
	"github.com/somefunprojects/kaagaz/lookup/front"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/rope"
	"github.com/somefunprojects/kaagaz/ui"
	"github.com/somefunprojects/kaagaz/view/filestore"
	"github.com/somefunprojects/kaagaz/wire"
)

// Guard (Attack 1): cmd-click right after openFunc returns (before its
// goroutine reaches DefAt), during open's warm, and right after open finishes
// gets exact editor answers, runs its own warm (separate flag), and starts
// one gopls process, not two.
func TestZZRevOpenStartsGuardClickTimingsAndSeparateSlots(t *testing.T) {
	t.Run("click immediately after openFunc and after ready", func(t *testing.T) {
		r := openRig(t, front.ModeGopls, front.Options{}, "")
		os.WriteFile(filepath.Join(r.dir, "hold"), nil, 0o644)
		click := defFastFunc(r.lk.(lookupwire.Fast), r.life)

		// Fire open and click back-to-back before open's goroutine reaches gopls.
		r.open(r.abs("a.go"))
		v, c, err := click(context.Background(), warmReq)
		if err != nil || c != nil || v.Fallback != lookup.NoteByName || hitsOf(v) != "b.go:3" {
			t.Fatalf("immediate click: confirm=%v err=%v fallback=%q hits=%q", c != nil, err, v.Fallback, hitsOf(v))
		}
		waitFile(t, filepath.Join(r.dir, "held"))
		os.WriteFile(filepath.Join(r.dir, "resume"), nil, 0o644)
		r.statusSeq(front.StatusReady)
		if err := r.warmEnded(); err != nil {
			t.Fatal(err)
		}
		// Both open's warm and click's warm reach the single gopls process.
		for end := time.Now().Add(15 * time.Second); r.count("def") < 2; time.Sleep(10 * time.Millisecond) {
			if time.Now().After(end) {
				t.Fatalf("expected both open warm and click warm defs, log=%q", r.log())
			}
		}
		if n := r.count("start"); n != 1 {
			t.Fatalf("starts=%d, want 1 (log=%q)", n, r.log())
		}
	})

	t.Run("click right after open finishes uses gopls as-is", func(t *testing.T) {
		// Use a fake gopls that answers Helper at b.go:3 so AtFast confirms.
		r := openRig(t, front.ModeGopls, front.Options{}, openGoplsWithHit(t))
		r.open(r.abs("a.go"))
		r.statusSeq(front.StatusReady)
		if err := r.warmEnded(); err != nil {
			t.Fatal(err)
		}
		click := defFastFunc(r.lk.(lookupwire.Fast), r.life)
		v, c, err := click(context.Background(), warmReq)
		if err != nil || c == nil || v.Fallback != "" || hitsOf(v) != "b.go:3" {
			t.Fatalf("click after open ready: confirm=%v err=%v fallback=%q hits=%q", c != nil, err, v.Fallback, hitsOf(v))
		}
		if _, same, err := c(context.Background()); err != nil || !same {
			t.Fatalf("confirm after open ready: same=%v err=%v", same, err)
		}
		if n := r.count("start"); n != 1 {
			t.Fatalf("starts=%d, want 1", n)
		}
	})
}

// openGoplsWithHit is openGopls returning b.go:3 for any non-0:0 definition and [] for 0:0.
func openGoplsWithHit(t *testing.T) string {
	t.Helper()
	return `#!/bin/sh
exec python3 -c '
import sys, json, time, os
d = sys.argv[1]
root = None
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
        send({"jsonrpc": "2.0", "id": msg["id"], "result": {"capabilities": {}}})
    elif m == "workspace/didChangeWorkspaceFolders":
        added = msg["params"]["event"].get("added") or []
        if added:
            root = added[0]["uri"]
    elif m == "textDocument/definition":
        p = msg["params"]
        ln, ch = p["position"]["line"], p["position"]["character"]
        log("def %d:%d %s" % (ln, ch, os.path.basename(p["textDocument"]["uri"])))
        if os.path.exists(os.path.join(d, "hold")):
            open(os.path.join(d, "held"), "w").close()
            while not os.path.exists(os.path.join(d, "resume")):
                time.sleep(0.01)
        if ln == 0 and ch == 0:
            send({"jsonrpc": "2.0", "id": msg["id"], "result": []})
        else:
            send({"jsonrpc": "2.0", "id": msg["id"], "result": [{"uri": root + "/b.go", "range": {"start": {"line": 2, "character": 5}, "end": {"line": 2, "character": 11}}}]})
    elif m == "shutdown":
        send({"jsonrpc": "2.0", "id": msg["id"], "result": None})
    elif m == "exit":
        break
    elif "id" in msg:
        send({"jsonrpc": "2.0", "id": msg["id"], "result": None})
' "$KGZ_OPEN_DIR"
`
}

// Guard (Attack 3): when an open's warm is cut while gopls is loading (as on
// the 30s budget), status stays "loading" (next open asks nothing), and the
// next click ends it and reaches "ready" with HoverReady "".
func TestZZRevOpenStartsGuardCutWarmEndedByNextClick(t *testing.T) {
	r := openRig(t, front.ModeGopls, front.Options{}, openGoplsWithHit(t))
	os.WriteFile(filepath.Join(r.dir, "hold"), nil, 0o644)
	shortLife, cancelShort := context.WithCancel(context.Background())
	t.Cleanup(cancelShort)
	openCut := openFunc(r.spy, r.h, r.top, shortLife)
	openCut(r.abs("a.go"))
	waitFile(t, filepath.Join(r.dir, "held"))
	if st := r.h.Status(); st != front.StatusLoading {
		t.Fatalf("status=%q, want loading", st)
	}
	// Cut the open's warm (same as 30s timeout cutting DefAt's ctx).
	cancelShort()
	if err := r.warmEnded(); err == nil {
		t.Fatal("expected cancelled error from cut warm")
	}
	if st := r.h.Status(); st != front.StatusLoading {
		t.Fatalf("after cut warm: status=%q, want loading", st)
	}
	// Release gopls so subsequent click can finish.
	os.WriteFile(filepath.Join(r.dir, "resume"), nil, 0o644)
	// Next open at StatusLoading asks nothing.
	r.open(r.abs("b.go"))
	r.quiet("open after cut warm at loading", 1)
	// Next click (by-name + click's warm) ends loading and reaches ready.
	click := defFastFunc(r.lk.(lookupwire.Fast), r.life)
	v, c, err := click(context.Background(), warmReq)
	if err != nil || c != nil || v.Fallback != lookup.NoteByName {
		t.Fatalf("click after cut warm: confirm=%v err=%v fallback=%q", c != nil, err, v.Fallback)
	}
	r.statusSeq(front.StatusReady)
	// Wait for deferred recheckCtx to clear f.load after StatusReady.
	for end := time.Now().Add(5 * time.Second); r.h.HoverReady() != ""; time.Sleep(5 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("HoverReady=%q after click ended loading", r.h.HoverReady())
		}
	}
}

// Guard (Attack 4): StopNow during starting or loading cuts the warm and sets
// StatusStopped; subsequent open asks nothing.
func TestZZRevOpenStartsGuardStopNowDuringWarm(t *testing.T) {
	t.Run("during starting", func(t *testing.T) {
		r := openRig(t, front.ModeGopls, front.Options{}, "#!/bin/sh\nexec sleep 600\n")
		r.open(r.abs("a.go"))
		r.statusSeq(front.StatusStarting)
		r.h.StopNow()
		r.statusSeq(front.StatusStopped)
		_ = r.warmEnded()
		r.open(r.abs("b.go"))
		r.quiet("open after StopNow during starting", 1)
	})
	t.Run("during loading", func(t *testing.T) {
		r := openRig(t, front.ModeGopls, front.Options{}, "")
		os.WriteFile(filepath.Join(r.dir, "hold"), nil, 0o644)
		r.open(r.abs("a.go"))
		waitFile(t, filepath.Join(r.dir, "held"))
		r.h.StopNow()
		r.statusSeq(front.StatusStopped)
		_ = r.warmEnded()
		r.open(r.abs("b.go"))
		r.quiet("open after StopNow during loading", 1)
	})
}

// Guard (Attack 4): closing the editor during StatusStarting ends the warm
// goroutine and stops the orphan gopls once start completes (no editors left).
func TestZZRevOpenStartsGuardCloseDuringStartStopsGopls(t *testing.T) {
	holdInit := `#!/bin/sh
exec python3 -c '
import sys, json, time, os
d = sys.argv[1]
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
while True:
    msg = read_msg()
    if msg is None:
        break
    m = msg.get("method", "")
    if m == "initialize":
        open(os.path.join(d, "init_held"), "w").close()
        while not os.path.exists(os.path.join(d, "init_resume")):
            time.sleep(0.01)
        send({"jsonrpc": "2.0", "id": msg["id"], "result": {"capabilities": {}}})
    elif m == "shutdown":
        send({"jsonrpc": "2.0", "id": msg["id"], "result": None})
    elif m == "exit":
        open(os.path.join(d, "exited"), "w").close()
        break
    elif "id" in msg:
        send({"jsonrpc": "2.0", "id": msg["id"], "result": None})
' "$KGZ_OPEN_DIR"
`
	r := openRig(t, front.ModeGopls, front.Options{}, holdInit)
	r.open(r.abs("a.go"))
	waitFile(t, filepath.Join(r.dir, "init_held"))
	// Close editor while gopls is starting.
	r.end()
	r.h.Release()
	if err := r.warmEnded(); err == nil {
		t.Fatal("warm did not return error on editor close")
	}
	// Let initialize finish; front sees no remaining users and stops gopls.
	if err := os.WriteFile(filepath.Join(r.dir, "init_resume"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	for end := time.Now().Add(10 * time.Second); r.h.Gopls() != nil; time.Sleep(10 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("orphan gopls still running after editor closed during start")
		}
	}
}

// Guard (Attack 4): Late with NoStartOnOpen binds nothing; WalkFirst does not
// suppress SetOpened; stop() unbinds and a second Late rebinds cleanly.
func TestZZRevOpenStartsGuardLateSwitchAndRebind(t *testing.T) {
	win := revmapWindow(t, "a.go", openFiles)
	ctl := ui.NewControl(win.l.W, wire.NewHub(nil))

	// NoStartOnOpen=true binds nothing (check via WalkFirst=true too).
	for _, wf := range []bool{false, true} {
		_, _, bind, stop, err := Late(win.top, "owner", ctl.Unsaved, Options{Mode: front.ModeOff, WalkFirst: wf, NoStartOnOpen: true})
		if err != nil {
			t.Fatal(err)
		}
		var called bool
		ctl.SetOpened(func(string) { called = true })
		bind(ctl) // must NOT overwrite or bind SetOpened when NoStartOnOpen is true
		win.open("b.go")
		if !win.l.W.Run(win.sf, ui.CmdQuickOpen) {
			t.Fatal("no quick open")
		}
		win.sf.Type("a.go")
		win.frame()
		win.key("enter")
		win.until("a.go shown", func() bool { return win.l.W.Summary().File == "a.go" })
		if !called {
			t.Fatalf("WalkFirst=%v NoStartOnOpen=true: bind overwrote existing SetOpened", wf)
		}
		stop()
		// After stop, SetOpened was cleared to nil.
		called = false
		win.open("b.go")
		if !win.l.W.Run(win.sf, ui.CmdQuickOpen) {
			t.Fatal("no quick open")
		}
		win.sf.Type("a.go")
		win.frame()
		win.key("enter")
		win.until("a.go shown 2", func() bool { return win.l.W.Summary().File == "a.go" })
		if called {
			t.Fatalf("WalkFirst=%v: stop() did not unbind SetOpened", wf)
		}
	}

	// Second Late on same Control with WalkFirst=true and NoStartOnOpen=false binds SetOpened.
	_, _, bind2, stop2, err := Late(win.top, "owner2", ctl.Unsaved, Options{Mode: front.ModeOff, WalkFirst: true, NoStartOnOpen: false})
	if err != nil {
		t.Fatal(err)
	}
	sentinel := false
	ctl.SetOpened(func(string) { sentinel = true })
	bind2(ctl) // should replace sentinel with openFunc
	win.open("b.go")
	if !win.l.W.Run(win.sf, ui.CmdQuickOpen) {
		t.Fatal("no quick open")
	}
	win.sf.Type("a.go")
	win.frame()
	win.key("enter")
	win.until("a.go shown 3", func() bool { return win.l.W.Summary().File == "a.go" })
	if sentinel {
		t.Fatal("WalkFirst=true with NoStartOnOpen=false did not bind SetOpened")
	}
	stop2()
}

// Guard (Attack 5): two editors on one worktree opening concurrently start one
// gopls process and both reach StatusReady with HoverReady "".
func TestZZRevOpenStartsGuardTwoEditorsOneWorktree(t *testing.T) {
	top := gwr3Repo(t, openFiles)
	dir := t.TempDir()
	bin := filepath.Join(dir, "gopls")
	if err := os.WriteFile(bin, []byte(openGopls), 0o755); err != nil {
		t.Fatal(err)
	}
	ws1, err := workspace.Open(context.Background(), top)
	if err != nil {
		t.Fatal(err)
	}
	ws2, err := workspace.Open(context.Background(), top)
	if err != nil {
		t.Fatal(err)
	}
	fr := front.New(front.Options{Binary: bin, Env: append(os.Environ(), "KGZ_OPEN_DIR="+dir)})
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = fr.Shutdown(ctx)
	})
	st1 := make(chan front.Status, 32)
	st2 := make(chan front.Status, 32)
	h1 := fr.Handle(ws1.ID().Root, front.ModeGopls, func(s front.Status) { st1 <- s })
	h2 := fr.Handle(ws2.ID().Root, front.ModeGopls, func(s front.Status) { st2 <- s })
	t.Cleanup(h1.Release)
	t.Cleanup(h2.Release)
	lk1 := lookupwire.NewFedTracked(offGate{lookup.New(ws1, h1), h1}, &lookupwire.FedTracker{}, nil)
	lk2 := lookupwire.NewFedTracked(offGate{lookup.New(ws2, h2), h2}, &lookupwire.FedTracker{}, nil)
	life, end := context.WithCancel(context.Background())
	t.Cleanup(end)
	open1 := openFunc(lk1, h1, top, life)
	open2 := openFunc(lk2, h2, top, life)

	var wg sync.WaitGroup
	wg.Add(2)
	go func() { defer wg.Done(); open1(filepath.Join(top, "a.go")) }()
	go func() { defer wg.Done(); open2(filepath.Join(top, "b.go")) }()
	wg.Wait()

	for name, ch := range map[string]chan front.Status{"h1": st1, "h2": st2} {
		deadline := time.After(15 * time.Second)
		for {
			select {
			case s := <-ch:
				if s == front.StatusReady {
					goto ok
				}
			case <-deadline:
				t.Fatalf("%s did not reach ready", name)
			}
		}
	ok:
	}
	for end := time.Now().Add(5 * time.Second); h1.HoverReady() != "" || h2.HoverReady() != ""; time.Sleep(5 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("HoverReady h1=%q h2=%q", h1.HoverReady(), h2.HoverReady())
		}
	}
	b, _ := os.ReadFile(filepath.Join(dir, "log"))
	starts := 0
	for _, line := range strings.Split(strings.TrimSpace(string(b)), "\n") {
		if line == "start" {
			starts++
		}
	}
	if starts != 1 {
		t.Fatalf("starts=%d, want 1 (log=%q)", starts, string(b))
	}
}

// Guard (Attack 5): four repositories at cap 3: opens evict LRU cleanly,
// evicted and refused editors stay at StatusCap where the next open starts
// nothing and the next click starts gopls.
func TestZZRevOpenStartsGuardFourReposCap3(t *testing.T) {
	lockDir := t.TempDir()
	binDir := t.TempDir()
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
	type ed struct {
		top  string
		h    *front.Handle
		lk   lookupwire.Lookups
		spy  *defSpy
		open func(string)
		st   chan front.Status
	}
	eds := make([]*ed, 4)
	life, end := context.WithCancel(context.Background())
	t.Cleanup(end)
	for i := range 4 {
		top := gwr3Repo(t, openFiles)
		ws, err := workspace.Open(context.Background(), top)
		if err != nil {
			t.Fatal(err)
		}
		st := make(chan front.Status, 32)
		h := fr.Handle(ws.ID().Root, front.ModeGopls, func(s front.Status) { st <- s })
		t.Cleanup(h.Release)
		lk := lookupwire.NewFedTracked(offGate{lookup.New(ws, h), h}, &lookupwire.FedTracker{}, nil)
		spy := &defSpy{Lookups: lk, ended: make(chan error, 8)}
		eds[i] = &ed{top: top, h: h, lk: lk, spy: spy, open: openFunc(spy, h, top, life), st: st}
	}
	waitSt := func(e *ed, want front.Status) {
		t.Helper()
		deadline := time.After(15 * time.Second)
		for {
			select {
			case s := <-e.st:
				if s == want {
					return
				}
			case <-deadline:
				t.Fatalf("did not reach %q (last=%q)", want, e.h.Status())
			}
		}
	}
	// Open repos 0, 1, 2 in order with small spacing so repo 0 is strictly LRU.
	for i := range 3 {
		eds[i].open(filepath.Join(eds[i].top, "a.go"))
		waitSt(eds[i], front.StatusReady)
		<-eds[i].spy.ended
		time.Sleep(30 * time.Millisecond)
	}
	// Open repo 3: hits cap 3, asks repo 0 to stop, repo 3 gets StatusCap.
	eds[3].open(filepath.Join(eds[3].top, "a.go"))
	waitSt(eds[3], front.StatusCap)
	<-eds[3].spy.ended
	// Repo 0 is evicted to StatusCap within the ticker period.
	waitSt(eds[0], front.StatusCap)

	// Neither repo 0 nor repo 3 starts anything on a subsequent open at StatusCap.
	c0, c3 := eds[0].spy.count(), eds[3].spy.count()
	eds[0].open(filepath.Join(eds[0].top, "b.go"))
	eds[3].open(filepath.Join(eds[3].top, "b.go"))
	time.Sleep(250 * time.Millisecond)
	if eds[0].spy.count() != c0 || eds[3].spy.count() != c3 {
		t.Fatalf("open at StatusCap asked: repo0 %d->%d repo3 %d->%d", c0, eds[0].spy.count(), c3, eds[3].spy.count())
	}

	// Next click on repo 3 succeeds and reaches StatusReady.
	if _, err := eds[3].lk.DefAt(context.Background(), "a.go", 1, 1, ""); err != nil {
		t.Fatalf("click on repo 3 after eviction: %v", err)
	}
	waitSt(eds[3], front.StatusReady)
	if eds[3].h.HoverReady() != "" {
		t.Fatalf("repo 3 HoverReady=%q", eds[3].h.HoverReady())
	}
}

// Guard (Attack 6): library file (outside root) and deleted file ask nothing;
// editor rooted in a subdirectory of the worktree starts gopls on open.
func TestZZRevOpenStartsGuardLibraryDeletedAndRooted(t *testing.T) {
	t.Run("outside library and missing file ask nothing", func(t *testing.T) {
		r := openRig(t, front.ModeGopls, front.Options{}, "")
		extDir := t.TempDir()
		extFile := filepath.Join(extDir, "print.go")
		if err := os.WriteFile(extFile, []byte("package fmt\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		r.open(extFile)
		r.open(r.abs("deleted.go"))
		r.quiet("library and missing file", 0)
		if st := r.h.Status(); st != "" {
			t.Fatalf("status=%q, want empty", st)
		}
	})

	t.Run("rooted below worktree starts gopls", func(t *testing.T) {
		top := gwr3Repo(t, map[string]string{
			"go.mod":   afMod,
			"sub/a.go": afUse,
			"sub/b.go": afDef,
		})
		subRoot := filepath.Join(top, "sub")
		dir := t.TempDir()
		bin := filepath.Join(dir, "gopls")
		if err := os.WriteFile(bin, []byte(openGopls), 0o755); err != nil {
			t.Fatal(err)
		}
		ws, err := workspace.Open(context.Background(), subRoot)
		if err != nil {
			t.Fatal(err)
		}
		fr := front.New(front.Options{Binary: bin, Env: append(os.Environ(), "KGZ_OPEN_DIR="+dir)})
		t.Cleanup(func() {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			_ = fr.Shutdown(ctx)
		})
		stCh := make(chan front.Status, 16)
		h := fr.Handle(ws.ID().Root, front.ModeGopls, func(s front.Status) { stCh <- s })
		t.Cleanup(h.Release)
		lk := rooted{lookupwire.NewFedTracked(offGate{lookup.New(ws, h), h}, &lookupwire.FedTracker{}, nil), ws.ID().Root, "sub/"}
		life, end := context.WithCancel(context.Background())
		t.Cleanup(end)
		open := openFunc(lk, h, subRoot, life)
		open(filepath.Join(subRoot, "a.go"))
		deadline := time.After(15 * time.Second)
		for {
			select {
			case s := <-stCh:
				if s == front.StatusReady {
					return
				}
			case <-deadline:
				t.Fatalf("rooted open did not reach ready (last=%q)", h.Status())
			}
		}
	})
}

// Guard (Attack 7): a pointer rest during open's start stays silent and sends
// nothing; after ready it speaks. With an unsaved Go buffer during open, the
// overlay is fed as for a click, and after save hover behaves identically to
// after a click on editor.
func TestZZRevOpenStartsGuardHoverAndUnsaved(t *testing.T) {
	t.Run("rest silent during open start, speaks after ready", func(t *testing.T) {
		r := newSlotRig(t)
		r.setHold(t, true)
		life, end := context.WithCancel(context.Background())
		t.Cleanup(end)
		open := openFunc(r.l, r.h, r.root, life)
		open(filepath.Join(r.root, "a.go"))
		for endWait := time.Now().Add(10 * time.Second); r.h.Status() != front.StatusLoading; time.Sleep(5 * time.Millisecond) {
			if time.Now().After(endWait) {
				t.Fatalf("status=%q, want loading", r.h.Status())
			}
		}
		c0 := r.counts()
		err := <-r.rest(200 * time.Millisecond)
		if err == nil || !strings.Contains(err.Error(), "gopls loading") {
			t.Fatalf("rest during open start: %v, want silent: gopls loading", err)
		}
		if d := sub(r.counts(), c0); d != [3]int{} {
			t.Fatalf("rest during open start walked/sent/asked %v, want none", d)
		}
		r.setHold(t, false)
		for endWait := time.Now().Add(10 * time.Second); r.h.Status() != front.StatusReady; time.Sleep(5 * time.Millisecond) {
			if time.Now().After(endWait) {
				t.Fatalf("status=%q, want ready", r.h.Status())
			}
		}
		if err := <-r.rest(0); err != nil {
			t.Fatalf("rest after open ready: %v", err)
		}
	})

	t.Run("unsaved buffer fed on open; after save matches click on editor", func(t *testing.T) {
		top := gwr3Repo(t, map[string]string{"go.mod": afMod, "a.go": hoverSrc})
		dir := t.TempDir()
		logPath := filepath.Join(dir, "log")
		holdPath := filepath.Join(dir, "hold")
		bin := heldGopls(t, logPath, holdPath)
		ws, err := workspace.Open(context.Background(), top)
		if err != nil {
			t.Fatal(err)
		}
		fr := front.New(front.Options{Binary: bin})
		t.Cleanup(func() {
			c, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			_ = fr.Shutdown(c)
		})
		stCh := make(chan front.Status, 16)
		h := fr.Handle(ws.ID().Root, front.ModeGopls, func(s front.Status) { stCh <- s })
		t.Cleanup(h.Release)

		var mu sync.Mutex
		dirtyBufs := []ui.Unsaved{{
			Path: "a.go",
			Text: buffer.New(rope.FromString(hoverSrc+"// unsaved\n"), buffer.Options{}).Snapshot(),
		}}
		getBufs := func() []ui.Unsaved {
			mu.Lock()
			defer mu.Unlock()
			return append([]ui.Unsaved(nil), dirtyBufs...)
		}
		f := &feed{bufs: getBufs, ov: h, mode: h.ModeNow, root: ws.ID().Root}
		tr := &lookupwire.FedTracker{}
		lk := lookupwire.NewFedTracked(offGate{lookup.New(ws, h), h}, tr, f.update)
		spy := &defSpy{Lookups: lk, ended: make(chan error, 4)}
		life, end := context.WithCancel(context.Background())
		t.Cleanup(end)
		open := openFunc(spy, h, top, life)
		open(filepath.Join(top, "a.go"))
		for deadline := time.After(15 * time.Second); ; {
			select {
			case s := <-stCh:
				if s == front.StatusReady {
					goto ready
				}
			case <-deadline:
				t.Fatalf("did not reach ready (last=%q)", h.Status())
			}
		}
	ready:
		// Wait for DefAt's deferred recheckCtx to clear f.load.
		select {
		case err := <-spy.ended:
			if err != nil {
				t.Fatalf("open warm err: %v", err)
			}
		case <-time.After(10 * time.Second):
			t.Fatal("open warm did not finish")
		}
		// Overlay was fed (HoverReady says unsaved buffer).
		if hr := h.HoverReady(); hr != "unsaved buffer" {
			t.Fatalf("while unsaved: HoverReady=%q, want unsaved buffer", hr)
		}
		// Save buffer (clean on disk, no unsaved buffers left).
		mu.Lock()
		dirtyBufs = nil
		mu.Unlock()
		at := ui.DefRequest{Path: "a.go", Line: 6, Col: 9, Name: "Hello", Seen: filestore.Hash(sha256.Sum256([]byte(hoverSrc)))}
		// hoverFunc (what Late binds, nil feed) stays silent "unsaved buffer" (same as after a click on editor).
		hvPlain := hoverFunc(lk, getBufs)
		if text, why, err := hvPlain(context.Background(), at); err != nil || text != "" || why != "unsaved buffer" {
			t.Fatalf("hoverFunc after save: text=%q why=%q err=%v", text, why, err)
		}
		// hoverRest (with feed) closes the saved overlay and speaks.
		hvClose := hoverRest(lk, f, tr, getBufs)
		if text, why, err := hvClose(context.Background(), at); err != nil || text == "" || why != "" {
			t.Fatalf("hoverRest after save: text=%q why=%q err=%v", text, why, err)
		}
	})
}

// Guard (Attack 2, real gopls): files that real gopls v0.24.0 handles cleanly
// via openFunc must end at StatusReady with HoverReady "" (or ask nothing /
// stay "" when outside any module or unreadable), never stuck at "loading".
func TestZZRevOpenStartsGuardRealGoplsSafeFiles(t *testing.T) {
	bin := realOpenGopls(t)
	base := func(extra map[string]string) map[string]string {
		m := map[string]string{"go.mod": afMod, "a.go": "package p\n\nfunc A() int { return 1 }\n"}
		for k, v := range extra {
			m[k] = v
		}
		return m
	}
	type tc struct {
		name     string
		files    map[string]string
		openPath string
		wantSt   front.Status
		wantAsk  bool
		extra    func(t *testing.T, top string)
	}
	cases := []tc{
		{"normal", base(nil), "a.go", front.StatusReady, true, nil},
		{"pkg_main", base(map[string]string{"cmd/main.go": "package main\n\nfunc main() {}\n"}), "cmd/main.go", front.StatusReady, true, nil},
		{"test_file", base(map[string]string{"a_test.go": "package p_test\n\nimport \"testing\"\nfunc TestX(t *testing.T) {}\n"}), "a_test.go", front.StatusReady, true, nil},
		{"syntax_err_line1", base(map[string]string{"bad.go": "not valid go\n"}), "bad.go", front.StatusReady, true, nil},
		{"empty", base(map[string]string{"empty.go": ""}), "empty.go", front.StatusReady, true, nil},
		{"bom", base(map[string]string{"bom.go": "\xef\xbb\xbfpackage p\n\nfunc B() {}\n"}), "bom.go", front.StatusReady, true, nil},
		{"no_gomod", map[string]string{"a.go": "package p\n"}, "a.go", "", true, nil},
		{"nested_mod", base(map[string]string{"sub/go.mod": "module example.com/sub\n\ngo 1.21\n", "sub/sub.go": "package sub\n"}), "sub/sub.go", front.StatusReady, true, nil},
		{"testdata", base(map[string]string{"testdata/t.go": "package td\n"}), "testdata/t.go", front.StatusReady, true, nil},
		{"underscore_dir", base(map[string]string{"_x/u.go": "package u\n"}), "_x/u.go", front.StatusReady, true, nil},
		{"dot_dir", base(map[string]string{".x/d.go": "package d\n"}), ".x/d.go", front.StatusReady, true, nil},
		{"vendor_dir", base(map[string]string{"vendor/example.com/v/v.go": "package v\n"}), "vendor/example.com/v/v.go", front.StatusReady, true, nil},
		{"generated", base(map[string]string{"gen.go": "// Code generated by tool. DO NOT EDIT.\n\npackage p\n"}), "gen.go", front.StatusReady, true, nil},
		{"cgo_on", base(map[string]string{"c.go": "package p\n\nimport \"C\"\n\nfunc CF() {}\n"}), "c.go", front.StatusReady, true, nil},
		{"gowork_omits", map[string]string{"go.work": "go 1.21\n\nuse ./m1\n", "m1/go.mod": "module example.com/m1\n\ngo 1.21\n", "m1/a.go": "package m1\n", "m2/go.mod": "module example.com/m2\n\ngo 1.21\n", "m2/b.go": "package m2\n"}, "m2/b.go", front.StatusReady, true, nil},
		{"symlink_file", base(nil), "link.go", front.StatusReady, true, func(t *testing.T, top string) {
			if err := os.Symlink(filepath.Join(top, "a.go"), filepath.Join(top, "link.go")); err != nil {
				t.Fatal(err)
			}
		}},
		{"case_diff", base(nil), "A.go", front.StatusReady, true, nil},
		{"missing_file", base(nil), "missing.go", "", false, nil},
		{"unreadable_file", base(map[string]string{"no.go": "package p\n"}), "no.go", "", false, func(t *testing.T, top string) {
			if err := os.Chmod(filepath.Join(top, "no.go"), 0); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = os.Chmod(filepath.Join(top, "no.go"), 0o644) })
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			top := gwr3Repo(t, c.files)
			if c.extra != nil {
				c.extra(t, top)
			}
			ws, err := workspace.Open(context.Background(), top)
			if err != nil {
				t.Fatal(err)
			}
			fr := front.New(front.Options{Binary: bin})
			t.Cleanup(func() {
				ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
				defer cancel()
				_ = fr.Shutdown(ctx)
			})
			h := fr.Handle(ws.ID().Root, front.ModeGopls, nil)
			t.Cleanup(h.Release)
			lk := lookupwire.NewFedTracked(offGate{lookup.New(ws, h), h}, &lookupwire.FedTracker{}, nil)
			spy := &defSpy{Lookups: lk, ended: make(chan error, 4)}
			life, end := context.WithCancel(context.Background())
			t.Cleanup(end)
			open := openFunc(spy, h, top, life)
			open(filepath.Join(top, filepath.FromSlash(c.openPath)))
			if c.wantAsk {
				select {
				case err := <-spy.ended:
					if err != nil {
						t.Fatalf("DefAt err: %v", err)
					}
				case <-time.After(15 * time.Second):
					t.Fatalf("DefAt hung (status=%q)", h.Status())
				}
			} else {
				time.Sleep(300 * time.Millisecond)
				if spy.count() != 0 {
					t.Fatalf("asked %d times, want 0", spy.count())
				}
			}
			if st := h.Status(); st != c.wantSt {
				t.Fatalf("status=%q, want %q (HoverReady=%q)", st, c.wantSt, h.HoverReady())
			}
			if c.wantSt == front.StatusReady && h.HoverReady() != "" {
				t.Fatalf("ready but HoverReady=%q", h.HoverReady())
			}
		})
	}
}
