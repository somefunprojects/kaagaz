package ui

import (
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/review/reviewdoc"
)

// A review opens in call order (the owner, 2026-12-11: "We can make call
// order by default"): the first frame that shows the review shows it laid
// out by calls, with no relayout after the load (no rank frame, then a
// jump), and the cap offers the rank.
func TestCallsDefaultFirstFrameInCallOrder(t *testing.T) {
	dir := t.TempDir()
	root := filepath.Join(dir, "ws")
	if _, err := NewScratchWorkspace(root, layoutFiles(1)); err != nil {
		t.Fatal(err)
	}
	// the first load, held where it reads the trees: the session it opens
	// is not there yet and no relayout can run beside it
	hold, entered := make(chan struct{}), make(chan struct{}, 1)
	was := testHookTreeRead
	testHookTreeRead = func() {
		select {
		case entered <- struct{}{}:
		default:
		}
		<-hold
	}
	released := false
	release := func() {
		if !released {
			released = true
			close(hold)
		}
	}
	t.Cleanup(func() { testHookTreeRead = was })
	r := &callRig{root: root}
	o := LoopOptions{Root: root, StateDir: filepath.Join(dir, "state"), Open: "cmd/main.go", Font: testFont(), ManualAgent: true, Strict: true}
	l, err := OpenLoop(o)
	if err != nil {
		t.Fatal(err)
	}
	r.foldRig = foldRig{t: t, l: l, o: o, w: l.W, s: newSurface(t, l.W)}
	t.Cleanup(func() { r.l.Close() })
	t.Cleanup(release) // before Close (cleanups run last first): Close waits for the load
	r.s.until("the first load", func() bool {
		select {
		case <-entered:
			return true
		default:
			return false
		}
	})
	// it opens its session laid out by calls: no relayout is owed when it
	// lands (a small review's would land in the frame the load does,
	// unseen by the frames below; a large one's would show the rank first)
	if !r.w.rv.byCalls || r.w.rv.sess != nil || !r.w.rv.loading || !r.w.rv.sessCalls {
		t.Fatalf("the first load: byCalls %v, a session already %v, loading %v, its session opened in call order %v",
			r.w.rv.byCalls, r.w.rv.sess != nil, r.w.rv.loading, r.w.rv.sessCalls)
	}
	release()
	r.s.settle()
	r.write(layoutFiles(2))
	r.w.Run(r.s.h, CmdReviewPane)
	r.w.Run(r.s.h, CmdReviewReload)
	frames, relaid := 0, false
	for end := time.Now().Add(20 * time.Second); ; {
		r.s.frame()
		relaid = relaid || r.w.rv.relaying
		if r.w.rv.shown != nil && len(r.w.rv.shown.Items) >= 5 {
			frames++
			if got := shownCodeDecls(r.w); !slices.Equal(got, layoutCode) {
				t.Fatalf("frame %d shows the review in %q, want the call order %q", frames, got, layoutCode)
			}
		}
		if !r.w.Busy() && len(r.w.ReviewItems()) == 7 && r.w.rv.order != nil {
			break
		}
		if time.Now().After(end) {
			t.Fatalf("waited in vain for the review: %+v, %q", r.w.Summary(), r.w.Message())
		}
		time.Sleep(2 * time.Millisecond)
	}
	if frames == 0 || relaid || !r.w.rv.sessCalls {
		t.Fatalf("frames shown %d, a relayout ran %v, session in call order %v", frames, relaid, r.w.rv.sessCalls)
	}
	r.waitItems(7)
	if got := r.viewDecls(); !slices.Equal(got, append(slices.Clone(layoutCode), "func TestHandle")) {
		t.Fatalf("the code view shows %q", got)
	}
	if _, word := r.layoutCap(); word != "By rank" {
		t.Fatalf("the cap says %q", word)
	}
}

// The default is not a stored choice: switched to the rank, a restart
// opens the review in call order again.
func TestCallsDefaultEachSession(t *testing.T) {
	r := newLayoutRig(t, layoutFiles, 7) // opened in the rank (inRank)
	r.layout(CmdOrderByCalls, 7)
	r.layout(CmdOrderDefault, 7) // the person's choice: the rank
	if r.w.rv.byCalls || slices.Equal(r.viewDecls()[:5], layoutCode) {
		t.Fatalf("premise: in the rank, %q", r.viewDecls())
	}
	r.restart(0)
	r.w.Run(r.s.h, CmdReviewPane)
	r.w.Run(r.s.h, CmdReviewReload)
	r.waitItems(7)
	if !r.w.rv.byCalls || !slices.Equal(r.viewDecls()[:5], layoutCode) {
		t.Fatalf("after a restart: byCalls %v, %q", r.w.rv.byCalls, r.viewDecls())
	}
}

// inRank lays w's review out by rank, as a review opened before call order
// was the default: for tests whose premise is the rank's order of items
// (an item by its index, a file split in two runs, a file past the cap, a
// switch from the rank). Before the first load it is the layout the
// session opens in; after it, a relayout (fitLayout) the caller waits for.
func inRank(w *Workspace) {
	w.mu.Lock()
	w.rv.byCalls = false
	w.mu.Unlock()
	w.fitLayout()
}

// relaidOut fails unless a switch to call order laid w's session out again:
// the session is now in call order (sessCalls, set only when a relayout
// ends, for a review opened in the rank) and, before not nil, its document
// replaced (Session.Relayout stores a new one). A switch to the layout
// already shown does nothing, so a test that means a switch asserts it.
func relaidOut(t *testing.T, w *Workspace, before *reviewdoc.Doc) {
	t.Helper()
	replaced := before == nil || w.rv.sess != nil && w.rv.sess.Doc() != before
	if !w.rv.byCalls || !w.rv.sessCalls || !replaced {
		t.Fatalf("the switch laid nothing out: byCalls %v, session in call order %v, document replaced %v", w.rv.byCalls, w.rv.sessCalls, replaced)
	}
}
