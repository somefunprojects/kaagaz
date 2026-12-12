package embed

// Freeze review (2026-11-26): the host froze 4-5 s after the person
// cmd-clicked into the editor and scrolled. The promise attacked here: the
// editor never holds the host's UI thread for more than a frame's worth of
// work, and never deadlocks it.
//
// On macOS the client's Event and Frame run on the view's goroutine WHILE
// the main thread waits for them (backend/giosurface/README.md, "Threading":
// "The client (Event, Frame) runs on the view's own goroutine while the main
// thread waits for it"). So every Frame and Event call below is time the
// host's (Fyne's) main thread is held. The Editor's own methods are called
// by the host on its UI thread, so their duration is held time too.
//
// This file is the rig: a surface maker that times every Frame and Event
// the view's goroutine makes, and a watchdog that sees a call that never
// returns.

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/internal/loadbudget"
	"github.com/somefunprojects/kaagaz/internal/testgit"

	"github.com/somefunprojects/kaagaz/port"
)

// freezeBudget is a frame's worth of work: no single call the host's UI
// thread waits for may take longer (stated by the brief: 50 ms per call),
// scaled by how loaded the machine is (internal/loadbudget; front ruling
// 2026-11-26).
func freezeBudget() time.Duration { return loadbudget.Budget(50 * time.Millisecond) }

// freezeHang is how long a call may stay inside before it counts as a
// deadlock (the host is frozen for good).
const freezeHang = 10 * time.Second

type freezeCall struct {
	what string
	d    time.Duration
	at   time.Duration // since the rig was made
}

// freezeRec records every UI-thread call.
type freezeRec struct {
	t0    time.Time
	mu    sync.Mutex
	calls []freezeCall
	// in is the start (UnixNano) and kind of the call in progress, 0 if none.
	in     atomic.Int64
	inWhat atomic.Value
}

func newFreezeRec() *freezeRec {
	r := &freezeRec{t0: time.Now()}
	r.inWhat.Store("")
	return r
}

func (r *freezeRec) run(what string, fn func()) {
	start := time.Now()
	r.inWhat.Store(what)
	r.in.Store(start.UnixNano())
	defer func() {
		r.in.Store(0)
		d := time.Since(start)
		r.mu.Lock()
		r.calls = append(r.calls, freezeCall{what: what, d: d, at: start.Sub(r.t0)})
		r.mu.Unlock()
	}()
	fn()
}

// stuck says whether a call has been inside for longer than freezeHang.
func (r *freezeRec) stuck() (string, time.Duration, bool) {
	s := r.in.Load()
	if s == 0 {
		return "", 0, false
	}
	d := time.Since(time.Unix(0, s))
	return r.inWhat.Load().(string), d, d > freezeHang
}

// mark returns the index of the next call: calls from here on are the
// ones a later worst() looks at.
func (r *freezeRec) mark() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.calls)
}

// worst is the longest call since mark, and how many went over budget.
func (r *freezeRec) worst(from int) (freezeCall, int, int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	var w freezeCall
	over := 0
	for _, c := range r.calls[from:] {
		if c.d > w.d {
			w = c
		}
		if c.d > freezeBudget() {
			over++
		}
	}
	return w, over, len(r.calls) - from
}

// top lists the n longest calls since mark, for the failure message.
func (r *freezeRec) top(from, n int) string {
	r.mu.Lock()
	cs := append([]freezeCall(nil), r.calls[from:]...)
	r.mu.Unlock()
	sort.Slice(cs, func(i, j int) bool { return cs[i].d > cs[j].d })
	var b strings.Builder
	for i := 0; i < n && i < len(cs); i++ {
		fmt.Fprintf(&b, "  %-28s %8.1f ms at +%.2fs\n", cs[i].what, float64(cs[i].d.Microseconds())/1000, cs[i].at.Seconds())
	}
	return b.String()
}

// timedClient is the workspace client as the view's goroutine sees it,
// each Frame and Event timed.
type timedClient struct {
	port.Client
	rec *freezeRec
}

func (c *timedClient) Frame(h port.Host, f port.FrameInfo, cv port.Canvas, s port.Shaper) {
	c.rec.run("Frame", func() { c.Client.Frame(h, f, cv, s) })
}

func (c *timedClient) Event(h port.Host, e port.Event) {
	c.rec.run(fmt.Sprintf("Event %T", e), func() { c.Client.Event(h, e) })
}

func (c *timedClient) SetWake(fn func()) {
	if wk, ok := c.Client.(port.Wakeable); ok {
		wk.SetWake(fn)
	}
}

type freezeRig struct {
	*rig
	rec *freezeRec
}

// newFreezeRig is newRig with every Frame and Event of the view timed.
func newFreezeRig(t *testing.T, o Options) *freezeRig {
	t.Helper()
	loadbudget.Watch(t)
	rec := newFreezeRec()
	fm := &fakeMaker{}
	mk := func(c port.Client, so surfaceOptions) (surface, error) {
		return fm.make(&timedClient{Client: c, rec: rec}, so)
	}
	r := &rig{t: t, h: &host{t: t}, m: fm}
	if o.Deliver == nil {
		o.Deliver = r.h.deliver
	}
	if o.OnEvent == nil {
		o.OnEvent = r.h.onEvent
	}
	var ed *Editor
	var err error
	rec.run("New", func() { ed, err = newEditor(o, mk) })
	if err != nil {
		t.Fatal(err)
	}
	r.ed = ed
	rec.run("Attach", func() { err = ed.Attach(1) })
	if err != nil {
		t.Fatal(err)
	}
	r.sf = fm.last()
	stop := make(chan struct{})
	go func() { // the watchdog: a call that never returns is a frozen host
		tk := time.NewTicker(500 * time.Millisecond)
		defer tk.Stop()
		for {
			select {
			case <-stop:
				return
			case <-tk.C:
				if what, d, ok := rec.stuck(); ok {
					buf := make([]byte, 4<<20)
					buf = buf[:runtime.Stack(buf, true)]
					t.Errorf("FREEZE: %s has held the host's UI thread for %v (deadlock budget %v); goroutines:\n%s", what, d.Round(time.Millisecond), freezeHang, buf)
					return
				}
			}
		}
	}()
	t.Cleanup(func() {
		close(stop)
		done := make(chan struct{})
		go func() { r95Close(ed); close(done) }()
		select {
		case <-done:
		case <-time.After(20 * time.Second):
			t.Error("Close (r95Close) did not return in 20 s")
		}
		select {
		case <-ed.Done():
		case <-time.After(20 * time.Second):
			t.Error("Close did not finish")
		}
	})
	return &freezeRig{rig: r, rec: rec}
}

// host calls fn as the host does, on its UI thread, timed.
func (fr *freezeRig) host(what string, fn func()) time.Duration {
	start := time.Now()
	fr.rec.run(what, fn)
	return time.Since(start)
}

// scroll sends n scroll events at the pane, as a trackpad does, one every
// 8 ms (each delivered while the host's UI thread waits).
func (fr *freezeRig) scroll(n int, dy float32) {
	for i := 0; i < n; i++ {
		fr.sf.event(port.ScrollEvent{Pos: port.Point{X: 600, Y: 350}, Delta: port.Point{Y: dy}, Precise: true})
		time.Sleep(8 * time.Millisecond)
	}
}

// requireUnder fails when a call since mark held the host's UI thread
// longer than freezeBudget; it prints the measured worst either way.
func (fr *freezeRig) requireUnder(t *testing.T, label string, from int) {
	t.Helper()
	w, over, n := fr.rec.worst(from)
	t.Logf("%s: worst UI-thread call %s %.1f ms (budget %v); %d of %d calls over budget", label, w.what, float64(w.d.Microseconds())/1000, freezeBudget(), over, n)
	if w.d > freezeBudget() {
		t.Errorf("%s: the host's UI thread was held %.1f ms by %s (budget %v; %d of %d calls over); longest:\n%s",
			label, float64(w.d.Microseconds())/1000, w.what, freezeBudget(), over, n, fr.rec.top(from, 8))
	}
}

// ---------------------------------------------------------------- repos

func freezeGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := testgit.Command(dir, append([]string{"-c", "user.name=t", "-c", "user.email=t@example.invalid", "-c", "core.fsmonitor=false"}, args...)...)
	cmd.Env = testgit.Env("GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

// freezeGoFile is a small Go file whose body depends on i and v.
func freezeGoFile(i, v, lines int) string {
	var b strings.Builder
	fmt.Fprintf(&b, "package p%d\n\n", i%50)
	for j := 0; j < lines; j++ {
		fmt.Fprintf(&b, "func F%d_%d() int { return %d }\n\n", i, j, j*v+i)
	}
	return b.String()
}

// freezeRepo makes a git repository of n Go files (each `lines` functions)
// in nested directories, commits it, then changes every function of every
// file in the working tree: a review of n changed files, n*lines hunks.
// a.go (the sample) is there unchanged, for Open. It returns the root and
// HEAD.
func freezeRepo(t *testing.T, n, lines int) (string, string) {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git")
	}
	// The repository sits beside 1500 others, as a work repo sits in
	// ~/code: path resolution that lists ancestor directories pays for
	// them, on any machine (not only one with a crowded $TMPDIR).
	parent := t.TempDir()
	for i := 0; i < 1500; i++ {
		if err := os.Mkdir(filepath.Join(parent, fmt.Sprintf("other%04d", i)), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	root := filepath.Join(parent, "work")
	if err := os.Mkdir(root, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "a.go"), []byte(sample), 0o644); err != nil {
		t.Fatal(err)
	}
	write := func(v int) {
		for i := 0; i < n; i++ {
			p := filepath.Join(root, fmt.Sprintf("pkg%03d", i%200), fmt.Sprintf("sub%02d", (i/200)%40), fmt.Sprintf("f%05d.go", i))
			if v == 1 {
				if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
					t.Fatal(err)
				}
			}
			if err := os.WriteFile(p, []byte(freezeGoFile(i, v, lines)), 0o644); err != nil {
				t.Fatal(err)
			}
		}
	}
	write(1)
	freezeGit(t, root, "init", "-q", "-b", "main")
	freezeGit(t, root, "add", "-A")
	freezeGit(t, root, "commit", "-q", "-m", "base")
	head := freezeGit(t, root, "rev-parse", "HEAD")
	write(2)
	return root, head
}
