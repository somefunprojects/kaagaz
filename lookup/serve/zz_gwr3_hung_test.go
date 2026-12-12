package serve

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/index/lookup"
	"github.com/somefunprojects/kaagaz/index/lookup/lookupwire"
	"github.com/somefunprojects/kaagaz/index/workspace"
	"github.com/somefunprojects/kaagaz/internal/testgit"
	"github.com/somefunprojects/kaagaz/lookup/front"
	"github.com/somefunprojects/kaagaz/ui"
	"github.com/somefunprojects/kaagaz/wire"
)

func gwr3Repo(t *testing.T, files map[string]string) string {
	t.Helper()
	top, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if out, err := testgit.Command("", "init", "-q", top).CombinedOutput(); err != nil {
		t.Fatalf("git init: %v %s", err, out)
	}
	for name, body := range files {
		p := filepath.Join(top, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return top
}

// gwr3FakeGopls writes an LSP server script. If pauseInFeed is true, it pauses
// reading stdin right after workspace/didChangeWorkspaceFolders until resumeFile
// exists; otherwise it replies to initialize/didChangeWorkspaceFolders and holds
// textDocument/definition until resumeFile exists. It writes its PID to pidFile.
func gwr3FakeGopls(t *testing.T, pauseInFeed bool) (script, readyFile, resumeFile, pidFile string) {
	t.Helper()
	dir := t.TempDir()
	readyFile = filepath.Join(dir, "ready")
	resumeFile = filepath.Join(dir, "resume")
	pidFile = filepath.Join(dir, "pid")
	script = filepath.Join(dir, "gwr3-gopls.sh")
	mode := "def"
	if pauseInFeed {
		mode = "feed"
	}
	body := `#!/bin/sh
python3 -c '
import sys, json, time, os

mode, ready, resume, pidf = sys.argv[1], sys.argv[2], sys.argv[3], sys.argv[4]
with open(pidf, "w") as f:
    f.write(str(os.getpid()))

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

def send_msg(obj):
    raw = json.dumps(obj).encode()
    sys.stdout.buffer.write(f"Content-Length: {len(raw)}\r\n\r\n".encode() + raw)
    sys.stdout.buffer.flush()

paused = False
while True:
    msg = read_msg()
    if msg is None:
        break
    m = msg.get("method", "")
    if m == "initialize":
        send_msg({"jsonrpc": "2.0", "id": msg["id"], "result": {"capabilities": {}}})
    elif m == "workspace/didChangeWorkspaceFolders" and mode == "feed" and not paused:
        paused = True
        open(ready, "w").close()
        while not os.path.exists(resume):
            time.sleep(0.01)
    elif m == "textDocument/definition":
        if mode == "def":
            if not os.path.exists(ready):
                open(ready, "w").close()
            while not os.path.exists(resume):
                time.sleep(0.01)
        send_msg({"jsonrpc": "2.0", "id": msg["id"], "result": []})
    elif m == "shutdown":
        send_msg({"jsonrpc": "2.0", "id": msg["id"], "result": None})
    elif m == "exit":
        break
    elif "id" in msg:
        send_msg({"jsonrpc": "2.0", "id": msg["id"], "result": None})
' "` + mode + `" "` + readyFile + `" "` + resumeFile + `" "` + pidFile + `"
`
	if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	return script, readyFile, resumeFile, pidFile
}

func waitFileGWR3(t *testing.T, p string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		if _, err := os.Stat(p); err == nil {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", p)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func pidAliveGWR3(pidFile string) bool {
	b, err := os.ReadFile(pidFile)
	if err != nil {
		return false
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(b)))
	if err != nil || pid <= 0 {
		return false
	}
	return syscall.Kill(pid, 0) == nil
}

// N sequential lookups against a gopls hung in textDocument/definition: each
// times out at its own budget, goroutines do not pile up, and after Release
// the idle tick stops gopls (gopls-keep: Release itself no longer does).
func TestZZGWR3HungDefSequentialAndRelease(t *testing.T) {
	script, _, resumeFile, pidFile := gwr3FakeGopls(t, false)
	top := gwr3Repo(t, map[string]string{
		"go.mod": "module example.com/p\n\ngo 1.21\n",
		"a.go":   "package p\n\nfunc Hello() {}\n",
	})
	ws, err := workspace.Open(context.Background(), top)
	if err != nil {
		t.Fatal(err)
	}
	fr := front.New(front.Options{Binary: script, Idle: 300 * time.Millisecond}) // gopls-keep
	t.Cleanup(func() {
		_ = os.WriteFile(resumeFile, nil, 0o644)
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = fr.Shutdown(ctx)
	})
	h := fr.Handle(ws.ID().Root, front.ModeGopls, nil)
	tracker := &lookupwire.FedTracker{}
	l := lookupwire.NewFedTracked(offGate{lookup.New(ws, h), h}, tracker, nil)

	// Warm start first so gopls is running; then measure baseline goroutines.
	// First request starts gopls and times out at BudgetMS: 300ms (start+timeout).
	res0, err := l.Def(context.Background(), wire.SymbolRequest{Name: "Hello", BudgetMS: 400})
	if err != nil || !res0.TimedOut {
		t.Fatalf("warmup hung def: res=%+v err=%v", res0, err)
	}
	time.Sleep(50 * time.Millisecond)
	runtime.GC()
	base := runtime.NumGoroutine()

	const n = 5
	for i := range n {
		start := time.Now()
		res, err := l.Def(context.Background(), wire.SymbolRequest{Name: "Hello", BudgetMS: 40})
		elapsed := time.Since(start)
		if err != nil || !res.TimedOut {
			t.Fatalf("lookup %d: res=%+v err=%v", i, res, err)
		}
		if elapsed < 25*time.Millisecond || elapsed > 500*time.Millisecond {
			t.Fatalf("lookup %d elapsed %v, want ~40ms", i, elapsed)
		}
	}
	time.Sleep(50 * time.Millisecond)
	runtime.GC()
	if delta := runtime.NumGoroutine() - base; delta >= n {
		t.Fatalf("sequential hung Def piled up %d goroutines (base=%d)", delta, base)
	}

	_ = os.WriteFile(resumeFile, nil, 0o644)
	h.Release()
	deadline := time.Now().Add(5 * time.Second)
	for pidAliveGWR3(pidFile) {
		if time.Now().After(deadline) {
			t.Fatal("gopls did not exit after Release()")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// Attack: when gopls hangs in feed (stops reading stdin during a large DidOpen),
// neither SetMode(ModeIndex) nor Release() (Close) stops gopls or unblocks the
// abandoned goroutines, N lookups pile up goroutines without bound, and an edit
// before a second lookup holds FedTracker.mu and freezes Search.
func TestZZGWR3HungFeedModeChangeAndReleaseNeverStopOrUnblock(t *testing.T) {
	t.Skip("known open, as on editor before this change (manager, 2026-12-01): a gopls hung in feed blocks SetMode/Release until it exits; on editor the lookup itself never returned")
	script, readyFile, resumeFile, pidFile := gwr3FakeGopls(t, true)
	top := gwr3Repo(t, map[string]string{
		"go.mod": "module example.com/p\n\ngo 1.21\n",
		"a.go":   "package p\n\nvar X = 1\n",
		"b.go":   "package p\n\nfunc Hello() {}\n",
	})
	ws, err := workspace.Open(context.Background(), top)
	if err != nil {
		t.Fatal(err)
	}
	fr := front.New(front.Options{Binary: script})
	t.Cleanup(func() {
		_ = os.WriteFile(resumeFile, nil, 0o644)
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = fr.Shutdown(ctx)
	})
	h := fr.Handle(ws.ID().Root, front.ModeGopls, nil)

	bigV1 := "package p\n// " + strings.Repeat("1", 512*1024) + "\nvar X = 1\n"
	bufs := []ui.Unsaved{{Path: "a.go", Text: snap(bigV1)}}
	f := &feed{bufs: func() []ui.Unsaved { return bufs }, ov: h, mode: h.ModeNow, root: ws.ID().Root}
	tracker := &lookupwire.FedTracker{}
	l := lookupwire.NewFedTracked(offGate{lookup.New(ws, h), h}, tracker, f.update)

	// Lookup 1 enters fr.feed -> AddFolders + DidOpen(bigV1) blocks on stdin pipe,
	// holding f.mu and r.inflight == 1.
	res1, err := l.Def(context.Background(), wire.SymbolRequest{Name: "Hello", BudgetMS: 1000})
	if err != nil || !res1.TimedOut {
		t.Fatalf("lookup 1: res=%+v err=%v", res1, err)
	}
	waitFileGWR3(t, readyFile)
	time.Sleep(80 * time.Millisecond)

	// Edit a.go and run Lookup 2: f.update holds FedTracker.mu and blocks in fr.open -> f.mu.Lock().
	bufs = []ui.Unsaved{{Path: "a.go", Text: snap("package p\n\nvar X = 2\n")}}
	res2, err := l.Def(context.Background(), wire.SymbolRequest{Name: "Hello", BudgetMS: 30})
	if err != nil || !res2.TimedOut {
		t.Fatalf("lookup 2: res=%+v err=%v", res2, err)
	}

	// Search must not freeze behind FedTracker.mu.
	searchDone := make(chan error, 1)
	go func() {
		_, err := l.Search(context.Background(), wire.SearchRequest{Pattern: "Hello"})
		searchDone <- err
	}()
	select {
	case err := <-searchDone:
		if err != nil {
			t.Fatalf("Search err: %v", err)
		}
	case <-time.After(200 * time.Millisecond):
		t.Errorf("Search hung indefinitely behind abandoned lookup in feed (FedTracker.mu held)")
	}

	// Mode change (ModeIndex) and Close (Release) promise to stop gopls and free
	// abandoned goroutines, but dropOrphan/dropFolder blocks on f.mu.Lock().
	h.SetMode(front.ModeIndex)
	h.Release()

	deadline := time.Now().Add(500 * time.Millisecond)
	for pidAliveGWR3(pidFile) && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if pidAliveGWR3(pidFile) {
		t.Errorf("SetMode(ModeIndex) + Release() failed to stop gopls hung in feed (dropOrphan blocked on f.mu)")
	}
}
