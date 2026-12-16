package ui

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

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/view"
	"github.com/somefunprojects/kaagaz/view/filestore"
)

// revUIDotStore wraps filestore.Local with optional read/replace gates and
// ErrUnknownOutcome injection for one base name.
type revUIDotStore struct {
	filestore.Local
	name string

	mu          sync.Mutex
	readGate    chan struct{}
	readIn      chan struct{}
	replaceGate chan struct{}
	replaceIn   chan struct{}
	lost        bool
	reads       int
}

func (s *revUIDotStore) Unwrap() filestore.Store { return s.Local }

func (s *revUIDotStore) Read(ctx context.Context, name string) ([]byte, filestore.Identity, error) {
	if filepath.Base(name) == s.name {
		s.mu.Lock()
		g, in := s.readGate, s.readIn
		s.reads++
		s.mu.Unlock()
		if g != nil {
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
	return s.Local.Read(ctx, name)
}

func (s *revUIDotStore) Replace(ctx context.Context, name string, expect filestore.Expect, h filestore.Hash, content []byte, opt filestore.Options) (filestore.Result, error) {
	if filepath.Base(name) == s.name {
		s.mu.Lock()
		lost, g, in := s.lost, s.replaceGate, s.replaceIn
		s.mu.Unlock()
		if lost {
			return filestore.Result{}, filestore.ErrUnknownOutcome
		}
		if g != nil {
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

type revUIDotHost struct {
	testHost
	ask func()
	mu  sync.Mutex
	ats []*time.Timer
}

func (h *revUIDotHost) Invalidate() { h.ask() }
func (h *revUIDotHost) InvalidateAt(at time.Time) {
	d := time.Until(at)
	if d <= 0 {
		h.ask()
		return
	}
	tm := time.AfterFunc(d, h.ask)
	h.mu.Lock()
	h.ats = append(h.ats, tm)
	h.mu.Unlock()
}
func (h *revUIDotHost) stop() {
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, tm := range h.ats {
		tm.Stop()
	}
	h.ats = nil
}

type revUIDotRig struct {
	t      *testing.T
	w      *Workspace
	s      *surface
	root   string
	store  *revUIDotStore
	h      *revUIDotHost
	c      *testCanvas
	size   port.Point
	woke   chan struct{}
	asked  atomic.Int32
	screen []string
}

func newRevUIDotRig(t *testing.T, files map[string]string, openFirst, openSecond string, watchName string) *revUIDotRig {
	t.Helper()
	root := t.TempDir()
	for rel, body := range files {
		full := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	r := &revUIDotRig{
		t:     t,
		root:  root,
		store: &revUIDotStore{Local: filestore.Local{Poll: 20 * time.Millisecond}, name: watchName},
		c:     &testCanvas{keep: true},
		size:  port.Point{X: 1200, Y: 900},
		woke:  make(chan struct{}, 1),
	}
	w, _, s := newMemWorkspace(t, nil, openFirst, func(c *Config) { c.Root, c.Store = root, r.store })
	s.settle()
	if openSecond != "" {
		s.open(openSecond)
	}
	r.w, r.s = w, s
	r.h = &revUIDotHost{ask: r.ask}
	t.Cleanup(r.h.stop)
	w.SetWake(r.ask)
	return r
}

func (r *revUIDotRig) ask() {
	r.asked.Add(1)
	select {
	case r.woke <- struct{}{}:
	default:
	}
}

func (r *revUIDotRig) frame() []string {
	r.c.texts = r.c.texts[:0]
	r.w.Frame(r.h, port.FrameInfo{Now: time.Now(), Size: r.size, Scale: 2}, r.c, testShaper{W: 8})
	r.screen = append([]string(nil), r.c.texts...)
	return r.screen
}

func (r *revUIDotRig) pump(d, quietFor time.Duration) int {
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

func (r *revUIDotRig) unfocusAndRest() {
	r.t.Helper()
	r.w.Event(r.h, port.FocusEvent{Focused: false})
	r.frame()
	r.h.stop()
	// Drain any pending wake before waiting for 1.5s of silence (past blame's 700ms timer).
	r.pump(15*time.Second, 1500*time.Millisecond)
	r.asked.Store(0)
}

func revTabDots(texts []string) int {
	n := 0
	for _, s := range texts {
		if s == view.UnsavedTabSign {
			n++
		}
	}
	return n
}

func revHeaderDots(texts []string) int {
	n := 0
	for _, s := range texts {
		if s != view.UnsavedTabSign && strings.Contains(s, view.UnsavedTabSign) {
			n++
		}
	}
	return n
}

func revHasText(texts []string, sub string) bool {
	return slices.ContainsFunc(texts, func(s string) bool { return strings.Contains(s, sub) })
}

// BIG (Attack 4 / 5): End-to-end UI proof that lookLanded comparing Buf.Saved()
// instead of modifiedLocked/CloseState leaves BOTH the tab dot AND the file
// header dot stale forever on an unfocused idle window when Owed() and Unsaved()
// change true -> false while Buf.Saved() is already at the head revision.
func TestZZRevDotUIMissingWakeWhenBufSavedUnchanged(t *testing.T) {
	r := newRevUIDotRig(t, map[string]string{
		"a.go": "one\n",
		"b.go": "package b\n",
	}, "b.go", "a.go", "a.go")
	path := filepath.Join(r.root, "a.go")
	doc := r.w.tabs["a.go"].doc

	// Step 1: edit to rev 1 ("two\none\n"), save with ErrUnknownOutcome (in doubt).
	a, b := r.w.TextInput().Selection()
	r.w.TextInput().ReplaceText(a, b, "two\n")
	r.frame()
	if !doc.Modified() || r.w.tabs["a.go"].ed.Text() != "two\none\n" {
		t.Fatalf("premise: edit did not land: text=%q modified=%v", r.w.tabs["a.go"].ed.Text(), doc.Modified())
	}
	r.store.mu.Lock()
	r.store.lost = true
	r.store.mu.Unlock()
	if !doc.Save(false) {
		t.Fatal("premise: save did not start")
	}
	doc.WaitSave()
	if !doc.InDoubt() {
		t.Fatalf("premise: expected save in doubt, got %+v", doc.CloseState())
	}

	// Step 2: edit to rev 2 ("three\ntwo\none\n"); agent writes same bytes ->
	// cleanAsFileLocked moves Buf.Saved() to rev 2 (still KeptInDoubt).
	r.w.tabs["a.go"].ed.SelectRange(r.h, 0, 0)
	a, b = r.w.TextInput().Selection()
	r.w.TextInput().ReplaceText(a, b, "three\n")
	r.frame()
	if r.w.tabs["a.go"].ed.Text() != "three\ntwo\none\n" {
		t.Fatalf("premise: second edit did not land: text=%q", r.w.tabs["a.go"].ed.Text())
	}
	if err := os.WriteFile(path, []byte("three\ntwo\none\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	r.pump(500*time.Millisecond, 0)
	if doc.Buf.Saved() != doc.Buf.Snapshot().Rev() {
		t.Fatalf("premise: expected Buf.Saved()==head rev, got %d vs %d", doc.Buf.Saved(), doc.Buf.Snapshot().Rev())
	}

	// Step 3: lost save of rev 1 ("two\none\n") lands -> savedAt(rev 1) fails MarkSaved
	// (1 < 2), setting ext.haveBase=true while Buf.Saved() stays at rev 2.
	if err := os.WriteFile(path, []byte("two\none\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	r.pump(500*time.Millisecond, 0)
	if doc.InDoubt() || !doc.Modified() {
		t.Fatalf("premise: expected doubt resolved and Modified=true, got %+v", doc.CloseState())
	}

	// Step 4: agent writes conflicting line ("FOUR\ntwo\none\n") -> merge keeps
	// user's "three\n" (0 edits) -> commitMergeLocked leaves state=SaveIdle,
	// reason="", inDoubt=false, saveFailed="", Buf.Saved()==head rev, and Modified=true.
	if err := os.WriteFile(path, []byte("FOUR\ntwo\none\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	r.pump(1200*time.Millisecond, 0)
	r.unfocusAndRest()
	st, why := doc.Status()
	if !doc.CloseState().Owed() || !doc.CloseState().Unsaved() || st != view.SaveIdle || why != "" {
		t.Fatalf("premise: want Owed&Unsaved with SaveIdle before final write; got cs=%+v status=(%v,%q) saved=%d rev=%d",
			doc.CloseState(), st, why, doc.Buf.Saved(), doc.Buf.Snapshot().Rev())
	}
	if revTabDots(r.screen) != 1 || revHeaderDots(r.screen) != 1 {
		t.Fatalf("premise: expected 1 tab dot and 1 header dot at rest, got tab=%d header=%d", revTabDots(r.screen), revHeaderDots(r.screen))
	}

	// Step 5: agent writes buffer's exact bytes ("three\ntwo\none\n") with no input.
	if err := os.WriteFile(path, []byte("three\ntwo\none\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	frames := r.pump(1500*time.Millisecond, 0)
	if doc.CloseState().Owed() || doc.CloseState().Unsaved() {
		t.Fatalf("premise: document should be clean now, got %+v", doc.CloseState())
	}
	if revTabDots(r.screen) != 0 || revHeaderDots(r.screen) != 0 {
		t.Fatalf("document became clean (Owed=false, Unsaved=false), but screen still shows tab dots=%d header dots=%d (%d frames asked)",
			revTabDots(r.screen), revHeaderDots(r.screen), frames)
	}
}

// Attack 3 / 4 (close prompt's list when an away folder returns):
// When a file's folder is moved away and back, placeForLook clears d.away and
// d.state inside lookClearAway before lookLanded captures `before`, so lookLanded
// wakes zero times and the close modal still paints "changed on disk".
func TestZZRevDotUIAwayHealedCloseModalStale(t *testing.T) {
	r := newRevUIDotRig(t, map[string]string{
		"sub/a.go": "one\n",
		"b.go":     "package b\n",
	}, "b.go", "sub/a.go", "a.go")
	sub := filepath.Join(r.root, "sub")
	subOld := filepath.Join(r.root, "sub.old")
	doc := r.w.tabs["sub/a.go"].doc

	// Make sub/a.go dirty so a look raises the away question (clean tabs silently follow).
	a, b := r.w.TextInput().Selection()
	r.w.TextInput().ReplaceText(a, b, "x")
	r.frame()

	if err := os.Rename(sub, subOld); err != nil {
		t.Fatal(err)
	}
	r.pump(500*time.Millisecond, 0)
	if !doc.CloseState().DiskConflict {
		t.Fatalf("premise: expected DiskConflict while folder moved away, got %+v", doc.CloseState())
	}

	// Open the close modal: it lists sub/a.go as "changed on disk".
	r.w.OpenCloseModal(r.h, CloseQuit, nil, nil)
	r.unfocusAndRest()
	if !revHasText(r.screen, "changed on disk") {
		t.Fatalf("premise: expected close modal to paint \"changed on disk\", got %q", r.screen)
	}

	// Move the exact same folder back -> DiskConflict clears (now plain "unsaved").
	if err := os.Rename(subOld, sub); err != nil {
		t.Fatal(err)
	}
	frames := r.pump(1500*time.Millisecond, 0)
	if doc.CloseState().DiskConflict {
		t.Fatalf("premise: expected DiskConflict cleared when folder returned, got %+v", doc.CloseState())
	}
	if revHasText(r.screen, "changed on disk") {
		t.Fatalf("folder returned (DiskConflict true -> false), yet close modal still paints \"changed on disk\" (%d frames asked)", frames)
	}
}
