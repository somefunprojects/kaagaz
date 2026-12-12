package front

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/index/lookup"
)

// pauseMidWatchGopls writes a fake LSP server script that handles initialize,
// didChangeWorkspaceFolders, and definition normally, except once armed
// (armFile exists), when it reads the Content-Length header of a large frame
// (> 64 KB), it writes startedFile and pauses before reading the body until
// resumeFile exists. That forces writeLoop to block mid-stdin.Write with
// item.state == 1 (already sending), then delivers the full frame to gopls
// once resumed.
func pauseMidWatchGopls(t *testing.T) (script, armFile, startedFile, resumeFile, logFile string) {
	t.Helper()
	dir := t.TempDir()
	armFile = filepath.Join(dir, "arm")
	startedFile = filepath.Join(dir, "started")
	resumeFile = filepath.Join(dir, "resume")
	logFile = filepath.Join(dir, "log")
	script = filepath.Join(dir, "pause-mid-watch.sh")
	body := `#!/bin/sh
exec python3 -c '
import sys, json, time, os

arm, started, resume, logp = sys.argv[1:5]
paused = False

def read_msg():
    global paused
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
    if not paused and n > 65536 and os.path.exists(arm):
        paused = True
        open(started, "w").close()
        while not os.path.exists(resume):
            time.sleep(0.005)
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
    with open(logp, "a") as f:
        f.write(m + "\n")
        f.flush()
    mid = msg.get("id")
    if m == "initialize":
        send_msg({"jsonrpc": "2.0", "id": mid, "result": {"capabilities": {}}})
    elif m == "textDocument/definition":
        send_msg({"jsonrpc": "2.0", "id": mid, "result": []})
    elif m == "shutdown":
        send_msg({"jsonrpc": "2.0", "id": mid, "result": None})
    elif m == "exit":
        break
    elif mid is not None:
        send_msg({"jsonrpc": "2.0", "id": mid, "result": None})
' "` + armFile + `" "` + startedFile + `" "` + resumeFile + `" "` + logFile + `"
`
	if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	return script, armFile, startedFile, resumeFile, logFile
}

func countLogMethod(t *testing.T, logFile, method string) int {
	t.Helper()
	b, err := os.ReadFile(logFile)
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	n := 0
	for _, line := range strings.Split(string(b), "\n") {
		if strings.TrimSpace(line) == method {
			n++
		}
	}
	return n
}

// BIG: lookup/front/query.go:175-179 assumes that when cl.DidChangeWatchedFiles(ctx, ev...)
// fails with ctx.Err(), keeping f.sent at its old bytes (H0) guarantees the batch goes again.
// In lookup/goplsclient/client.go:651-656, once writeLoop starts sending (item.state == 1),
// ctx cancel returns ctx.Err() while writeLoop still finishes writing the full notification to
// gopls. gopls reads the edited bytes (W), f.sent still holds H0, and when disk returns to H0
// (edit undone / branch switched back), diff is empty, asIs trusts stale gopls, and the file
// is never re-sent.
func TestZZResendCtxCutMidBatchWrite(t *testing.T) {
	script, armFile, startedFile, resumeFile, logFile := pauseMidWatchGopls(t)
	fr := newHooked(t, Options{Binary: script})
	t.Cleanup(func() { _ = os.WriteFile(resumeFile, nil, 0o644) })
	root := newRepo(t)
	xPath := filepath.Join(root, "x.go")
	origX := "package a\n\nfunc X() {}\n"
	write(t, xPath, origX)

	// Create enough .go files so the didChangeWatchedFiles frame exceeds the 64 KB pipe buffer.
	extra := make([]string, 1500)
	for i := range extra {
		p := filepath.Join(root, fmt.Sprintf("pad_%04d_abcdefghijklmnopqrstuvwxyz.go", i))
		write(t, p, fmt.Sprintf("package a\n\nvar Pad%d = %d\n", i, i))
		extra[i] = p
	}

	h := fr.Handle(root, ModeGopls, nil)
	snap0 := snapOf(t, filepath.Join(root, "a.go"))
	if _, err := h.Definition(context.Background(), atCall(root), snap0); err != nil {
		t.Fatalf("warm: %v", err)
	}
	beforeBatches := countLogMethod(t, logFile, "workspace/didChangeWatchedFiles")

	// Edit x.go and pad files to W, walk snap1, and arm the mid-write pause.
	write(t, xPath, srcW)
	for i, p := range extra {
		write(t, p, fmt.Sprintf("package a\n\nvar Pad%d = %d\n", i, i+1))
	}
	snap1 := snapOf(t, filepath.Join(root, "a.go"))
	if err := os.WriteFile(armFile, nil, 0o644); err != nil {
		t.Fatal(err)
	}

	ctx1, cancel1 := context.WithCancel(context.Background())
	defer cancel1()
	q1Done := make(chan error, 1)
	go func() {
		_, err := h.Definition(ctx1, atCall(root), snap1)
		q1Done <- err
	}()

	// Deterministic hand-off: script has read Content-Length of the >64 KB batch,
	// so writeLoop is blocked mid-stdin.Write with item.state == 1.
	waitFile(t, startedFile)
	cancel1()
	if err := <-q1Done; !errors.Is(err, context.Canceled) {
		t.Fatalf("Q1 err = %v, want context.Canceled", err)
	}

	// Resume script so gopls drains and receives the entire in-flight didChangeWatchedFiles.
	if err := os.WriteFile(resumeFile, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for countLogMethod(t, logFile, "workspace/didChangeWatchedFiles") == beforeBatches {
		if time.Now().After(deadline) {
			t.Fatal("premise failed: gopls did not receive the mid-write didChangeWatchedFiles batch")
		}
		time.Sleep(5 * time.Millisecond)
	}

	// Undo disk edits back to snap0's bytes (H0).
	write(t, xPath, origX)
	for i, p := range extra {
		write(t, p, fmt.Sprintf("package a\n\nvar Pad%d = %d\n", i, i))
	}
	snapBack := snapOf(t, filepath.Join(root, "a.go"))

	// Table still says H0 while gopls received the W batch: asIs must refuse and
	// the next walk-first Definition must re-send didChangeWatchedFiles.
	_, err := h.DefinitionAsIs(context.Background(), atCall(root), snapBack)
	var na *lookup.NotAsIs
	if !errors.As(err, &na) || na.Why != "other" {
		t.Errorf("DefinitionAsIs after mid-write ctx cancel and undo: err = %v, want NotAsIs(other)", err)
	}
	afterBeforeDef := countLogMethod(t, logFile, "workspace/didChangeWatchedFiles")
	if _, err := h.Definition(context.Background(), atCall(root), snapBack); err != nil {
		t.Fatalf("Definition after undo: %v", err)
	}
	if countLogMethod(t, logFile, "workspace/didChangeWatchedFiles") == afterBeforeDef {
		t.Errorf("Definition sent no didChangeWatchedFiles after mid-write ctx cancel and undo; table still trusted H0")
	}
}
