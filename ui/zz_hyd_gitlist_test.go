package ui

import (
	"context"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/view"
	"github.com/somefunprojects/kaagaz/view/filestore"
)

func gitRowWindowPos(t *testing.T, w *Workspace, rel string) port.Point {
	t.Helper()
	var target view.ItemID
	for id, row := range w.rv.git.src.rows {
		if row.path == rel {
			target = id
			break
		}
	}
	if target == 0 {
		t.Fatalf("no git row %q", rel)
	}
	rc, ok := w.rv.git.list.ItemRect(target)
	if !ok {
		t.Fatalf("git row %q has no painted rect", rel)
	}
	body := w.lay.body[paneRight]
	return port.Point{
		X: body.Min.X + rc.Min.X + min(20, max(2, rc.Dx()/2)),
		Y: body.Min.Y + (rc.Min.Y+rc.Max.Y)/2,
	}
}

type hydGateStore struct {
	filestore.Store
	mu    sync.Mutex
	gates map[string]chan struct{}
	hits  map[string]chan struct{}
}

func newHydGateStore() *hydGateStore {
	return &hydGateStore{
		Store: filestore.Local{Poll: 250 * time.Millisecond},
		gates: map[string]chan struct{}{},
		hits:  map[string]chan struct{}{},
	}
}

func (g *hydGateStore) Unwrap() filestore.Store { return g.Store }

func (g *hydGateStore) gate(absPath string) (entered chan struct{}, release func()) {
	g.mu.Lock()
	ch := make(chan struct{})
	en := make(chan struct{})
	g.gates[absPath] = ch
	g.hits[absPath] = en
	g.mu.Unlock()
	var once sync.Once
	return en, func() { once.Do(func() { close(ch) }) }
}

func (g *hydGateStore) Read(ctx context.Context, name string) ([]byte, filestore.Identity, error) {
	g.mu.Lock()
	ch := g.gates[name]
	en := g.hits[name]
	delete(g.gates, name)
	delete(g.hits, name)
	g.mu.Unlock()
	if en != nil {
		close(en)
	}
	if ch != nil {
		select {
		case <-ch:
		case <-ctx.Done():
			return nil, filestore.Identity{}, ctx.Err()
		}
	}
	return g.Store.Read(ctx, name)
}

// BIG: When the workspace opens, the file pane (paneLeft) has the keys.
// Clicking a file row in git's list via a real PointerPress event moves
// kside to paneRight inside pointer(), then calls gitPress -> openThen
// (starting an async file read), and then pointer()'s defer calls
// keysMoved() -> useScreen(), advancing w.used past p.used so the file
// lands in the background instead of opening on screen and getting the keys.
func TestHydClickFileRowOpensAndKeepsKeys(t *testing.T) {
	r := newGitRig(t, map[string]string{"docs/guide.md": "# guide\n"}, func(root string) {
		writeFile(t, root, "docs/guide.md", "# guide\nmore\n")
	})
	w, s := r.w, r.s
	s.until("git's list", func() bool { return w.GitListShown() >= 0 })
	s.frame()

	if w.kside != paneLeft {
		t.Fatalf("expected initial focus on paneLeft, got %v", w.kside)
	}

	pos := gitRowWindowPos(t, w, "docs/guide.md")
	w.Event(s.h, port.PointerEvent{Kind: port.PointerPress, Pos: pos, Button: port.ButtonPrimary, Clicks: 1})
	w.Event(s.h, port.PointerEvent{Kind: port.PointerRelease, Pos: pos, Button: port.ButtonPrimary, Clicks: 1})

	s.until("clicked file opens on screen", func() bool {
		s.frame()
		return !w.Loading()
	})
	if !w.focusIs(kindFile) || w.cur.path != "docs/guide.md" {
		t.Fatalf("clicked file did not open with keys: focus=%v path=%q msg=%q", w.keysRole(), w.cur.path, w.Message())
	}

	r.release()
	s.settle()
	if !w.focusIs(kindFile) || w.cur.path != "docs/guide.md" {
		t.Fatalf("opened file lost keys after swap: focus=%v path=%q", w.keysRole(), w.cur.path)
	}
}

// BIG: When gitSwap runs while a file clicked in git's list is still reading
// from disk (openThen async), syncFocus runs with focus still on the review
// pane, spends landNext via landPicked, and then openThen's setFocus(paneLeft)
// calls dropAim(), clearing lastFold. When the user later switches to the
// review pane, the picked file's header does not get the caret.
func TestHydPickedCaretSurvivesAsyncOpenAcrossSwap(t *testing.T) {
	gitIsolate(t)
	dir := t.TempDir()
	root := filepath.Join(dir, "ws")
	all := ScratchFiles("")
	all["docs/guide.md"] = "# guide\n"
	head, err := NewScratchWorkspace(root, all)
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, root, Sample, SampleText+"// agent\n")
	writeFile(t, root, "docs/guide.md", "# guide\nmore\n")

	hold := make(chan struct{})
	was := testHookTreeRead
	testHookTreeRead = func() { <-hold }
	var relOnce sync.Once
	releaseReview := func() { relOnce.Do(func() { close(hold) }) }
	t.Cleanup(func() { releaseReview(); testHookTreeRead = was })

	st := newHydGateStore()

	l, err := OpenLoop(LoopOptions{
		Root:        root,
		Base:        head,
		StateDir:    filepath.Join(dir, "state"),
		Open:        Sample,
		Font:        testFont(),
		ManualAgent: true,
		Strict:      true,
		Store:       st,
	})
	if err != nil {
		t.Fatal(err)
	}
	w := l.W
	guideAbs := filepath.Join(w.cfg.Root, "docs", "guide.md")
	entered, releaseGuide := st.gate(guideAbs)
	t.Cleanup(func() { releaseReview(); releaseGuide(); l.Close() })
	s := newSurface(t, w)

	s.until("git's list", func() bool { return w.GitListShown() >= 0 })
	// Focus the review pane first so keysMoved() doesn't interfere.
	w.Run(s.h, CmdReviewPane)
	s.frame()

	pos := gitRowWindowPos(t, w, "docs/guide.md")
	w.Event(s.h, port.PointerEvent{Kind: port.PointerPress, Pos: pos, Button: port.ButtonPrimary, Clicks: 1})
	w.Event(s.h, port.PointerEvent{Kind: port.PointerRelease, Pos: pos, Button: port.ButtonPrimary, Clicks: 1})
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("file read never entered gate")
	}

	// Review document lands and swaps while the clicked file is still reading.
	releaseReview()
	s.until("swap completed", func() bool {
		s.frame()
		return !w.gitUp() && w.rv.code.doc != nil && !w.firstBuild()
	})

	// Now the clicked file read completes and takes focus on paneLeft.
	releaseGuide()
	s.settle()
	if !w.focusIs(kindFile) || w.cur.path != "docs/guide.md" {
		t.Fatalf("clicked file did not open with keys: focus=%v path=%q", w.keysRole(), w.cur.path)
	}

	// Switch back to the review pane: picked file's header must get the caret.
	w.Run(s.h, CmdReviewPane)
	s.frame()
	s.frame()
	hd, ok := w.headWithCaret()
	if it := w.rv.code.src.Current().ItemOf(hd); !ok || it == nil || it.NewPath != "docs/guide.md" {
		t.Fatalf("caret not on picked file's head: ok=%v it=%+v", ok, it)
	}
}

// SMALL: While git's list is up and the review pane has focus, syncFocus sends
// FocusEvent{Focused: true} to w.rv.code.list instead of w.rv.git.list, so
// git.list.HasFocus() is false even when focused (and code.list.HasFocus() is
// true with no document).
func TestHydGitListHasFocusWhenReviewFocused(t *testing.T) {
	r := newGitRig(t, nil, func(root string) {
		writeFile(t, root, Sample, SampleText+"// agent\n")
	})
	w, s := r.w, r.s
	s.until("git's list", func() bool { return w.GitListShown() >= 0 })

	w.Run(s.h, CmdReviewPane)
	s.frame()
	if !w.gitFocused() {
		t.Fatalf("expected gitFocused() true, got false (role=%v)", w.keysRole())
	}
	if !w.rv.git.list.HasFocus() {
		t.Fatalf("w.rv.git.list.HasFocus() = false while review has keys")
	}
	if w.rv.code.list.HasFocus() {
		t.Fatalf("w.rv.code.list.HasFocus() = true while git's list is shown")
	}
}
