package serve

// hoverFunc's one hover slot per editor (hover send on a rest): a rest that
// began a send holds it until gopls answers; a rest that waits for it and
// is moved on asks nothing.

import (
	"context"
	"crypto/sha256"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/index/lookup"
	"github.com/somefunprojects/kaagaz/index/lookup/lookupwire"
	"github.com/somefunprojects/kaagaz/index/workspace"
	"github.com/somefunprojects/kaagaz/internal/testgit"
	"github.com/somefunprojects/kaagaz/lookup/front"
	"github.com/somefunprojects/kaagaz/ui"
	"github.com/somefunprojects/kaagaz/view/filestore"
)

// heldGopls is a fake gopls that logs each method and, while hold exists,
// answers neither definition nor hover (each on its own thread: the rest
// flows).
func heldGopls(t *testing.T, logPath, holdPath string) string {
	t.Helper()
	script := filepath.Join(t.TempDir(), "held-gopls.sh")
	body := `#!/bin/sh
exec python3 -c '
import sys, json, os, time, threading
log_path, hold_path = sys.argv[1], sys.argv[2]
lock = threading.Lock()
def log(m):
    with lock:
        with open(log_path, "a") as f:
            f.write(m + "\n")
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
        sys.stdout.buffer.write(b"Content-Length: %d\r\n\r\n" % len(raw) + raw)
        sys.stdout.buffer.flush()
def held(mid, result):
    while os.path.exists(hold_path):
        time.sleep(0.005)
    send_msg({"jsonrpc": "2.0", "id": mid, "result": result})
while True:
    msg = read_msg()
    if msg is None:
        break
    m, mid = msg.get("method", ""), msg.get("id")
    if m:
        log(m)
    if m == "initialize":
        send_msg({"jsonrpc": "2.0", "id": mid, "result": {"capabilities": {}}})
    elif m == "textDocument/definition":
        threading.Thread(target=held, args=(mid, []), daemon=True).start()
    elif m == "textDocument/hover":
        threading.Thread(target=held, args=(mid, {"contents": {"kind": "plaintext", "value": "func Hello() int"}}), daemon=True).start()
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

type slotRig struct {
	root, log, hold string
	ws              *workspace.Workspace
	h               *front.Handle
	l               lookupwire.Lookups
	hover           func(context.Context, ui.DefRequest) (string, string, error)
}

var slotAt = ui.DefRequest{Path: "a.go", Line: 6, Col: 9, Name: "Hello"}

func newSlotRig(t *testing.T) *slotRig {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for name, text := range map[string]string{"go.mod": afMod, "a.go": hoverSrc} {
		if err := os.WriteFile(filepath.Join(root, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if out, err := testgit.Command("", "init", "-q", root).CombinedOutput(); err != nil {
		t.Fatalf("git init: %s %v", out, err)
	}
	ws, err := workspace.Open(context.Background(), root)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	r := &slotRig{root: root, log: filepath.Join(dir, "log"), hold: filepath.Join(dir, "hold"), ws: ws}
	fr := front.New(front.Options{Binary: heldGopls(t, r.log, r.hold)})
	t.Cleanup(func() {
		c, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = fr.Shutdown(c)
	})
	r.h = fr.Handle(root, front.ModeGopls, nil)
	t.Cleanup(r.h.Release)
	r.l = lookupwire.NewFedTracked(offGate{lookup.New(ws, r.h), r.h}, &lookupwire.FedTracker{}, nil)
	r.hover = hoverFunc(r.l, func() []ui.Unsaved { return nil })
	return r
}

func (r *slotRig) click(t *testing.T) {
	t.Helper()
	if _, err := r.l.DefAt(context.Background(), slotAt.Path, slotAt.Line, slotAt.Col, slotAt.Name); err != nil {
		t.Fatal(err)
	}
}

func (r *slotRig) setHold(t *testing.T, on bool) {
	t.Helper()
	if !on {
		_ = os.Remove(r.hold)
	} else if err := os.WriteFile(r.hold, nil, 0o644); err != nil {
		t.Fatal(err)
	}
}

// counts is walks, file-change sends and hovers asked so far.
func (r *slotRig) counts() [3]int {
	b, _ := os.ReadFile(r.log) // none yet: nothing logged
	m := strings.Fields(string(b))
	return [3]int{r.ws.Stats().Refreshes, countMethod(m, "workspace/didChangeWatchedFiles"), countMethod(m, "textDocument/hover")}
}

func (r *slotRig) waitCount(t *testing.T, i, n int) {
	t.Helper()
	for end := time.Now().Add(10 * time.Second); r.counts()[i] < n; time.Sleep(5 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("counts %v, want [%d] >= %d", r.counts(), i, n)
		}
	}
}

func sub(a, b [3]int) [3]int { return [3]int{a[0] - b[0], a[1] - b[1], a[2] - b[2]} }

// rest asks hoverFunc with a context moved on after d (0: never), on a
// goroutine, carrying the hash of a.go on disk; the result comes on the channel.
func (r *slotRig) rest(d time.Duration) <-chan error {
	ctx, cancel := context.Background(), context.CancelFunc(func() {})
	if d > 0 {
		ctx, cancel = context.WithTimeout(ctx, d)
	}
	at := slotAt
	if b, err := os.ReadFile(filepath.Join(r.root, at.Path)); err == nil {
		at.Seen = filestore.Hash(sha256.Sum256(b))
	}
	got := make(chan error, 1)
	go func() {
		defer cancel()
		text, why, err := r.hover(ctx, at)
		if err == nil && text == "" {
			err = errors.New("silent: " + why)
		}
		got <- err
	}()
	return got
}

// A rest cancelled while it waits for the slot returns its context's error
// and walks, sends and asks nothing; the rest holding the slot goes on.
func TestHoverSlotCancelledWaitingAsksNothing(t *testing.T) {
	r := newSlotRig(t)
	r.click(t)
	r.click(t)
	if err := <-r.rest(0); err != nil {
		t.Fatalf("ready: %v", err)
	}
	if err := os.WriteFile(filepath.Join(r.root, "a.go"), []byte(hoverSrc+"// edited\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	r.setHold(t, true)
	c0 := r.counts()
	first := r.rest(0)
	r.waitCount(t, 2, c0[2]+1) // walked, sent, its hover held
	c1 := r.counts()
	waiting := r.rest(100 * time.Millisecond)
	select {
	case err := <-waiting:
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("waiting rest: %v, want its context's error", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("a rest waiting for the slot did not return when moved on")
	}
	time.Sleep(100 * time.Millisecond)
	if d := sub(r.counts(), c1); d != [3]int{} {
		t.Fatalf("the moved-on rest walked, sent, asked %v; want none", d)
	}
	if d := sub(c1, c0); d != [3]int{1, 1, 1} {
		t.Fatalf("the first rest walked, sent, asked %v; want 1 each", d)
	}
	r.setHold(t, false)
	if err := <-first; err != nil {
		t.Fatalf("first rest: %v", err)
	}
}

// Three rests while gopls loads the worktree (a first question held): each
// silent at once, having walked, sent and asked nothing ("gopls loading" is
// no reason to send, front 2026-12-13); after the load a rest answers.
func TestHoverSlotThreeRestsDuringLoad(t *testing.T) {
	r := newSlotRig(t)
	if _, err := r.ws.Refresh(context.Background()); err != nil {
		t.Fatal(err)
	}
	r.setHold(t, true)
	clicked := make(chan struct{})
	go func() {
		defer close(clicked)
		_, _ = r.l.DefAt(context.Background(), slotAt.Path, slotAt.Line, slotAt.Col, slotAt.Name)
	}()
	for end := time.Now().Add(10 * time.Second); r.h.Status() != front.StatusLoading; time.Sleep(5 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("status %q, want loading", r.h.Status())
		}
	}
	if err := os.WriteFile(filepath.Join(r.root, "b.go"), []byte("package p\n\nvar B = 1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	c0 := r.counts()
	var rests []<-chan error
	for range 3 {
		rests = append(rests, r.rest(150*time.Millisecond))
		time.Sleep(200 * time.Millisecond) // moved on, then the next rest
	}
	d := sub(r.counts(), c0)
	t.Logf("three rests during the load: %d walks, %d sends, %d hovers asked", d[0], d[1], d[2])
	if d != [3]int{} {
		t.Fatalf("walks, sends, hovers %v; want none", d)
	}
	for i, got := range rests {
		if err := <-got; err == nil || err.Error() != "silent: gopls loading" {
			t.Fatalf("rest %d: %v, want silent: gopls loading", i+1, err)
		}
	}
	r.setHold(t, false)
	<-clicked
	if err := <-r.rest(0); err != nil {
		t.Fatalf("after the load: %v", err)
	}
}
