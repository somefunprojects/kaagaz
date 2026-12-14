package serve

// A rest closes the overlays of its editor's buffers no longer unsaved, at
// gopls, before it asks (hoverRest runs feed.run(true)), and sends nothing
// else; form S: only while none of the editor's buffers is unsaved, of any
// kind. And what that does to a cmd-click in flight. Each runs on a fake gopls and on gopls
// v0.24.0 behind a proxy that holds definition answers (~/go/bin/gopls;
// skipped without it).

import (
	"context"
	"crypto/sha256"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/index/lookup"
	"github.com/somefunprojects/kaagaz/index/lookup/lookupwire"
	"github.com/somefunprojects/kaagaz/index/workspace"
	"github.com/somefunprojects/kaagaz/internal/testgit"
	"github.com/somefunprojects/kaagaz/lookup/front"
	"github.com/somefunprojects/kaagaz/ui"
	"github.com/somefunprojects/kaagaz/view/filestore"
	"github.com/somefunprojects/kaagaz/wire"
)

const csB = "package p\n\nvar Y = Hello()\n"

var csFiles = map[string]string{"go.mod": afMod, "a.go": hoverSrc, "b.go": csB, "c.go": "package p\n\nvar Z = Hello()\n", "d.go": "package p\n\nvar W = Hello()\n"}

var csT1 = strings.Replace(hoverSrc, "hi.", "yo.", 1) // a.go as edited and saved

// csPy is the shared head of the two python gopls: framing, the method log,
// and answers sent on their own thread while hold exists.
const csPy = `
import sys, json, os, time, threading, subprocess
log_path, hold_path = sys.argv[1], sys.argv[2]
lock = threading.Lock()
def log(m):
    with lock:
        with open(log_path, "a") as f:
            f.write(m + "\n")
def read_msg(r):
    n = 0
    while True:
        line = r.readline()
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
`

// csFake: definition answers a.go:4 (held while hold exists), hover a fixed text.
const csFake = csPy + `
root = sys.argv[3]
loc = [{"uri": "file://" + root + "/a.go", "range": {"start": {"line": 3, "character": 5}, "end": {"line": 3, "character": 10}}}]
while True:
    msg = read_msg(sys.stdin.buffer)
    if msg is None:
        break
    m, mid = msg.get("method", ""), msg.get("id")
    if m:
        log(m + " " + uri(msg))
    if m == "initialize":
        send_msg({"jsonrpc": "2.0", "id": mid, "result": {"capabilities": {}}})
    elif m == "textDocument/definition":
        threading.Thread(target=held, args=({"jsonrpc": "2.0", "id": mid, "result": loc},), daemon=True).start()
    elif m == "textDocument/hover":
        send_msg({"jsonrpc": "2.0", "id": mid, "result": {"contents": {"kind": "plaintext", "value": "func Hello() int"}}})
    elif m == "exit":
        sys.exit(0)
    elif mid is not None:
        send_msg({"jsonrpc": "2.0", "id": mid, "result": None})
`

// csProxy: real gopls (argv[3]) behind a proxy that logs the client's
// methods and holds definition answers while hold exists; gopls's PID goes
// to argv[4].
const csProxy = csPy + `
p = subprocess.Popen([sys.argv[3]], stdin=subprocess.PIPE, stdout=subprocess.PIPE)
with open(sys.argv[4], "w") as f:
    f.write(str(p.pid))
defs = set()
def up():
    while True:
        msg = read_msg(p.stdout)
        if msg is None:
            os._exit(0)
        if "method" not in msg and msg.get("id") in defs:
            defs.discard(msg.get("id"))
            threading.Thread(target=held, args=(msg,), daemon=True).start()
        else:
            send_msg(msg)
threading.Thread(target=up, daemon=True).start()
while True:
    msg = read_msg(sys.stdin.buffer)
    if msg is None:
        p.stdin.close()
        p.wait()
        break
    m = msg.get("method", "")
    if m:
        log(m + " " + uri(msg))
    if m == "textDocument/definition":
        defs.add(msg.get("id"))
    raw = json.dumps(msg).encode()
    p.stdin.write(b"Content-Length: %d\r\n\r\n" % len(raw) + raw)
    p.stdin.flush()
`

type csRig struct {
	t               *testing.T
	real            bool
	root, log, hold string
	pidFile         string
	ws              *workspace.Workspace
	fr              *front.Front
	mu              sync.Mutex
	pids            map[int]bool
}

func newCsRig(t *testing.T, real bool) *csRig {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for name, text := range csFiles {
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
	r := &csRig{t: t, real: real, root: root, log: filepath.Join(dir, "log"), hold: filepath.Join(dir, "hold"), pidFile: filepath.Join(dir, "gopls.pid"), ws: ws, pids: map[int]bool{}}
	py, args := csFake, "'"+r.log+"' '"+r.hold+"' '"+root+"'"
	if real {
		home, _ := os.UserHomeDir()
		bin := filepath.Join(home, "go", "bin", "gopls")
		if _, err := os.Stat(bin); err != nil {
			t.Skip("gopls not installed at ~/go/bin/gopls")
		}
		py, args = csProxy, "'"+r.log+"' '"+r.hold+"' '"+bin+"' '"+r.pidFile+"'"
	}
	script := filepath.Join(dir, "gopls.sh")
	if err := os.WriteFile(script, []byte("#!/bin/sh\nexec python3 -c '"+strings.ReplaceAll(py, "'", `"`)+"' "+args+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	r.fr = front.New(front.Options{Binary: script})
	t.Cleanup(func() {
		_ = os.Remove(r.hold)
		c, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = r.fr.Shutdown(c)
		if b, err := os.ReadFile(r.pidFile); err == nil {
			if p, err := strconv.Atoi(strings.TrimSpace(string(b))); err == nil {
				r.pids[p] = true
			}
		}
		for end := time.Now().Add(5 * time.Second); ; time.Sleep(50 * time.Millisecond) {
			alive := r.alive()
			if len(alive) == 0 {
				break
			}
			if time.Now().After(end) {
				t.Errorf("gopls PIDs %v alive after Shutdown", alive)
				break
			}
		}
	})
	return r
}

// alive: the recorded PIDs ps -p still lists.
func (r *csRig) alive() []int {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []int
	for p := range r.pids {
		if b, _ := exec.Command("ps", "-p", strconv.Itoa(p), "-o", "pid=").Output(); strings.TrimSpace(string(b)) != "" {
			out = append(out, p)
		}
	}
	return out
}

func (r *csRig) setHold(on bool) {
	r.t.Helper()
	if !on {
		_ = os.Remove(r.hold)
	} else if err := os.WriteFile(r.hold, nil, 0o644); err != nil {
		r.t.Fatal(err)
	}
}

// csCounts: walks, didChangeWatchedFiles, hovers, didOpen, didClose,
// definitions, didChange.
type csCounts [7]int

func (r *csRig) counts() csCounts {
	b, _ := os.ReadFile(r.log)
	m := strings.Fields(string(b))
	return csCounts{r.ws.Stats().Refreshes, countMethod(m, "workspace/didChangeWatchedFiles"), countMethod(m, "textDocument/hover"),
		countMethod(m, "textDocument/didOpen"), countMethod(m, "textDocument/didClose"), countMethod(m, "textDocument/definition"), countMethod(m, "textDocument/didChange")}
}

func (c csCounts) sub(d csCounts) csCounts {
	for i := range c {
		c[i] -= d[i]
	}
	return c
}

func (c csCounts) String() string {
	return fmt.Sprintf("walks %d sends %d hovers %d didOpen %d didChange %d didClose %d defs %d", c[0], c[1], c[2], c[3], c[6], c[4], c[5])
}

// waitFor waits until counts()[i] >= n: a fire-and-forget write (didClose)
// reaches the log a moment after the call returns.
func (r *csRig) waitFor(i, n int) {
	r.t.Helper()
	for end := time.Now().Add(10 * time.Second); r.counts()[i] < n; time.Sleep(5 * time.Millisecond) {
		if time.Now().After(end) {
			r.t.Fatalf("counts %v, want [%d] >= %d", r.counts(), i, n)
		}
	}
}

type csEd struct {
	r     *csRig
	h     *front.Handle
	f     *feed
	tr    *lookupwire.FedTracker
	l     lookupwire.Lookups
	hover func(context.Context, ui.DefRequest) (string, string, error) // hoverRest, the rest step its feed's
	plain func(context.Context, ui.DefRequest) (string, string, error) // hoverFunc: no rest step (before this piece)
	mu    sync.Mutex
	bufs  []ui.Unsaved
	calls int         // unsaved() calls
	hook  func(n int) // called (e.mu held) at the nth call, before it reads bufs
}

func (r *csRig) editor() *csEd {
	e := &csEd{r: r}
	e.h = r.fr.Handle(r.root, front.ModeGopls, nil)
	r.t.Cleanup(e.h.Release)
	e.f = &feed{bufs: e.unsaved, ov: e.h, mode: e.h.ModeNow, root: r.root}
	e.tr = &lookupwire.FedTracker{}
	e.l = lookupwire.NewFedTracked(offGate{lookup.New(r.ws, e.h), e.h}, e.tr, e.f.update)
	e.hover = hoverRest(e.l, e.f, e.tr, e.unsaved)
	e.plain = hoverFunc(e.l, e.unsaved)
	return e
}

// restStep is the rest step as the editor's lookups build it: the feed's
// rest under the feed's tracker.
func (e *csEd) restStep() {
	e.tr.Feed(func() (map[string]int64, uint64, []string) { return e.f.run(true) })
}

func (e *csEd) unsaved() []ui.Unsaved {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.calls++
	if e.hook != nil {
		e.hook(e.calls)
	}
	return e.bufs
}

// edit makes file unsaved with text (beside the other unsaved buffers).
func (e *csEd) edit(file, text string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.bufs = slices.DeleteFunc(e.bufs, func(u ui.Unsaved) bool { return u.Path == file })
	e.bufs = append(e.bufs, ui.Unsaved{Path: file, Text: snap(text)})
}

// clean ends file's edits with file holding text: a save (text the
// buffer's), a reload, undo back to the saved text or a discard (text the
// disk's already: write nothing, "" for no write). A save-as ends them too.
func (e *csEd) clean(file, text string) {
	if text != "" {
		if err := os.WriteFile(filepath.Join(e.r.root, file), []byte(text), 0o644); err != nil {
			e.r.t.Fatal(err)
		}
	}
	e.mu.Lock()
	e.bufs = nil
	e.mu.Unlock()
}

// cleanOnly ends file's edits alone (other buffers stay unsaved).
func (e *csEd) cleanOnly(file, text string) {
	if err := os.WriteFile(filepath.Join(e.r.root, file), []byte(text), 0o644); err != nil {
		e.r.t.Fatal(err)
	}
	e.mu.Lock()
	e.bufs = slices.DeleteFunc(e.bufs, func(u ui.Unsaved) bool { return u.Path == file })
	e.mu.Unlock()
}

type csClick struct {
	v   wire.LookupResult
	err error
}

func (c csClick) String() string {
	stale := 0
	for _, g := range c.v.Groups {
		for _, h := range g.Hits {
			if h.Stale {
				stale++
			}
		}
	}
	return fmt.Sprintf("groups %d, stale hits %d, changed %v, fallback %q, err %v", len(c.v.Groups), stale, c.v.Changed, c.v.Fallback, c.err)
}

// jumped: an answer the editor lands on, every hit fresh.
func (c csClick) jumped() bool {
	if c.err != nil || c.v.Changed || c.v.Fallback != "" || len(c.v.Groups) == 0 {
		return false
	}
	for _, g := range c.v.Groups {
		for _, h := range g.Hits {
			if h.Stale {
				return false
			}
		}
	}
	return true
}

func (e *csEd) click(file string, line int) csClick {
	v, err := e.l.DefAt(context.Background(), file, line, 9, "Hello")
	e.record()
	return csClick{v, err}
}

func (e *csEd) record() {
	if cl := e.h.Gopls(); cl != nil {
		e.r.mu.Lock()
		e.r.pids[cl.PID()] = true
		e.r.mu.Unlock()
	}
}

// heldClick starts a cmd-click with definition answers held, and returns
// once gopls was asked; the click comes on the channel after setHold(false).
func (e *csEd) heldClick(file string, line int) <-chan csClick {
	e.r.t.Helper()
	e.r.setHold(true)
	c0 := e.r.counts()
	got := make(chan csClick, 1)
	go func() { got <- e.click(file, line) }()
	e.r.waitFor(5, c0[5]+1)
	return got
}

type csRest struct {
	text, why string
	err       error
	d         csCounts
}

func (r csRest) String() string {
	return fmt.Sprintf("text %q why %q err %v; %v", r.text, r.why, r.err, r.d)
}

// rest is a rest on file at line carrying the hash of its disk bytes (a tab
// showing them); its counts include a close it wrote.
func (e *csEd) rest(file string, line int) csRest { return e.restWith(e.hover, file, line) }

func (e *csEd) restWith(hover func(context.Context, ui.DefRequest) (string, string, error), file string, line int) csRest {
	c0 := e.r.counts()
	at := ui.DefRequest{Path: file, Line: line, Col: 9, Name: "Hello"}
	if b, err := os.ReadFile(filepath.Join(e.r.root, file)); err == nil {
		at.Seen = filestore.Hash(sha256.Sum256(b))
	}
	text, why, err := hover(context.Background(), at)
	time.Sleep(50 * time.Millisecond) // a didClose written reaches the log
	return csRest{text, why, err, e.r.counts().sub(c0)}
}

// warm starts gopls and loads the worktree: cmd-clicks until a rest answers.
func (e *csEd) warm() {
	e.r.t.Helper()
	for end := time.Now().Add(90 * time.Second); ; time.Sleep(200 * time.Millisecond) {
		e.click("a.go", 6)
		if e.rest("a.go", 6).text != "" {
			return
		}
		if time.Now().After(end) {
			e.r.t.Fatal("gopls never answered a rest")
		}
	}
}

func csBoth(t *testing.T, fn func(t *testing.T, real bool)) {
	t.Run("fake", func(t *testing.T) { fn(t, false) })
	t.Run("gopls", func(t *testing.T) { fn(t, true) })
}

// (i) The overlay left by a save, a reload, a discard or a save-as is closed
// by the next cmd-click's own feed before it asks: a rest inside that
// click's flight closes nothing, and the click lands.
func TestHoverClosesSavedClickAfterCleanLands(t *testing.T) {
	csBoth(t, func(t *testing.T, real bool) {
		for _, how := range []string{"save", "reload", "save-as", "discard-new"} {
			r := newCsRig(t, real)
			e := r.editor()
			e.warm()
			file, line := "a.go", 6
			if how == "discard-new" { // a file gopls never had on disk
				file = "n.go"
			}
			e.edit(file, csT1)
			e.click(file, line)
			switch how {
			case "save":
				e.clean("a.go", csT1)
			case "reload", "discard-new":
				e.clean("a.go", "")
			case "save-as":
				e.clean("c.go", "package p\n\nvar Z = 3\n")
			}
			c0 := r.counts()
			got := e.heldClick("a.go", 6)
			opened := r.counts().sub(c0)
			rest := e.rest("a.go", 6)
			r.setHold(false)
			c := <-got
			csLog(t, "%s: the click's feed %v; rest inside its flight: %v; the click: %v", how, opened, rest, c)
			if opened[4] != 1 || rest.d[4] != 0 || rest.d[3] != 0 {
				t.Errorf("%s: the click's feed closed %d, the rest closed %d, opened %d; want 1, 0, 0", how, opened[4], rest.d[4], rest.d[3])
			}
			if !c.jumped() {
				t.Errorf("%s: the click in flight: %v; want it to land", how, c)
			}
			if rest.text == "" {
				t.Errorf("%s: the rest: %v; want an answer", how, rest)
			}
		}
	})
}

// (ii) A save (or a reload, or undo back to the saved text) inside a
// cmd-click's flight that was fed the unsaved text: the rest inside the
// flight closes the overlay and answers; the click is dropped, "ask again",
// as when a second lookup's feed closes it (the generation moved).
func TestHoverClosesSavedSaveInFlightDropsClick(t *testing.T) {
	csBoth(t, func(t *testing.T, real bool) {
		for _, how := range []string{"save", "undo"} {
			r := newCsRig(t, real)
			e := r.editor()
			e.warm()
			e.edit("a.go", csT1)
			got := e.heldClick("a.go", 6)
			if how == "save" {
				e.clean("a.go", csT1)
			} else {
				e.clean("a.go", "")
			}
			rest := e.rest("a.go", 6)
			r.setHold(false)
			c := <-got
			csLog(t, "%s in flight: rest %v; the click: %v", how, rest, c)
			if rest.text == "" || rest.d[0] != 1 || rest.d[1] != 1 || rest.d[4] != 1 || rest.d[3] != 0 {
				t.Errorf("%s: rest %v; want an answer after 1 walk, 1 send, 1 didClose, no didOpen", how, rest)
			}
			if !c.v.Changed || !strings.Contains(c.v.Fallback, "ask again") {
				t.Errorf("%s: the click: %v; want dropped, ask again", how, c)
			}
		}
	})
}

// (iii) No buffer of either editor unsaved during editor 2's cmd-click
// flight: editor 1 saved b.go before it (its overlay still open at gopls),
// editor 2 asks in a.go (its hit in a.go, not in editor 1's file). Inside
// the flight editor 1 rests (this piece), does nothing (control), or
// cmd-clicks (what a lookup's feed did before this piece). A close inside
// a question's flight moves the front's churn (overlay.go, moved): every
// place of the answer then counts as another editor's text, and its hit
// comes back stale (not jumped to). Asserted as it is.
func TestHoverClosesSavedOtherEditorInFlight(t *testing.T) {
	csBoth(t, func(t *testing.T, real bool) {
		for _, how := range []string{"rest", "none", "click"} {
			r := newCsRig(t, real)
			e1, e2 := r.editor(), r.editor()
			e1.warm()
			e2.click("a.go", 6)
			bT := csB + "// editor 1\n"
			e1.edit("b.go", bT)
			e1.click("b.go", 3)
			e1.clean("b.go", bT)
			c0 := r.counts()
			got := e2.heldClick("a.go", 6)
			var by string
			switch how {
			case "rest":
				by = e1.rest("b.go", 3).String()
			case "click":
				c1 := r.counts()
				go e1.click("b.go", 3) // held too; its feed closes first
				r.waitFor(4, c1[4]+1)
				by = "editor 1's click fed: " + r.counts().sub(c1).String()
			}
			r.setHold(false)
			c := <-got
			csLog(t, "%s inside editor 2's flight: %s; whole flight %v; editor 2's click: %v", how, by, r.counts().sub(c0), c)
			if want := how == "none"; c.jumped() != want {
				t.Errorf("%s: editor 2's click landed %v, want %v: %v", how, c.jumped(), want, c)
			}
		}
	})
}

// csLog is t.Logf, also appended to $CS_LOG when set (a passing run's counts).
func csLog(t *testing.T, f string, a ...any) {
	t.Helper()
	t.Logf(f, a...)
	if p := os.Getenv("CS_LOG"); p != "" {
		if fh, err := os.OpenFile(p, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644); err == nil {
			fmt.Fprintf(fh, "%s: %s\n", t.Name(), fmt.Sprintf(f, a...))
			fh.Close()
		}
	}
}

// logLines is the gopls log's lines so far (method and the document's URI).
func (r *csRig) logLines() []string {
	b, _ := os.ReadFile(r.log)
	return strings.Split(strings.TrimRight(string(b), "\n"), "\n")
}

// closedSince is the files (base names) closed at gopls after line mark.
func (r *csRig) closedSince(mark int) []string {
	time.Sleep(100 * time.Millisecond) // a didClose written reaches the log
	var out []string
	for _, l := range r.logLines()[mark:] {
		if m, u, ok := strings.Cut(l, " "); ok && m == "textDocument/didClose" {
			out = append(out, filepath.Base(u))
		}
	}
	slices.Sort(out)
	return out
}

// staleA leaves a.go's overlay open after a save: edit, cmd-click, save.
func (e *csEd) staleA() {
	e.edit("a.go", csT1)
	e.click("a.go", 6)
	e.clean("a.go", csT1)
}

// The reviewer's first question, "a rest that sends or opens anything": a
// tab turning unsaved at each point of a rest that can be ordered by hand
// (the unsaved list's nth read: 1 the first check, 2 the check in the slot,
// 3 the rest step's read, 4 the check after the answer). The rest writes no
// didOpen and no didChange, and refuses: it never answers for text the tab
// does not show.
func TestHoverClosesSavedRestSendsNothing(t *testing.T) {
	type turn struct {
		name string
		at   int
		file string // made unsaved; a.go: the saved file typed in again
	}
	turns := []turn{{"before the first check", 1, "a.go"}, {"before the slot's check", 2, "a.go"},
		{"before the rest step reads, the saved file", 3, "a.go"}, {"before the rest step reads, a file never sent", 3, "b.go"},
		{"after the rest step, before the answer is given", 4, "a.go"}}
	csBoth(t, func(t *testing.T, real bool) {
		for _, tn := range turns {
			r := newCsRig(t, real)
			e := r.editor()
			e.warm()
			e.staleA()
			e.mu.Lock()
			e.calls = 0
			e.hook = func(n int) {
				if n == tn.at {
					e.bufs = append(e.bufs, ui.Unsaved{Path: tn.file, Text: snap(strings.Replace(csFiles[tn.file], "Hello()", "Hello() + 2", 1))})
				}
			}
			e.mu.Unlock()
			rest := e.rest("a.go", 6)
			csLog(t, "%s (%s): %v", tn.name, tn.file, rest)
			if rest.d[3] != 0 || rest.d[6] != 0 {
				t.Errorf("%s: the rest wrote didOpen %d, didChange %d; want none", tn.name, rest.d[3], rest.d[6])
			}
			if rest.text != "" || rest.why != "unsaved buffer" {
				t.Errorf("%s: %v; want silent, unsaved buffer", tn.name, rest)
			}
			if tn.at == 3 && tn.file == "a.go" && rest.d[4] != 0 {
				t.Errorf("%s: the rest closed %d; an unsaved buffer's overlay stays", tn.name, rest.d[4])
			}
		}
	})
}

// The reviewer's second question, "a close of an overlay whose buffer is
// unsaved", under form S: editor 1 holds a.go saved and b.go unsaved (both
// fed) and n.go unsaved (never fed); editor 2 holds c.go unsaved and d.go
// saved (both fed). While an editor has any unsaved buffer its rest step
// closes nothing and the generation stays; with none, it closes exactly its
// own saved overlays, never the other editor's.
func TestHoverClosesSavedClosesOnlySaved(t *testing.T) {
	r := newCsRig(t, false)
	e1, e2 := r.editor(), r.editor()
	e1.warm()
	e1.edit("a.go", csT1)
	e1.edit("b.go", csB+"// unsaved\n")
	e1.click("a.go", 6)
	e1.cleanOnly("a.go", csT1)
	e1.edit("n.go", "package p\n")
	e2.edit("c.go", csFiles["c.go"]+"// unsaved\n")
	e2.edit("d.go", csFiles["d.go"]+"// saved\n")
	e2.click("c.go", 3)
	e2.cleanOnly("d.go", csFiles["d.go"]+"// saved\n")
	for _, s := range []struct {
		e    *csEd
		name string
		save func(e *csEd) // before the rest step
		want string
	}{
		{e1, "editor 1 (b.go, n.go unsaved)", nil, ""},
		{e2, "editor 2 (c.go unsaved)", nil, ""},
		{e1, "editor 1 (n.go unsaved)", func(e *csEd) { e.cleanOnly("b.go", csB+"// unsaved\n") }, ""},
		{e1, "editor 1 (none unsaved)", func(e *csEd) { e.clean("n.go", "") }, "a.go b.go"},
		{e2, "editor 2 (none unsaved)", func(e *csEd) { e.clean("c.go", csFiles["c.go"]+"// unsaved\n") }, "c.go d.go"},
		{e1, "editor 1 again", nil, ""},
	} {
		if s.save != nil {
			s.save(s.e)
		}
		s.e.f.mu.Lock()
		g0 := s.e.f.gen
		s.e.f.mu.Unlock()
		mark, c0 := len(r.logLines()), r.counts()
		s.e.restStep()
		got := r.closedSince(mark)
		d := r.counts().sub(c0)
		s.e.f.mu.Lock()
		g := s.e.f.gen - g0
		s.e.f.mu.Unlock()
		csLog(t, "%s's rest step: closed %v, generation +%d; %v", s.name, got, g, d)
		if want := strings.Fields(s.want); !slices.Equal(got, want) || d[3] != 0 || d[6] != 0 || g != uint64(len(want)) {
			t.Errorf("%s's rest step closed %v (didOpen %d, didChange %d, generation +%d); want %v, nothing sent, the generation up by the closes", s.name, got, d[3], d[6], g, want)
		}
	}
}

// The fault: edit, cmd-click while unsaved, save. The first rest closes the
// overlay, walks, sends and answers; the next, and one in another file,
// answer as is.
func TestHoverClosesSavedFault(t *testing.T) {
	csBoth(t, func(t *testing.T, real bool) {
		r := newCsRig(t, real)
		e := r.editor()
		e.warm()
		e.staleA()
		rests := []csRest{e.rest("a.go", 6), e.rest("a.go", 6), e.rest("b.go", 3)}
		csLog(t, "rest 1 %v; rest 2 %v; rest in b.go %v", rests[0], rests[1], rests[2])
		if d := rests[0].d; rests[0].text == "" || d[0] != 1 || d[1] != 1 || d[4] != 1 || d[3] != 0 || d[6] != 0 {
			t.Errorf("rest 1: %v; want an answer after 1 walk, 1 send, 1 didClose", rests[0])
		}
		if real && !strings.Contains(rests[0].text, "Hello says yo.") {
			t.Errorf("rest 1: %q; want the saved text's doc", rests[0].text)
		}
		for i, rs := range rests[1:] {
			if rs.text == "" || rs.d[0] != 0 || rs.d[1] != 0 || rs.d[4] != 0 {
				t.Errorf("rest %d: %v; want an answer as is", i+2, rs)
			}
		}
	})
}

// A save rewritten on disk after it (a formatter, another program): the
// tab reloads; the first rest answers from the disk's text.
func TestHoverClosesSavedFormatterRewrite(t *testing.T) {
	csBoth(t, func(t *testing.T, real bool) {
		r := newCsRig(t, real)
		e := r.editor()
		e.warm()
		e.staleA()
		e.clean("a.go", strings.Replace(hoverSrc, "hi.", "fm.", 1))
		r1, r2 := e.rest("a.go", 6), e.rest("a.go", 6)
		csLog(t, "after the rewrite: rest 1 %v; rest 2 %v", r1, r2)
		if r1.text == "" || r1.d[0] != 1 || r1.d[1] != 1 || r1.d[4] != 1 || real && !strings.Contains(r1.text, "Hello says fm.") {
			t.Errorf("rest 1: %v; want the rewritten text's answer after 1 walk, 1 send, 1 didClose", r1)
		}
		if r2.text == "" || r2.d[0] != 0 || r2.d[1] != 0 {
			t.Errorf("rest 2: %v; want an answer as is", r2)
		}
	})
}

// A failed save: the buffer stays unsaved; a rest refuses and does nothing.
func TestHoverClosesSavedFailedSave(t *testing.T) {
	r := newCsRig(t, false)
	e := r.editor()
	e.warm()
	e.edit("a.go", csT1)
	e.click("a.go", 6)
	rest := e.rest("a.go", 6) // the save failed: disk and buffer as they were
	csLog(t, "after a failed save: %v", rest)
	if rest.why != "unsaved buffer" || rest.d != (csCounts{}) {
		t.Errorf("%v; want silent, unsaved buffer, nothing done", rest)
	}
}

// gopls not running (StopNow), loading (a first question held), the mode
// index only, lookups off: with a saved file's overlay left open, a rest
// says what it said before this piece (hoverFunc, no rest step), sends no
// text and starts no gopls. Whether its close is written is asserted as run.
func TestHoverClosesSavedStates(t *testing.T) {
	for _, st := range []string{"stopped", "loading", "index", "off"} {
		r := newCsRig(t, false)
		e := r.editor()
		if st == "loading" {
			if _, err := r.ws.Refresh(context.Background()); err != nil {
				t.Fatal(err)
			}
			e.edit("a.go", csT1)
			got := e.heldClick("a.go", 6) // its feed opens the overlay; gopls loads, held
			defer func() { r.setHold(false); <-got }()
			for end := time.Now().Add(10 * time.Second); e.h.Status() != front.StatusLoading; time.Sleep(5 * time.Millisecond) {
				if time.Now().After(end) {
					t.Fatalf("status %q, want loading", e.h.Status())
				}
			}
			e.clean("a.go", csT1)
		} else {
			e.warm()
			e.staleA()
		}
		switch st {
		case "stopped":
			e.h.StopNow()
			for end := time.Now().Add(10 * time.Second); e.h.Gopls() != nil; time.Sleep(5 * time.Millisecond) {
				if time.Now().After(end) {
					t.Fatal("gopls still running after StopNow")
				}
			}
		case "index":
			e.h.SetMode(front.ModeIndex)
		case "off":
			e.h.SetMode(front.ModeOff)
		}
		before := e.restWith(e.plain, "a.go", 6)
		after := e.rest("a.go", 6)
		csLog(t, "%s: before this piece %v; the rest %v", st, before, after)
		if before.why != after.why || before.text != "" || after.text != "" {
			t.Errorf("%s: before %v, after %v; want the same silence", st, before, after)
		}
		if d := after.d; d[0] != 0 || d[1] != 0 || d[3] != 0 || d[6] != 0 || d[2] != 0 {
			t.Errorf("%s: the rest %v; want no walk, no send, no hover asked", st, after)
		}
		if st == "loading" {
			if after.d[4] != 1 {
				t.Errorf("loading: the rest closed %d; run: its close is written into the loading gopls", after.d[4])
			}
		} else if after.d[4] != 0 {
			t.Errorf("%s: the rest wrote didClose %d; want none (gopls not held)", st, after.d[4])
		}
		if st == "stopped" && e.h.Gopls() != nil {
			t.Errorf("stopped: the rest started gopls")
		}
	}
}

// Shutdown of the lookups while a rest's close runs: the rest returns, and
// gopls is gone (the rig's cleanup checks its PIDs).
func TestHoverClosesSavedShutdownDuringClose(t *testing.T) {
	for i := range 8 {
		r := newCsRig(t, false)
		e := r.editor()
		e.warm()
		e.staleA()
		done := make(chan csRest, 1)
		go func() { done <- e.rest("a.go", 6) }()
		time.Sleep(time.Duration(i) * time.Millisecond)
		c, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		err := r.fr.Shutdown(c)
		cancel()
		select {
		case rest := <-done:
			csLog(t, "shutdown %d ms into a rest: %v; shutdown err %v", i, rest, err)
			if rest.d[3] != 0 || rest.d[6] != 0 {
				t.Errorf("%d: the rest sent text: %v", i, rest)
			}
		case <-time.After(15 * time.Second):
			t.Fatalf("%d: a rest did not return after Shutdown", i)
		}
	}
}

// The two-editor limit, asserted as it is: editor 2's saved buffer keeps
// editor 1's rests silent until editor 2 rests or looks up.
func TestHoverClosesSavedOtherEditorLimit(t *testing.T) {
	csBoth(t, func(t *testing.T, real bool) {
		for _, until := range []string{"rest", "cmd-click"} {
			r := newCsRig(t, real)
			e1, e2 := r.editor(), r.editor()
			e1.warm()
			bT := csB + "// editor 2\n"
			e2.edit("b.go", bT)
			e2.click("b.go", 3)
			e2.clean("b.go", bT)
			silent := e1.rest("a.go", 6)
			if until == "rest" {
				e2.rest("b.go", 3)
			} else {
				e2.click("b.go", 3)
			}
			after := e1.rest("a.go", 6)
			csLog(t, "editor 1 after editor 2's save: %v; after editor 2's %s: %v", silent, until, after)
			if silent.why != "unsaved buffer" || silent.d[4] != 0 {
				t.Errorf("editor 1's rest after editor 2's save: %v; want silent, unsaved buffer, closing nothing of editor 2's", silent)
			}
			if after.text == "" {
				t.Errorf("editor 1's rest after editor 2's %s: %v; want an answer", until, after)
			}
		}
	})
}

// A rest, a cmd-click and a save at once, many times (the lead runs it
// under -race): nothing hangs, and once all is saved a rest answers. (What
// a rest sends is not counted here: the click's feed writes beside it;
// RestSendsNothing orders that by hand.)
func TestHoverClosesSavedRestClickSaveAtOnce(t *testing.T) {
	r := newCsRig(t, false)
	e := r.editor()
	e.warm()
	var wg sync.WaitGroup
	for i := range 40 {
		text := strings.Replace(hoverSrc, "hi.", fmt.Sprintf("%02d.", i), 1)
		e.edit("a.go", text)
		wg.Add(3)
		go func() { defer wg.Done(); e.rest("a.go", 6) }()
		go func() { defer wg.Done(); e.click("a.go", 6) }()
		go func() { defer wg.Done(); e.clean("a.go", text) }()
		ch := make(chan struct{})
		go func() { wg.Wait(); close(ch) }()
		select {
		case <-ch:
		case <-time.After(30 * time.Second):
			t.Fatalf("round %d: a rest, a click and a save did not all return", i)
		}
	}
	e.click("a.go", 6)
	rest := e.rest("a.go", 6)
	csLog(t, "after 40 rounds, all saved: %v", rest)
	if rest.text == "" {
		t.Errorf("after the rounds: %v; want an answer", rest)
	}
}
