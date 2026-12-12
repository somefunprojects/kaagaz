package ui

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/somefunprojects/kaagaz/comments"
	"github.com/somefunprojects/kaagaz/port"
)

// BIG (scroll position after fold): when the caret is scrolled down inside a
// tall file whose file head is above the viewport AND another file follows it,
// pressing CmdFoldFile folds the file by removing all its item rows from the
// snapshot and calls List.HoldFold(). HoldFold expects folded rows to stay in
// the snapshot with Item.Folded==true, so it finds nothing, List.neighbour
// scans forward to the NEXT file, and the folded file's head is scrolled OFF
// SCREEN above the top. Immediately pressing CmdUnfoldFile or CmdMarkReviewed
// then fails with "Cursor is not in a review item" because aimHead() requires
// the head to be visible.
func TestZZFFFoldFromInsideScrollsHeadOffScreen(t *testing.T) {
	l, s := fcSurface(t, 30)
	defer l.Close()
	w := l.W

	// Add a file z/z.go AFTER gen/g.go (also in Generated, or make a/a.go have 30 items before b/b.go).
	// Put 30 functions in a/a.go (Section Code, BEFORE gen/g.go in Generated!).
	fcWrite(t, w.cfg.Root, "a/a.go", "package a\n\n"+fcFuncs("A", 30, 2))
	w.Run(s.h, CmdReviewReload)
	s.until("a/a.go reloaded with 30 items", func() bool {
		return !w.Busy() && !w.rv.loading && !w.codeBuilding() && len(ffItemsOf(w, "a/a.go")) >= 30
	})
	w.setFocus(s.h, paneRight)
	for range 3 {
		s.frame()
	}

	// Place caret inside item #15 of a/a.go (far below a/a.go's file head, with b/b.go & gen/g.go after it).
	s.until("a/a.go live", func() bool { return w.CodeGoTo(s.h, "func A15()") == nil })
	for range 3 {
		s.frame()
	}
	in := w.caretItem()
	if in == nil || in.Header.Title != "a/a.go" {
		t.Fatalf("premise: caret not in a/a.go (%v)", in)
	}
	fhd := fileHeadID(t, w, "a/a.go")
	if slices.Contains(w.ReviewList().Visible(), fhd) {
		t.Fatal("premise: expected a/a.go's file head to be scrolled above the viewport at func A15()")
	}

	// Fold a/a.go via CmdFoldFile.
	w.Run(s.h, CmdFoldFile)
	s.until("folded", func() bool { return !w.codeBuilding() && w.fileFoldedNow("a/a.go") })
	s.frame()

	// The folded file's head (where the caret landed) MUST be visible on screen
	// so the reader sees what folded and can act on it with CmdUnfoldFile / CmdMarkReviewed.
	if hd, ok := w.aimHead(); !ok {
		t.Fatalf("after CmdFoldFile from inside a/a.go, folded file head is scrolled off screen (aimHead=false, visible=%d rows)", len(w.ReviewList().Visible()))
	} else if t2, ok := w.foldedFileAt(hd); !ok || t2 != "a/a.go" {
		t.Fatalf("after CmdFoldFile, aimed head is %q (%v), want a/a.go", t2, ok)
	}

	// Immediately pressing CmdUnfoldFile must open a/a.go again (not say "Cursor is not in a review item").
	w.Run(s.h, CmdUnfoldFile)
	s.until("unfolded", func() bool { return !w.codeBuilding() })
	s.frame()
	if w.fileFoldedNow("a/a.go") {
		t.Fatalf("CmdUnfoldFile immediately after CmdFoldFile did not unfold a/a.go (msg=%q)", w.Message())
	}
}

// SMALL (reload while folded): keepFolds drops a folded file when it leaves the
// review, but patchCode (PatchReload) only deletes gone items from cv.fold and
// never drops gone files from cv.foldFiles. If an agent reverts a folded file
// (patched reload) and later edits it again, it silently re-appears folded.
func TestZZFFPatchedReloadKeepsGoneFoldedFile(t *testing.T) {
	l, s := fcSurface(t, 4)
	defer l.Close()
	w := l.W

	ffFold(t, w, s, "b/b.go", true)
	if !w.fileFoldedNow("b/b.go") {
		t.Fatal("premise: b/b.go not folded")
	}

	// Agent removes b/b.go (reverts it back to base snapshot, where b/b.go did not exist) —
	// trigger a background reload (not CmdReviewReload, which sets foldLoad and skips PatchReload).
	if err := os.Remove(filepath.Join(w.cfg.Root, "b/b.go")); err != nil {
		t.Fatal(err)
	}
	w.reviewDirty.Store(true)
	s.until("b/b.go gone from review", func() bool {
		return !w.Busy() && !w.rv.loading && !w.codeBuilding() && w.rv.shown != nil && len(w.rv.shown.FileContents("b/b.go")) == 0 && w.rv.code.doc == w.rv.shown
	})
	s.frame()

	if w.fileFoldedNow("b/b.go") {
		t.Fatalf("patched reload left gone file b/b.go in cv.foldFiles: %v", w.rv.code.foldFiles)
	}

	// Agent edits b/b.go again: it is a fresh file in the review and must appear open, not folded.
	fcWrite(t, w.cfg.Root, "b/b.go", "package b\n\nfunc B() int {\n\treturn 99\n}\n")
	w.reviewDirty.Store(true)
	s.until("b/b.go back in review", func() bool {
		return !w.Busy() && !w.rv.loading && !w.codeBuilding() && w.rv.shown != nil && len(w.rv.shown.FileContents("b/b.go")) > 0 && w.rv.code.doc == w.rv.shown
	})
	s.frame()

	if w.fileFoldedNow("b/b.go") || len(ffItemsOf(w, "b/b.go")) == 0 {
		t.Fatalf("b/b.go re-entered review silently folded after having left via PatchReload (foldFiles=%v)", w.rv.code.foldFiles)
	}
}

// SMALL (comment/draft in folded file + tray): a draft comment inside a folded
// item is placeless (foldOf != nil) so trayPick never evicts it when 6+ newer
// comments exist. When its file is folded with Fold File instead, foldOf
// returns nil and placeless returns false, so trayPick evicts the draft from
// the tray while the folded file head also gives no draft count.
func TestZZFFDraftInFoldedFileEvictedFromTray(t *testing.T) {
	l, s := fcSurface(t, 12)
	defer l.Close()
	w := l.W

	// Open a/a.go in the review and add a file-side draft on its changed line.
	s.until("a/a.go live", func() bool { return w.CodeGoTo(s.h, "return 222") == nil })
	s.frame()
	tabA := w.tabs["a/a.go"]
	if tabA == nil {
		t.Fatal("premise: a/a.go not open in tabs")
	}
	bsA := tabA.doc.Buf.Snapshot()
	txtA := bsA.Text().String()
	offA := len(txtA) - len("\treturn 222\n}\n")
	if offA < 0 {
		t.Fatalf("premise: unexpected a/a.go text %q", txtA)
	}
	draftA, err := l.Book.Add("a/a.go", comments.Selection{
		Rev:   uint64(bsA.Rev()),
		Start: offA,
		End:   offA + len("\treturn 222"),
		Quote: "\treturn 222",
	}, "draft inside folded file", comments.Human)
	if err != nil {
		t.Fatal(err)
	}
	w.bookChanged()
	s.frame()

	// Fold a/a.go with Fold File.
	ffFold(t, w, s, "a/a.go", true)

	// Add 8 newer comments on Sample (rect.go) so the tray window (max 6 rows)
	// would evict draftA unless it is marked placeless.
	bsS := w.Document().Buf.Snapshot()
	for ln := range 8 {
		a, z := bsS.Text().LineStart(ln+2), bsS.Text().LineEnd(ln+2)
		if _, err := l.Book.Add(Sample, comments.Selection{
			Rev:   uint64(bsS.Rev()),
			Start: a,
			End:   z,
			Quote: bsS.Text().Slice(a, z).String(),
		}, fmt.Sprintf("other comment %d", ln), comments.Human); err != nil {
			t.Fatal(err)
		}
	}
	w.bookChanged()
	w.traySel = w.trayList()[len(w.trayList())-1].ID
	s.size = port.Point{X: 1400, Y: 900}
	s.frame()
	s.frame()

	var viewA *comments.View
	for _, v := range w.trayList() {
		if v.ID == draftA.ID {
			v := v
			viewA = &v
			break
		}
	}
	if viewA == nil {
		t.Fatal("premise: draftA not in trayList")
	}
	ids, _, _ := w.TrayRows()
	if !w.placeless(viewA) || !slices.Contains(ids, draftA.ID) {
		t.Fatalf("draft %s inside folded file a/a.go has placeless=%v and was evicted from tray rows %v", draftA.ID, w.placeless(viewA), ids)
	}
}
