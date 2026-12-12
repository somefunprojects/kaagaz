package ui

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/review/reviewdoc"
)

// cr3PastCapTwoItemSurface builds a review with 65 Decisions files (m00..m64)
// and one past-cap file z_two.go containing ChangedA (modified) and OtherB
// (initially unchanged), so z_two.go stays past MaxFiles=64 even after OtherB
// is edited and saved.
func cr3PastCapTwoItemSurface(t *testing.T, hiddenChar bool) (*Loop, *surface, string, *reviewdoc.Item) {
	t.Helper()
	dir := t.TempDir()
	root := filepath.Join(dir, "ws")
	files := map[string]string{
		"open.txt": "open\n",
	}
	for i := range 65 {
		p := fmt.Sprintf("m%02d.go", i)
		files[p] = fmt.Sprintf("package p\n\nfunc M%02d() int { return 1 }\n", i)
	}
	var oldZ, newZ strings.Builder
	oldZ.WriteString("package p\n\nfunc ChangedA() int {\n\treturn 1\n}\n")
	if hiddenChar {
		newZ.WriteString("package p\n\nfunc ChangedA() int {\n\treturn 2 // \u200bcopy\n}\n")
	} else {
		newZ.WriteString("package p\n\nfunc ChangedA() int {\n\treturn 2\n}\n")
	}
	for i := range 25 {
		fmt.Fprintf(&oldZ, "// filler %02d\n", i)
		fmt.Fprintf(&newZ, "// filler %02d\n", i)
	}
	oldZ.WriteString("func OtherB() int {\n\treturn 10\n}\n")
	newZ.WriteString("func OtherB() int {\n\treturn 10\n}\n")
	files["z_two.go"] = oldZ.String()

	if _, err := NewScratchWorkspace(root, files); err != nil {
		t.Fatal(err)
	}
	for i := range 65 {
		p := fmt.Sprintf("m%02d.go", i)
		body := fmt.Sprintf("package p\n\nfunc M%02d() int { return 2 } //nolint\n", i)
		if err := os.WriteFile(filepath.Join(root, p), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(root, "z_two.go"), []byte(newZ.String()), 0o644); err != nil {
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
	t.Cleanup(func() { l.Close() })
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

	snap := w.ReviewComposite()
	for _, it := range w.rv.shown.Items {
		if it.NewPath == "z_two.go" && snap.IsCopy(it.Content) {
			return l, s, root, it
		}
	}
	t.Fatal("premise: missing past-cap copy item for z_two.go")
	return nil, nil, "", nil
}

// TestZZCR3FoldDocDropsJobBFoldDuringSlicedReload checks that when w.rv.shown
// (doc2, load hash H1) and snap.Doc (doc1, load hash H0) both contain the same
// past-cap copy c during a sliced reload, foldDoc prefers w.rv.shown while
// changedFolded still compares the open tab against snap.Doc. A job-B fold
// made over tab H1 on doc1 (stored {sum:H1, load:H0}) then saved and reloaded
// to doc2 (H1) is spuriously unfolded mid-build because dropDriftedFolds sees
// c in changedFolded(doc1) and compares stored load H0 against foldDoc(doc2)
// load H1, even though the tab's content never changed and a non-sliced reload
// keeps it folded.
func TestZZCR3FoldDocDropsJobBFoldDuringSlicedReload(t *testing.T) {
	l, s, _, itemA := cr3PastCapTwoItemSurface(t, false)
	w := l.W
	cidA := itemA.Content

	w.setFocus(s.h, paneLeft)
	if err := w.Open(s.h, "z_two.go", nil); err != nil {
		t.Fatal(err)
	}
	s.until("z_two.go open", func() bool { return w.cur != nil && w.cur.path == "z_two.go" })

	// Edit OtherB unsaved (hash H1 != doc1 load H0), then fold ChangedA by hand (job B).
	if err := s.driver().GoTo("return 10"); err != nil {
		t.Fatal(err)
	}
	s.driver().Type("/*b*/ ")
	for range 3 {
		s.frame()
	}
	w.setFolds(true, cidA)
	for range 3 {
		s.frame()
	}
	if !w.rv.code.fold[cidA] || !coItemHead(t, w, cidA).Head.Folded {
		t.Fatal("premise: job-B fold on ChangedA did not stay folded")
	}

	// Save z_two.go (tab still has hash H1) and start a sliced reload (doc2 has load H1).
	defer func(n int) { codeStep = n }(codeStep)
	codeStep = 128

	s.tap("cmd-S")
	s.until("z_two.go saved", func() bool { return !w.tabs["z_two.go"].doc.Modified() })

	w.setFocus(s.h, paneRight)
	w.Run(s.h, CmdReviewReload)
	s.until("sliced reload doc2 building", func() bool {
		return w.rv.shown != nil && w.ReviewComposite().Doc != nil &&
			w.rv.shown != w.ReviewComposite().Doc &&
			len(w.rv.shown.FileContents(itemA.Header.Title)) >= 2 &&
			w.codeBuilding()
	})
	if _, inOld := w.ReviewComposite().Doc.Item(cidA); !inOld {
		t.Fatal("premise: snap.Doc missing cidA")
	}
	if _, inNew := w.rv.shown.Item(cidA); !inNew {
		t.Fatal("premise: w.rv.shown missing cidA")
	}

	// Step a frame while doc2 is still building (dropDriftedFolds runs in Poll).
	s.frame()
	foldedMidBuild := w.rv.code.fold[cidA]

	// Let the sliced build finish with no further edits to z_two.go.
	codeStep = 512 * 64
	s.until("reload build finished", func() bool {
		return !w.codeBuilding() && w.ReviewComposite().Doc == w.rv.shown
	})
	for range 3 {
		s.frame()
	}

	hd := coItemHead(t, w, cidA)
	if !foldedMidBuild || !hd.Head.Folded || !w.rv.code.fold[cidA] {
		t.Fatalf("job-B folded past-cap copy ChangedA spuriously unfolded during sliced reload of saved H1 (foldedMidBuild=%v Head.Folded=%v cv.fold=%v)",
			foldedMidBuild, hd.Head.Folded, w.rv.code.fold[cidA])
	}
}

// TestZZCR3FoldDocFoldLoadUndoStaysFoldedOverUnsaved checks the converse
// direction of foldDoc preferring w.rv.shown over snap.Doc: when ChangedA is
// ticked (unfolded by editing OtherB to H1), the person saves H1, triggers
// CmdReviewReload (foldLoad=true, sliced build of doc2 with load H1 over
// snap.Doc=doc1 with load H0), and undoes unsaved back to H0 before doc2
// lands. autoFold runs on doc2 while snap.Doc is still doc1 (H0): changedFolded
// compares tab H0 against snap.Doc (H0) and reports clean, so autoFold folds
// ChangedA, while foldNow calls foldDoc and records doc2's load H1
// ({sum:H0, load:H1}). Once doc2 commits, dropDriftedFolds compares stored
// {sum:H0, load:H1} against {sum:H0, load:H1} and leaves the ticked past-cap
// copy FOLDED over unsaved edits (violating R115).
func TestZZCR3FoldDocFoldLoadUndoStaysFoldedOverUnsaved(t *testing.T) {
	l, s, _, itemA := cr3PastCapTwoItemSurface(t, true)
	w := l.W
	cidA := itemA.Content

	w.setFocus(s.h, paneLeft)
	if err := w.Open(s.h, "z_two.go", nil); err != nil {
		t.Fatal(err)
	}
	s.until("z_two.go open", func() bool { return w.cur != nil && w.cur.path == "z_two.go" })

	// Tick ChangedA on doc1 (load H0).
	w.markItem(itemA)
	for range 3 {
		s.frame()
	}
	if !w.rv.code.fold[cidA] {
		t.Fatal("premise: ChangedA did not auto-fold on tick")
	}

	// Edit OtherB to H1 (unfolding ChangedA) and save H1 to disk.
	if err := s.driver().GoTo("return 10"); err != nil {
		t.Fatal(err)
	}
	s.driver().Type("/*b*/ ")
	for range 3 {
		s.frame()
	}
	if w.rv.code.fold[cidA] {
		t.Fatal("premise: ChangedA should have unfolded on unsaved edit")
	}

	defer func(n int) { codeStep = n }(codeStep)
	codeStep = 128

	// Save H1 (without settling the reload), start CmdReviewReload (foldLoad=true),
	// and undo unsaved back to H0 while doc2 (H1) is loading/building over doc1 (H0).
	s.key("cmd-S")
	s.release("cmd-S")
	s.until("z_two.go saved", func() bool { return !w.tabs["z_two.go"].doc.Modified() })

	w.setFocus(s.h, paneRight)
	w.Run(s.h, CmdReviewReload)

	w.setFocus(s.h, paneLeft)
	s.key("cmd-Z")
	s.release("cmd-Z")
	if !w.tabs["z_two.go"].doc.Modified() {
		t.Fatal("premise: z_two.go tab should be modified after unsaved undo")
	}

	// Wait for doc2 to land (autoFold runs on foldLoad while doc2 builds in slices over doc1),
	// then let the sliced build finish while the tab stays modified at H0.
	s.until("doc2 landed mid-build", func() bool {
		return !w.rv.loading && !w.rv.again &&
			w.rv.shown != nil && len(w.rv.shown.FileContents(itemA.Header.Title)) >= 2
	})
	codeStep = 512 * 64
	s.until("reload build finished", func() bool {
		return !w.codeBuilding() && w.ReviewComposite().Doc == w.rv.shown
	})
	for range 3 {
		s.frame()
	}
	if !w.tabs["z_two.go"].doc.Modified() || !w.changedFolded()[cidA] {
		snap := w.ReviewComposite()
		t.Fatalf("premise: mod=%v changedFolded=%v fold=%v isCopy=%v needsGuard=%v hasCopies=%v drifted=%v shownSame=%v files=%d",
			w.tabs["z_two.go"].doc.Modified(), w.changedFolded()[cidA], w.rv.code.fold[cidA],
			snap.IsCopy(cidA), snap.NeedsTabGuard(cidA), snap.HasCopies(), snap.Drifted(cidA),
			snap.Doc == w.rv.shown, len(w.rv.shown.FileContents(itemA.Header.Title)))
	}
	if !w.ReviewComposite().IsCopy(cidA) {
		t.Fatal("premise: ChangedA must still be a read-only copy after doc2 commits")
	}

	hd := coItemHead(t, w, cidA)
	if hd.Head.Folded || w.rv.code.fold[cidA] {
		t.Fatalf("ticked read-only copy ChangedA auto-folded during CmdReviewReload over unsaved undo stayed folded after doc2 committed (Head.Folded=%v cv.fold=%v stored=%+v now=%+v)",
			hd.Head.Folded, w.rv.code.fold[cidA], "parked", "parked")
	}
}
