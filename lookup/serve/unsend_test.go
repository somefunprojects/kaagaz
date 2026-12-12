package serve

import (
	"context"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/index/lookup"
	"github.com/somefunprojects/kaagaz/index/lookup/lookupwire"
	"github.com/somefunprojects/kaagaz/index/workspace"
	"github.com/somefunprojects/kaagaz/lookup/front"
	"github.com/somefunprojects/kaagaz/ui"
	"github.com/somefunprojects/kaagaz/wire"
)

// unsendGopls is a fake gopls that keeps an overlay and a disk cache the way
// stock gopls does: adding the folder and a watched-file event for c.go read
// c.go from disk; didOpen/didChange keep an overlay; didClose drops it and
// rereads disk. Definition answers b.go:5 (T1.Helper) or b.go:9 (T2.Helper)
// from whichever text of c.go it holds.
func unsendGopls(t *testing.T, root string) string {
	t.Helper()
	script := filepath.Join(t.TempDir(), "unsend-gopls.sh")
	py := `#!/bin/sh
exec python3 -c '
import sys, json, os, urllib.parse

root = sys.argv[1]
cache = {}
overlays = {}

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
    elif m == "textDocument/didOpen":
        td = msg.get("params", {}).get("textDocument", {})
        if td.get("uri", "").endswith("/c.go"):
            overlays["c.go"] = td.get("text", "")
    elif m == "textDocument/didChange":
        p = msg.get("params", {})
        if p.get("textDocument", {}).get("uri", "").endswith("/c.go"):
            changes = p.get("contentChanges", [])
            if changes:
                overlays["c.go"] = changes[-1].get("text", "")
    elif m == "textDocument/didClose":
        td = msg.get("params", {}).get("textDocument", {})
        if td.get("uri", "").endswith("/c.go"):
            overlays.pop("c.go", None)
            read_c()
    elif m == "textDocument/definition":
        text = overlays.get("c.go", cache.get("c.go", ""))
        line = 4 # 0-based line 4 => 1-based line 5 (T1.Helper)
        if "T2" in text:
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

// TestUnsendOnOverlayClose: walk-first only, no fast path. An overlay is open
// on c.go, the user saves and it closes (didClose, so gopls rereads disk),
// then c.go goes back on disk. The next Definition must answer from the disk
// text: what was fed to gopls has to forget c.go when its overlay closes, or
// the walk sees no change against it and never tells gopls.
func TestUnsendOnOverlayClose(t *testing.T) {
	const (
		mod = "module example.com/p\n\ngo 1.22\n"
		cT1 = "package p\n\nfunc mk() T1 { return T1{} }\n"
		cT2 = "package p\n\nfunc mk() T2 { return T2{} }\n"
	)
	top := gwr3Repo(t, map[string]string{
		"go.mod": mod,
		"a.go":   "package p\n\nvar x = mk()\n\nvar _ = x.Helper\n",
		"b.go":   "package p\n\ntype T1 struct{}\n\nfunc (T1) Helper() {}\n\ntype T2 struct{}\n\nfunc (T2) Helper() {}\n",
		"c.go":   cT1,
	})
	ws, err := workspace.Open(context.Background(), top)
	if err != nil {
		t.Fatal(err)
	}
	fr := front.New(front.Options{Binary: unsendGopls(t, top)})
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = fr.Shutdown(ctx)
	})
	h := fr.Handle(ws.ID().Root, front.ModeGopls, nil)

	var (
		mu      sync.Mutex
		unsaved []ui.Unsaved
	)
	setUnsaved := func(u []ui.Unsaved) { mu.Lock(); unsaved = u; mu.Unlock() }
	bufs := func() []ui.Unsaved {
		mu.Lock()
		defer mu.Unlock()
		return append([]ui.Unsaved(nil), unsaved...)
	}
	fd := &feed{bufs: bufs, ov: h, mode: h.ModeNow, root: ws.ID().Root}
	lk := lookupwire.NewFedTracked(offGate{lookup.New(ws, h), h}, &lookupwire.FedTracker{}, fd.update)
	ctx := context.Background()
	def := func(step string, want string) {
		t.Helper()
		v, err := lk.DefAt(ctx, "a.go", 5, 11, "Helper")
		if err != nil || hitsOf(v) != want {
			t.Fatalf("%s: Definition = %q err=%v, want %s", step, hitsOf(v), err, want)
		}
	}
	write := func(text string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(top, "c.go"), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	def("warm, c.go T1 on disk", "b.go:5")

	setUnsaved([]ui.Unsaved{{Path: "c.go", Text: snap(cT2)}})
	def("c.go edited to T2, unsaved", "b.go:9")

	// Save: T2 on disk, the buffer is clean. The next ask feeds, the overlay
	// closes and gopls rereads disk (T2). A search walks but asks gopls nothing.
	write(cT2)
	setUnsaved(nil)
	if _, err := lk.Search(ctx, wire.SearchRequest{Pattern: "Helper"}); err != nil {
		t.Fatal(err)
	}

	// c.go goes back to T1 on disk (a revert, a checkout).
	write(cT1)
	def("after save, close, and c.go back to T1 on disk", "b.go:5")
}
