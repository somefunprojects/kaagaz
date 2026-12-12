package ui

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/view"
)

func xfamr7Filler() string {
	var b strings.Builder
	for i := range 25 {
		fmt.Fprintf(&b, "// filler %02d\n", i)
	}
	return b.String()
}

func xfamr7AppendUnsaved(t *testing.T, w *Workspace, name, add string) {
	t.Helper()
	mt := w.tabs[name]
	if mt == nil || mt.doc == nil {
		t.Fatalf("premise: %s tab not open", name)
	}
	snap := mt.doc.Buf.Snapshot()
	end := snap.Text().Len()
	cs, err := change.New(end, change.Replace{Start: end, End: end, Text: add})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := mt.doc.Buf.Apply(buffer.Tx{Actor: view.Human, Base: snap.Rev(), Changes: cs}); err != nil {
		t.Fatal(err)
	}
	if !mt.doc.Modified() {
		t.Fatalf("premise: %s not modified", name)
	}
}

func xfamr7ItemOf(t *testing.T, d *reviewdoc.Doc, title string) *reviewdoc.Item {
	t.Helper()
	for _, it := range d.Items {
		if it.Header.Title == title {
			return it
		}
	}
	t.Fatalf("premise: no item for %s", title)
	return nil
}

// xfamr7BaseGoneSetup opens a workspace against an explicit base commit, folds
// m00.go with an unsaved edit outside its hunk, then amends and prunes the base
// commit so rv.baseGone is set while doc1 (L1) remains shown.
func xfamr7BaseGoneSetup(t *testing.T) (*Loop, *surface, *reviewdoc.Doc) {
	t.Helper()
	dir := t.TempDir()
	root := filepath.Join(dir, "ws")
	filler := xfamr7Filler()
	if _, err := NewScratchWorkspace(root, map[string]string{
		"open.txt": "open\n",
		"m00.go":   "package p\n\nfunc M00() int { return 1 }\n" + filler,
		"m01.go":   "package p\n\nfunc M01() int { return 1 }\n",
	}); err != nil {
		t.Fatal(err)
	}
	gone := uiMBGit(t, root, "rev-parse", "HEAD")
	uiMBWrite(t, root, "m00.go", "package p\n\nfunc M00() int { return 2 }\n"+filler)

	l, err := OpenLoop(LoopOptions{
		Root:        root,
		Base:        gone,
		StateDir:    filepath.Join(dir, "state"),
		Open:        "open.txt",
		Font:        testFont(),
		ManualAgent: true,
		Strict:      true,
	})
	if err != nil {
		t.Fatal(err)
	}
	w := l.W
	s := newSurface(t, w)
	s.size = port.Point{X: 1100, Y: 500}
	s.settle()
	s.until("review loaded", func() bool {
		return w.CodeView() && !w.Busy() && !w.codeBuilding() && w.rv.shown != nil && len(w.ReviewItems()) >= 1
	})

	if err := w.Open(s.h, filepath.Join(w.cfg.Root, "m00.go"), nil); err != nil {
		l.Close()
		t.Fatal(err)
	}
	s.settle()
	ffFold(t, w, s, "m00.go", true)

	// Amend and prune `gone` so the explicit base becomes unreachable while
	// m00.go stays modified against the new HEAD.
	uiMBWrite(t, root, "m01.go", "package p\n\nfunc M01() int { return 2 }\n")
	uiMBGit(t, root, "add", "m01.go")
	uiMBGit(t, root, "commit", "-q", "--amend", "-m", "amended")
	uiMBGit(t, root, "reflog", "expire", "--expire=now", "--expire-unreachable=now", "--all")
	uiMBGit(t, root, "prune", "--expire=now")

	loads := w.ReviewLoads()
	w.Run(s.h, CmdReviewReload)
	s.until("baseGone set", func() bool { return w.ReviewLoads() > loads && !w.Busy() })
	s.settle()
	if w.rv.baseGone == "" {
		l.Close()
		t.Fatal("premise: baseGone not set after pruning base")
	}

	doc1 := w.rv.shown
	xfamr7AppendUnsaved(t, w, "m00.go", "\nfunc AddedUnsaved() int { return 77 }\n")
	s.frame()
	return l, s, doc1
}

// TestZZXfamr7UnfoldHiddenAfterReloadLandedFalseTicks attacks setFileFolded's
// `d := cv.doc; if d == nil { d = shown }` choice when an in-flight reload
// lands while the review is hidden (LayoutFile):
//
//  1. Load doc1 (ledger L1), open m00.go in a tab, fold m00.go, and make an
//     unsaved edit outside m00.go's hunk.
//  2. Start a reload (agent write to m01.go) and hide the review (LayoutFile)
//     before the load finishes.
//  3. The reload lands while !reviewShown(): poll updates w.rv.shown = doc2
//     (ledger L2), while beginCode skips building so cv.doc stays non-nil doc1
//     (ledger L1). m00.go was folded throughout doc2's load.
//  4. Unfold m00.go while hidden (openFileOf): because cv.doc != nil,
//     setFileFolded records cv.opened["m00.go"] = L1 instead of L2 (w.rv.shown).
//  5. Return to LayoutSplit: beginCode builds doc2 (L2) unfolded. Because
//     cv.opened["m00.go"] (L1) != L2, foldedUnseen and changedFolded are both
//     false, Drifted is false, and markItem FALSE-TICKS m00.go over unsaved
//     edits without ever reloading after the unfold.
func TestZZXfamr7UnfoldHiddenAfterReloadLandedFalseTicks(t *testing.T) {
	dir := t.TempDir()
	root := filepath.Join(dir, "ws")
	filler := xfamr7Filler()
	if _, err := NewScratchWorkspace(root, map[string]string{
		"open.txt": "open\n",
		"m00.go":   "package p\n\nfunc M00() int { return 1 }\n" + filler,
		"m01.go":   "package p\n\nfunc M01() int { return 1 }\n",
	}); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "m00.go"), []byte("package p\n\nfunc M00() int { return 2 }\n"+filler), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "m01.go"), []byte("package p\n\nfunc M01() int { return 2 }\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	l, err := OpenLoop(LoopOptions{
		Root:        root,
		Base:        "HEAD",
		StateDir:    filepath.Join(dir, "state"),
		Open:        "open.txt",
		Font:        testFont(),
		ManualAgent: true,
		Strict:      true,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	w := l.W
	s := newSurface(t, w)
	s.size = port.Point{X: 1100, Y: 500}
	s.settle()
	s.until("review loaded", func() bool {
		return w.CodeView() && !w.Busy() && !w.codeBuilding() && w.rv.shown != nil && len(w.ReviewItems()) >= 2
	})

	if err := w.Open(s.h, filepath.Join(w.cfg.Root, "m00.go"), nil); err != nil {
		t.Fatal(err)
	}
	s.settle()
	ffFold(t, w, s, "m00.go", true)
	xfamr7AppendUnsaved(t, w, "m00.go", "\nfunc AddedUnsaved() int { return 77 }\n")
	s.frame()

	doc1 := w.rv.shown
	if w.rv.code.doc != doc1 {
		t.Fatalf("premise: cv.doc != doc1")
	}

	// Start a reload (agent writes m01.go) and hold it briefly while we hide the review.
	entered := make(chan struct{}, 1)
	release := make(chan struct{})
	var releaseOnce sync.Once
	unblock := func() { releaseOnce.Do(func() { close(release) }) }
	defer unblock()

	prevHook := testHookTreeRead
	testHookTreeRead = func() {
		select {
		case entered <- struct{}{}:
		default:
		}
		<-release
	}
	defer func() { testHookTreeRead = prevHook }()

	if err := os.WriteFile(filepath.Join(root, "m01.go"), []byte("package p\n\nfunc M01() int { return 3 }\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	w.Run(s.h, CmdReviewReload)
	s.until("reload started", func() bool {
		select {
		case <-entered:
			return true
		default:
			return false
		}
	})

	// Hide the review while the reload is in flight, then let it land.
	w.cfg.Layout = LayoutFile
	w.setFocus(s.h, paneLeft)
	s.frame()
	if w.reviewShown() {
		t.Fatal("premise: review still shown")
	}
	unblock()
	s.until("doc2 landed while hidden", func() bool {
		return !w.rv.loading && w.rv.shown != nil && w.rv.shown != doc1 && w.rv.shown.Ledger != doc1.Ledger
	})
	doc2 := w.rv.shown
	if w.rv.code.doc != doc1 {
		t.Fatalf("premise: expected stale non-nil cv.doc == doc1 while hidden, got nil=%v", w.rv.code.doc == nil)
	}
	if !w.fileFoldedNow("m00.go") {
		t.Fatal("premise: m00.go no longer folded")
	}

	// Unfold m00.go while hidden.
	it2 := xfamr7ItemOf(t, doc2, "m00.go")
	w.openFileOf(it2.Content)
	if w.fileFoldedNow("m00.go") {
		t.Fatal("premise: m00.go still folded after unfold")
	}

	// Return to split: doc2 builds unfolded with no reload after the unfold.
	showAgain(s, w)
	if w.rv.shown.Ledger != doc2.Ledger || w.ReviewComposite().Doc.Ledger != doc2.Ledger {
		t.Fatal("premise: review did not build doc2")
	}

	cur := xfamr7ItemOf(t, w.rv.shown, "m00.go")
	w.markItem(cur)
	s.frame()
	if ticked(w, cur.Content) {
		t.Fatalf("FALSE TICK: markItem ticked m00.go over unsaved edits after hidden unfold with stale cv.doc (opened==L1:%v, opened==L2:%v, msg=%q)",
			w.rv.code.openedIn("m00.go", doc1.Ledger), w.rv.code.openedIn("m00.go", doc2.Ledger), w.Message())
	}
}

// TestZZXfamr7UnfoldHiddenAfterUseHeadAsBaseFalseTicks attacks setFileFolded
// when "Use HEAD as base" runs while the review is hidden (LayoutFile, no hooks):
// useHeadAsBase calls loadReview() even while !reviewShown(), landing doc2 (L2)
// into w.rv.shown while cv.doc stays non-nil doc1 (L1). Unfolding m00.go while
// hidden records L1 instead of L2; returning to LayoutSplit builds doc2 unfolded
// and markItem FALSE-TICKS m00.go over unsaved edits.
func TestZZXfamr7UnfoldHiddenAfterUseHeadAsBaseFalseTicks(t *testing.T) {
	l, s, doc1 := xfamr7BaseGoneSetup(t)
	defer l.Close()
	w := l.W

	w.cfg.Layout = LayoutFile
	w.setFocus(s.h, paneLeft)
	s.frame()
	if w.reviewShown() {
		t.Fatal("premise: review still shown")
	}

	loads := w.ReviewLoads()
	w.UseHeadAsBase(s.h)
	s.until("UseHeadAsBase loaded while hidden", func() bool {
		return w.ReviewLoads() > loads && !w.rv.loading && w.rv.shown != nil && w.rv.shown.Ledger != doc1.Ledger
	})
	doc2 := w.rv.shown
	if w.rv.code.doc != doc1 {
		t.Fatalf("premise: expected stale cv.doc == doc1, got nil=%v", w.rv.code.doc == nil)
	}

	it2 := xfamr7ItemOf(t, doc2, "m00.go")
	w.openFileOf(it2.Content)
	if w.fileFoldedNow("m00.go") {
		t.Fatal("premise: m00.go still folded")
	}

	showAgain(s, w)
	cur := xfamr7ItemOf(t, w.rv.shown, "m00.go")
	w.markItem(cur)
	s.frame()
	if ticked(w, cur.Content) {
		t.Fatalf("FALSE TICK: markItem ticked m00.go over unsaved edits after hidden UseHeadAsBase + unfold (opened==L1:%v, opened==L2:%v, msg=%q)",
			w.rv.code.openedIn("m00.go", doc1.Ledger), w.rv.code.openedIn("m00.go", doc2.Ledger), w.Message())
	}
}

// TestZZXfamr7FoldAllOpenWithStaleCodeDocFalseTicks attacks foldAll(foldOpen)
// when doc2 has already landed in w.rv.shown while cv.doc still points to doc1
// (here after UseHeadAsBase while hidden in LayoutFile; reviewCode() is still
// non-nil because cv.doc != nil). foldAll calls cv.setFileFolded(t, false,
// w.rv.shown), which ignores w.rv.shown because cv.doc != nil and records L1
// instead of L2; returning to split builds doc2 unfolded and markItem
// FALSE-TICKS m00.go over unsaved edits.
func TestZZXfamr7FoldAllOpenWithStaleCodeDocFalseTicks(t *testing.T) {
	l, s, doc1 := xfamr7BaseGoneSetup(t)
	defer l.Close()
	w := l.W

	w.cfg.Layout = LayoutFile
	w.setFocus(s.h, paneLeft)
	s.frame()

	loads := w.ReviewLoads()
	w.UseHeadAsBase(s.h)
	s.until("UseHeadAsBase loaded while hidden", func() bool {
		return w.ReviewLoads() > loads && !w.rv.loading && w.rv.shown != nil && w.rv.shown.Ledger != doc1.Ledger
	})
	doc2 := w.rv.shown
	if w.rv.code.doc != doc1 {
		t.Fatalf("premise: expected stale cv.doc == doc1, got nil=%v", w.rv.code.doc == nil)
	}

	w.foldAll(foldOpen)
	if w.fileFoldedNow("m00.go") {
		t.Fatal("premise: foldAll(foldOpen) did not unfold m00.go")
	}

	showAgain(s, w)
	cur := xfamr7ItemOf(t, w.rv.shown, "m00.go")
	w.markItem(cur)
	s.frame()
	if ticked(w, cur.Content) {
		t.Fatalf("FALSE TICK: markItem ticked m00.go over unsaved edits after foldAll(foldOpen) with stale cv.doc (opened==L1:%v, opened==L2:%v, msg=%q)",
			w.rv.code.openedIn("m00.go", doc1.Ledger), w.rv.code.openedIn("m00.go", doc2.Ledger), w.Message())
	}
}

// TestZZXfamr7UnfoldClosedReviewTabAfterUseHeadAsBaseFalseTicks attacks closing
// the review tab (closeReviewNow leaves cv.doc non-nil at doc1), switching base
// to HEAD while closed (w.rv.shown advances to doc2 while cv.doc stays doc1),
// unfolding m00.go while closed (setFileFolded records L1 before remakeFile
// drops cv.doc), and reopening the review tab: doc2 builds unfolded and
// markItem FALSE-TICKS m00.go over unsaved edits.
func TestZZXfamr7UnfoldClosedReviewTabAfterUseHeadAsBaseFalseTicks(t *testing.T) {
	l, s, doc1 := xfamr7BaseGoneSetup(t)
	defer l.Close()
	w := l.W

	v := w.reviewTab()
	w.closeReview(s.h, w.whereIs(v), v)
	s.frame()
	if w.reviewTab() != nil {
		t.Fatal("premise: review tab still open")
	}
	if w.rv.code.doc != doc1 {
		t.Fatalf("premise: expected stale cv.doc == doc1 after closeReview, got nil=%v", w.rv.code.doc == nil)
	}

	loads := w.ReviewLoads()
	w.UseHeadAsBase(s.h)
	s.until("UseHeadAsBase loaded while closed", func() bool {
		return w.ReviewLoads() > loads && !w.rv.loading && w.rv.shown != nil && w.rv.shown.Ledger != doc1.Ledger
	})
	doc2 := w.rv.shown

	it2 := xfamr7ItemOf(t, doc2, "m00.go")
	w.openFileOf(it2.Content)
	if w.fileFoldedNow("m00.go") {
		t.Fatal("premise: m00.go still folded")
	}

	w.toReview(s.h)
	showAgain(s, w)
	cur := xfamr7ItemOf(t, w.rv.shown, "m00.go")
	w.markItem(cur)
	s.frame()
	if ticked(w, cur.Content) {
		t.Fatalf("FALSE TICK: markItem ticked m00.go over unsaved edits after closeReview + UseHeadAsBase + unfold + reopen (opened==L1:%v, opened==L2:%v, msg=%q)",
			w.rv.code.openedIn("m00.go", doc1.Ledger), w.rv.code.openedIn("m00.go", doc2.Ledger), w.Message())
	}
}
