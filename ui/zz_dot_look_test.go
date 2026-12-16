package ui

// LOOK (t3/dot-look): does a file tab's unsaved dot (●) stay painted, stale,
// after an event that changes what the model says of it, when no input
// follows? Failing tests only; no production code changed.
//
// Each test: a real edit makes a.go unsaved and a frame paints the dot; the
// event then happens with no key, no pointer and no host call that asks a
// frame; from then on frames run ONLY when one is asked (the workspace's
// wake, Host.Invalidate, Host.InvalidateAt), as in the real window and
// embed. The assertion is on what the window shows: the strings the last
// frame run PAINTED (a frame not asked is never run), never on the model (the model is read only as the premise that the event
// happened).
//
// The editor is unfocused before the event (the person is in the agent's
// terminal): an unfocused editor runs no cursor-blink timer, which would
// otherwise ask a frame every blink and hide a missing wake.

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/view"
	"github.com/somefunprojects/kaagaz/view/filestore"
)

// dotGateStore is a filestore.Local (polling watcher, real files) whose
// Read and Replace of one base name can be held at a gate.
type dotGateStore struct {
	filestore.Local
	name string

	mu          sync.Mutex
	readGate    chan struct{} // non-nil: Reads of name wait for it to close
	readIn      chan struct{}
	replaceGate chan struct{}
	replaceIn   chan struct{}
	lost        bool  // Replace of name writes nothing and answers ErrUnknownOutcome
	readLens    []int // the lengths of name's reads
}

func (s *dotGateStore) gates() (rg, ri, pg, pi chan struct{}) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.readGate, s.readIn, s.replaceGate, s.replaceIn
}

func (s *dotGateStore) Read(ctx context.Context, name string) ([]byte, filestore.Identity, error) {
	if filepath.Base(name) == s.name {
		if g, in, _, _ := s.gates(); g != nil {
			select {
			case in <- struct{}{}:
			default:
			}
			select {
			case <-g:
			case <-ctx.Done():
			}
		}
	}
	data, id, err := s.Local.Read(ctx, name)
	if filepath.Base(name) == s.name {
		s.mu.Lock()
		s.readLens = append(s.readLens, len(data))
		s.mu.Unlock()
	}
	return data, id, err
}

func (s *dotGateStore) Replace(ctx context.Context, name string, expect filestore.Expect, h filestore.Hash, content []byte, opt filestore.Options) (filestore.Result, error) {
	if filepath.Base(name) == s.name {
		s.mu.Lock()
		lost := s.lost
		s.mu.Unlock()
		if lost {
			return filestore.Result{}, filestore.ErrUnknownOutcome
		}
		if _, _, g, in := s.gates(); g != nil {
			select {
			case in <- struct{}{}:
			default:
			}
			select {
			case <-g:
			case <-ctx.Done():
			}
		}
	}
	return s.Local.Replace(ctx, name, expect, h, content, opt)
}

// dotHost counts the frames asked through the host and arms InvalidateAt
// timers for real.
type dotHost struct {
	testHost
	ask func(how string)
	mu  sync.Mutex
	ats []*time.Timer
}

func (h *dotHost) Invalidate() { h.ask("Host.Invalidate") }
func (h *dotHost) InvalidateAt(at time.Time) {
	d := time.Until(at)
	if d <= 0 {
		h.ask("Host.InvalidateAt(now)")
		return
	}
	by := dotCaller()
	t := time.AfterFunc(d, func() { h.ask(fmt.Sprintf("Host.InvalidateAt(%v timer armed by %s)", d.Round(time.Millisecond), by)) })
	h.mu.Lock()
	h.ats = append(h.ats, t)
	h.mu.Unlock()
}
func (h *dotHost) stop() {
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, t := range h.ats {
		t.Stop()
	}
	h.ats = nil
}

// dotRig is a workspace on real files, driven only by asked frames.
type dotRig struct {
	t     *testing.T
	w     *Workspace
	root  string
	store *dotGateStore
	h     *dotHost
	c     *testCanvas
	size  port.Point

	woke   chan struct{}
	asked  atomic.Int32
	mu     sync.Mutex
	askers []string // who asked each frame since the last mark
	screen []string // what the last frame run painted: what the window shows
}

func newDotRig(t *testing.T) *dotRig {
	t.Helper()
	root := t.TempDir()
	for _, f := range []string{"a.go", "b.go"} {
		if err := os.WriteFile(filepath.Join(root, f), []byte("package a\n\nfunc one() {}\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	r := &dotRig{t: t, root: root, store: &dotGateStore{Local: filestore.Local{Poll: 20 * time.Millisecond}, name: "a.go"},
		c: &testCanvas{keep: true}, size: port.Point{X: 1100, Y: 900}, woke: make(chan struct{}, 1)}
	w, _, s := newMemWorkspace(t, nil, "b.go", func(c *Config) { c.Root, c.Store = root, r.store })
	s.settle()
	s.open("a.go") // two file tabs: the strip shows both
	r.w = w
	r.h = &dotHost{ask: r.ask}
	t.Cleanup(r.h.stop)
	w.SetWake(func() { r.ask(dotCaller()) })
	return r
}

// dotCaller names the callers outside the wake plumbing: who asked.
func dotCaller() string {
	pc := make([]uintptr, 24)
	n := runtime.Callers(3, pc)
	fr := runtime.CallersFrames(pc[:n])
	var out []string
	for {
		f, more := fr.Next()
		name := f.Function
		if i := strings.LastIndex(name, "/"); i >= 0 {
			name = name[i+1:]
		}
		if !strings.Contains(name, "dotRig") && !strings.Contains(name, "dotHost") && !strings.HasPrefix(name, "runtime.") && !strings.HasPrefix(name, "safego.") && !strings.HasPrefix(name, "time.") && !strings.Contains(name, "wakeUp") {
			out = append(out, name)
		}
		if len(out) == 4 || !more {
			break
		}
	}
	return strings.Join(out, " < ")
}

func (r *dotRig) ask(who string) {
	r.asked.Add(1)
	r.mu.Lock()
	r.askers = append(r.askers, who)
	r.mu.Unlock()
	select {
	case r.woke <- struct{}{}:
	default:
	}
}

func (r *dotRig) frame() []string {
	r.c.texts = r.c.texts[:0]
	r.w.Frame(r.h, port.FrameInfo{Now: time.Now(), Size: r.size, Scale: 2}, r.c, testShaper{W: 8})
	r.screen = append([]string(nil), r.c.texts...)
	return r.screen
}

// pump runs a frame for each asked one until d passes, or until quiet (no
// frame asked) for quietFor if quietFor > 0. It returns the frames run.
func (r *dotRig) pump(d, quietFor time.Duration) int {
	end := time.After(d)
	n := 0
	for {
		var quiet <-chan time.Time
		if quietFor > 0 {
			quiet = time.After(quietFor)
		}
		select {
		case <-r.woke:
			r.frame()
			n++
		case <-quiet:
			return n
		case <-end:
			return n
		}
	}
}

// mark resets the record of who asked, returning what it held.
func (r *dotRig) mark() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	a := r.askers
	r.askers = nil
	r.asked.Store(0)
	return a
}

// dotsIn counts the tab strip's unsaved dots painted: the close slot's
// string is the sign alone (the file header's "a.go  ●" is not counted).
func dotsIn(texts []string) int {
	n := 0
	for _, s := range texts {
		if s == view.UnsavedTabSign {
			n++
		}
	}
	return n
}

// headerDots counts other painted strings that carry the sign (the file
// header's name), logged only.
func headerDots(texts []string) int {
	n := 0
	for _, s := range texts {
		if s != view.UnsavedTabSign && strings.Contains(s, view.UnsavedTabSign) {
			n++
		}
	}
	return n
}

// dirty makes a.go unsaved by a real edit, paints the dot, then unfocuses
// and lets everything the edit started come to rest on asked frames only.
func (r *dotRig) dirty() []byte {
	t := r.t
	t.Helper()
	a, b := r.w.TextInput().Selection()
	r.w.TextInput().ReplaceText(a, b, "x")
	painted := r.frame()
	if dotsIn(painted) != 1 {
		t.Fatalf("premise: the edit's frame paints %d unsaved dots, want 1: %q", dotsIn(painted), painted)
	}
	r.w.Event(r.h, port.FocusEvent{Focused: false})
	r.frame()
	r.h.stop()
	// rest: frames only when asked, until 1.5s pass with none asked. Blame
	// asks a frame blameRest (700ms) after the cursor rests and again when
	// its run ends: the rest outlasts both, so no frame blame asks for the
	// edit lands after the event and hides a missing wake.
	r.pump(15*time.Second, 1500*time.Millisecond)
	if dotsIn(r.screen) != 1 {
		t.Fatalf("premise: at rest the tab paints %d dots, want 1: %q", dotsIn(r.screen), r.screen)
	}
	t.Logf("edit and rest: asked by %q", r.mark())
	return []byte(r.w.tabs["a.go"].ed.Text())
}

func (r *dotRig) report(what string, frames int, askers []string) {
	r.t.Helper()
	r.t.Logf("%s: %d frames asked and run; asked by %q; on screen: tab dots %d, header dots %d", what, frames, askers, dotsIn(r.screen), headerDots(r.screen))
	if frames == 0 {
		r.t.Logf("%s: no frame asked: the screen still shows the frame painted before the event", what)
	}
}

// (a) An agent writes to disk bytes equal to the unsaved buffer. The model
// is then clean (no dot); a frame must be asked that paints the tab with no
// dot.
func TestZZDotLookAgentWritesSameBytes(t *testing.T) {
	r := newDotRig(t)
	text := r.dirty()
	doc := r.w.tabs["a.go"].doc

	// the agent's write: through the file system, not the store
	if err := os.WriteFile(filepath.Join(r.root, "a.go"), text, 0o644); err != nil {
		t.Fatal(err)
	}
	frames := r.pump(1500*time.Millisecond, 0)
	askers := r.mark()
	if doc.CloseState().Owed() {
		t.Fatalf("premise: the document still owes its text after the file came to hold it: %+v", doc.CloseState())
	}
	r.report("(a) same bytes on disk", frames, askers)
	if dotsIn(r.screen) != 0 {
		t.Fatalf("(a) the file now holds the buffer's text (clean), but the tab still shows the unsaved dot: %d frames asked in 1.5s after the write", frames)
	}
}

// (b) A save that starts in flight (held at the store): the model says
// Owed (FlightSave), so the tab must paint the dot in every asked frame;
// and when the save lands, a frame must be asked that paints no dot.
// The save is asked through SaveDocs (a host's Save all), which asks no
// frame itself.
func TestZZDotLookSaveInFlight(t *testing.T) {
	r := newDotRig(t)
	r.dirty()
	doc := r.w.tabs["a.go"].doc
	gate, in := make(chan struct{}), make(chan struct{}, 1)
	r.store.mu.Lock()
	r.store.replaceGate, r.store.replaceIn = gate, in
	r.store.mu.Unlock()
	released := false
	t.Cleanup(func() {
		if !released {
			close(gate)
		}
	})

	done := make(chan []FileResult, 1)
	go func() { done <- r.w.SaveDocs(context.Background(), []*view.Document{doc}) }()
	select {
	case <-in:
	case <-time.After(5 * time.Second):
		t.Fatal("premise: the save never reached the store")
	}
	frames := r.pump(600*time.Millisecond, 0)
	askers := r.mark()
	st := doc.CloseState()
	if st.Flight != view.FlightSave || !st.Owed() {
		t.Fatalf("premise: a save is held in flight: %+v", st)
	}
	r.report("(b) save in flight", frames, askers)
	if dotsIn(r.screen) != 1 {
		t.Fatalf("(b) a save is in flight (Owed: the dot), but the tab shows %d dots (%d frames asked)", dotsIn(r.screen), frames)
	}

	close(gate)
	released = true
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("premise: the save never ended")
	}
	frames = r.pump(800*time.Millisecond, 0)
	askers = r.mark()
	if doc.CloseState().Owed() {
		t.Fatalf("premise: the save landed: %+v", doc.CloseState())
	}
	r.report("(b) save landed", frames, askers)
	if dotsIn(r.screen) != 0 {
		t.Fatalf("(b) the save landed (clean), but the tab still shows the unsaved dot: %d frames asked in 0.8s", frames)
	}
}

// (c) The merge path: an agent's write is seen mid-write (half the bytes,
// written in place), then settles to exactly the buffer's text. The model
// is then clean; a frame must be asked that paints the tab with no dot.
func TestZZDotLookMergeMidWriteSettles(t *testing.T) {
	r := newDotRig(t)
	text := r.dirty()
	doc := r.w.tabs["a.go"].doc
	half := len(text) / 2

	f, err := os.OpenFile(filepath.Join(r.root, "a.go"), os.O_WRONLY|os.O_TRUNC, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.Write(text[:half]); err != nil {
		t.Fatal(err)
	}
	frames := r.pump(60*time.Millisecond, 0) // the watcher (20ms) sees the half
	if _, err := f.Write(text[half:]); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	frames += r.pump(3*time.Second, 0) // past settleCut (2s)
	askers := r.mark()
	r.store.mu.Lock()
	lens := append([]int(nil), r.store.readLens...)
	r.store.mu.Unlock()
	sawHalf := false
	for _, n := range lens {
		sawHalf = sawHalf || n == half
	}
	if !sawHalf {
		t.Fatalf("premise: no read saw the write half done (reads %v, half %d)", lens, half)
	}
	if doc.CloseState().Owed() || r.w.tabs["a.go"].ed.Text() != string(text) {
		t.Fatalf("premise: the file settled to the buffer's text and the document is clean: %+v", doc.CloseState())
	}
	r.report("(c) mid-write, settled to the buffer's bytes", frames, askers)
	if dotsIn(r.screen) != 0 {
		t.Fatalf("(c) the file settled to the buffer's text (clean), but the tab still shows the unsaved dot: %d frames asked in 3s", frames)
	}
}

// (d) The idle promise: polls that change nothing ask no frame (no wake, no
// Invalidate): first with the file untouched over 25 polls, then with the
// file written again with the very bytes it holds (a new mtime, the same
// content: Saved does not change) over 25 more.
func TestZZDotLookPollThatChangesNothingAsksNoFrame(t *testing.T) {
	r := newDotRig(t)
	r.dirty()
	path := filepath.Join(r.root, "a.go")
	disk, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if frames := r.pump(500*time.Millisecond, 0); frames != 0 || r.asked.Load() != 0 {
		t.Fatalf("(d) the file untouched, %d frames asked over 25 polls: %q", r.asked.Load(), r.mark())
	}
	time.Sleep(20 * time.Millisecond) // a later mtime
	if err := os.WriteFile(path, disk, 0o644); err != nil {
		t.Fatal(err)
	}
	frames := r.pump(500*time.Millisecond, 0)
	if n := r.asked.Load(); frames != 0 || n != 0 {
		t.Fatalf("(d) the file written again with the bytes it held, %d frames asked over 25 polls: %q", n, r.mark())
	}
	if dotsIn(r.screen) != 1 {
		t.Fatalf("premise: the tab still shows the dot (the buffer is unsaved): %d", dotsIn(r.screen))
	}
}

// (f) A save whose answer was lost (ErrUnknownOutcome, in doubt: the dot
// stays) whose bytes land on disk later, outside the save. The look that
// sees them settles the save as landed: clean; a frame must be asked that
// paints the tab with no dot.
func TestZZDotLookLostSaveLandsLate(t *testing.T) {
	r := newDotRig(t)
	text := r.dirty()
	doc := r.w.tabs["a.go"].doc
	r.store.mu.Lock()
	r.store.lost = true
	r.store.mu.Unlock()
	if !doc.Save(false) {
		t.Fatal("premise: the save did not start")
	}
	doc.WaitSave()
	r.pump(15*time.Second, 1500*time.Millisecond)
	if st := doc.CloseState(); st.Kept != view.KeptInDoubt || dotsIn(r.screen) != 1 {
		t.Fatalf("premise: the save is in doubt and the tab shows the dot: %+v, dots %d", st, dotsIn(r.screen))
	}
	r.mark()

	if err := os.WriteFile(filepath.Join(r.root, "a.go"), text, 0o644); err != nil {
		t.Fatal(err)
	}
	frames := r.pump(1500*time.Millisecond, 0)
	askers := r.mark()
	if doc.CloseState().Owed() {
		t.Fatalf("premise: the lost save's bytes landed and the document is clean: %+v", doc.CloseState())
	}
	r.report("(f) a lost save lands late", frames, askers)
	if dotsIn(r.screen) != 0 {
		t.Fatalf("(f) the lost save's bytes landed (clean), but the tab still shows the unsaved dot: %d frames asked", frames)
	}
}
