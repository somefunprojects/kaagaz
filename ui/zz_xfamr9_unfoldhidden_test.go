package ui

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/agentport/fake"
	"github.com/somefunprojects/kaagaz/comments"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/review/bytetext"
	"github.com/somefunprojects/kaagaz/review/changeset"
	"github.com/somefunprojects/kaagaz/review/diffcore"
	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/review/wsfacts"
	"github.com/somefunprojects/kaagaz/ui/reviewcomp"
	"github.com/somefunprojects/kaagaz/view"
)

// TestZZXfamr9CoarseLoadFailedRetryAdoptsWithoutFoldSetFalseTicks attacks the
// load-adoption path in poll (ui/review.go):
//
//  1. Load doc1 (L1) with m00.go and m01.go; open m00.go, fold m00.go, append
//     an unsaved edit outside m00.go's hunk.
//  2. Start reload L2 while m00.go is folded (spec.files has m00.go: true).
//  3. While L2 is in flight (review visible), unfold m00.go: setFileFolded
//     records L1 in opened/openedNext and removes m00.go from foldFiles.
//  4. L2 finishes ReloadShared (moving w.rv.sess to doc2 / L2) with a Coarse
//     item: refineCoarse returns true, so poll skips adopting L2 and discards
//     res2.folded, while immediately starting retry load L3 with m00.go now
//     open (res3.folded does not contain m00.go).
//  5. Retry load L3 fails (res3.err != nil): poll enters the adopt block
//     (res.err != nil), sees w.rv.sess.Doc().Ledger (L2) != w.rv.load (L1),
//     adopts L2 into w.rv.load and w.rv.shown, and calls
//     openedSince(res3.folded, L2) with L3's empty fold set instead of L2's.
//  6. doc2 (L2) builds unfolded with openedIn("m00.go", L2) == false, and
//     markItem FALSE-TICKS m00.go over unsaved edits.
func TestZZXfamr9CoarseLoadFailedRetryAdoptsWithoutFoldSetFalseTicks(t *testing.T) {
	dir := t.TempDir()
	filler := xfamr7Filler()
	baseFiles := map[string]string{
		"open.txt": "open\n",
		"m00.go":   "package p\n\nfunc M00() int { return 1 }\n" + filler,
		"m01.go":   "package p\n\nfunc M01() int { return 1 }\n",
	}
	diskFiles := map[string]string{
		"open.txt": "open\n",
		"m00.go":   "package p\n\nfunc M00() int { return 2 }\n" + filler,
		"m01.go":   "package p\n\nfunc M01() int { return 2 }\n",
	}
	for rel, body := range diskFiles {
		if err := os.WriteFile(filepath.Join(dir, rel), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	mkCS := func(coarseM01 bool, m01Body string) *changeset.ChangeSet {
		files := []struct {
			rel    string
			oldB   []byte
			newB   []byte
			coarse bool
		}{
			{"m00.go", []byte(baseFiles["m00.go"]), []byte(diskFiles["m00.go"]), false},
			{"m01.go", []byte(baseFiles["m01.go"]), []byte(m01Body), coarseM01},
		}
		var fcs []*changeset.FileChange
		for _, f := range files {
			res, _ := diffcore.Diff(context.Background(), bytetext.New(f.oldB), bytetext.New(f.newB), diffcore.Options{})
			var prec diffcore.Precision
			if f.coarse {
				prec = diffcore.Coarse
			}
			fcs = append(fcs, &changeset.FileChange{
				Status:    changeset.Modified,
				OldPath:   f.rel,
				NewPath:   f.rel,
				Old:       changeset.Entry{Mode: changeset.ModeFile, Data: f.oldB, Size: int64(len(f.oldB)), Sum: changeset.SumOf(f.oldB)},
				New:       changeset.Entry{Mode: changeset.ModeFile, Data: f.newB, Size: int64(len(f.newB)), Sum: changeset.SumOf(f.newB)},
				Precision: prec,
				Changes:   []changeset.Change{{Kind: changeset.KindHunk, Path: f.rel, Hunks: res.Hunks}},
			})
		}
		return &changeset.ChangeSet{
			Dir:   dir,
			Base:  changeset.Rev{Spec: "HEAD", ID: "0000000000000000000000000000000000000001", Tree: "0000000000000000000000000000000000000001", Source: changeset.SourceRepository},
			Files: fcs,
		}
	}

	enteredL2 := make(chan struct{}, 1)
	releaseL2 := make(chan struct{})
	var releaseOnce sync.Once
	unblockL2 := func() { releaseOnce.Do(func() { close(releaseL2) }) }
	defer unblockL2()

	var loadN atomic.Int32
	book, err := comments.OpenBook(&comments.MemJournal{}, comments.Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = book.Close() })

	w, err := New(Config{
		Root: dir, Base: "HEAD", Book: book, Marks: reviewdoc.NewMemStore(), Port: fake.New(), Font: testFont(), Strict: true,
		ReviewLoad: func(context.Context, string, changeset.Options) (*changeset.ChangeSet, *wsfacts.Facts, error) {
			switch loadN.Add(1) {
			case 1:
				return mkCS(false, diskFiles["m01.go"]), nil, nil
			case 2:
				select {
				case enteredL2 <- struct{}{}:
				default:
				}
				<-releaseL2
				return mkCS(true, "package p\n\nfunc M01() int { return 3 }\n"), nil, nil
			default:
				return nil, nil, errors.New("transient reload failure")
			}
		},
	}, "open.txt")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(w.Close)

	s := newSurface(t, w)
	s.size = port.Point{X: 1100, Y: 500}
	s.settle()
	s.until("initial review loaded", func() bool {
		return w.CodeView() && !w.Busy() && !w.codeBuilding() && w.rv.shown != nil && len(w.ReviewItems()) >= 2
	})

	if err := w.Open(s.h, filepath.Join(dir, "m00.go"), nil); err != nil {
		t.Fatal(err)
	}
	s.settle()
	ffFold(t, w, s, "m00.go", true)
	xfamr7AppendUnsaved(t, w, "m00.go", "\nfunc AddedUnsaved() int { return 77 }\n")
	s.frame()

	doc1 := w.rv.shown
	it1 := xfamr7ItemOf(t, doc1, "m00.go")

	// Trigger L2 while m00.go is folded; wait until L2 is in flight.
	w.Run(s.h, CmdReviewReload)
	s.until("L2 entered ReviewLoad while m00.go folded", func() bool {
		select {
		case <-enteredL2:
			return true
		default:
			return false
		}
	})

	// Unfold m00.go while L2 is in flight.
	w.openFileOf(it1.Content)
	if w.fileFoldedNow("m00.go") {
		t.Fatal("premise: m00.go still folded after unfold")
	}

	// Let L2 return Coarse (held back by refineCoarse, which immediately starts
	// L3 with m00.go open) and let L3 fail so poll adopts L2 with L3's fold set.
	unblockL2()
	s.until("L2 adopted after L3 failure and built unfolded", func() bool {
		return loadN.Load() >= 3 && !w.rv.loading && !w.codeBuilding() &&
			w.rv.shown != nil && w.rv.shown.Ledger != doc1.Ledger &&
			w.ReviewComposite().Doc == w.rv.shown
	})
	s.frame()

	doc2 := w.rv.shown
	cur := xfamr7ItemOf(t, doc2, "m00.go")
	if _, folded := w.ReviewComposite().FoldedHead(cur.Content); folded {
		t.Fatal("premise: m00.go still folded in doc2 composite")
	}

	w.markItem(cur)
	s.frame()
	if ticked(w, cur.Content) {
		t.Fatalf("FALSE TICK: markItem ticked m00.go over unsaved edits after coarse L2 was adopted via failed L3 (openedIn(L2)=%v, msg=%q)",
			w.rv.code.openedIn("m00.go", doc2.Ledger), w.Message())
	}
}

// TestZZXfamr9DismissBannerDuringSlicedBuildUnfoldsPaintedDocFalseTicks attacks
// setFileFolded's assumption that while cv.src.Building() is true the painted
// composite (cur.Doc) stays folded and need not be recorded in opened:
//
//  1. Load doc2 (L2) after a reload so the "changed" banner (ActDismiss) is
//     painted on screen; fold m00.go and append an unsaved edit outside its hunk.
//  2. Start a sliced build of doc3 (L3) (codeStep=1, cv.doc=doc3, cur.Doc=doc2).
//  3. Unfold m00.go while doc3 is building: setFileFolded sees
//     cv.src.Building() == true and records L3 in both opened and openedNext,
//     omitting L2 (cur.Doc).
//  4. Click "OK" (ActDismiss) on the painted banner: Source.Dismiss drops
//     doc3's build and rebuilds cur.Doc (doc2, L2) with current options
//     (m00.go UNFOLDED!). As written, it asserted the fault cured by
//     t3/dismiss-keeps-newer-doc: cv.doc left at doc3, so doc2 stayed
//     painted for good. Restated: that build's end builds doc3, which
//     settles painted with m00.go unfolded.
//  5. markItem on the settled composite must not tick m00.go over its
//     unsaved edits (the false tick this test was written to catch).
func TestZZXfamr9DismissBannerDuringSlicedBuildUnfoldsPaintedDocFalseTicks(t *testing.T) {
	dir := t.TempDir()
	root := filepath.Join(dir, "ws")
	filler := xfamr7Filler()
	files := map[string]string{
		"open.txt": "open\n",
		"m00.go":   "package p\n\nfunc M00() int { return 1 }\n" + filler,
	}
	for i := 1; i <= 8; i++ {
		files[fmt.Sprintf("m%02d.go", i)] = fmt.Sprintf("package p\n\nfunc M%02d() int { return 1 }\n", i)
	}
	if _, err := NewScratchWorkspace(root, files); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "m00.go"), []byte("package p\n\nfunc M00() int { return 2 }\n"+filler), 0o644); err != nil {
		t.Fatal(err)
	}
	for i := 1; i <= 8; i++ {
		if err := os.WriteFile(filepath.Join(root, fmt.Sprintf("m%02d.go", i)), fmt.Appendf(nil, "package p\n\nfunc M%02d() int { return 2 }\n", i), 0o644); err != nil {
			t.Fatal(err)
		}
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
	s.until("doc1 loaded", func() bool {
		return w.CodeView() && !w.Busy() && !w.codeBuilding() && w.rv.shown != nil && len(w.ReviewItems()) >= 9
	})

	if err := w.Open(s.h, filepath.Join(w.cfg.Root, "m00.go"), nil); err != nil {
		t.Fatal(err)
	}
	s.settle()

	// Modify m01.go and reload so doc2 paints the changed-items banner (ActDismiss).
	doc1 := w.rv.shown
	if err := os.WriteFile(filepath.Join(root, "m01.go"), []byte("package p\n\nfunc M01() int { return 3 }\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	w.Run(s.h, CmdReviewReload)
	s.until("doc2 loaded", func() bool {
		return w.rv.shown != nil && w.rv.shown.Ledger != doc1.Ledger && !w.Busy() && !w.codeBuilding() && w.ReviewComposite().Doc == w.rv.shown
	})
	s.frame()

	ffFold(t, w, s, "m00.go", true)
	xfamr7AppendUnsaved(t, w, "m00.go", "\nfunc AddedUnsaved() int { return 77 }\n")
	s.frame()

	doc2 := w.rv.shown
	var bannerID view.ItemID
	snap2 := w.ReviewComposite()
	for i := range snap2.Len() {
		it := snap2.Item(i)
		if it.Head != nil {
			for _, c := range it.Head.Cells {
				if c.Action == reviewcomp.ActDismiss {
					bannerID = it.ID
					break
				}
			}
		}
		if bannerID != 0 {
			break
		}
	}
	if bannerID == 0 {
		t.Fatal("premise: no ActDismiss banner painted on doc2")
	}

	// Start a sliced build of doc3 (L3) while doc2 (L2) remains painted.
	oldStep := codeStep
	codeStep = 1
	defer func() { codeStep = oldStep }()

	if err := os.WriteFile(filepath.Join(root, "m01.go"), []byte("package p\n\nfunc M01() int { return 4 }\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	w.Run(s.h, CmdReviewReload)
	s.until("doc3 landed and sliced build started", func() bool {
		return w.rv.shown != nil && w.rv.shown.Ledger != doc2.Ledger && w.codeBuilding() && w.ReviewComposite().Doc == doc2
	})
	doc3 := w.rv.shown

	// Unfold m00.go while doc3 is building: setFileFolded records L3 only, not L2.
	it3 := xfamr7ItemOf(t, doc3, "m00.go")
	w.openFileOf(it3.Content)
	if w.fileFoldedNow("m00.go") {
		t.Fatal("premise: m00.go still folded after unfold")
	}
	if !w.codeBuilding() || w.ReviewComposite().Doc != doc2 {
		t.Fatal("premise: expected sliced build of doc3 still running over painted doc2")
	}

	// Click "OK" (ActDismiss) on the painted doc2 banner: Dismiss drops doc3's
	// build and rebuilds doc2 with m00.go UNFOLDED; that build's end builds
	// doc3, the newer (t3/dismiss-keeps-newer-doc: before it, doc2 stayed
	// painted for good).
	codeStep = oldStep
	w.codeAction(s.h, bannerID, reviewcomp.ActDismiss)
	s.until("Dismiss finished rebuilding doc2", func() bool {
		return !w.codeBuilding()
	})
	s.frame()

	// Restated premise: the newer doc3 settles painted, m00.go unfolded in it.
	cur := w.ReviewComposite()
	if cur.Doc != doc3 {
		t.Fatalf("premise: expected the newer doc3 to settle painted after OK, got doc2=%v", cur.Doc == doc2)
	}
	it3 = xfamr7ItemOf(t, doc3, "m00.go")
	if _, folded := cur.FoldedHead(it3.Content); folded {
		t.Fatal("premise: m00.go folded in the doc3 composite after its unfold")
	}

	// Tick m00.go on the unfolded painted doc3 composite.
	w.markItem(it3)
	s.frame()
	if ticked(w, it3.Content) {
		t.Fatalf("FALSE TICK: markItem ticked m00.go over unsaved edits after ActDismiss settled on unfolded doc3 (openedIn(L2)=%v, openedIn(L3)=%v, msg=%q)",
			w.rv.code.openedIn("m00.go", doc2.Ledger), w.rv.code.openedIn("m00.go", doc3.Ledger), w.Message())
	}
}

// TestZZXfamr9InFlightLoadEvictsOpenedNextDuringSlicedBuild attacks
// openedSince's `cv.markOpened(t, cv.opened[t], l)` overwriting cv.openedNext[t]
// and evicting an intermediate ledger that is already building unfolded:
//
//  1. Load doc1 (L1), tick m00.go, fold m00.go, append unsaved edit outside its hunk.
//  2. With codeStep=1, reload doc2 (L2) starts building in slices (cv.doc=doc2,
//     cur.Doc=doc1), then doc3 (L3) lands in w.rv.shown while doc2 is still
//     building, then reload L4 starts while m00.go is still folded (held at
//     testHookTreeRead).
//  3. Unfold m00.go while doc2 is still building: setFileFolded records
//     opened=L2, openedNext=L3.
//  4. Let doc2 finish (folded); stepCode begins building doc3 (L3) unfolded.
//  5. Release L4 while doc3 is still building: openedSince(res4.folded, L4)
//     sets opened=L2, openedNext=L4 — evicting L3!
//  6. Let doc3 finish building unfolded while doc4 begins building in slices:
//     on the painted composite cur (cur.Doc == doc3, m00.go unfolded),
//     openedIn("m00.go", L3) is false, so foldedUnseen and changedFolded are
//     both false and reviewed m00.go paints as ticked (not lapsed) over unsaved
//     edits.
func TestZZXfamr9InFlightLoadEvictsOpenedNextDuringSlicedBuild(t *testing.T) {
	dir := t.TempDir()
	root := filepath.Join(dir, "ws")
	filler := xfamr7Filler()
	files := map[string]string{
		"open.txt": "open\n",
		"m00.go":   "package p\n\nfunc M00() int { return 1 }\n" + filler,
	}
	for i := 1; i <= 14; i++ {
		files[fmt.Sprintf("m%02d.go", i)] = fmt.Sprintf("package p\n\nfunc M%02d() int { return 1 }\n", i)
	}
	if _, err := NewScratchWorkspace(root, files); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "m00.go"), []byte("package p\n\nfunc M00() int { return 2 }\n"+filler), 0o644); err != nil {
		t.Fatal(err)
	}
	for i := 1; i <= 14; i++ {
		if err := os.WriteFile(filepath.Join(root, fmt.Sprintf("m%02d.go", i)), fmt.Appendf(nil, "package p\n\nfunc M%02d() int { return 2 }\n", i), 0o644); err != nil {
			t.Fatal(err)
		}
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
	s.until("doc1 loaded", func() bool {
		return w.CodeView() && !w.Busy() && !w.codeBuilding() && w.rv.shown != nil && len(w.ReviewItems()) >= 15
	})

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
	xfamr7AppendUnsaved(t, w, "m00.go", "\nfunc AddedUnsaved() int { return 77 }\n")
	s.frame()

	doc1 := w.rv.shown

	oldStep := codeStep
	codeStep = 1
	defer func() { codeStep = oldStep }()

	// Land doc2 (L2) and start its sliced build while cur.Doc stays doc1.
	if err := os.WriteFile(filepath.Join(root, "m01.go"), []byte("package p\n\nfunc M01() int { return 3 }\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	w.Run(s.h, CmdReviewReload)
	s.until("doc2 landed and building in slices", func() bool {
		return w.rv.shown != nil && w.rv.shown.Ledger != doc1.Ledger && w.codeBuilding() && w.rv.code.doc == w.rv.shown && w.ReviewComposite().Doc == doc1
	})
	doc2 := w.rv.shown

	// Land doc3 (L3) in w.rv.shown while doc2 is still building.
	if err := os.WriteFile(filepath.Join(root, "m01.go"), []byte("package p\n\nfunc M01() int { return 4 }\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	// premise: while a load is read, a frame only when one moves a load on
	// (a result to take in, a load due, a check's answer to post); each
	// frame steps doc2's sliced build, and under load a starved loader let
	// the build end first (doc2 no longer building when L3 or L4 began)
	loadsUntil := func(what string, cond func() bool) {
		t.Helper()
		for end := time.Now().Add(20 * time.Second); !cond(); {
			if time.Now().After(end) {
				t.Fatalf("waited in vain for %s: %+v, %q", what, w.Summary(), w.Message())
			}
			w.mu.Lock()
			due := w.rvRes != nil || w.treeRes != nil || w.checks > 0
			w.mu.Unlock()
			if due || !w.rv.loading && (w.rv.again || w.reviewDirty.Load()) {
				s.frame()
			}
			time.Sleep(2 * time.Millisecond)
		}
	}
	w.Run(s.h, CmdReviewReload)
	loadsUntil("doc3 landed while doc2 still building", func() bool {
		// premise: and the disk checks of the m01.go writes answered, with no
		// load owed (a late "dirty" would start a load over doc3 before L4)
		w.mu.Lock()
		checks := w.checks
		w.mu.Unlock()
		return !w.rv.loading && w.rv.shown != nil && w.rv.shown.Ledger != doc2.Ledger && !w.rv.again && !w.reviewDirty.Load() && checks == 0
	})
	doc3 := w.rv.shown
	if !w.codeBuilding() || w.rv.code.doc != doc2 {
		t.Fatalf("premise: expected doc2 still building when doc3 landed (building=%v doc==doc2:%v)", w.codeBuilding(), w.rv.code.doc == doc2)
	}

	// Start L4 while m00.go is still folded and hold it at testHookTreeRead.
	enteredL4 := make(chan struct{}, 1)
	releaseL4 := make(chan struct{})
	var releaseOnce sync.Once
	unblockL4 := func() { releaseOnce.Do(func() { close(releaseL4) }) }
	defer unblockL4()

	prevHook := testHookTreeRead
	testHookTreeRead = func() {
		select {
		case enteredL4 <- struct{}{}:
		default:
		}
		<-releaseL4
	}
	defer func() { testHookTreeRead = prevHook }()

	if err := os.WriteFile(filepath.Join(root, "m01.go"), []byte("package p\n\nfunc M01() int { return 5 }\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	w.Run(s.h, CmdReviewReload)
	loadsUntil("L4 in flight while m00.go folded", func() bool {
		select {
		case <-enteredL4:
			return true
		default:
			return false
		}
	})
	if !w.codeBuilding() || w.rv.code.doc != doc2 {
		t.Fatalf("premise: expected doc2 still building when L4 started (building=%v doc==doc2:%v)", w.codeBuilding(), w.rv.code.doc == doc2)
	}
	// premise: doc3 is the newest load landed while doc2 builds, read with
	// m00.go folded. A load nobody asked for (a tab's disk look marking the
	// review due, answering after the wait above) can land over doc3 before
	// L4 is held; it is then doc3.
	if w.rv.shown != doc3 {
		if w.rv.shown == nil || w.rv.shown.Ledger == doc2.Ledger {
			t.Fatal("premise: no load newer than doc2 shown while L4 is held")
		}
		t.Logf("an unasked load replaced doc3 before L4 was held (fast refreshes %d)", w.rv.fasts)
		doc3 = w.rv.shown
	}

	// Unfold m00.go while doc2 is building and w.rv.shown == doc3:
	// setFileFolded records opened=L2, openedNext=L3.
	it3 := xfamr7ItemOf(t, doc3, "m00.go")
	w.openFileOf(it3.Content)
	if w.fileFoldedNow("m00.go") {
		t.Fatal("premise: m00.go still folded after unfold")
	}

	// Advance frames until doc2 finishes (folded) and doc3 begins building unfolded.
	s.until("doc3 started building unfolded", func() bool {
		return w.ReviewComposite().Doc == doc2 && w.rv.code.doc == doc3 && w.codeBuilding()
	})

	// Release L4 while doc3 is still building: openedSince(res4.folded, L4)
	// overwrites openedNext from L3 to L4, evicting L3.
	testHookTreeRead = prevHook
	unblockL4()
	var doc4 *reviewdoc.Doc
	s.until("L4 landed while doc3 still building", func() bool {
		if w.rv.shown != nil && w.rv.shown.Ledger != doc3.Ledger {
			doc4 = w.rv.shown
			return true
		}
		return false
	})
	if !w.codeBuilding() || w.rv.code.doc != doc3 {
		t.Fatalf("premise: expected doc3 still building when L4 landed (building=%v doc==doc3:%v)", w.codeBuilding(), w.rv.code.doc == doc3)
	}

	// Advance frames until doc3 finishes building unfolded and becomes painted
	// while doc4 starts building in slices.
	for range 500 {
		if w.ReviewComposite().Doc == doc3 {
			break
		}
		s.frame()
	}
	if w.ReviewComposite().Doc != doc3 {
		t.Fatalf("premise: doc3 never committed (cur==doc2:%v cur==doc4:%v building=%v)",
			w.ReviewComposite().Doc == doc2, w.ReviewComposite().Doc == doc4, w.codeBuilding())
	}

	cur := w.ReviewComposite()
	if _, folded := cur.FoldedHead(it3.Content); folded {
		t.Fatal("premise: doc3 did not build with m00.go unfolded")
	}
	if !w.foldedUnseen(cur, it3) {
		t.Errorf("painted doc3 shows unfolded m00.go without foldedUnseen after L4 evicted L3 (openedIn(L3)=%v, openedIn(L2)=%v, openedIn(L4)=%v)",
			w.rv.code.openedIn("m00.go", doc3.Ledger), w.rv.code.openedIn("m00.go", doc2.Ledger), w.rv.code.openedIn("m00.go", doc4.Ledger))
	}
	if !w.changedFolded()[it3.Content] {
		t.Errorf("painted doc3 shows reviewed m00.go unfolded over unsaved edits as NOT changed (changedFolded=false, reviewedNow=%v, ReviewedDrifted=%d, msg=%q)",
			w.reviewedNow(it3), cur.ReviewedDrifted(), strings.TrimSpace(w.Message()))
	}
}
