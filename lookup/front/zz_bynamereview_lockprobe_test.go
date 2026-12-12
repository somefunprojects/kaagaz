package front

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/index/lookup"
)

// SMALL: When StopNow cancels an in-flight start just after goplsclient.Start
// succeeds (front.go:574-608), start clears r.up to nil under r.mu BEFORE
// running cl.Shutdown and unlock(lock). During that shutdown window,
// r.cl == nil, r.up == nil, r.stopping == nil (so ours == false), yet THIS
// front still holds the repo's R49a lock. DefinitionAsIs probes our own lock
// and falsely returns lookup.ErrElsewhere.
func TestZZByNameReviewAsIsOwnCancelledStartNotElsewhere(t *testing.T) {
	root := newRepo(t)
	lockDir := realTemp(t)
	stateDir := t.TempDir()
	script := filepath.Join(t.TempDir(), "slow-shutdown-gopls.sh")
	inInit := filepath.Join(stateDir, "in_init")
	goInit := filepath.Join(stateDir, "go_init")
	inShutdown := filepath.Join(stateDir, "in_shutdown")
	goShutdown := filepath.Join(stateDir, "go_shutdown")

	py := `#!/bin/sh
exec python3 -c '
import sys, json, os, time

in_init, go_init, in_sd, go_sd = sys.argv[1:5]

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
        open(in_init, "w").close()
        while not os.path.exists(go_init):
            time.sleep(0.005)
        send_msg({"jsonrpc": "2.0", "id": mid, "result": {"capabilities": {}}})
    elif m == "shutdown":
        open(in_sd, "w").close()
        while not os.path.exists(go_sd):
            time.sleep(0.005)
        send_msg({"jsonrpc": "2.0", "id": mid, "result": None})
    elif m == "exit":
        break
    elif mid is not None:
        send_msg({"jsonrpc": "2.0", "id": mid, "result": None})
' "` + inInit + `" "` + goInit + `" "` + inShutdown + `" "` + goShutdown + `"
`
	if err := os.WriteFile(script, []byte(py), 0o755); err != nil {
		t.Fatal(err)
	}
	fr := newHooked(t, Options{Binary: script, LockDir: lockDir})
	h := fr.Handle(root, ModeGopls, nil)
	snap := snapOf(t, filepath.Join(root, "a.go"))

	// Start gopls via Definition; wait until fake gopls is inside initialize.
	defDone := make(chan error, 1)
	go func() {
		_, err := h.Definition(context.Background(), atCall(root), snap)
		defDone <- err
	}()
	waitMarker(t, inInit)

	// Simulate StopNow landing just as goplsclient.Start finishes initialize
	// and before start acquires r.mu: stopWhy is set, initialize replies, and
	// start enters cl.Shutdown holding lock with r.up == nil, r.cl == nil,
	// r.stopping == nil.
	var f *folder
	withLock(&fr.mu, func() { f = fr.folders[root] })
	withLock(&f.r.mu, func() { f.r.stopWhy = StatusStopped })
	if err := os.WriteFile(goInit, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	waitMarker(t, inShutdown)
	defer os.WriteFile(goShutdown, nil, 0o644)

	_, err := h.DefinitionAsIs(context.Background(), atCall(root), snap)
	if err := os.WriteFile(goShutdown, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	<-defDone
	if errors.Is(err, lookup.ErrElsewhere) {
		t.Fatalf("DefinitionAsIs falsely reported ErrElsewhere while this front's own cancelled start was shutting down: %v", err)
	}
}

func waitMarker(t *testing.T, p string) {
	t.Helper()
	for end := time.Now().Add(5 * time.Second); time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
		if _, err := os.Stat(p); err == nil {
			return
		}
	}
	t.Fatalf("timed out waiting for %s", p)
}

// SMALL: If a confirm's context is already cancelled right before acquire
// (e.g. Workspace.Close cancels confirm's ctx before Handle.Release runs),
// acquire does not check ctx.Err() before acquireStep spawns fr.start, so a
// cancelled confirm can still start gopls after Close.
func TestZZByNameReviewAcquireDoesNotStartGoplsAfterCancel(t *testing.T) {
	fk := newFake(t)
	root := newRepo(t)
	fr := newHooked(t, fk.options())
	h := fr.Handle(root, ModeGopls, nil)
	snap := snapOf(t, filepath.Join(root, "a.go"))

	ctx, cancel := context.WithCancel(context.Background())
	// Simulate Close cancelling the confirm's ctx after routeUse finishes,
	// right before acquire runs (and before Handle.Release has run).
	fr.onRouted = func(*folder) { cancel() }

	_, err := h.Definition(ctx, atCall(root), snap)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("Definition with cancelled ctx returned %v, want context.Canceled", err)
	}
	// Give any background start goroutine spawned by acquireStep a moment to log.
	deadline := time.Now().Add(200 * time.Millisecond)
	for time.Now().Before(deadline) {
		if len(fk.methods("start")) > 0 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if n := len(fk.methods("start")); n != 0 {
		t.Fatalf("cancelled Definition started %d gopls processes after ctx was cancelled, want 0", n)
	}
}
