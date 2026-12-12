package ui

// R102: a frame never asks the file system to name a file, whichever
// goroutine called in before it. The workspace knew its UI goroutine only
// from events and from the frame's jobs (runJobs, after the review's poll),
// so a frame after an event from another goroutine (or a frame on a new
// goroutine: a subtest's, TestControlShowBadRefsChangeNothing) took a
// review load in its poll and built the rows with rel's disk naming
// (relDisk: Names.same, lstat) on the host's thread.
//
// The rig makes that order certain: an event from another goroutine;
// then a reload read with no frame or event running, so its result waits
// (rvRes) and no event's poll takes it first; then frames on the test's.

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/agentport/fake"
	"github.com/somefunprojects/kaagaz/comments"
	"github.com/somefunprojects/kaagaz/internal/diskguard"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/review/bytetext"
	"github.com/somefunprojects/kaagaz/review/changeset"
	"github.com/somefunprojects/kaagaz/review/diffcore"
	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/review/wsfacts"
	"github.com/somefunprojects/kaagaz/wire"
)

// r102FrameRig is a workspace whose review is shown, with a frame counter
// of the file system calls a frame's goroutine makes while it is in Frame.
type r102FrameRig struct {
	t    *testing.T
	l    *Loop
	w    *Workspace
	s    *surface
	real string // the workspace's directory (the root may be a link to it)

	frameG atomic.Uint64 // the goroutine whose frames are counted
	in     atomic.Bool
	mu     sync.Mutex
	hits   []string
}

func newR102FrameRig(t *testing.T, linkedRoot bool) *r102FrameRig {
	t.Helper()
	dir := t.TempDir()
	real := filepath.Join(dir, "ws")
	commit, err := NewScratchWorkspace(real, map[string]string{
		"a.go": r801Old, "pkg/b.go": "package pkg\n\nvar b = 1\n", "pkg/ünï.go": "package pkg\n\nvar u = 1\n",
	})
	if err != nil {
		t.Fatal(err)
	}
	for name, text := range map[string]string{"a.go": r801New, "pkg/b.go": "package pkg\n\nvar b = 2\n", "pkg/ünï.go": "package pkg\n\nvar u = 2\n"} {
		if err := os.WriteFile(filepath.Join(real, filepath.FromSlash(name)), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	root := real
	if linkedRoot {
		root = filepath.Join(dir, "link")
		if err := os.Symlink(real, root); err != nil {
			t.Fatal(err)
		}
	}
	r := &r102FrameRig{t: t, real: real}
	r.frameG.Store(goid())
	stop := diskguard.Observe(func(op, path string) {
		if r.in.Load() && goid() == r.frameG.Load() {
			r.mu.Lock()
			r.hits = append(r.hits, op+" "+path)
			r.mu.Unlock()
		}
	})
	t.Cleanup(stop)
	l, err := OpenLoop(LoopOptions{Root: root, StateDir: filepath.Join(dir, "state"), Base: commit, Open: "a.go", Font: testFont(), ManualAgent: true, Strict: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	r.l, r.w = l, l.W
	r.s = newSurface(t, l.W)
	r.w.Event(r.s.h, port.FocusEvent{Focused: true})
	r.s.settle()
	r.s.until("the review", func() bool { return r.w.CodeView() && len(r.w.ReviewItems()) >= 3 && !r.w.Busy() })
	return r
}

// frame is one frame on the test's goroutine, its file system calls counted.
func (r *r102FrameRig) frame() {
	r.in.Store(true)
	r.s.frame()
	r.in.Store(false)
}

// eventElsewhere delivers an event from another goroutine, as a host whose
// events and frames come from different goroutines (or a control request's
// caller) may.
func (r *r102FrameRig) eventElsewhere() {
	done := make(chan struct{})
	go func() {
		defer close(done)
		r.w.Event(r.s.h, port.FocusEvent{Focused: true})
	}()
	<-done
}

// reloadWaiting reads the review again with no frame running: when it
// returns, the load's result waits for the next frame's poll.
func (r *r102FrameRig) reloadWaiting() {
	r.t.Helper()
	before := r.w.rv.loads
	r.w.loadReview() // on the test's goroutine: the UI goroutine so far
	for end := time.Now().Add(20 * time.Second); ; time.Sleep(time.Millisecond) {
		r.w.mu.Lock()
		got := r.w.rvRes != nil
		r.w.mu.Unlock()
		if got {
			break
		}
		if time.Now().After(end) {
			r.t.Fatal("the review's reload never came")
		}
	}
	if r.w.rv.loads != before {
		r.t.Fatal("premise: a frame took the reload")
	}
}

func (r *r102FrameRig) noHits(when string) {
	r.t.Helper()
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.hits) > 0 {
		r.t.Fatalf("%s: a frame asked the file system (%d calls), first: %s", when, len(r.hits), r.hits[0])
	}
}

func (r *r102FrameRig) paths() []string {
	var out []string
	for _, it := range r.w.ReviewItems() {
		out = append(out, it.Path)
	}
	slices.Sort(out)
	return slices.Compact(out)
}

func (r *r102FrameRig) wantPaths(want ...string) {
	r.t.Helper()
	end := time.Now().Add(20 * time.Second)
	for r.w.Busy() || !slices.Equal(r.paths(), want) {
		if time.Now().After(end) {
			r.t.Fatalf("the review names %q, want %q", r.paths(), want)
		}
		r.s.frame()
		time.Sleep(2 * time.Millisecond)
	}
}

func TestR102FrameAfterOtherGoroutineEventNamesNothingOnDisk(t *testing.T) {
	for _, linked := range []bool{false, true} {
		name := "plain root"
		if linked {
			name = "symlinked root"
		}
		t.Run(name, func(t *testing.T) {
			r := newR102FrameRig(t, linked)
			r.wantPaths("a.go", "pkg/b.go", "pkg/ünï.go")
			// a file comes, one is renamed mid-review: the reload's rows
			// carry names never seen before
			if err := os.WriteFile(filepath.Join(r.real, "pkg", "c.go"), []byte("package pkg\n\nvar c = 3\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			for from, to := range map[string]string{"ünï.go": "ünï2.go", "b.go": "B.go"} { // the second re-cased
				if err := os.Rename(filepath.Join(r.real, "pkg", from), filepath.Join(r.real, "pkg", to)); err != nil {
					t.Fatal(err)
				}
			}
			r.eventElsewhere() // its own poll would take a load waiting now
			r.reloadWaiting()
			loads := r.w.rv.loads
			r.frame() // its poll takes the reload and builds the rows
			if r.w.rv.loads == loads {
				t.Fatal("premise: the frame did not take the reload")
			}
			r.frame() // a second frame after the same event
			r.noHits("after an event from another goroutine")
			r.wantPaths("a.go", "pkg/B.go", "pkg/c.go", "pkg/ünï2.go")
		})
	}
}

// TestR102FrameOnANewGoroutineNamesNothingOnDisk: a frame from a goroutine
// that never called in before (a subtest's) is the UI goroutine from its
// first line.
func TestR102FrameOnANewGoroutineNamesNothingOnDisk(t *testing.T) {
	r := newR102FrameRig(t, false)
	if err := os.WriteFile(filepath.Join(r.real, "pkg", "c.go"), []byte("package pkg\n\nvar c = 3\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	r.reloadWaiting()
	done := make(chan struct{})
	go func() {
		defer close(done)
		r.frameG.Store(goid())
		r.frame()
		r.frame()
	}()
	<-done
	r.frameG.Store(goid())
	r.noHits("a frame on a new goroutine")
	r.wantPaths("a.go", "pkg/b.go", "pkg/c.go", "pkg/ünï.go")
}

// TestR102ControlShowNamesNothingOnDiskInAFrame: the control socket's path.
// A request's references are resolved on the server's goroutine (resolve,
// shortRef: EvalSymlinks, fileid.Real) and only the change it makes runs in
// a frame (Control.do). Here a request names a file through a link and
// through a missing one, after an event from another goroutine and with
// a review reload waiting for the frame: the frames the request is pumped
// with make no file system call (the armed guard's hits, In a Frame).
func TestR102ControlShowNamesNothingOnDiskInAFrame(t *testing.T) {
	if !diskguard.Armed() {
		t.Skip("the guard is not armed (KAAGAZ_BIGREPO)")
	}
	x := newControlled(t)
	refsFiles(t, x)
	if err := os.Symlink(filepath.Join(x.root, "pkg", "b.go"), filepath.Join(x.root, "pkg", "bb.go")); err != nil {
		t.Fatal(err)
	}
	x.s.settle()
	done := make(chan struct{})
	go func() { defer close(done); x.l.W.Event(x.s.h, port.FocusEvent{Focused: true}) }()
	<-done
	x.l.W.loadReview()
	for end := time.Now().Add(20 * time.Second); ; time.Sleep(time.Millisecond) {
		x.l.W.mu.Lock()
		got := x.l.W.rvRes != nil
		x.l.W.mu.Unlock()
		if got {
			break
		}
		if time.Now().After(end) {
			t.Fatal("the review's reload never came")
		}
	}
	diskguard.Take() // from here, this test's
	link := filepath.Join(x.root, "pkg", "bb.go")
	if _, err := x.show(t, wire.ShowRequest{Kind: wire.ShowRefs, Refs: []wire.Ref{ref(t, "pkg/b.go:1-3"), ref(t, link+":3")}}); err == nil || !strings.Contains(err.Error(), "overlaps reference 1") {
		t.Fatalf("two spellings of one file: %v", err)
	}
	if _, err := x.show(t, wire.ShowRequest{Kind: wire.ShowRefs, Refs: []wire.Ref{ref(t, "pkg/c.go:1"), ref(t, "pkg/nope.go:1")}}); err == nil {
		t.Fatal("a missing file was shown")
	}
	v, err := x.show(t, wire.ShowRequest{Kind: wire.ShowFile, Ref: ref(t, link+":2")})
	if err != nil || v.Path != "pkg/b.go" {
		t.Fatalf("a file through a link: %+v, %v", v, err)
	}
	for range 2 {
		x.s.frame()
	}
	for _, h := range diskguard.Take() {
		if !h.Allowed {
			t.Errorf("a %s asked the file system: %s %s\n%s", h.In, h.Op, h.Path, h.Stack)
		}
	}
}

// TestR102BuildOfAnOlderLoadNamesByItsOwnLoad: a load that lands while the
// code view builds the one before is patched in at the build's end (R103
// Stage 0 part 3), and the build goes on meanwhile; it names its items by
// its own load's names, not the newer one's (which may not have them), and
// keepNames keeps them till it ends. Before, the rest of the build named
// pkg/link.go by its own spelling (relNow), a second document for
// pkg/real.go (R102 names review).
func TestR102BuildOfAnOlderLoadNamesByItsOwnLoad(t *testing.T) {
	dir := t.TempDir()
	real := filepath.Join(dir, "ws")
	files := map[string]string{"a.go": "package main\n\nfunc main() {}\n", "pkg/first.go": "package pkg\n\nvar first = 1\n", "pkg/real.go": "package pkg\n\nvar second = 1\n"}
	for name, text := range files {
		p := filepath.Join(real, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink("real.go", filepath.Join(real, "pkg", "link.go")); err != nil {
		t.Skip(err)
	}
	book, err := comments.OpenBook(&comments.MemJournal{}, comments.Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = book.Close() })
	var phase atomic.Int32
	change := func(path, old, neu string) *changeset.FileChange {
		res, _ := diffcore.Diff(context.Background(), bytetext.New([]byte(old)), bytetext.New([]byte(neu)), diffcore.Options{})
		return &changeset.FileChange{Status: changeset.Modified, OldPath: path, NewPath: path,
			Old:     changeset.Entry{Mode: changeset.ModeFile, Data: []byte(old), Size: int64(len(old))},
			New:     changeset.Entry{Mode: changeset.ModeFile, Data: []byte(neu), Size: int64(len(neu))},
			Changes: []changeset.Change{{Kind: changeset.KindHunk, Path: path, Hunks: res.Hunks}}}
	}
	load := func(context.Context, string, changeset.Options) (*changeset.ChangeSet, *wsfacts.Facts, error) {
		fs := []*changeset.FileChange{change("pkg/first.go", "package pkg\n\nvar first = 0\n", files["pkg/first.go"])}
		if phase.Load() == 1 {
			fs = append(fs, change("pkg/link.go", "package pkg\n\nvar second = 0\n", files["pkg/real.go"]))
		}
		id := "1111111111111111111111111111111111111111"
		return &changeset.ChangeSet{Dir: real, Base: changeset.Rev{Spec: "HEAD", ID: id, Tree: id, Source: changeset.SourceRepository}, Files: fs}, &wsfacts.Facts{}, nil
	}
	w, err := New(Config{Root: real, Base: "1111111111111111111111111111111111111111", Book: book, Marks: reviewdoc.NewMemStore(),
		Port: fake.New(), Font: testFont(), Strict: true, ReviewLoad: load}, "a.go")
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	s := newSurface(t, w)
	w.Event(s.h, port.FocusEvent{Focused: true})
	s.settle()
	wasStep := codeStep
	codeStep = 100 // a build of several frames
	defer func() { codeStep = wasStep }()
	waitLoad := func() {
		for end := time.Now().Add(10 * time.Second); ; time.Sleep(time.Millisecond) {
			w.mu.Lock()
			ready := w.rvRes != nil
			w.mu.Unlock()
			if ready {
				return
			}
			if time.Now().After(end) {
				t.Fatal("the load never came")
			}
		}
	}
	phase.Store(1)
	w.loadReview()
	waitLoad()
	s.frame() // takes L1, begins its build
	if !w.codeBuilding() {
		t.Fatal("premise: L1's build ended in one frame")
	}
	d1 := w.rv.code.doc
	phase.Store(2)
	w.loadReview()
	waitLoad()
	byLink := func() bool { return w.tabs["pkg/link.go"] != nil || w.rv.code.bufs.held["pkg/link.go"] }
	for end := time.Now().Add(10 * time.Second); w.codeBuilding() && w.rv.code.doc == d1; {
		if time.Now().After(end) {
			t.Fatal("L1's build never ended")
		}
		s.frame()
		if byLink() {
			t.Fatal("the build of L1 named pkg/link.go by its own spelling after L2 landed")
		}
		if w.codeBuilding() {
			if _, ok := w.rv.names[d1.Ledger]; !ok {
				t.Fatal("keepNames let go of the names of the load being built")
			}
		}
	}
	s.settle()
	if byLink() {
		t.Fatal("pkg/link.go is held by its own spelling")
	}
}

// on runs fns one at a time on a goroutine of its own, each when sent: a
// test orders two goroutines' steps with no sleeps.
type r102On struct{ do chan func() }

func newR102On(t *testing.T) *r102On {
	o := &r102On{do: make(chan func())}
	go func() {
		for fn := range o.do {
			fn()
		}
	}()
	t.Cleanup(func() { close(o.do) })
	return o
}

func (o *r102On) run(fn func()) {
	done := make(chan struct{})
	o.do <- func() { defer close(done); fn() }
	<-done
}

// TestR102UIMarksArePerGoroutine: the marks of host calls (Event,
// EnterUI) are per goroutine and end with the call, however two
// goroutines' calls overlap: X enters, H enters, X leaves, H leaves (and
// the other order of leaving). A single "current goroutine" with a saved
// previous one left X marked for good there (the front's case).
func TestR102UIMarksArePerGoroutine(t *testing.T) {
	l, _ := newZZHydLoop(t)
	w := l.W
	frames := newR102On(t)
	frames.run(func() { newSurface(t, w) }) // the frames' goroutine: the host's UI goroutine
	for _, xFirst := range []bool{true, false} {
		x, h := newR102On(t), newR102On(t)
		on := func(o *r102On) (ui bool) { o.run(func() { ui = w.onUI() }); return ui }
		var leaveX, leaveH func()
		x.run(func() { leaveX = w.enterUI() })
		h.run(func() { leaveH = w.enterUI() })
		if !on(x) || !on(h) {
			t.Fatal("a goroutine inside a host call is not the UI goroutine")
		}
		if xFirst {
			x.run(leaveX)
			if on(x) || !on(h) {
				t.Fatalf("after X left (H inside): X %v, H %v", on(x), on(h))
			}
			h.run(leaveH)
		} else {
			h.run(leaveH)
			if !on(x) || on(h) {
				t.Fatalf("after H left (X inside): X %v, H %v", on(x), on(h))
			}
			x.run(leaveX)
		}
		if on(x) || on(h) {
			t.Fatalf("after both left: X %v, H %v (xFirst %v)", on(x), on(h), xFirst)
		}
		if !on(frames) {
			t.Fatal("the frames' goroutine is no longer the UI goroutine")
		}
		// nested on one goroutine: the mark ends with the outer call
		x.run(func() {
			outer := w.enterUI()
			inner := w.enterUI()
			inner()
			if !w.onUI() {
				t.Error("the inner call's end ended the outer one's mark")
			}
			outer()
			if w.onUI() {
				t.Error("marked after the outer call ended")
			}
		})
	}
	// a real Event from another goroutine: marked while it runs, never after
	x := newR102On(t)
	var during bool
	w.SetOnChange(func() {
		if !during {
			during = w.onUI() // inside the Event (OnChange runs at its end)
		}
	})
	x.run(func() { w.Event(nopHost{}, port.FocusEvent{Focused: false}) })
	x.run(func() { w.Event(nopHost{}, port.FocusEvent{Focused: true}) })
	if x.run(func() { during = during && !w.onUI() }); !during {
		t.Fatal("an Event's goroutine is not the UI goroutine while it runs, or is after")
	}
}
