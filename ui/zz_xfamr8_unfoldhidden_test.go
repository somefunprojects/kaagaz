package ui

import (
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/review/reviewdoc"
)

// TestZZXfamr8UnfoldHiddenWhileReloadInFlightFalseTicks attacks setFileFolded
// when a reload (L2) starts while m00.go is still folded and finishes reading
// the working tree before the unfold, but lands in w.rv.shown AFTER the hidden
// unfold and BEFORE the return to LayoutSplit:
//
//  1. Load doc1 (L1), open m00.go, fold m00.go, append unsaved edit outside
//     m00.go's hunk.
//  2. Start reload L2 (agent writes m01.go); L2 clones foldFiles with
//     m00.go folded and finishes changeset.Load (held at testHookTreeRead).
//  3. Hide the review (LayoutFile) while L2 is still in flight.
//  4. Unfold m00.go while hidden (openFileOf): w.rv.shown and cv.doc are both
//     still doc1 (L1), so setFileFolded records L1 in both opened and
//     openedNext.
//  5. Release L2 so it lands in w.rv.shown (doc2, L2) while still hidden.
//  6. Return to LayoutSplit: beginCode builds doc2 (L2) unfolded. L2 is
//     neither opened nor openedNext, so foldedUnseen and changedFolded are
//     both false, Drifted is false, and markItem FALSE-TICKS m00.go over
//     unsaved edits.
func TestZZXfamr8UnfoldHiddenWhileReloadInFlightFalseTicks(t *testing.T) {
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
		t.Fatal("premise: cv.doc != doc1")
	}

	// Start reload L2 while m00.go is folded; hold after changeset.Load.
	entered := make(chan struct{}, 1)
	release := make(chan struct{})
	var once sync.Once
	unblock := func() { once.Do(func() { close(release) }) }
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
	s.until("reload read disk while m00.go folded", func() bool {
		select {
		case <-entered:
			return true
		default:
			return false
		}
	})

	// Hide review while L2 is still in flight.
	w.cfg.Layout = LayoutFile
	w.setFocus(s.h, paneLeft)
	s.frame()
	if w.reviewShown() {
		t.Fatal("premise: review still shown")
	}
	if w.rv.shown != doc1 || !w.rv.loading {
		t.Fatalf("premise: expected w.rv.shown==doc1 and loading=true, got same=%v loading=%v", w.rv.shown == doc1, w.rv.loading)
	}

	// Unfold m00.go while hidden and while L2 is still in flight: both opened
	// and openedNext record L1.
	it1 := xfamr7ItemOf(t, doc1, "m00.go")
	w.openFileOf(it1.Content)
	if w.fileFoldedNow("m00.go") {
		t.Fatal("premise: m00.go still folded after unfold")
	}

	// Now let L2 land while hidden, before returning to split.
	unblock()
	s.until("doc2 landed while hidden", func() bool {
		return !w.rv.loading && w.rv.shown != nil && w.rv.shown.Ledger != doc1.Ledger
	})
	doc2 := w.rv.shown

	// Return to split: doc2 (L2) builds unfolded.
	showAgain(s, w)
	if w.rv.shown.Ledger != doc2.Ledger || w.ReviewComposite().Doc.Ledger != doc2.Ledger {
		t.Fatal("premise: review did not build doc2")
	}

	cur := xfamr7ItemOf(t, w.rv.shown, "m00.go")
	w.markItem(cur)
	s.frame()
	if ticked(w, cur.Content) {
		t.Fatalf("FALSE TICK: markItem ticked m00.go over unsaved edits after hidden unfold while reload L2 was in flight (opened==L2:%v, openedNext==L2:%v, msg=%q)",
			w.rv.code.openedIn("m00.go", doc2.Ledger), w.rv.code.startGen[doc2.Ledger], w.Message())
	}
}

// TestZZXfamr8UnfoldClosedWhileUseHeadAsBaseInFlightFalseTicks attacks closing
// the review tab, starting UseHeadAsBase (L2) while m00.go is still folded,
// unfolding m00.go while closed before L2 lands, letting L2 land while closed,
// and reopening the review tab: doc2 (L2) builds unfolded with L2 recorded in
// neither opened nor openedNext, and markItem FALSE-TICKS m00.go over unsaved
// edits.
func TestZZXfamr8UnfoldClosedWhileUseHeadAsBaseInFlightFalseTicks(t *testing.T) {
	l, s, doc1 := xfamr7BaseGoneSetup(t)
	defer l.Close()
	w := l.W

	v := w.reviewTab()
	w.closeReview(s.h, w.whereIs(v), v)
	s.frame()
	if w.reviewTab() != nil {
		t.Fatal("premise: review tab still open")
	}

	entered := make(chan struct{}, 1)
	release := make(chan struct{})
	var once sync.Once
	unblock := func() { once.Do(func() { close(release) }) }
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

	// Start UseHeadAsBase while m00.go is still folded and review tab is closed.
	w.UseHeadAsBase(s.h)
	s.until("UseHeadAsBase read disk while m00.go folded", func() bool {
		select {
		case <-entered:
			return true
		default:
			return false
		}
	})

	// Unfold m00.go while closed and L2 is still in flight.
	it1 := xfamr7ItemOf(t, doc1, "m00.go")
	w.openFileOf(it1.Content)
	if w.fileFoldedNow("m00.go") {
		t.Fatal("premise: m00.go still folded")
	}

	// Let L2 land while review tab is still closed.
	unblock()
	s.until("UseHeadAsBase doc2 landed while closed", func() bool {
		return !w.rv.loading && w.rv.shown != nil && w.rv.shown.Ledger != doc1.Ledger
	})
	doc2 := w.rv.shown

	// Reopen review tab: doc2 builds unfolded.
	w.toReview(s.h)
	showAgain(s, w)
	if w.rv.shown.Ledger != doc2.Ledger || w.ReviewComposite().Doc.Ledger != doc2.Ledger {
		t.Fatal("premise: review did not build doc2")
	}

	cur := xfamr7ItemOf(t, w.rv.shown, "m00.go")
	w.markItem(cur)
	s.frame()
	if ticked(w, cur.Content) {
		t.Fatalf("FALSE TICK: markItem ticked m00.go over unsaved edits after closed unfold while UseHeadAsBase L2 was in flight (opened==L2:%v, openedNext==L2:%v, msg=%q)",
			w.rv.code.openedIn("m00.go", doc2.Ledger), w.rv.code.startGen[doc2.Ledger], w.Message())
	}
}

// TestZZXfamr8UnfoldHiddenNilCodeDocPatchesOldSnapshotWithoutRecording attacks
// setFileFolded's `d := cv.doc; if d == nil { d = shown }` fallback when
// cv.doc was dropped to nil while the painted snapshot cv.src.Current().Doc is
// still doc1 (L1) and w.rv.shown has already advanced to doc2 (L2):
//
//  1. Load doc1 (L1) with m00.go and m01.go; tick m00.go, fold both m00.go and
//     m01.go (so m01.go is not yet read into cv.bufs), append unsaved edit
//     outside m00.go's hunk.
//  2. Hide review (LayoutFile, review tab still open) and let doc2 (L2) land
//     via UseHeadAsBase (cur.Doc == doc1, cv.doc == doc1, w.rv.shown == doc2).
//  3. Unfold m01.go while hidden: remakeFile patches doc1 and starts an async
//     file read for m01.go in cv.bufs. When that read lands, cv.dirty fires;
//     patchLanded refuses because w.rv.shown != cur.Doc, dropping cv.doc = nil
//     while cur.Doc stays doc1 (L1).
//  4. Unfold m00.go while hidden: setFileFolded sees cv.doc == nil and records
//     L2 in BOTH opened and openedNext (forgetting L1!), then remakeFile
//     patches cur.Doc (doc1, L1) to unfold m00.go.
//  5. On the painted composite doc1 (L1) with m00.go now unfolded, neither
//     opened nor openedNext matches L1: foldedUnseen is false, changedFolded
//     omits m00.go, and while doc2 builds in slices the review paints m00.go
//     unfolded as reviewed (not lapsed) over unsaved edits.
func TestZZXfamr8UnfoldHiddenNilCodeDocPatchesOldSnapshotWithoutRecording(t *testing.T) {
	dir := t.TempDir()
	root := filepath.Join(dir, "ws")
	filler := xfamr7Filler()
	if _, err := NewScratchWorkspace(root, map[string]string{
		"open.txt": "open\n",
		"m00.go":   "package p\n\nfunc M00() int { return 1 }\n" + filler,
		"m01.go":   "package p\n\nfunc M01() int { return 1 }\n",
		"m02.go":   "package p\n\nfunc M02() int { return 1 }\n",
	}); err != nil {
		t.Fatal(err)
	}
	gone := uiMBGit(t, root, "rev-parse", "HEAD")
	uiMBWrite(t, root, "m00.go", "package p\n\nfunc M00() int { return 2 }\n"+filler)
	uiMBWrite(t, root, "m01.go", "package p\n\nfunc M01() int { return 2 }\n")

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
	defer l.Close()
	w := l.W
	s := newSurface(t, w)
	s.size = port.Point{X: 1100, Y: 500}
	s.settle()
	s.until("review loaded", func() bool {
		return w.CodeView() && !w.Busy() && !w.codeBuilding() && w.rv.shown != nil && len(w.ReviewItems()) >= 2
	})

	// Open m00.go, tick m00.go, fold m00.go and m01.go, then release m01.go
	// from cv.bufs via a reload so unfolding m01.go later triggers an async read.
	if err := w.Open(s.h, filepath.Join(w.cfg.Root, "m00.go"), nil); err != nil {
		t.Fatal(err)
	}
	s.settle()
	it0 := xfamr7ItemOf(t, w.rv.shown, "m00.go")
	w.markItem(it0)
	s.frame()
	if !ticked(w, it0.Content) {
		t.Fatalf("premise: m00.go not ticked (%q)", w.Message())
	}
	ffFold(t, w, s, "m00.go", true)
	ffFold(t, w, s, "m01.go", true)

	// Reload once while m01.go is folded so cv.bufs sweeps m01.go.
	loads := w.ReviewLoads()
	w.Run(s.h, CmdReviewReload)
	s.until("reloaded with m01.go folded", func() bool {
		return w.ReviewLoads() > loads && !w.Busy() && !w.codeBuilding() && w.ReviewComposite().Doc == w.rv.shown
	})
	s.settle()

	// Amend and prune base commit so UseHeadAsBase can run while hidden.
	uiMBWrite(t, root, "m02.go", "package p\n\nfunc M02() int { return 2 }\n")
	uiMBGit(t, root, "add", "m02.go")
	uiMBGit(t, root, "commit", "-q", "--amend", "-m", "amended")
	uiMBGit(t, root, "reflog", "expire", "--expire=now", "--expire-unreachable=now", "--all")
	uiMBGit(t, root, "prune", "--expire=now")

	loads = w.ReviewLoads()
	w.Run(s.h, CmdReviewReload)
	s.until("baseGone set", func() bool { return w.ReviewLoads() > loads && !w.Busy() })
	s.settle()
	if w.rv.baseGone == "" {
		t.Fatal("premise: baseGone not set")
	}

	doc1 := w.rv.shown
	it1 := xfamr7ItemOf(t, doc1, "m00.go")
	if it1.State != reviewdoc.Reviewed {
		t.Fatal("premise: m00.go not reviewed in doc1")
	}
	xfamr7AppendUnsaved(t, w, "m00.go", "\nfunc AddedUnsaved() int { return 77 }\n")
	s.frame()

	// Hide review (review tab remains open).
	w.cfg.Layout = LayoutFile
	w.setFocus(s.h, paneLeft)
	s.frame()
	if w.reviewShown() || w.reviewTab() == nil {
		t.Fatal("premise: expected reviewTab != nil and !reviewShown")
	}

	// Land doc2 (L2) in w.rv.shown while hidden; cur.Doc remains doc1 (L1).
	loads = w.ReviewLoads()
	w.UseHeadAsBase(s.h)
	s.until("UseHeadAsBase landed doc2 while hidden", func() bool {
		return w.ReviewLoads() > loads && !w.rv.loading && w.rv.shown != nil && w.rv.shown.Ledger != doc1.Ledger
	})
	doc2 := w.rv.shown
	if w.ReviewComposite().Doc != doc1 {
		t.Fatal("premise: cur.Doc != doc1")
	}

	// Unfold m01.go while hidden: remakeFile patches doc1 and starts an async
	// read for m01.go; when that read lands, patchLanded refuses (rv.shown !=
	// cur.Doc) and frame drops cv.doc = nil while cur.Doc stays doc1.
	m01 := xfamr7ItemOf(t, doc2, "m01.go")
	w.openFileOf(m01.Content)
	s.until("m01.go read landed and dropped cv.doc to nil", func() bool {
		return w.rv.code.doc == nil
	})
	if w.ReviewComposite().Doc != doc1 {
		t.Fatal("premise: cur.Doc changed from doc1")
	}

	// Now unfold m00.go while hidden with cv.doc == nil, cur.Doc == doc1,
	// w.rv.shown == doc2: setFileFolded records L2 in both opened and
	// openedNext, forgetting L1, then remakeFile patches doc1 unfolded!
	m00 := xfamr7ItemOf(t, doc2, "m00.go")
	w.openFileOf(m00.Content)
	if w.fileFoldedNow("m00.go") {
		t.Fatal("premise: m00.go still folded")
	}

	// Switch back to split with codeStep=1 so doc2 builds in slices while
	// doc1 (with m00.go now unfolded!) is painted on screen.
	oldStep := codeStep
	codeStep = 1
	defer func() { codeStep = oldStep }()
	w.cfg.Layout = LayoutSplit
	s.frame()

	cur := w.ReviewComposite()
	if cur.Doc != doc1 {
		t.Fatalf("premise: expected painted snapshot to remain doc1 during sliced build, got doc2=%v", cur.Doc == doc2)
	}
	if _, folded := cur.FoldedHead(it1.Content); folded {
		t.Fatal("premise: remakeFile did not patch doc1 to unfold m00.go")
	}
	if !w.foldedUnseen(cur, it1) {
		t.Errorf("painted doc1 shows unfolded m00.go without foldedUnseen (opened==L1:%v, openedNext==L1:%v)",
			w.rv.code.openedIn("m00.go", doc1.Ledger), w.rv.code.startGen[doc1.Ledger])
	}
	if !w.changedFolded()[it1.Content] {
		t.Errorf("painted doc1 shows reviewed m00.go unfolded over unsaved edits as NOT changed (changedFolded=false, reviewedNow=%v, ReviewedDrifted=%d)",
			w.reviewedNow(it1), cur.ReviewedDrifted())
	}
}
