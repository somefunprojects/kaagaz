package serve

// A person's own open of a Go file starts gopls (openFunc, the front's
// ruling of 2026-12-14): the click's own definition at 1:1, its answer
// dropped, in the open's own warm slot, while the worktree's gopls never
// started or stopped idle; a file the build leaves out is asked as any
// (R124 (a): gopls's "no package metadata" counts as ready).

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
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

// openGopls is an LSP server script that logs "start" and each
// definition ("def <line>:<char> <file>") to dir/log; a definition while
// dir/hold exists makes dir/held and waits for dir/resume. It answers
// every definition with no place.
const openGopls = `#!/bin/sh
exec python3 -c '
import sys, json, time, os
d = sys.argv[1]
def log(s):
    with open(os.path.join(d, "log"), "a") as f:
        f.write(s + "\n")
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
def send(obj):
    raw = json.dumps(obj).encode()
    sys.stdout.buffer.write(b"Content-Length: %d\r\n\r\n" % len(raw) + raw)
    sys.stdout.buffer.flush()
log("start")
while True:
    msg = read_msg()
    if msg is None:
        break
    m = msg.get("method", "")
    if m == "initialize":
        send({"jsonrpc": "2.0", "id": msg["id"], "result": {"capabilities": {}}})
    elif m == "textDocument/definition":
        p = msg["params"]
        log("def %d:%d %s" % (p["position"]["line"], p["position"]["character"], os.path.basename(p["textDocument"]["uri"])))
        if os.path.exists(os.path.join(d, "hold")):
            open(os.path.join(d, "held"), "w").close()
            while not os.path.exists(os.path.join(d, "resume")):
                time.sleep(0.01)
        send({"jsonrpc": "2.0", "id": msg["id"], "result": []})
    elif m == "shutdown":
        send({"jsonrpc": "2.0", "id": msg["id"], "result": None})
    elif m == "exit":
        break
    elif "id" in msg:
        send({"jsonrpc": "2.0", "id": msg["id"], "result": None})
' "$KGZ_OPEN_DIR"
`

// defSpy counts the DefAt calls an open makes and says when each ends.
type defSpy struct {
	lookupwire.Lookups
	mu    sync.Mutex
	asked []string
	ended chan error
}

func (s *defSpy) DefAt(ctx context.Context, path string, line, col int, name string) (wire.LookupResult, error) {
	s.mu.Lock()
	s.asked = append(s.asked, path)
	s.mu.Unlock()
	v, err := s.Lookups.DefAt(ctx, path, line, col, name)
	if err == nil {
		err = ctx.Err()
	}
	s.ended <- err
	return v, err
}

func (s *defSpy) count() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.asked)
}

type openRigT struct {
	t        *testing.T
	top, dir string
	h        *front.Handle
	lk       lookupwire.Lookups
	spy      *defSpy
	statuses chan front.Status
	life     context.Context
	end      context.CancelFunc
	open     func(abs string)
}

var openFiles = map[string]string{"go.mod": afMod, "a.go": afUse, "b.go": afDef, "x_" + otherOS() + ".go": "package p\n"}

// otherOS is a GOOS the build here leaves out.
func otherOS() string {
	if runtime.GOOS == "windows" {
		return "linux"
	}
	return "windows"
}

// openRig is the real front running script (openGopls when "") as gopls,
// an editor's handle in mode, and openFunc on its lookups.
func openRig(t *testing.T, mode front.Mode, o front.Options, script string) *openRigT {
	t.Helper()
	r := &openRigT{t: t, top: gwr3Repo(t, openFiles), dir: t.TempDir(), statuses: make(chan front.Status, 64)}
	ws, err := workspace.Open(context.Background(), r.top)
	if err != nil {
		t.Fatal(err)
	}
	if o.Binary == "" {
		o.Binary = filepath.Join(r.dir, "gopls")
		if err := os.WriteFile(o.Binary, []byte(cmpOr(script, openGopls)), 0o755); err != nil {
			t.Fatal(err)
		}
		o.Env = append(os.Environ(), "KGZ_OPEN_DIR="+r.dir)
	}
	fr := front.New(o)
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = fr.Shutdown(ctx)
	})
	r.h = fr.Handle(ws.ID().Root, mode, func(s front.Status) { r.statuses <- s })
	t.Cleanup(r.h.Release)
	r.lk = lookupwire.NewFedTracked(offGate{lookup.New(ws, r.h), r.h}, &lookupwire.FedTracker{}, nil)
	r.spy = &defSpy{Lookups: r.lk, ended: make(chan error, 16)}
	r.life, r.end = context.WithCancel(context.Background())
	t.Cleanup(r.end)
	r.open = openFunc(r.spy, r.h, r.top, r.life)
	return r
}

func cmpOr(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

func (r *openRigT) abs(name string) string { return filepath.Join(r.top, name) }

// log is the fake gopls's log lines.
func (r *openRigT) log() []string {
	b, _ := os.ReadFile(filepath.Join(r.dir, "log"))
	return strings.Fields(strings.ReplaceAll(strings.TrimSpace(string(b)), " ", "_"))
}

func (r *openRigT) count(prefix string) int {
	n := 0
	for _, l := range r.log() {
		if strings.HasPrefix(l, prefix) {
			n++
		}
	}
	return n
}

// statusSeq waits for want and returns every status up to it.
func (r *openRigT) statusSeq(want front.Status) []front.Status {
	r.t.Helper()
	var seen []front.Status
	for end := time.After(15 * time.Second); ; {
		select {
		case s := <-r.statuses:
			seen = append(seen, s)
			if s == want {
				return seen
			}
		case <-end:
			r.t.Fatalf("no status %q; saw %q", want, seen)
		}
	}
}

// warmEnded waits for the open's DefAt to end.
func (r *openRigT) warmEnded() error {
	r.t.Helper()
	select {
	case err := <-r.spy.ended:
		return err
	case <-time.After(15 * time.Second):
		r.t.Fatal("the open's warm did not end")
		return nil
	}
}

// quiet: nothing asked for a while after an open that should ask nothing.
func (r *openRigT) quiet(what string, asked int) {
	r.t.Helper()
	time.Sleep(300 * time.Millisecond)
	if n := r.spy.count(); n != asked {
		r.t.Fatalf("%s: %d DefAt, want %d (log %q)", what, n, asked, r.log())
	}
}

func waitFile(t *testing.T, p string) {
	t.Helper()
	for end := time.Now().Add(15 * time.Second); ; time.Sleep(5 * time.Millisecond) {
		if _, err := os.Stat(p); err == nil {
			return
		}
		if time.Now().After(end) {
			t.Fatalf("no %s", p)
		}
	}
}

// At "": one gopls starts, the definition at 1:1 is asked, the folder is
// ready; the host hears starting, loading, ready, nothing else.
func TestOpenStartsGoplsNeverStarted(t *testing.T) {
	r := openRig(t, front.ModeGopls, front.Options{}, "")
	r.open(r.abs("a.go"))
	seen := r.statusSeq(front.StatusReady)
	if got := strings.Join(statusStrings(seen), " "); got != "starting loading ready" {
		t.Fatalf("statuses %q", got)
	}
	if err := r.warmEnded(); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(r.log(), " "); got != "start def_0:0_a.go" {
		t.Fatalf("gopls log %q, want one start and one definition at 1:1", got)
	}
	if hr := r.h.HoverReady(); hr != "" {
		t.Fatalf("HoverReady %q after the open's warm", hr)
	}
	r.open(r.abs("b.go")) // ready: nothing asked
	r.quiet("an open at ready", 1)
}

func statusStrings(s []front.Status) []string {
	out := make([]string, len(s))
	for i, x := range s {
		out[i] = string(x)
	}
	return out
}

// At "stopped: idle" an open starts gopls again.
func TestOpenStartsGoplsAfterIdle(t *testing.T) {
	r := openRig(t, front.ModeGopls, front.Options{Idle: 300 * time.Millisecond}, "")
	r.open(r.abs("a.go"))
	r.statusSeq(front.StatusReady)
	r.warmEnded()
	r.statusSeq(front.StatusIdle)
	r.open(r.abs("b.go"))
	r.statusSeq(front.StatusReady)
	r.warmEnded()
	if n := r.count("start"); n != 2 {
		t.Fatalf("%d starts, want 2 (log %q)", n, r.log())
	}
}

// At any other status the open asks nothing: starting, loading (another
// open's own slot, the first's warm held), stopped, failed; index-only
// and off ask nothing either.
func TestOpenAsksNothingAtOtherStatus(t *testing.T) {
	t.Run("starting", func(t *testing.T) {
		r := openRig(t, front.ModeGopls, front.Options{}, "#!/bin/sh\nexec sleep 600\n") // never answers initialize
		r.open(r.abs("a.go"))
		r.statusSeq(front.StatusStarting)
		second := openFunc(r.spy, r.h, r.top, r.life) // its own slot: only the status stops it
		second(r.abs("b.go"))
		r.quiet("an open while starting", 1)
	})
	t.Run("loading, then stopped", func(t *testing.T) {
		r := openRig(t, front.ModeGopls, front.Options{}, "")
		os.WriteFile(filepath.Join(r.dir, "hold"), nil, 0o644)
		r.open(r.abs("a.go"))
		waitFile(t, filepath.Join(r.dir, "held"))
		if s := r.h.Status(); s != front.StatusLoading {
			t.Fatalf("status %q, want loading", s)
		}
		second := openFunc(r.spy, r.h, r.top, r.life)
		second(r.abs("b.go"))
		r.quiet("an open while loading", 1)
		os.WriteFile(filepath.Join(r.dir, "resume"), nil, 0o644)
		r.statusSeq(front.StatusReady)
		r.warmEnded()
		r.h.StopNow()
		r.statusSeq(front.StatusStopped)
		r.open(r.abs("b.go"))
		r.quiet("an open after stop now", 1)
	})
	t.Run("failed", func(t *testing.T) {
		r := openRig(t, front.ModeGopls, front.Options{}, "#!/bin/sh\nexit 1\n")
		r.open(r.abs("a.go"))
		r.statusSeq(front.StatusFailed)
		r.warmEnded()
		r.open(r.abs("b.go"))
		r.quiet("an open after a failed start", 1)
	})
	for name, m := range map[string]front.Mode{"index": front.ModeIndex, "off": front.ModeOff} {
		t.Run("mode "+name, func(t *testing.T) {
			r := openRig(t, m, front.Options{}, "")
			r.open(r.abs("a.go"))
			r.quiet("an open in mode "+name, 0)
			if n := r.count("start"); n != 0 {
				t.Fatalf("gopls started: %q", r.log())
			}
		})
	}
}

// A second open during the open's warm is skipped (its slot); a cmd-click
// meanwhile gets its by-name answer and runs its own warm, as on editor:
// both join the one start (one gopls process).
func TestOpenWarmSlotAndClick(t *testing.T) {
	r := openRig(t, front.ModeGopls, front.Options{}, "")
	os.WriteFile(filepath.Join(r.dir, "hold"), nil, 0o644)
	r.open(r.abs("a.go"))
	waitFile(t, filepath.Join(r.dir, "held"))
	r.open(r.abs("b.go"))
	r.quiet("a second open during the warm", 1)
	click := defFastFunc(r.lk.(lookupwire.Fast), r.life)
	v, c, err := click(context.Background(), warmReq)
	if err != nil || c != nil || v.Fallback != lookup.NoteByName || hitsOf(v) != "b.go:3" {
		t.Fatalf("the click during the open's warm: confirm %v, %v, %q %q", c != nil, err, v.Fallback, hitsOf(v))
	}
	os.WriteFile(filepath.Join(r.dir, "resume"), nil, 0o644) // the fake reads no more while it holds one
	r.statusSeq(front.StatusReady)
	r.warmEnded()
	for end := time.Now().Add(15 * time.Second); r.count("def") < 2; time.Sleep(10 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("the click's own warm did not ask: %q", r.log())
		}
	}
	if n := r.count("start"); n != 1 {
		t.Fatalf("%d gopls starts, want 1 (log %q)", n, r.log())
	}
}

// The editor closed during the warm (life ended) ends it.
func TestOpenWarmEndsWithEditor(t *testing.T) {
	r := openRig(t, front.ModeGopls, front.Options{}, "")
	os.WriteFile(filepath.Join(r.dir, "hold"), nil, 0o644)
	r.open(r.abs("a.go"))
	waitFile(t, filepath.Join(r.dir, "held"))
	r.end()
	if err := r.warmEnded(); err == nil {
		t.Fatal("the warm ended with no error after the editor closed")
	}
}

// R124 (a), restated from the first form's "a file the build leaves out
// asks nothing" (MatchFile gone): x_windows.go here is asked as any file
// and the folder is ready; a file outside the root is never asked.
func TestOpenBuildExcludedAsks(t *testing.T) {
	r := openRig(t, front.ModeGopls, front.Options{}, "")
	r.open(filepath.Join(filepath.Dir(r.top), "elsewhere.go"))
	r.quiet("a file outside the root", 0)
	r.open(r.abs("x_" + otherOS() + ".go"))
	r.statusSeq(front.StatusReady)
	if err := r.warmEnded(); err != nil {
		t.Fatal(err)
	}
	if hr := r.h.HoverReady(); hr != "" {
		t.Fatalf("HoverReady %q", hr)
	}
}

// In a window bound as Late binds it: the person's own open starts gopls
// and the strip says nothing and nothing is busy through to ready; a host
// Open asks nothing; NoStartOnOpen binds nothing.
func TestOpenStartsGoplsInWindow(t *testing.T) {
	for _, off := range []bool{false, true} {
		r := openRig(t, front.ModeGopls, front.Options{}, "")
		win := revmapWindow(t, "a.go", openFiles)
		ctl := ui.NewControl(win.l.W, wire.NewHub(nil))
		open := openFunc(r.spy, r.h, win.top, r.life) // the window's root: its own tree
		if !off {
			ctl.SetOpened(open)
		}
		win.open("b.go") // the host's
		r.quiet("a host Open", 0)
		hold := filepath.Join(r.dir, "hold")
		if err := os.WriteFile(hold, nil, 0o644); err != nil { // the open's question waits in gopls
			t.Fatal(err)
		}
		if !win.l.W.Run(win.sf, ui.CmdQuickOpen) {
			t.Fatal("no quick open")
		}
		win.sf.Type("a.go")
		win.frame()
		win.key("enter")
		win.until("a.go shown", func() bool { return win.l.W.Summary().File == "a.go" })
		// a.go is open in a tab already: quick open re-resolves its name and
		// the window is Busy until that ends (recheck, R109 f6c335f42), not
		// for the open's start
		win.until("the name's recheck ended", func() bool { return !win.l.W.Busy() })
		if off {
			_ = os.Remove(hold)
			r.quiet("NoStartOnOpen", 0)
			continue
		}
		waitFile(t, filepath.Join(r.dir, "held")) // the open's question is in gopls
		for i := 0; i < 5; i++ {
			win.frame()
			if m := win.l.W.Message(); m != "" || win.l.W.Busy() {
				t.Fatalf("the strip while the open's question waits: %q busy %v", m, win.l.W.Busy())
			}
		}
		if err := os.WriteFile(filepath.Join(r.dir, "resume"), nil, 0o644); err != nil {
			t.Fatal(err)
		}
		for end := time.Now().Add(15 * time.Second); r.h.Status() != front.StatusReady; time.Sleep(5 * time.Millisecond) {
			win.frame()
			if m := win.l.W.Message(); m != "" || win.l.W.Busy() {
				t.Fatalf("the strip during the open's start: %q busy %v", m, win.l.W.Busy())
			}
			if time.Now().After(end) {
				t.Fatalf("no ready: %q", r.h.Status())
			}
		}
	}
}

// realOpenGopls is ~/go/bin/gopls, or a skip (lookup/front's realGopls).
func realOpenGopls(t *testing.T) string {
	t.Helper()
	if testing.Short() {
		t.Skip("real gopls: not in -short")
	}
	home, _ := os.UserHomeDir()
	p := filepath.Join(home, "go", "bin", "gopls")
	if _, err := os.Stat(p); err != nil {
		t.Skip("no ~/go/bin/gopls")
	}
	return p
}

// Real gopls: an open through openFunc on a temp module reaches ready.
func TestRealGoplsOpenReachesReady(t *testing.T) {
	r := openRig(t, front.ModeGopls, front.Options{Binary: realOpenGopls(t)}, "")
	r.open(r.abs("a.go"))
	r.statusSeq(front.StatusReady)
	if err := r.warmEnded(); err != nil {
		t.Fatal(err)
	}
	if hr := r.h.HoverReady(); hr != "" {
		t.Fatalf("HoverReady %q", hr)
	}
}

// Real gopls, R124 (a), restated (MatchFile gone): an open of a file the
// build leaves out is asked; gopls says "no package metadata", which counts
// as ready (t3/no-metadata-ready), so the folder is ready and hover may
// speak; an open of a.go after it asks nothing.
func TestRealGoplsOpenBuildExcluded(t *testing.T) {
	r := openRig(t, front.ModeGopls, front.Options{Binary: realOpenGopls(t)}, "")
	r.open(r.abs("x_" + otherOS() + ".go"))
	r.statusSeq(front.StatusReady)
	r.warmEnded()
	r.open(r.abs("a.go"))
	r.quiet("a.go after ready", 1)
	if hr := r.h.HoverReady(); hr != "" {
		t.Fatalf("HoverReady %q", hr)
	}
}
