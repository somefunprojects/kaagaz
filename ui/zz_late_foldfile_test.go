package ui

import (
	"strings"
	"sync/atomic"
	"testing"

	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/view"
)

func lateFileBox(t *testing.T, w *Workspace, title string) view.MarkState {
	t.Helper()
	snap := w.ReviewComposite()
	id := fileHeadID(t, w, title)
	i, ok := snap.Index(id)
	if !ok {
		t.Fatalf("no index for file head %s", title)
	}
	it := snap.Item(i)
	if it.Head == nil || len(it.Head.Cells) == 0 || it.Head.Cells[0].Role != view.CellMark {
		t.Fatalf("file head %s has no mark cell: %+v", title, it.Head)
	}
	return it.Head.Cells[0].Mark
}

func lateFileHeadFolded(t *testing.T, w *Workspace, title string) bool {
	t.Helper()
	snap := w.ReviewComposite()
	id := fileHeadID(t, w, title)
	i, ok := snap.Index(id)
	if !ok {
		t.Fatalf("no index for file head %s", title)
	}
	return snap.Item(i).Head.Folded
}

// BIG (f24b62e5d / piece 10): Opening a folded file too big for the frame's
// patch budget is refused up front (FoldFile returns false) and clears
// cv.foldFiles[title] while leaving cur with the file's 1-row fileOnly
// segment until the multi-frame sliced build finishes. Ticking the file (or
// its section) before the sliced build finishes triggers RefoldItems ->
// foldSeg, which sets Head.Folded = o.FoldFiles[title] (false) on the
// fileOnly head row — leaving the file looking open while its item rows are
// missing.
func TestZZLateRefusedOpenLeavesFileLookingOpen(t *testing.T) {
	l, s := fcSurface(t, 100)
	defer l.Close()
	w := l.W

	ffFold(t, w, s, "gen/g.go", true)
	if !lateFileHeadFolded(t, w, "gen/g.go") || len(ffItemsOf(w, "gen/g.go")) != 0 {
		t.Fatalf("premise: gen/g.go not folded (headFolded=%v items=%d)", lateFileHeadFolded(t, w, "gen/g.go"), len(ffItemsOf(w, "gen/g.go")))
	}

	// Click gen/g.go's chevron to open it: FoldFile refuses up front and starts
	// a multi-frame sliced build.
	w.codeAction(s.h, fileHeadID(t, w, "gen/g.go"), "foldFile")
	if !w.codeBuilding() {
		t.Fatal("premise: opening 100-item gen/g.go did not fall back to a sliced build")
	}

	// Tick gen/g.go's file box while the sliced build is still in flight.
	w.codeAction(s.h, fileHeadID(t, w, "gen/g.go"), "markFile")

	items := len(ffItemsOf(w, "gen/g.go"))
	headFolded := lateFileHeadFolded(t, w, "gen/g.go")
	if !headFolded && items == 0 {
		t.Fatalf("gen/g.go head shows Folded=false (looks open) while %d item rows are present", items)
	}
}

// BIG (866a8e54f, 01ab3a0eb / piece 10): fileMark only reads reviewdoc.Doc's
// State and Snapshot.Item never updates HeadFile's CellMark from FoldedChanged.
// When all items of a folded file are ticked and the file changes (unsaved edit,
// save before reload lands, or agent disk edit taken in before reload lands),
// the folded file's head box still shows view.MarkDone over changed code.
func TestZZLateFoldedFileTickBoxShowsTickedOverChangedCode(t *testing.T) {
	t.Run("UnsavedEdit", func(t *testing.T) {
		l, s := fcSurface(t, 2)
		defer l.Close()
		w := l.W
		fcTabsCaughtUp(t, l, s, 2) // setup (manager-approved): the tabs took the fixture writes in, the review loaded after

		if err := w.Open(s.h, "b/b.go", nil); err != nil {
			t.Fatal(err)
		}
		s.until("b/b.go tab open", func() bool { return w.tabs["b/b.go"] != nil })
		w.codeAction(s.h, fileHeadID(t, w, "b/b.go"), "markFile")
		s.frame()
		ffFold(t, w, s, "b/b.go", true)
		if box := lateFileBox(t, w, "b/b.go"); box != view.MarkDone {
			t.Fatalf("premise: folded b/b.go box is %v", box)
		}

		w.setFocus(s.h, paneLeft)
		s.until("b/b.go active", func() bool { return w.cur != nil && w.cur.path == "b/b.go" })
		if err := s.driver().GoTo("func B"); err != nil {
			t.Fatal(err)
		}
		s.driver().Type("/*unsaved*/ ")
		w.setFocus(s.h, paneRight)
		for range 3 {
			s.frame()
		}

		if box := lateFileBox(t, w, "b/b.go"); box == view.MarkDone {
			t.Fatalf("folded b/b.go file box falsely shows MarkDone over unsaved edits")
		}
	})

	t.Run("SaveBeforeReload", func(t *testing.T) {
		l, s := fcSurface(t, 2)
		defer l.Close()
		w := l.W

		if err := w.Open(s.h, "b/b.go", nil); err != nil {
			t.Fatal(err)
		}
		s.until("b/b.go tab open", func() bool { return w.tabs["b/b.go"] != nil })
		w.codeAction(s.h, fileHeadID(t, w, "b/b.go"), "markFile")
		s.frame()
		ffFold(t, w, s, "b/b.go", true)

		w.setFocus(s.h, paneLeft)
		s.until("b/b.go active", func() bool { return w.cur != nil && w.cur.path == "b/b.go" })
		if err := s.driver().GoTo("func B"); err != nil {
			t.Fatal(err)
		}
		s.driver().Type("/*saved*/ ")

		entered := make(chan struct{}, 4)
		release := make(chan struct{})
		var calls atomic.Int32
		was := testHookTreeRead
		testHookTreeRead = func() {
			if calls.Add(1) == 1 {
				entered <- struct{}{}
				<-release
			}
		}
		defer func() {
			testHookTreeRead = was
			select {
			case <-release:
			default:
				close(release)
			}
		}()

		w.Document().Save(false)
		w.Document().WaitSave()
		s.until("reload started", func() bool {
			select {
			case <-entered:
				return true
			default:
				return false
			}
		})
		w.setFocus(s.h, paneRight)
		for range 3 {
			s.frame()
		}

		if box := lateFileBox(t, w, "b/b.go"); box == view.MarkDone {
			t.Fatalf("folded b/b.go file box falsely shows MarkDone after save before reload lands")
		}
	})

	t.Run("AgentWriteTakenInBeforeReload", func(t *testing.T) {
		l, s := fcSurface(t, 2)
		defer l.Close()
		w := l.W

		if err := w.Open(s.h, "b/b.go", nil); err != nil {
			t.Fatal(err)
		}
		s.until("b/b.go tab open", func() bool { return w.tabs["b/b.go"] != nil })
		w.codeAction(s.h, fileHeadID(t, w, "b/b.go"), "markFile")
		s.frame()
		ffFold(t, w, s, "b/b.go", true)

		entered := make(chan struct{}, 4)
		release := make(chan struct{})
		var calls atomic.Int32
		was := testHookTreeRead
		testHookTreeRead = func() {
			if calls.Add(1) == 1 {
				entered <- struct{}{}
				<-release
			}
		}
		defer func() {
			testHookTreeRead = was
			select {
			case <-release:
			default:
				close(release)
			}
		}()

		fcWrite(t, w.cfg.Root, "b/b.go", "package b\n\nfunc B() int {\n\treturn 999 // agent\n}\n")
		w.CheckDisk("b/b.go")
		s.until("MergeDisk updated b/b.go", func() bool {
			tb := w.tabs["b/b.go"]
			return tb != nil && strings.Contains(tb.doc.Buf.Snapshot().Text().String(), "// agent")
		})
		s.until("reload started", func() bool {
			select {
			case <-entered:
				return true
			default:
				return false
			}
		})
		for range 3 {
			s.frame()
		}

		if box := lateFileBox(t, w, "b/b.go"); box == view.MarkDone {
			t.Fatalf("folded b/b.go file box falsely shows MarkDone after agent write taken in before reload lands")
		}
	})
}

// BIG (866a8e54f, 01ab3a0eb / piece 10): When a folded file's tab had unsaved
// edits at the time the review load began, rv.revs[ledger][name] records the
// modified buffer's Rev while the review was built from disk. Saving the tab
// before the reload lands clears Modified() without advancing Rev(), so
// changedFolded hits `rev == base && !Modified()` and drops the file from
// changedFolded — dropping ReviewedDrifted() to 0 and flipping the section box
// to view.MarkDone over the newly saved bytes.
func TestZZLateFoldedFileSectionBoxTickedOverChangedCode(t *testing.T) {
	t.Run("ModifiedAtLoadThenSavedBeforeReload", func(t *testing.T) {
		l, s := fcSurface(t, 2)
		defer l.Close()
		w := l.W
		sec := reviewdoc.SectionCode

		if err := w.Open(s.h, "b/b.go", nil); err != nil {
			t.Fatal(err)
		}
		s.until("b/b.go tab open", func() bool { return w.tabs["b/b.go"] != nil })
		// premise: fcSurface's writes reach the tabs (a 250 ms watch poll) before the press,
		// else the press can meet a tab mid-update and skip it as unsaved
		fcTabsCaughtUp(t, l, s, 2)
		ff3PressSectionBox(t, w, s, sec)
		if b := sectionBoxOf(t, w, sec); b != view.MarkDone {
			t.Fatalf("premise: SectionCode box is %v", b)
		}
		ffFold(t, w, s, "b/b.go", true)

		// Edit b/b.go unsaved, then trigger a reload while b/b.go is still unsaved
		// so rv.revs[newLedger]["b/b.go"] captures the modified buffer's Rev.
		w.setFocus(s.h, paneLeft)
		s.until("b/b.go active", func() bool { return w.cur != nil && w.cur.path == "b/b.go" })
		if err := s.driver().GoTo("func B"); err != nil {
			t.Fatal(err)
		}
		s.driver().Type("/*unsaved-at-load*/ ")
		w.setFocus(s.h, paneRight)
		w.Run(s.h, CmdReviewReload)
		s.until("reload with unsaved b/b.go shown", func() bool {
			return !w.Busy() && !w.rv.loading && !w.codeBuilding() && w.rv.code.doc == w.rv.shown
		})
		for range 3 {
			s.frame()
		}
		if b := sectionBoxOf(t, w, sec); b != view.MarkOpen {
			t.Fatalf("premise: section box with unsaved folded b/b.go is %v", b)
		}

		// Now save b/b.go while the post-save reload is held in flight: Modified()
		// clears while Rev stays equal to rv.revs[l]["b/b.go"].
		entered := make(chan struct{}, 4)
		release := make(chan struct{})
		var calls atomic.Int32
		was := testHookTreeRead
		testHookTreeRead = func() {
			if calls.Add(1) == 1 {
				entered <- struct{}{}
				<-release
			}
		}
		defer func() {
			testHookTreeRead = was
			select {
			case <-release:
			default:
				close(release)
			}
		}()

		w.setFocus(s.h, paneLeft)
		w.Document().Save(false)
		w.Document().WaitSave()
		s.until("post-save reload started", func() bool {
			select {
			case <-entered:
				return true
			default:
				return false
			}
		})
		w.setFocus(s.h, paneRight)
		for range 3 {
			s.frame()
		}

		if w.ReviewComposite().ReviewedDrifted() == 0 {
			t.Fatalf("ReviewedDrifted() dropped to 0 after saving folded b/b.go that was modified at load")
		}
		if b := sectionBoxOf(t, w, sec); b != view.MarkOpen {
			t.Fatalf("section box falsely showed %v (want MarkOpen)", b)
		}
	})
}
