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
)

// p1r2StatefulOverlayGopls models stock gopls's overlay and disk-cache
// semantics: AddFolders and didChangeWatchedFiles load c.go from disk;
// didOpen/didChange store an in-memory overlay; didClose drops the overlay
// and immediately reloads c.go from disk; definition answers b.go:5 (T1) or
// b.go:9 (T2) from the overlay if open, else the cached c.go.
func p1r2StatefulOverlayGopls(t *testing.T, root string) string {
	t.Helper()
	script := filepath.Join(t.TempDir(), "p1r2-gopls.sh")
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

// TestZZP1Review2DidCloseAfterSaveBreaksAsIsAndDesyncs reproduces the didClose
// desync through lookupwire.AtFast -> front.Handle.DefinitionAsIs
// (index/lookup/lookupwire/lookupwire.go:156, lookup/front/overlay.go:88,
// lookup/front/query.go:159):
//
//  1. Warm lookup establishes ws.Last() = S1 (c.go = T1) and f.sent = S1.
//  2. User edits c.go unsaved to T2; a lookup feeds didOpen(c.go, T2).
//     ws.Last() and f.sent stay S1 (c.go = T1).
//  3. User saves c.go (T2) to disk; c.go leaves the unsaved buffer list.
//  4. User asks AtFast on a.go (unchanged on disk). lookupwire.AtFast runs
//     l.fed(req) FIRST, which sends didClose(c.go) -> gopls drops the overlay
//     and reloads c.go = T2 from disk. Then DefinitionAsIs checks only
//     f.loaded == cl && diff(f.sent, Last) == 0, which PASSES even though gopls
//     now holds disk T2 instead of Last's T1! Leg 1 answers b.go:9 (T2) with
//     confirm != nil.
//  5. If c.go reverts to T1 before confirm walks, confirm sees
//     !goChanged(Last={T1}, fresh={T1}) and silently confirms the wrong b.go:9,
//     AND leaves f.sent={T1} permanently desynced from gopls={T2} so even
//     subsequent walk-first DefAt calls keep returning the wrong b.go:9.
func TestZZP1Review2DidCloseAfterSaveBreaksAsIsAndDesyncs(t *testing.T) {
	const (
		cT1 = "package p\n\nfunc mk() T1 { return T1{} }\n"
		cT2 = "package p\n\nfunc mk() T2 { return T2{} }\n"
	)
	top := gwr3Repo(t, map[string]string{
		"go.mod": afMod,
		"a.go":   "package p\n\nvar x = mk()\n\nvar _ = x.Helper\n",
		"b.go":   "package p\n\ntype T1 struct{}\n\nfunc (T1) Helper() {}\n\ntype T2 struct{}\n\nfunc (T2) Helper() {}\n",
		"c.go":   cT1,
	})
	ws, err := workspace.Open(context.Background(), top)
	if err != nil {
		t.Fatal(err)
	}
	script := p1r2StatefulOverlayGopls(t, top)
	fr := front.New(front.Options{Binary: script})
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
	bufs := func() []ui.Unsaved {
		mu.Lock()
		defer mu.Unlock()
		return append([]ui.Unsaved(nil), unsaved...)
	}
	fd := &feed{bufs: bufs, ov: h, mode: h.ModeNow, root: ws.ID().Root}
	lk := lookupwire.NewFedTracked(offGate{lookup.New(ws, h), h}, &lookupwire.FedTracker{}, fd.update)
	fast := lk.(lookupwire.Fast)

	// 1. Warm walk-first lookup: ws.Last() = S1 (c.go = T1), f.sent = S1.
	v0, err := lk.DefAt(context.Background(), "a.go", 5, 11, "Helper")
	if err != nil || hitsOf(v0) != "b.go:5" {
		t.Fatalf("warm DefAt: hits=%q err=%v", hitsOf(v0), err)
	}

	// 2. User edits c.go unsaved to T2 and triggers a lookup (feeds didOpen).
	mu.Lock()
	unsaved = []ui.Unsaved{{Path: "c.go", Text: snap(cT2)}}
	mu.Unlock()
	vEdit, err := lk.DefAt(context.Background(), "a.go", 5, 11, "Helper")
	if err != nil || hitsOf(vEdit) != "b.go:9" {
		t.Fatalf("unsaved c.go DefAt: hits=%q err=%v", hitsOf(vEdit), err)
	}

	// 3. User saves c.go (T2) to disk; c.go is no longer unsaved.
	if err := os.WriteFile(filepath.Join(top, "c.go"), []byte(cT2), 0o644); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	unsaved = nil
	mu.Unlock()

	// 4. AtFast on unchanged a.go: feed sends didClose(c.go), making gopls
	//    reload T2 from disk while f.sent still holds T1.
	v1, conf, err := fast.AtFast(context.Background(), "a.go", 5, 11, "Helper")
	if err != nil {
		t.Fatal(err)
	}
	if conf != nil {
		// 5. Disk reverts c.go to T1 before confirm walks.
		if err := os.WriteFile(filepath.Join(top, "c.go"), []byte(cT1), 0o644); err != nil {
			t.Fatal(err)
		}
		_, same, cerr := conf(context.Background())
		vAfter, derr := lk.DefAt(context.Background(), "a.go", 5, 11, "Helper")
		if same && cerr == nil {
			t.Fatalf("after didClose(c.go) on save, AtFast took fast path (leg1=%q) and confirm silently returned same=true after c.go reverted to T1; subsequent walk-first DefAt returned %q (err=%v, want b.go:5)",
				hitsOf(v1), hitsOf(vAfter), derr)
		}
		if derr != nil || hitsOf(vAfter) != "b.go:5" {
			t.Fatalf("after didClose(c.go) on save, gopls remained desynced: subsequent DefAt returned %q err=%v (want b.go:5)",
				hitsOf(vAfter), derr)
		}
	}
}
