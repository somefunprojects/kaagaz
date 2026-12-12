package serve

// Review findings (P4: unchecked type assertions panic; ModeOff post-call leak):
//  1. rooted.HoverAt asserts r.Lookups.(lookupwire.Hover) unchecked, while
//     rooted unconditionally implements lookupwire.Hover: hoverFunc(rooted{nonHover})
//     returns a non-nil function that panics when called (nothing catches it).
//  2. offGate.LookupHover asserts g.Service.(lookup.Hovers) unchecked, while
//     offGate unconditionally implements lookup.Hovers: calling LookupHover
//     when gopls is running panics if g.Service does not implement lookup.Hovers.
//  3. offGate.LookupHover does not re-check g.h.Mode() == front.ModeOff after
//     the inner call returns (unlike offGate.Lookup at serve.go:431), so turning
//     lookups off during an in-flight hover still returns the hover text.

import (
	"context"
	"os"
	"path/filepath"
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

type nonHoverLookups struct{}

func (nonHoverLookups) Search(context.Context, wire.SearchRequest) (wire.LookupResult, error) {
	return wire.LookupResult{}, nil
}
func (nonHoverLookups) Refs(context.Context, wire.SymbolRequest) (wire.LookupResult, error) {
	return wire.LookupResult{}, nil
}
func (nonHoverLookups) Def(context.Context, wire.SymbolRequest) (wire.LookupResult, error) {
	return wire.LookupResult{}, nil
}
func (nonHoverLookups) DefAt(context.Context, string, int, int, string) (wire.LookupResult, error) {
	return wire.LookupResult{}, nil
}
func (nonHoverLookups) At(context.Context, lookup.Kind, string, int, int, string) (wire.LookupResult, error) {
	return wire.LookupResult{}, nil
}

type nonHoversService struct{}

func (nonHoversService) Lookup(context.Context, lookup.Request) (*lookup.Result, error) {
	return &lookup.Result{}, nil
}

type blockingHoverService struct {
	nonHoversService
	started chan struct{}
	release chan struct{}
}

func (b *blockingHoverService) LookupHover(context.Context, lookup.Request) (string, string, error) {
	close(b.started)
	<-b.release
	return "func Hello() int", "", nil
}

// minimalFakeGopls starts a scripted LSP subprocess that answers initialize,
// definition, hover, and shutdown without needing ~/go/bin/gopls.
func minimalFakeGopls(t *testing.T, logPath, holdPath string) string {
	t.Helper()
	script := filepath.Join(t.TempDir(), "fake-gopls.sh")
	body := `#!/bin/sh
exec python3 -c '
import sys, json, os, time, threading

log_path = sys.argv[1]
hold_path = sys.argv[2]
lock = threading.Lock()

def log(method):
    if not log_path:
        return
    with lock:
        with open(log_path, "a") as f:
            f.write(method + "\n")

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
    with lock:
        sys.stdout.buffer.write(f"Content-Length: {len(raw)}\r\n\r\n".encode() + raw)
        sys.stdout.buffer.flush()

def answer_def(mid):
    while hold_path and os.path.exists(hold_path):
        time.sleep(0.005)
    send_msg({"jsonrpc": "2.0", "id": mid, "result": []})

while True:
    msg = read_msg()
    if msg is None:
        break
    m = msg.get("method", "")
    mid = msg.get("id")
    if m:
        log(m)
    if m == "initialize":
        send_msg({"jsonrpc": "2.0", "id": mid, "result": {"capabilities": {}}})
    elif m == "textDocument/definition":
        threading.Thread(target=answer_def, args=(mid,), daemon=True).start()
    elif m == "textDocument/hover":
        send_msg({"jsonrpc": "2.0", "id": mid, "result": {"contents": {"kind": "plaintext", "value": "func Hello() int // from disk"}}})
    elif m == "shutdown":
        send_msg({"jsonrpc": "2.0", "id": mid, "result": None})
    elif m == "exit":
        sys.exit(0)
    elif mid is not None:
        send_msg({"jsonrpc": "2.0", "id": mid, "result": None})
' ` + "'" + logPath + "' '" + holdPath + "'" + "\n"
	if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	return script
}

func startFakeHandle(t *testing.T, logPath, holdPath string) (string, *workspace.Workspace, *front.Front, *front.Handle) {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "go.mod"), []byte(afMod), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "a.go"), []byte(hoverSrc), 0o644); err != nil {
		t.Fatal(err)
	}
	if out, err := testgit.Command("", "init", "-q", root).CombinedOutput(); err != nil {
		t.Fatalf("git init: %s %v", out, err)
	}
	ws, err := workspace.Open(context.Background(), root)
	if err != nil {
		t.Fatal(err)
	}
	fr := front.New(front.Options{Binary: minimalFakeGopls(t, logPath, holdPath)})
	t.Cleanup(func() {
		c, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = fr.Shutdown(c)
	})
	h := fr.Handle(root, front.ModeGopls, nil)
	t.Cleanup(h.Release)
	return root, ws, fr, h
}

func TestZZHoverRootedPanicsOnNonHoverLookups(t *testing.T) {
	r := rooted{Lookups: nonHoverLookups{}, top: "/tmp/repo", sub: "sub/"}
	fn := hoverFunc(r)
	if fn == nil {
		return // safe: non-hover Lookups wrapped in rooted does not claim to hover
	}
	defer func() {
		if rec := recover(); rec != nil {
			t.Fatalf("BIG (P4 panic): hoverFunc(rooted{nonHoverLookups}) panicked on call: %v", rec)
		}
	}()
	_, _, _ = fn(context.Background(), ui.DefRequest{Path: "a.go", Line: 1, Col: 1, Name: "Hello"})
}

func TestZZHoverOffGatePanicsOnNonHoversService(t *testing.T) {
	root, ws, _, h := startFakeHandle(t, "", "")
	// Warm gopls so h.Gopls() != nil and offGate reaches g.Service.(lookup.Hovers).
	snap, err := ws.Refresh(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.Definition(context.Background(), lookup.Loc{Path: filepath.Join(root, "a.go"), Line: 6, Col: 9}, snap); err != nil {
		t.Fatal(err)
	}
	if h.Gopls() == nil {
		t.Fatal("setup: gopls not running")
	}

	g := offGate{Service: nonHoversService{}, h: h}
	l := lookupwire.NewFedTracked(g, &lookupwire.FedTracker{}, nil)
	fn := hoverFunc(l)
	if fn == nil {
		return
	}
	defer func() {
		if rec := recover(); rec != nil {
			t.Fatalf("BIG (P4 panic): offGate{nonHoversService}.LookupHover panicked when gopls runs: %v", rec)
		}
	}()
	_, _, _ = fn(context.Background(), ui.DefRequest{Path: "a.go", Line: 6, Col: 9, Name: "Hello"})
}

func TestZZHoverOffModeDuringCallLeaksAnswer(t *testing.T) {
	root, ws, _, h := startFakeHandle(t, "", "")
	snap, err := ws.Refresh(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.Definition(context.Background(), lookup.Loc{Path: filepath.Join(root, "a.go"), Line: 6, Col: 9}, snap); err != nil {
		t.Fatal(err)
	}

	svc := &blockingHoverService{started: make(chan struct{}), release: make(chan struct{})}
	g := offGate{Service: svc, h: h}

	type res struct {
		text, why string
		err       error
	}
	ch := make(chan res, 1)
	go func() {
		text, why, err := g.LookupHover(context.Background(), lookup.Request{Pos: &lookup.Pos{Path: "a.go", Line: 6, Col: 9}})
		ch <- res{text, why, err}
	}()
	<-svc.started
	h.SetMode(front.ModeOff)
	close(svc.release)

	got := <-ch
	if got.text != "" || got.why != lookup.NoteLookupsOff {
		t.Fatalf("SMALL (P4 off-mode race): offGate.LookupHover leaked %q (why=%q, err=%v) after SetMode(ModeOff) during call; want \"\", %q", got.text, got.why, got.err, lookup.NoteLookupsOff)
	}
}
