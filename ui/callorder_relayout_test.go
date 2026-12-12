package ui

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/somefunprojects/kaagaz/agentport/fake"
	"github.com/somefunprojects/kaagaz/comments"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/review/changeset"
	"github.com/somefunprojects/kaagaz/review/gitsource"
	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/review/wsfacts"
	"github.com/somefunprojects/kaagaz/wire"
)

// The layout switch relayouts the document in memory and starts no load
// (Host lead 2026-12-09). These restate Neon's rounds 1 and 2
// (zz_callorderreview_*_test.go, skipped by name as superseded) in that
// shape.

// heldLoads is a host load (Config.ReviewLoad) that counts its reads,
// holds the next one while asked, fails while fail is set (failOthers: a
// load not held), and gives the base another manifest while moved is.
type heldLoads struct {
	mu                      sync.Mutex
	hold, entered           chan struct{}
	reads                   atomic.Int32
	fail, failOthers, moved atomic.Bool
}

func (h *heldLoads) load(ctx context.Context, server, b string, _ changeset.Options) (*changeset.ChangeSet, *wsfacts.Facts, error) {
	h.reads.Add(1)
	h.mu.Lock()
	hold, entered := h.hold, h.entered
	h.hold, h.entered = nil, nil
	h.mu.Unlock()
	if hold != nil {
		close(entered)
		<-hold
	}
	if h.fail.Load() || hold == nil && h.failOthers.Load() {
		return nil, nil, errors.New("remote load failed")
	}
	cs, err := changeset.Load(ctx, server, b, "", changeset.Options{Git: gitsource.Git})
	if err == nil && h.moved.Load() {
		cs.Base.Manifest = "moved-" + cs.Base.Manifest
	}
	return cs, &wsfacts.Facts{}, err
}

// holdNext holds the next load; release lets it go, entered closes once
// it has begun.
func (h *heldLoads) holdNext() (release func(), entered chan struct{}) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.hold, h.entered = make(chan struct{}), make(chan struct{})
	hold := h.hold
	return func() { close(hold) }, h.entered
}

// settledIn waits for everything owed and fails unless the pane shows the
// layout chosen.
func settledIn(t *testing.T, w *Workspace, s *surface, what string) {
	t.Helper()
	s.until(what, func() bool { return !w.rv.loading && !w.reviewDirty.Load() && !w.rv.again && !w.Busy() })
	if w.rv.shown == nil {
		t.Fatalf("%s: nothing shown (err %q)", what, w.rv.err)
	}
	if got := slices.Equal(shownCodeDecls(w), layoutCode); got != w.rv.byCalls {
		t.Fatalf("%s: chosen byCalls=%v, shown %q", what, w.rv.byCalls, shownCodeDecls(w))
	}
}

// storeReads counts the reads of the review's marks store.
type storeReads struct {
	reviewdoc.Store
	n atomic.Int32
}

func (s *storeReads) Marks(scope string) ([]reviewdoc.Mark, error) {
	s.n.Add(1)
	return s.Store.Marks(scope)
}

// A switch reads nothing (no load, no host read, no mark-store read) and
// cannot fail: with every host read failing, both switches land, and
// the same switch again is nothing to do (Neon round 1's failed switch
// and its retry).
func TestRelayoutReadsNothingAndCannotFail(t *testing.T) {
	h := &heldLoads{}
	store := &storeReads{Store: reviewdoc.NewMemStore()}
	w, s := newHeldRemoteWS(t, h.load, store)
	s.until("initial review", func() bool { return !w.Busy() && w.rv.shown != nil && len(w.rv.shown.Items) == 7 })
	rank := shownCodeDecls(w)
	h.fail.Store(true)
	store.n.Store(0)
	reads, loads := h.reads.Load(), w.rv.loads
	for _, sw := range []struct {
		id   string
		want []string
	}{{CmdOrderByCalls, layoutCode}, {CmdOrderByCalls, layoutCode}, {CmdOrderDefault, rank}} {
		w.Run(s.h, sw.id)
		settledIn(t, w, s, sw.id)
		if got := shownCodeDecls(w); !slices.Equal(got, sw.want) || w.rv.err != "" {
			t.Fatalf("%s: shown %q (want %q), err %q", sw.id, got, sw.want, w.rv.err)
		}
	}
	if h.reads.Load() != reads || w.rv.loads != loads || store.n.Load() != 0 {
		t.Fatalf("the switches read: %d host reads, %d loads, %d mark-store reads", h.reads.Load()-reads, w.rv.loads-loads, store.n.Load())
	}
}

// A load in flight at a switch ends in the layout chosen; a load started
// after the switch builds in it (no relayout after it); a first load
// whose session opened before the switch ends in it; and switch, switch
// back, Reload, all while one is in flight, end in the last chosen (Neon
// round 1's stale load, shown and hidden).
func TestRelayoutWithLoadsInFlight(t *testing.T) {
	t.Run("load_in_flight", func(t *testing.T) {
		for _, back := range []bool{false, true} {
			h := &heldLoads{}
			w, s := newRemoteLayoutWS(t, h.load)
			release, entered := h.holdNext()
			w.Run(s.h, CmdReviewReload)
			s.frame()
			<-entered
			w.Run(s.h, CmdOrderByCalls)
			if back {
				w.Run(s.h, CmdOrderDefault)
				w.Run(s.h, CmdTabClose) // hidden as it lands
				s.frame()
			}
			release()
			s.until("the load", func() bool { return !w.rv.loading && !w.Busy() })
			w.Run(s.h, CmdReviewPane)
			settledIn(t, w, s, fmt.Sprintf("in flight, back=%v", back))
		}
	})
	t.Run("relayout_in_flight", func(t *testing.T) {
		h := &heldLoads{}
		w, s := newRemoteLayoutWS(t, h.load)
		w.Run(s.h, CmdOrderByCalls) // its result lands in a frame: none between
		w.Run(s.h, CmdOrderDefault)
		settledIn(t, w, s, "back while the relayout was under way")
		w.Run(s.h, CmdOrderByCalls)
		w.Run(s.h, CmdOrderDefault)
		w.Run(s.h, CmdOrderByCalls)
		settledIn(t, w, s, "three switches in one frame")
	})
	t.Run("load_after", func(t *testing.T) {
		h := &heldLoads{}
		w, s := newRemoteLayoutWS(t, h.load)
		w.Run(s.h, CmdOrderByCalls)
		settledIn(t, w, s, "the switch")
		loads := w.rv.loads
		w.Run(s.h, CmdReviewReload)
		s.until("the load lands", func() bool { return w.rv.loads > loads })
		if !slices.Equal(shownCodeDecls(w), layoutCode) {
			t.Fatalf("a load after the switch landed in %q", shownCodeDecls(w))
		}
		settledIn(t, w, s, "the load")
	})
	t.Run("first_load", func(t *testing.T) {
		h := &heldLoads{}
		release, entered := h.holdNext()
		w, s := newHeldRemoteWS(t, h.load, reviewdoc.NewMemStore())
		<-entered
		w.Run(s.h, CmdOrderByCalls)
		release()
		settledIn(t, w, s, "first load opened before the switch")
	})
	t.Run("switch_back_reload", func(t *testing.T) {
		h := &heldLoads{}
		w, s := newRemoteLayoutWS(t, h.load)
		release, entered := h.holdNext()
		w.Run(s.h, CmdReviewReload)
		s.frame()
		<-entered
		w.Run(s.h, CmdOrderByCalls)
		w.Run(s.h, CmdOrderDefault)
		w.Run(s.h, CmdReviewReload)
		w.Run(s.h, CmdOrderByCalls)
		release()
		settledIn(t, w, s, "calls after switch, back, reload, switch")
		release, entered = h.holdNext()
		w.Run(s.h, CmdReviewReload)
		s.frame()
		<-entered
		w.Run(s.h, CmdOrderDefault)
		w.Run(s.h, CmdOrderByCalls)
		w.Run(s.h, CmdOrderDefault)
		release()
		settledIn(t, w, s, "default after three switches with a load in flight")
	})
	t.Run("moved_base", func(t *testing.T) {
		h := &heldLoads{}
		w, s := newRemoteLayoutWS(t, h.load)
		scope := w.rv.shown.Scope
		h.moved.Store(true)
		release, entered := h.holdNext()
		w.Run(s.h, CmdReviewReload)
		s.frame()
		<-entered
		w.Run(s.h, CmdOrderByCalls)
		release()
		settledIn(t, w, s, "calls after a moved base")
		if w.rv.shown.Scope == scope {
			t.Fatal("premise: the base did not move")
		}
	})
}

// newHeldRemoteWS is newRemoteLayoutWS with marks as its mark store,
// returning once its first load is asked (the caller may hold it).
func newHeldRemoteWS(t *testing.T, load func(ctx context.Context, server, base string, o changeset.Options) (*changeset.ChangeSet, *wsfacts.Facts, error), marks reviewdoc.Store) (*Workspace, *surface) {
	t.Helper()
	dir := t.TempDir()
	server := filepath.Join(dir, "server")
	base, err := NewScratchWorkspace(server, layoutFiles(1))
	if err != nil {
		t.Fatal(err)
	}
	for p, data := range layoutFiles(2) {
		if err := os.WriteFile(filepath.Join(server, filepath.FromSlash(p)), []byte(data), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	book, err := comments.OpenBook(&comments.MemJournal{}, comments.Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { book.Close() })
	w, err := New(Config{
		Root: server, Base: base, Book: book, Marks: marks,
		Port: fake.New(), Font: testFont(), Strict: true,
		ReviewLoad: func(ctx context.Context, b string, o changeset.Options) (*changeset.ChangeSet, *wsfacts.Facts, error) {
			return load(ctx, server, b, o)
		},
	}, "cmd/main.go")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { w.Close() })
	s := newSurface(t, w)
	inRank(w) // its users switch from the rank and back
	w.Event(s.h, port.FocusEvent{Focused: true})
	w.Run(s.h, CmdReviewPane)
	s.frame()
	return w, s
}

// After a Reload fails, the document shown stays in the layout chosen,
// ticks work and the error is said (Neon round 2's two BIGs: the failure
// no longer comes from a switch, but a failed Reload must not poison the
// session or swallow the error). first: the switch came while the first
// load was in flight.
func TestRelayoutThenFailedReload(t *testing.T) {
	for _, first := range []bool{false, true} {
		t.Run(fmt.Sprintf("first=%v", first), func(t *testing.T) {
			h := &heldLoads{}
			release, entered := h.holdNext()
			var w *Workspace
			var s *surface
			if first {
				w, s = newHeldRemoteWS(t, h.load, reviewdoc.NewMemStore())
			} else {
				release()
				w, s = newRemoteLayoutWS(t, h.load)
				release, entered = h.holdNext()
				w.Run(s.h, CmdReviewReload)
				s.frame()
			}
			<-entered
			w.Run(s.h, CmdOrderByCalls)
			h.failOthers.Store(true) // every load after the one held
			release()
			settledIn(t, w, s, "the switch")
			loads := w.rv.loads
			w.Run(s.h, CmdReviewReload)
			s.until("the failed reload", func() bool { return w.rv.loads > loads && !w.rv.loading && !w.Busy() })
			if w.rv.shown == nil || !slices.Equal(shownCodeDecls(w), layoutCode) {
				t.Fatalf("after a failed reload the pane shows %v", w.rv.shown != nil)
			}
			if !strings.Contains(w.rv.err, "remote load failed") || !strings.Contains(w.Message(), "remote load failed") {
				t.Fatalf("the failure was not said: err %q, message %q", w.rv.err, w.Message())
			}
			target := w.rv.shown.Items[0]
			w.markItem(target)
			s.frame()
			if it, ok := w.rv.shown.Item(target.Content); !ok || it.State != reviewdoc.Reviewed {
				t.Fatalf("a tick after the failed reload was refused: %q", w.Message())
			}
		})
	}
}

// The first load fails after a switch while it was read: the error is
// said in the pane, its text and kgz review text (as with no switch).
func TestRelayoutFirstLoadFailsSaid(t *testing.T) {
	h := &heldLoads{}
	release, entered := h.holdNext()
	w, s := newHeldRemoteWS(t, h.load, reviewdoc.NewMemStore())
	<-entered
	h.fail.Store(true)
	w.Run(s.h, CmdOrderByCalls)
	release()
	s.until("the failed first load", func() bool { return w.rv.loads > 0 && !w.rv.loading && !w.Busy() })
	if note := w.reviewNoteText(); !strings.Contains(note, "remote load failed") {
		t.Fatalf("the pane's note: %q", note)
	}
	if txt := w.ReviewText(); !strings.Contains(txt, "remote load failed") {
		t.Fatalf("the review text: %q", txt)
	}
	ctl := NewControl(w, wire.NewHub(nil))
	done := make(chan error, 1)
	go func() {
		_, err := ctl.Show(context.Background(), wire.ShowRequest{Kind: wire.ShowReview, AsText: true})
		done <- err
	}()
	var err error
	s.until("kgz review text", func() bool {
		select {
		case err = <-done:
			return true
		default:
			return false
		}
	})
	if err == nil {
		t.Fatal("kgz review text said no error")
	}
}

// A torn load moves the base only with the document shown (Neon round 2's
// torn load): one in flight at a switch lands as on editor, shown with its
// base, and the relayout follows; its retry failing changes neither.
func TestRelayoutTornLoadMovesBaseWithItsDocument(t *testing.T) {
	const base1, base2 = "1111111111111111111111111111111111111111", "2222222222222222222222222222222222222222"
	dir := t.TempDir()
	server := filepath.Join(dir, "server")
	realBase, err := NewScratchWorkspace(server, layoutFiles(1))
	if err != nil {
		t.Fatal(err)
	}
	for p, data := range layoutFiles(2) {
		if err := os.WriteFile(filepath.Join(server, filepath.FromSlash(p)), []byte(data), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	book, err := comments.OpenBook(&comments.MemJournal{}, comments.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer book.Close()
	h := &heldLoads{}
	var torn atomic.Bool
	w, err := New(Config{
		Root: server, AutoBase: true, Book: book, Marks: reviewdoc.NewMemStore(),
		Port: fake.New(), Font: testFont(), Strict: true,
		ReviewLoad: func(ctx context.Context, _ string, o changeset.Options) (*changeset.ChangeSet, *wsfacts.Facts, error) {
			cs, f, err := h.load(ctx, server, realBase, o)
			if err != nil {
				return nil, nil, err
			}
			cs.Base.ID, cs.Base.Spec, cs.Base.ByName = base1, "merge base with main", true
			if torn.Swap(false) {
				cs.Base.ID, cs.Base.Manifest, cs.Torn = base2, "moved-"+cs.Base.Manifest, true
				h.failOthers.Store(true) // its retry fails
			}
			return cs, f, nil
		},
	}, "cmd/main.go")
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	s := newSurface(t, w)
	inRank(w) // the switch below is from the rank: a review opens in call order
	w.Event(s.h, port.FocusEvent{Focused: true})
	w.Run(s.h, CmdReviewPane)
	s.until("initial review", func() bool { return !w.Busy() && w.rv.shown != nil && len(w.rv.shown.Items) == 7 })
	if w.rv.baseID != base1 || w.rv.sessCalls {
		t.Fatalf("premise: base %q, in call order before the switch %v", w.rv.baseID, w.rv.sessCalls)
	}
	scope := w.rv.shown.Scope
	torn.Store(true)
	release, entered := h.holdNext()
	w.Run(s.h, CmdReviewReload)
	s.frame()
	<-entered
	w.Run(s.h, CmdOrderByCalls)
	release()
	s.until("a torn load and its failed retry", func() bool { return !w.rv.loading && !w.reviewDirty.Load() && !w.rv.again && !w.Busy() })
	if moved, shown := w.rv.baseID == base2, w.rv.shown.Scope != scope; moved != shown || !moved {
		t.Fatalf("base moved %v, document shown of the torn load %v (on editor both)", moved, shown)
	}
	settledIn(t, w, s, "a torn load and its failed retry")
	relaidOut(t, w, nil) // sessCalls false before: the switch relaid out
	if w.rv.sess.Doc().Ledger != w.rv.load {
		t.Fatal("the session holds a document the pane does not show")
	}
}

// waitOrdered waits for the relayout's call order (and an agent's walk)
// and fails if the switch loaded.
func waitOrdered(r *orderRig, loads int) {
	r.t.Helper()
	r.s.until("the relayout", func() bool {
		return !r.w.Busy() && r.w.rv.order != nil && r.w.rv.order.doc == r.w.rv.shown &&
			(r.w.rv.agent == nil || r.w.rv.agentWalk != nil && r.w.rv.agentWalk.co == r.w.rv.order)
	})
	if r.w.rv.loads != loads {
		r.t.Fatalf("the switch loaded %d times", r.w.rv.loads-loads)
	}
}

// kgz review places is the same in both layouts (built from the rank), a
// binary file's two items split in rank order by another binary file
// (Neon round 1).
func TestRelayoutPlacesBinarySplit(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git")
	}
	dir := t.TempDir()
	root := filepath.Join(dir, "ws")
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	uiMBGit(t, root, "init", "-q", "-b", "main")
	uiMBWrite(t, root, "a.go", "package p\n\nfunc A() int { return 1 }\n")
	for name, b := range map[string][]byte{"a.bin": {0, 1, 2, 3}, "b.bin": {0, 4, 5, 6}} {
		if err := os.WriteFile(filepath.Join(root, name), b, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	uiMBGit(t, root, "add", ".")
	uiMBGit(t, root, "commit", "-q", "-m", "base")
	uiMBWrite(t, root, "a.go", "package p\n\nfunc A() int { return 2 }\n")
	if err := os.WriteFile(filepath.Join(root, "a.bin"), []byte{0, 9, 8, 7}, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(filepath.Join(root, "a.bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "b.bin"), []byte{0, 6, 5, 4}, 0o644); err != nil {
		t.Fatal(err)
	}
	r := openOrderRig(t, dir, root, "a.go")
	r.w.Run(r.s.h, CmdReviewPane)
	r.reload()
	placesDefault := r.places()
	loads, before := r.w.rv.loads, r.w.rv.sess.Doc()
	r.w.Run(r.s.h, CmdOrderByCalls)
	waitOrdered(r, loads)
	relaidOut(t, r.w, before)
	if placesCalls := r.places(); placesCalls != placesDefault {
		t.Fatalf("kgz review places changed under call layout:\n--- default ---\n%s--- calls ---\n%s", placesDefault, placesCalls)
	}
}

func openOrderRig(t *testing.T, dir, root, open string) *orderRig {
	t.Helper()
	l, err := OpenLoop(LoopOptions{Root: root, StateDir: filepath.Join(dir, "state"), Open: open, Font: testFont(), ManualAgent: true, Strict: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	r := &orderRig{foldRig: foldRig{t: t, l: l, w: l.W, s: newSurface(t, l.W)}, root: root, ctl: NewControl(l.W, wire.NewHub(nil))}
	inRank(r.w) // its users switch from the rank: a review opens in call order
	r.s.settle()
	return r
}

// kgz review order's refusal lists a file's changed lines in rank order in
// both layouts, the file's items reordered by the call layout (Neon round
// 1).
func TestRelayoutOrderRefusalMatchesRank(t *testing.T) {
	dir := t.TempDir()
	root := filepath.Join(dir, "ws")
	if _, err := NewScratchWorkspace(root, map[string]string{"keep.go": "package k\n\nfunc Keep() int { return 1 }\n"}); err != nil {
		t.Fatal(err)
	}
	r := openOrderRig(t, dir, root, "keep.go")
	addGo := "package q\n\nfunc Sub() int { return 1 }\n\nfunc Top() int { return Sub() }\n"
	if err := os.WriteFile(filepath.Join(root, "q.go"), []byte(addGo), 0o644); err != nil {
		t.Fatal(err)
	}
	r.w.Run(r.s.h, CmdReviewPane)
	r.reload()
	_, errDefault := r.order("base:q.go:1\n")
	if errDefault == nil {
		t.Fatal("premise: base:q.go:1 on an added file should be refused")
	}
	loads, before := r.w.rv.loads, r.w.rv.sess.Doc()
	r.w.Run(r.s.h, CmdOrderByCalls)
	waitOrdered(r, loads)
	relaidOut(t, r.w, before)
	if _, errCalls := r.order("base:q.go:1\n"); errCalls == nil || errCalls.Error() != errDefault.Error() {
		t.Fatalf("kgz review order refusal changed under call layout:\ndefault: %v\ncalls:   %v", errDefault, errCalls)
	}
}

// alt-F6 with an agent order lands on the same folded item head in both
// layouts, a stop spanning a file's two items (Neon round 1).
func TestRelayoutAgentOrderFoldedStopLanding(t *testing.T) {
	files := func(v int) map[string]string {
		return map[string]string{
			"p/p.go": fmt.Sprintf("package p\n\nfunc Callee() int { return %d }\n\nfunc Caller() int { return Callee() + %d }\n", v, v),
		}
	}
	dir := t.TempDir()
	root := filepath.Join(dir, "ws")
	if _, err := NewScratchWorkspace(root, files(1)); err != nil {
		t.Fatal(err)
	}
	r := openOrderRig(t, dir, root, "p/p.go")
	for p, data := range files(2) {
		if err := os.WriteFile(filepath.Join(root, filepath.FromSlash(p)), []byte(data), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	r.w.Run(r.s.h, CmdReviewPane)
	r.reload()
	r.w.setFolds(true, r.w.rv.shown.Items[0].Content, r.w.rv.shown.Items[1].Content)
	r.frames()
	land := func(what string) string {
		if _, err := r.order("p/p.go:3-5\n"); err != nil {
			t.Fatal(err)
		}
		r.w.Run(r.s.h, CmdCallNext)
		r.frames()
		it, ok := r.w.rv.shown.Item(r.w.rv.code.lastFold)
		if !ok {
			t.Fatalf("%s alt-F6 did not land on a folded item head", what)
		}
		return strings.Join(it.Decls, "+")
	}
	defDecls := land("default")
	loads, before := r.w.rv.loads, r.w.rv.sess.Doc()
	r.w.Run(r.s.h, CmdOrderByCalls)
	waitOrdered(r, loads)
	relaidOut(t, r.w, before)
	r.frames()
	if callsDecls := land("calls"); callsDecls != defDecls {
		t.Fatalf("alt-F6 on folded multi-item stop landed on %q in calls layout, want %q (default layout)", callsDecls, defDecls)
	}
}
