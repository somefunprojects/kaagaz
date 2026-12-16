package serve

// The rig of the gopls watchdog tests: a fake gopls that can hold its
// definition and rename answers (hold) and stop reading stdin (pause), and
// editors on one folder. Taken from the parked hover rig (wip/host/gopls-watchdog-size).

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/agentport"
	"github.com/somefunprojects/kaagaz/agentport/fake"
	"github.com/somefunprojects/kaagaz/backend/textsurface"
	"github.com/somefunprojects/kaagaz/comments"
	"github.com/somefunprojects/kaagaz/index/lookup"
	"github.com/somefunprojects/kaagaz/internal/testgit"
	"github.com/somefunprojects/kaagaz/lookup/front"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/ui"
	"github.com/somefunprojects/kaagaz/wire"
	"github.com/somefunprojects/kaagaz/wire/sock"
)

// zzWDPy is a fake gopls for review tests: supports hold (holds definition
// and rename answers), pause (stops reading stdin), and pause_after_open
// (automatically pauses reading stdin immediately after receiving a
// textDocument/didOpen so a subsequent large didChangeWatchedFiles blocks in
// Front.send while FedTracker.mu is free).
const zzWDPy = `
import sys, json, os, time, threading
log_path, hold_path, pause_path, pause_after_open_path, pid_path, root = sys.argv[1:7]
with open(pid_path, "w") as f:
    f.write(str(os.getpid()))
lock = threading.Lock()
def log(m):
    with lock:
        with open(log_path, "a") as f:
            f.write(m + "\n")
def read_msg(r):
    n = 0
    while True:
        line = r.readline()
        while os.path.exists(pause_path):
            time.sleep(0.005)
        if not line:
            return None
        s = line.strip()
        if not s:
            break
        if s.lower().startswith(b"content-length:"):
            n = int(s.split(b":", 1)[1].strip())
    return json.loads(r.read(n))
def send_msg(obj):
    raw = json.dumps(obj).encode()
    with lock:
        sys.stdout.buffer.write(b"Content-Length: %d\r\n\r\n" % len(raw) + raw)
        sys.stdout.buffer.flush()
def uri(msg):
    p = msg.get("params") or {}
    d = p.get("textDocument") if isinstance(p, dict) else None
    return d.get("uri", "") if isinstance(d, dict) else ""
def held(obj):
    while os.path.exists(hold_path):
        time.sleep(0.005)
    send_msg(obj)
loc = [{"uri": "file://" + root + "/a.go", "range": {"start": {"line": 3, "character": 5}, "end": {"line": 3, "character": 10}}}]
rename_edit = {"changes": {"file://" + root + "/a.go": [{"range": {"start": {"line": 3, "character": 5}, "end": {"line": 3, "character": 10}}, "newText": "Hi"}]}}
while True:
    msg = read_msg(sys.stdin.buffer)
    if msg is None:
        break
    m, mid = msg.get("method", ""), msg.get("id")
    if m:
        log(m + " " + uri(msg))
    if m == "textDocument/didOpen" and os.path.exists(pause_after_open_path):
        try:
            os.remove(pause_after_open_path)
        except OSError:
            pass
        with open(pause_path, "w") as f:
            pass
    if m == "initialize":
        send_msg({"jsonrpc": "2.0", "id": mid, "result": {"capabilities": {"renameProvider": True}}})
    elif m == "textDocument/definition":
        threading.Thread(target=held, args=({"jsonrpc": "2.0", "id": mid, "result": loc},), daemon=True).start()
    elif m == "textDocument/rename":
        threading.Thread(target=held, args=({"jsonrpc": "2.0", "id": mid, "result": rename_edit},), daemon=True).start()
    elif m == "textDocument/hover":
        send_msg({"jsonrpc": "2.0", "id": mid, "result": {"contents": {"kind": "plaintext", "value": "func Hello() int"}}})
    elif m == "exit":
        sys.exit(0)
    elif mid is not None:
        send_msg({"jsonrpc": "2.0", "id": mid, "result": None})
`

type zzWDRig struct {
	t                          *testing.T
	root                       string
	log, hold, pause, pauseAft string
	pidf                       string
	lockDir                    string
}

func newZZWDRig(t *testing.T, files map[string]string) *zzWDRig {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for name, text := range files {
		p := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if out, err := testgit.Command("", "init", "-q", root).CombinedOutput(); err != nil {
		t.Fatalf("git init: %s %v", out, err)
	}
	dir := t.TempDir()
	r := &zzWDRig{
		t:        t,
		root:     root,
		log:      filepath.Join(dir, "log"),
		hold:     filepath.Join(dir, "hold"),
		pause:    filepath.Join(dir, "pause"),
		pauseAft: filepath.Join(dir, "pause_after_open"),
		pidf:     filepath.Join(dir, "gopls.pid"),
	}
	bin := filepath.Join(dir, "bin")
	if err := os.Mkdir(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	py := filepath.Join(dir, "gopls.py")
	if err := os.WriteFile(py, []byte(zzWDPy), 0o644); err != nil {
		t.Fatal(err)
	}
	q := func(s string) string { return "'" + s + "'" }
	shim := "#!/bin/sh\nexec python3 " + strings.Join([]string{q(py), q(r.log), q(r.hold), q(r.pause), q(r.pauseAft), q(r.pidf), q(root)}, " ") + "\n"
	if err := os.WriteFile(filepath.Join(bin, "gopls"), []byte(shim), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("XDG_RUNTIME_DIR", t.TempDir())
	lockDir, err := sock.Dir()
	if err != nil {
		t.Fatal(err)
	}
	r.lockDir = lockDir
	t.Cleanup(func() {
		_ = os.Remove(r.pause)
		_ = os.Remove(r.pauseAft)
		_ = os.Remove(r.hold)
		c, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = front.Shared(front.Options{LockDir: lockDir}).Shutdown(c)
		b, err := os.ReadFile(r.pidf)
		if err != nil {
			return
		}
		pid, _ := strconv.Atoi(strings.TrimSpace(string(b)))
		for end := time.Now().Add(5 * time.Second); pid > 0 && syscall.Kill(pid, 0) == nil; time.Sleep(20 * time.Millisecond) {
			if time.Now().After(end) {
				t.Errorf("fake gopls %d alive after Shutdown", pid)
				return
			}
		}
	})
	return r
}

func (r *zzWDRig) touch(p string, on bool) {
	r.t.Helper()
	if !on {
		_ = os.Remove(p)
	} else if err := os.WriteFile(p, nil, 0o644); err != nil {
		r.t.Fatal(err)
	}
}

func (r *zzWDRig) logText() string {
	b, _ := os.ReadFile(r.log)
	return string(b)
}

func (r *zzWDRig) logLines() []string {
	return strings.FieldsFunc(r.logText(), func(c rune) bool { return c == '\n' })
}

func (r *zzWDRig) count(method string) int {
	n := 0
	for _, ln := range r.logLines() {
		if m, _, _ := strings.Cut(ln, " "); m == method {
			n++
		}
	}
	return n
}

func (r *zzWDRig) first(method string, suffix string) int {
	for i, ln := range r.logLines() {
		m, u, _ := strings.Cut(ln, " ")
		if m == method && (suffix == "" || strings.HasSuffix(u, suffix)) {
			return i
		}
	}
	return -1
}

type zzWDEditor struct {
	r     *zzWDRig
	w     *ui.Workspace
	ctl   *ui.Control
	sf    *textsurface.Surface
	lk    wire.Lookups
	h     *front.Handle
	bind  func(*ui.Control)
	stop  func()
	mu    sync.Mutex
	extra []ui.Unsaved
}

func (r *zzWDRig) newEditor(file string, o Options) *zzWDEditor {
	r.t.Helper()
	book, err := comments.OpenBook(&comments.MemJournal{}, comments.Options{})
	if err != nil {
		r.t.Fatal(err)
	}
	r.t.Cleanup(func() { book.Close() })
	agent := fake.New(agentport.SessionInfo{ID: "s1", Title: "terminal 1", Active: true, State: agentport.StateIdle})
	w, err := ui.New(ui.Config{Root: r.root, Font: port.FontSpec{Family: "Go Mono", Weight: 400, Size: 14}, Book: book, Marks: reviewdoc.NewMemStore(), Port: agent, Strict: true}, file)
	if err != nil {
		r.t.Fatal(err)
	}
	r.t.Cleanup(func() { w.Close() })
	ctl := ui.NewControl(w, wire.NewHub(nil))
	e := &zzWDEditor{r: r, w: w, ctl: ctl}
	unsaved := func() []ui.Unsaved {
		e.mu.Lock()
		defer e.mu.Unlock()
		return append(ctl.Unsaved(), e.extra...)
	}
	lk, h, bind, stop, err := Late(r.root, "", unsaved, o)
	if err != nil {
		r.t.Fatal(err)
	}
	e.lk, e.h, e.bind, e.stop = lk, h, bind, stop
	r.t.Cleanup(stop)
	bind(ctl)
	e.sf = textsurface.New(w, textsurface.Options{Cols: 100, Rows: 30, CellW: 8, CellH: 21, Palette: textsurface.PaletteOf(ui.ColorNames(w.Theme()))})
	e.pumpUntil("window settles", 10*time.Second, func() bool { return !w.Busy() && e.row("var X = Hello()") >= 0 })
	return e
}

func (e *zzWDEditor) setExtra(u ...ui.Unsaved) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.extra = u
}

func (e *zzWDEditor) pumpUntil(what string, d time.Duration, ok func() bool) {
	e.r.t.Helper()
	for end := time.Now().Add(d); ; time.Sleep(2 * time.Millisecond) {
		e.sf.Frame(time.Now())
		if ok() {
			return
		}
		if time.Now().After(end) {
			e.r.t.Fatalf("timed out waiting for %s; log:\n%s", what, e.r.logText())
		}
	}
}

func (e *zzWDEditor) rowText(i int) string {
	g := e.sf.Grid()
	var b strings.Builder
	for c := range g.Cols {
		cell := g.At(i, c)
		switch {
		case cell.Cont:
		case cell.Text == "":
			b.WriteByte(' ')
		default:
			b.WriteString(cell.Text)
		}
	}
	return b.String()
}

func (e *zzWDEditor) row(line string) int {
	for i := range e.sf.Grid().Rows {
		if strings.Contains(e.rowText(i), line) {
			return i
		}
	}
	return -1
}

func (e *zzWDEditor) at(ctx context.Context, path string, line, col int, name string) (wire.LookupResult, error) {
	at := e.lk.(interface {
		At(context.Context, lookup.Kind, string, int, int, string) (wire.LookupResult, error)
	})
	return at.At(ctx, lookup.KindDef, path, line, col, name)
}

func zzWDFeedHung() bool {
	buf := make([]byte, 8<<20)
	for _, g := range strings.Split(string(buf[:runtime.Stack(buf, true)]), "\n\n") {
		if strings.Contains(g, "serve.(*feed).run") && strings.Contains(g, "front.(*Handle).Open") {
			return true
		}
	}
	return false
}
