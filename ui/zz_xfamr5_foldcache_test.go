package ui

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/view"
)

// TestZZXfamr5UnfoldWhileReviewHiddenDropsOpenedAndAllowsFalseTick attacks
// setFileFolded's `if cv.foldFiles[title] && cv.doc != nil` guard:
//
//  1. Load a review with > MaxFiles (65+ files so s.mb.Waiting() is true and
//     FoldFile refuses in-place patching) and fold live file m00.go.
//  2. Hide the review pane (LayoutFile: reviewTab() != nil, !reviewShown())
//     and make an unsaved edit in m00.go outside its diff hunk (so live
//     excerpts built later will have Drifted == false).
//  3. Frame runs poll -> foldNotes -> fileNotesNow -> remakeFile("m00.go") ->
//     FoldFile refuses ("files wait past the cap") -> sets cv.doc = nil;
//     refreshCode returns without rebuilding because !reviewShown().
//  4. Unfold m00.go via openFileOf while cv.doc == nil: setFileFolded skips
//     recording cv.opened["m00.go"]!
//  5. Return to LayoutSplit: doc1 rebuilds (same ledger) with m00.go unfolded
//     and holding unsaved edits, yet foldedUnseen and changedFolded both return
//     false and Drifted is false, so markItem FALSE-TICKS m00.go over unsaved
//     edits without ever reloading or comparing it.
func TestZZXfamr5UnfoldWhileReviewHiddenDropsOpenedAndAllowsFalseTick(t *testing.T) {
	dir := t.TempDir()
	root := filepath.Join(dir, "ws")
	var filler strings.Builder
	for i := range 25 {
		fmt.Fprintf(&filler, "// filler %02d\n", i)
	}
	files := map[string]string{
		"open.txt": "open\n",
		"m00.go":   "package p\n\nfunc M00() int { return 1 }\n" + filler.String(),
	}
	for i := 1; i < 66; i++ {
		p := fmt.Sprintf("m%02d.go", i)
		files[p] = fmt.Sprintf("package p\n\nfunc M%02d() int { return 1 }\n", i)
	}
	if _, err := NewScratchWorkspace(root, files); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "m00.go"), []byte("package p\n\nfunc M00() int { return 2 }\n"+filler.String()), 0o644); err != nil {
		t.Fatal(err)
	}
	for i := 1; i < 66; i++ {
		p := fmt.Sprintf("m%02d.go", i)
		body := fmt.Sprintf("package p\n\nfunc M%02d() int { return 2 }\n", i)
		if err := os.WriteFile(filepath.Join(root, p), []byte(body), 0o644); err != nil {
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
	s.until("review loaded", func() bool {
		return w.CodeView() && !w.Busy() && !w.codeBuilding() && w.rv.shown != nil && len(w.ReviewItems()) >= 66
	})
	for range 3 {
		s.frame()
	}

	// Open m00.go in a tab and fold m00.go in the review.
	mPath := filepath.Join(w.cfg.Root, "m00.go")
	if err := w.Open(s.h, mPath, nil); err != nil {
		t.Fatal(err)
	}
	s.settle()
	ffFold(t, w, s, "m00.go", true)
	if !w.fileFoldedNow("m00.go") {
		t.Fatal("premise: m00.go not folded")
	}

	// Hide the review pane (review tab stays open, layout switches to file only).
	w.cfg.Layout = LayoutFile
	w.setFocus(s.h, paneLeft)
	s.frame()
	if w.reviewShown() || w.reviewTab() == nil {
		t.Fatalf("premise: expected reviewTab!=nil and !reviewShown (shown=%v tab=%v)", w.reviewShown(), w.reviewTab() != nil)
	}

	// Make an unsaved edit at the end of m00.go (far past the changed function
	// hunk so live excerpts built later will not report Drifted).
	mt := w.tabs["m00.go"]
	if mt == nil || mt.doc == nil {
		t.Fatal("premise: m00.go tab not open")
	}
	snap := mt.doc.Buf.Snapshot()
	end := snap.Text().Len()
	cs, err := change.New(end, change.Replace{Start: end, End: end, Text: "\nfunc AddedUnsaved() int { return 77 }\n"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := mt.doc.Buf.Apply(buffer.Tx{
		Actor:   view.Human,
		Base:    snap.Rev(),
		Changes: cs,
	}); err != nil {
		t.Fatal(err)
	}
	if !mt.doc.Modified() {
		t.Fatal("premise: m00.go not modified")
	}

	// Frame runs poll -> foldNotes -> fileNotesNow -> remakeFile("m00.go") ->
	// FoldFile refuses (s.mb.Waiting()) -> sets cv.doc = nil; !reviewShown keeps it nil.
	s.frame()
	if w.rv.code.doc != nil {
		t.Fatalf("premise: expected cv.doc == nil after hidden remakeFile refusal (note=%q refusal=%q)",
			w.rv.code.fileNotes["m00.go"], w.rv.code.src.Refusal())
	}

	// Unfold m00.go via openFileOf while cv.doc == nil.
	var mItem *reviewdoc.Item
	for _, it := range w.rv.shown.Items {
		if it.Header.Title == "m00.go" {
			mItem = it
			break
		}
	}
	if mItem == nil {
		t.Fatal("premise: no item for m00.go")
	}
	w.openFileOf(mItem.Content)

	// Show the review pane again: doc1 rebuilds (same ledger) with m00.go unfolded.
	w.cfg.Layout = LayoutSplit
	s.until("review rebuilt unfolded", func() bool {
		return w.reviewShown() && !w.codeBuilding() && w.rv.code.doc == w.rv.shown && w.ReviewComposite().Doc == w.rv.shown
	})
	s.frame()

	// m00.go was opened from a fold in this load without reloading AND holds
	// unsaved edits: markItem must refuse to tick it.
	cur, ok := w.rv.shown.Item(mItem.Content)
	if !ok {
		t.Fatal("premise: m00.go item gone")
	}
	w.markItem(cur)
	s.frame()
	if after, ok := w.rv.shown.Item(mItem.Content); ok && after.State == reviewdoc.Reviewed {
		t.Errorf("FALSE TICK: markItem ticked m00.go after unfolding while cv.doc was nil (unsaved edits present, opened=%v, msg=%q)",
			w.rv.code.opened["m00.go"] != 0, w.Message())
	}
}
