package ui

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/view"
)

// SMALL (fold from inside during multi-frame fallback build): when folding a
// tall file from inside via CmdFoldFile and FoldFile refuses (e.g. a ghost is
// standing, or >MaxFiles live files wait past the cap), remakeFile starts a
// multi-frame whole build via refreshCode() -> beginCode() BEFORE setFileFold
// calls landHead(h, in.Content). Because beginCode() saw lastFold==0, holdAim
// is 0; and because the multi-frame build is still running when setFileFold
// checks FoldedHead, ScrollToItem(hd) is skipped too. When the build finishes,
// the folded file head is scrolled off screen above the viewport.
func TestZZFF2FoldFromInsideFallbackBuildScrollsHeadOffScreen(t *testing.T) {
	dir := t.TempDir()
	root := filepath.Join(dir, "ws")
	if _, err := NewScratchWorkspace(root, map[string]string{
		"a/a.go": "package a\n\n" + fcFuncs("A", 10, 1),
		"b/b.go": "package b\n\nfunc B() int {\n\treturn 1\n}\n",
		"c/c.go": "package c\n\n" + fcFuncs("C", 30, 1),
	}); err != nil {
		t.Fatal(err)
	}
	l, err := OpenLoop(LoopOptions{Root: root, StateDir: filepath.Join(dir, "state"), Open: "a/a.go", Font: testFont(), ManualAgent: true, Strict: true})
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	t.Cleanup(func() {
		if b, ok := l.W.cfg.Marks.(reviewdoc.Behind); ok {
			b.Flush(10 * time.Second)
		}
	})
	w := l.W
	s := newSurface(t, w)
	s.settle()

	fcWrite(t, root, "a/a.go", "package a\n\n"+fcFuncs("A", 10, 2))
	fcWrite(t, root, "b/b.go", "package b\n\nfunc B() int {\n\treturn 1 //nolint\n}\n")
	fcWrite(t, root, "c/c.go", "package c\n\n"+fcFuncs("C", 30, 2))
	w.Run(s.h, CmdReviewPane)
	w.Run(s.h, CmdReviewReload)
	s.until("loaded", func() bool {
		return !w.Busy() && !w.rv.loading && !w.codeBuilding() &&
			len(ffItemsOf(w, "a/a.go")) >= 10 && len(ffItemsOf(w, "b/b.go")) == 1 && len(ffItemsOf(w, "c/c.go")) >= 30
	})
	w.setFocus(s.h, paneRight)
	for range 3 {
		s.frame()
	}

	// Put the top visible reader row on b/b.go's item head, then revert b/b.go to produce a ghost.
	bHead := ffItemsOf(w, "b/b.go")[0]
	w.ReviewList().ScrollToItem(bHead)
	s.frame()
	if r, ok := w.ReviewList().ItemRect(bHead); ok { // under the pinned heads the reader reads b/b.go's item by pointing at it
		w.Event(s.h, port.PointerEvent{Kind: port.PointerMove, Pos: screenOf(w, port.Point{X: r.Min.X + r.Dx()/2, Y: (r.Min.Y + r.Max.Y) / 2})})
		s.frame()
	}
	if rr, rok := w.ReviewList().ReaderRow(); !rok || rr != bHead {
		t.Fatalf("premise: expected ReaderRow=%d (b/b.go), got %d (%v)", bHead, rr, rok)
	}
	fcWrite(t, root, "b/b.go", "package b\n\nfunc B() int {\n\treturn 1\n}\n")
	w.reviewDirty.Store(true)
	s.until("ghost present", func() bool {
		return !w.Busy() && !w.rv.loading && !w.codeBuilding() && len(w.rv.shown.FileContents("b/b.go")) == 0 && w.rv.code.doc == w.rv.shown
	})
	s.frame()
	hasGhost := false
	snap := w.rv.code.src.Current()
	for i := 0; i < snap.Len() && !hasGhost; i++ {
		it := snap.Item(i)
		if it.Kind != view.Header || it.Head == nil {
			continue
		}
		for _, cl := range it.Head.Cells {
			if strings.Contains(cl.Text, "removed from review since last viewed") {
				hasGhost = true
				break
			}
		}
	}
	if !hasGhost {
		t.Fatalf("premise: expected ghost for removed b/b.go in snapshot (%d rows)", snap.Len())
	}

	w.Event(s.h, port.PointerEvent{Kind: port.PointerLeave})
	s.frame()

	// Scroll down into item #15 of c/c.go (c/c.go's file head is above viewport).
	s.until("c/c.go live", func() bool { return w.CodeGoTo(s.h, "func C15()") == nil })
	for range 3 {
		s.frame()
	}
	fhd := fileHeadID(t, w, "c/c.go")
	if slices.Contains(w.ReviewList().Visible(), fhd) {
		t.Fatal("premise: expected c/c.go's file head to be scrolled above the viewport at func C15()")
	}

	// Force the fallback whole build to take multiple frames.
	savedStep := codeStep
	codeStep = 16
	defer func() { codeStep = savedStep }()

	w.Run(s.h, CmdFoldFile)
	if !w.codeBuilding() {
		t.Fatal("premise: expected multi-frame whole build when FoldFile refused due to ghost")
	}

	codeStep = savedStep
	s.until("build finished", func() bool { return !w.codeBuilding() && w.fileFoldedNow("c/c.go") })
	s.frame()

	if hd, ok := w.aimHead(); !ok {
		t.Fatalf("after CmdFoldFile from inside c/c.go via multi-frame fallback build, folded head is scrolled off screen (aimHead=false, visible=%d rows)", len(w.ReviewList().Visible()))
	} else if t2, ok := w.foldedFileAt(hd); !ok || t2 != "c/c.go" {
		t.Fatalf("after CmdFoldFile, aimed head is %q (%v), want c/c.go", t2, ok)
	}
}
