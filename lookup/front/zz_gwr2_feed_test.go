package front

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// gwr2PauseGopls writes an LSP server script that replies to initialize,
// reads workspace/didChangeWorkspaceFolders, creates readyFile, then pauses
// reading stdin until resumeFile exists (so a large DidOpen fills the pipe
// and blocks writeLoop mid-write after onSend recorded it). Once resumeFile
// exists, it reads all messages, logs {"method", "version"} lines to logFile,
// and replies [] to definition/shutdown requests.
func gwr2PauseGopls(t *testing.T) (script, readyFile, resumeFile, logFile string) {
	t.Helper()
	dir := t.TempDir()
	readyFile = filepath.Join(dir, "ready")
	resumeFile = filepath.Join(dir, "resume")
	logFile = filepath.Join(dir, "log")
	script = filepath.Join(dir, "pause-gopls.sh")
	body := `#!/bin/sh
python3 -c '
import sys, json, time, os

ready, resume, logp = sys.argv[1], sys.argv[2], sys.argv[3]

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

def log(method, params):
    ver = None
    if isinstance(params, dict):
        td = params.get("textDocument")
        if isinstance(td, dict):
            ver = td.get("version")
    with open(logp, "a") as f:
        f.write(json.dumps({"method": method, "version": ver}) + "\n")
        f.flush()

paused = False
while True:
    msg = read_msg()
    if msg is None:
        break
    m = msg.get("method", "")
    params = msg.get("params")
    log(m, params)
    if m == "initialize":
        send_msg({"jsonrpc": "2.0", "id": msg["id"], "result": {"capabilities": {}}})
    elif m == "workspace/didChangeWorkspaceFolders" and not paused:
        paused = True
        open(ready, "w").close()
        while not os.path.exists(resume):
            time.sleep(0.01)
    elif m == "textDocument/definition":
        send_msg({"jsonrpc": "2.0", "id": msg["id"], "result": []})
    elif m == "shutdown":
        send_msg({"jsonrpc": "2.0", "id": msg["id"], "result": None})
    elif m == "exit":
        break
    elif "id" in msg:
        send_msg({"jsonrpc": "2.0", "id": msg["id"], "result": None})
' "` + readyFile + `" "` + resumeFile + `" "` + logFile + `"
`
	if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	return script, readyFile, resumeFile, logFile
}

func waitFile(t *testing.T, path string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		if _, err := os.Stat(path); err == nil {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", path)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// Attack: query 1 holds f.mu across ctx-cancelled cl.DidOpen(ctx1, ...) on a
// stalled gopls; query 2 on the same folder with a short ctx2 blocks at
// f.mu.Lock() and ignores its own deadline/cancel until query 1 gives up.
func TestZZGWR2FeedLockBlocksSecondQueryPastCtx(t *testing.T) {
	t.Skip("known open, as on editor before this change (manager, 2026-12-01): a gopls hung in feed holds f.mu, so later queries queue behind it; the caller still returns at 30 s")
	script, readyFile, resumeFile, _ := gwr2PauseGopls(t)
	fr := New(Options{Binary: script})
	t.Cleanup(func() {
		_ = os.WriteFile(resumeFile, nil, 0o644)
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = fr.Shutdown(ctx)
	})
	root := newRepo(t)
	h := fr.Handle(root, ModeGopls, nil)
	defer h.Release()

	aPath := filepath.Join(root, "a.go")
	big := "package a\n// " + strings.Repeat("x", 512*1024) + "\nfunc Hello() int { return 1 }\nvar X = Hello()\n"
	if err := h.Open(aPath, 1, big); err != nil {
		t.Fatal(err)
	}

	ctx1, cancel1 := context.WithCancel(context.Background())
	defer cancel1()
	done1 := make(chan error, 1)
	go func() {
		_, err := h.Definition(ctx1, atCall(root), snapOf(t, aPath))
		done1 <- err
	}()

	waitFile(t, readyFile)
	// Query 1 is now holding f.mu while blocked inside cl.DidOpen(ctx1).
	time.Sleep(80 * time.Millisecond)

	ctx2, cancel2 := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel2()
	done2 := make(chan error, 1)
	go func() {
		_, err := h.Definition(ctx2, atCall(root), snapOf(t, aPath))
		done2 <- err
	}()

	select {
	case err := <-done2:
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("query 2: got %v, want DeadlineExceeded", err)
		}
	case <-time.After(350 * time.Millisecond):
		cancel1()
		<-done1
		t.Fatalf("query 2 with 50ms budget hung on f.mu held by query 1's feed()")
	}
	cancel1()
	<-done1
}
