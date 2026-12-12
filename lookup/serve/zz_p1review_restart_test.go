package serve

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/index/lookup"
	"github.com/somefunprojects/kaagaz/index/lookup/lookupwire"
	"github.com/somefunprojects/kaagaz/index/workspace"
	"github.com/somefunprojects/kaagaz/lookup/front"
)

// p1FakeStatefulGopls models gopls's disk-cache semantics: AddFolders loads
// c.go from disk; didChangeWatchedFiles reloads c.go from disk; definition
// answers b.go:5 (T1) or b.go:9 (T2) from its cached c.go.
func p1FakeStatefulGopls(t *testing.T, root string) string {
	t.Helper()
	script := filepath.Join(t.TempDir(), "p1-gopls.sh")
	body := `#!/bin/sh
exec python3 - "$1" <<'PY'
import sys, json, os, urllib.parse

root = ` + "`" + `` + "`" + `
PY
`
	_ = body
	py := `#!/bin/sh
exec python3 -c '
import sys, json, os, urllib.parse

root = sys.argv[1]
cache = {}

def read_c():
    try:
        with open(os.path.join(root, "c.go"), "r") as f:
            cache["c.go"] = f.read()
    except OSError:
        cache["c.go"] = ""

def path_to_uri(p):
    return "file://" + urllib.parse.quote(p)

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

while True:
    msg = read_msg()
    if msg is None:
        break
    m = msg.get("method", "")
    mid = msg.get("id")
    if m == "initialize":
        send_msg({"jsonrpc": "2.0", "id": mid, "result": {"capabilities": {}}})
    elif m == "workspace/didChangeWorkspaceFolders":
        read_c()
    elif m == "workspace/didChangeWatchedFiles":
        for ch in msg.get("params", {}).get("changes", []):
            if ch.get("uri", "").endswith("/c.go"):
                read_c()
    elif m == "textDocument/definition":
        line = 4 # 0-based line 4 => 1-based line 5 (T1.Helper)
        if "T2" in cache.get("c.go", ""):
            line = 8 # 0-based line 8 => 1-based line 9 (T2.Helper)
        loc = [{
            "uri": path_to_uri(os.path.join(root, "b.go")),
            "range": {"start": {"line": line, "character": 10}, "end": {"line": line, "character": 16}},
        }]
        send_msg({"jsonrpc": "2.0", "id": mid, "result": loc})
    elif m == "shutdown":
        send_msg({"jsonrpc": "2.0", "id": mid, "result": None})
    elif m == "exit":
        break
    elif mid is not None:
        send_msg({"jsonrpc": "2.0", "id": mid, "result": None})
' "` + root + `"
`
	if err := os.WriteFile(script, []byte(py), 0o755); err != nil {
		t.Fatal(err)
	}
	return script
}

// TestZZP1ReviewAfterRestartWalksFirstAndNoDesync reproduces the post-restart
// fast-path bug in offGate.LookupFast (lookup/serve/serve.go:370-379):
// after gopls stops (StopNow / idle / crash), h.Gopls() is nil while ws.Last()
// still holds the pre-restart snapshot (c.go = T1). On the first AtFast after
// restart, was == nil bypasses the restart check (was != nil && cl != was),
// so LookupFast feeds stale Last into AddFolders (which reads disk c.go = T2)
// while recording f.sent = Last (c.go = T1), and returns a fast answer with
// confirm != nil instead of walking first.
//
// Worse, if c.go reverts to T1 before confirm walks, confirm sees
// !goChanged(Last={T1}, fresh={T1}) and silently confirms the wrong T2 answer
// (b.go:9), leaving f.sent={T1} permanently desynced from gopls={T2} so even
// subsequent walk-first DefAt queries keep returning the wrong b.go:9.
func TestZZP1ReviewAfterRestartWalksFirstAndNoDesync(t *testing.T) {
	top := gwr3Repo(t, map[string]string{
		"go.mod": afMod,
		"a.go":   "package p\n\nvar x = mk()\n\nvar _ = x.Helper\n",
		"b.go":   "package p\n\ntype T1 struct{}\n\nfunc (T1) Helper() {}\n\ntype T2 struct{}\n\nfunc (T2) Helper() {}\n",
		"c.go":   "package p\n\nfunc mk() T1 { return T1{} }\n",
	})
	ws, err := workspace.Open(context.Background(), top)
	if err != nil {
		t.Fatal(err)
	}
	script := p1FakeStatefulGopls(t, top)
	fr := front.New(front.Options{Binary: script})
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = fr.Shutdown(ctx)
	})
	h := fr.Handle(ws.ID().Root, front.ModeGopls, nil)
	lk := lookupwire.NewFedTracked(offGate{lookup.New(ws, h), h}, &lookupwire.FedTracker{}, nil)
	f := lk.(lookupwire.Fast)

	// Warm: first walk-first lookup establishes ws.Last() with c.go = T1.
	v0, err := lk.DefAt(context.Background(), "a.go", 5, 11, "Helper")
	if err != nil || hitsOf(v0) != "b.go:5" {
		t.Fatalf("warm DefAt: hits=%q err=%v", hitsOf(v0), err)
	}

	// Restart/stop gopls (simulating StopNow, idle drop, memory stop, or crash).
	h.StopNow()
	for end := time.Now().Add(5 * time.Second); h.Gopls() != nil && time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
	}
	if h.Gopls() != nil {
		t.Fatal("gopls did not stop")
	}

	// Disk changes c.go to T2 before the post-restart lookup.
	if err := os.WriteFile(filepath.Join(top, "c.go"), []byte("package p\n\nfunc mk() T2 { return T2{} }\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	// First lookup after restart: must walk first (conf == nil).
	v1, conf, err := f.AtFast(context.Background(), "a.go", 5, 11, "Helper")
	if err != nil {
		t.Fatal(err)
	}
	if conf != nil {
		// Demonstrate the full desync hazard: c.go reverts to T1 before confirm.
		if err := os.WriteFile(filepath.Join(top, "c.go"), []byte("package p\n\nfunc mk() T1 { return T1{} }\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		_, same, cerr := conf(context.Background())
		vAfter, derr := lk.DefAt(context.Background(), "a.go", 5, 11, "Helper")
		t.Fatalf("after restart, AtFast did not walk first (conf != nil, leg1=%q); "+
			"after c.go reverted to T1: confirm returned same=%v err=%v, and subsequent DefAt returned %q err=%v (want b.go:5)",
			hitsOf(v1), same, cerr, hitsOf(vAfter), derr)
	}
}
