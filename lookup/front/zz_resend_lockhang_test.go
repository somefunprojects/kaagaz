package front

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// pauseAfterDefReplyGopls replies normally to initialize, folder add, and the
// first definition (warm). On the second definition it creates inDefFile, waits
// for releaseDefFile, replies [] to that definition, and then pauses reading
// stdin until resumeFile exists so a concurrent Open's large pipe write stays
// blocked holding f.mu while the answered definition enters recheck.
func pauseAfterDefReplyGopls(t *testing.T) (script, inDefFile, releaseDefFile, resumeFile string) {
	t.Helper()
	dir := t.TempDir()
	inDefFile = filepath.Join(dir, "in_def")
	releaseDefFile = filepath.Join(dir, "release_def")
	resumeFile = filepath.Join(dir, "resume")
	script = filepath.Join(dir, "pause-after-def.sh")
	body := `#!/bin/sh
exec python3 -c '
import sys, json, time, os

in_def, release_def, resume = sys.argv[1:4]
defs = 0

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
    elif m == "textDocument/definition":
        defs += 1
        if defs == 2:
            open(in_def, "w").close()
            while not os.path.exists(release_def):
                time.sleep(0.005)
            send_msg({"jsonrpc": "2.0", "id": mid, "result": []})
            while not os.path.exists(resume):
                time.sleep(0.005)
        else:
            send_msg({"jsonrpc": "2.0", "id": mid, "result": []})
    elif m == "shutdown":
        send_msg({"jsonrpc": "2.0", "id": mid, "result": None})
    elif m == "exit":
        break
    elif mid is not None:
        send_msg({"jsonrpc": "2.0", "id": mid, "result": None})
' "` + inDefFile + `" "` + releaseDefFile + `" "` + resumeFile + `"
`
	if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	return script, inDefFile, releaseDefFile, resumeFile
}

// SMALL: lookup/front/query.go:113 calls recheck after call(cl, ctx, pos), and
// recheck acquires f.mu.Lock() without ctx when marking a batch or sweeping a
// load. Meanwhile Open/Close/AddFolders hold f.mu across pipe writes using
// fr.ctx (unbounded by any query ctx). A query whose ctx was cancelled (or that
// already received its answer from gopls) now hangs in recheck on f.mu while a
// concurrent Open blocks on a full pipe (holding f.inflight > 0 as well).
func TestZZResendRecheckHangsOnFolderLock(t *testing.T) {
	big := "package a\n// " + strings.Repeat("x", 512*1024) + "\nfunc Hello() int { return 1 }\nvar X = Hello()\n"

	t.Run("cancelled_question", func(t *testing.T) {
		r := newSentRig(t)
		write(t, r.x(), srcW)
		snap1 := r.snap()

		r.fk.set("hold", "")
		ctx1, cancel1 := context.WithCancel(context.Background())
		defer cancel1()
		q1Done := make(chan error, 1)
		go func() {
			_, err := r.h.Definition(ctx1, atCall(r.root), snap1)
			q1Done <- err
		}()
		r.until("textDocument/definition")

		openDone := make(chan error, 1)
		go func() {
			openDone <- r.h.Open(filepath.Join(r.root, "a.go"), 1, big)
		}()

		var f *folder
		withLock(&r.h.fr.mu, func() { f = r.h.fr.folders[r.root] })
		deadline := time.Now().Add(5 * time.Second)
		for f.mu.TryLock() {
			f.mu.Unlock()
			if time.Now().After(deadline) {
				t.Fatal("Open never acquired f.mu")
			}
			time.Sleep(time.Millisecond)
		}

		cancel1()
		select {
		case <-q1Done:
		case <-time.After(300 * time.Millisecond):
			r.fk.unset("hold")
			<-q1Done
			<-openDone
			t.Fatalf("cancelled Definition hung in recheck waiting on f.mu held by Open's pipe write")
		}
		r.fk.unset("hold")
		<-openDone
	})

	t.Run("answered_question", func(t *testing.T) {
		script, inDefFile, releaseDefFile, resumeFile := pauseAfterDefReplyGopls(t)
		fr := newHooked(t, Options{Binary: script})
		t.Cleanup(func() {
			_ = os.WriteFile(releaseDefFile, nil, 0o644)
			_ = os.WriteFile(resumeFile, nil, 0o644)
		})
		root := newRepo(t)
		xPath := filepath.Join(root, "x.go")
		write(t, xPath, "package a\n\nfunc X() {}\n")
		h := fr.Handle(root, ModeGopls, nil)
		if _, err := h.Definition(context.Background(), atCall(root), snapOf(t, filepath.Join(root, "a.go"))); err != nil {
			t.Fatalf("warm: %v", err)
		}

		write(t, xPath, srcW)
		snap1 := snapOf(t, filepath.Join(root, "a.go"))
		q1Done := make(chan error, 1)
		go func() {
			_, err := h.Definition(context.Background(), atCall(root), snap1)
			q1Done <- err
		}()
		waitFile(t, inDefFile)

		// Change x.go on disk so recheck needs f.mu to mark x.go as resend.
		write(t, xPath, srcG)
		openDone := make(chan error, 1)
		go func() {
			openDone <- h.Open(filepath.Join(root, "a.go"), 1, big)
		}()

		var f *folder
		withLock(&fr.mu, func() { f = fr.folders[root] })
		deadline := time.Now().Add(5 * time.Second)
		for f.mu.TryLock() {
			f.mu.Unlock()
			if time.Now().After(deadline) {
				t.Fatal("Open never acquired f.mu")
			}
			time.Sleep(time.Millisecond)
		}

		// Let gopls reply to Q1 while still not draining stdin (Open still holds f.mu).
		if err := os.WriteFile(releaseDefFile, nil, 0o644); err != nil {
			t.Fatal(err)
		}
		select {
		case <-q1Done:
		case <-time.After(300 * time.Millisecond):
			_ = os.WriteFile(resumeFile, nil, 0o644)
			<-q1Done
			<-openDone
			t.Fatalf("already-answered Definition hung in recheck waiting on f.mu held by Open's pipe write")
		}
		_ = os.WriteFile(resumeFile, nil, 0o644)
		<-openDone
	})
}
