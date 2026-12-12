package ui

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/review/reviewdoc"
)

// cr4ThreeFuncFile builds z_two.go with three well-separated functions
// (ChangedA, OtherB, ThirdC) so each edits into its own review item whose
// ContentID stays stable when another function changes.
func cr4ThreeFuncFile(changedA, changedB, changedC bool) string {
	var b strings.Builder
	b.WriteString("package p\n\nfunc ChangedA() int {\n")
	if changedA {
		b.WriteString("\treturn 2\n")
	} else {
		b.WriteString("\treturn 1\n")
	}
	b.WriteString("}\n")
	for i := range 25 {
		fmt.Fprintf(&b, "// fillerA %02d\n", i)
	}
	b.WriteString("func OtherB() int {\n")
	if changedB {
		b.WriteString("\treturn 20\n")
	} else {
		b.WriteString("\treturn 10\n")
	}
	b.WriteString("}\n")
	for i := range 25 {
		fmt.Fprintf(&b, "// fillerB %02d\n", i)
	}
	b.WriteString("func ThirdC() int {\n")
	if changedC {
		b.WriteString("\treturn 200\n")
	} else {
		b.WriteString("\treturn 100\n")
	}
	b.WriteString("}\n")
	return b.String()
}

// cr4Surface creates a workspace with 65 modified files (m00..m64) plus
// z_two.go (past MaxFiles=64) and optional z_del.go (deleted relative to HEAD).
func cr4Surface(t *testing.T, changedA, changedB, changedC, deleteDel bool) (*Loop, *surface, string) {
	t.Helper()
	dir := t.TempDir()
	root := filepath.Join(dir, "ws")
	files := map[string]string{
		"open.txt": "open\n",
		"z_del.go": "package p\n\nfunc DeletedFunc() int { return 7 }\n",
	}
	for i := range 65 {
		p := fmt.Sprintf("m%02d.go", i)
		files[p] = fmt.Sprintf("package p\n\nfunc M%02d() int { return 1 }\n", i)
	}
	files["z_two.go"] = cr4ThreeFuncFile(false, false, false)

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
	if err := os.WriteFile(filepath.Join(root, "z_two.go"), []byte(cr4ThreeFuncFile(changedA, changedB, changedC)), 0o644); err != nil {
		t.Fatal(err)
	}
	if deleteDel {
		if err := os.Remove(filepath.Join(root, "z_del.go")); err != nil {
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
	return l, s, root
}

func cr4FindZItem(doc *reviewdoc.Doc, needle string) *reviewdoc.Item {
	if doc == nil {
		return nil
	}
	want := []byte(needle)
	for _, it := range doc.Items {
		if it.NewPath != "z_two.go" {
			continue
		}
		for _, ex := range it.Excerpts {
			for _, pt := range ex.Parts {
				if bytes.Contains(pt.New, want) {
					return it
				}
			}
		}
	}
	return nil
}

// TestZZCR4NewReloadItemAutoFoldedOverUnsavedStaysFolded checks Question 1:
// when a previously ticked deleted-file copy (z_del.go) is absent from snap.Doc
// (doc1) and returns in a sliced CmdReviewReload (doc2, foldLoad=true) while
// z_del.go is open with unsaved edits, autoFold reads w.rv.shown (doc2),
// reviewedNow checks snap.Doc (doc1, missing cidDel -> reports clean), and
// foldDoc falls back to w.rv.shown (doc2), recording {open:true, sum:H_unsaved}.
// Once doc2 commits, dropDriftedFolds matches that record and leaves cidDel
// folded over unsaved edits (R115).
func TestZZCR4NewReloadItemAutoFoldedOverUnsavedStaysFolded(t *testing.T) {
	l, s, root := cr4Surface(t, true, false, false, true)
	w := l.W

	var delItem *reviewdoc.Item
	for _, it := range w.rv.shown.Items {
		if it.OldPath == "z_del.go" {
			delItem = it
			break
		}
	}
	if delItem == nil {
		t.Fatal("premise: missing deleted z_del.go item in initial review")
	}
	cidDel := delItem.Content
	if !w.ReviewComposite().IsCopy(cidDel) {
		t.Fatal("premise: z_del.go should be a read-only copy")
	}

	// Tick z_del.go so cidDel is persisted as Reviewed in rv.sess.
	w.markItem(delItem)
	for range 3 {
		s.frame()
	}
	if cur, ok := w.rv.shown.Item(cidDel); !ok || cur.State != reviewdoc.Reviewed {
		t.Fatalf("premise: z_del.go not marked Reviewed (msg=%q)", w.Message())
	}

	// Restore z_del.go on disk to match HEAD and settle reload so doc1 (snap.Doc)
	// does NOT contain cidDel.
	const headBody = "package p\n\nfunc DeletedFunc() int { return 7 }\n"
	if err := os.WriteFile(filepath.Join(root, "z_del.go"), []byte(headBody), 0o644); err != nil {
		t.Fatal(err)
	}
	w.setFocus(s.h, paneRight)
	w.Run(s.h, CmdReviewReload)
	s.until("doc1 without cidDel settled", func() bool {
		if w.Busy() || w.rv.loading || w.codeBuilding() || w.rv.shown == nil {
			return false
		}
		snap := w.ReviewComposite()
		if snap.Doc != w.rv.shown {
			return false
		}
		_, hasDel := snap.Doc.Item(cidDel)
		return !hasDel
	})
	for range 3 {
		s.frame()
	}

	// Open z_del.go, make an unsaved edit, and delete z_del.go on disk so doc2
	// brings cidDel back (Reviewed) while the tab holds unsaved edits.
	w.setFocus(s.h, paneLeft)
	if err := w.Open(s.h, "z_del.go", nil); err != nil {
		t.Fatal(err)
	}
	s.until("z_del.go open", func() bool { return w.cur != nil && w.cur.path == "z_del.go" })
	s.driver().Type("// unsaved edit\n")
	for range 3 {
		s.frame()
	}
	if !w.tabs["z_del.go"].doc.Modified() {
		t.Fatal("premise: z_del.go tab should be modified")
	}
	if err := os.Remove(filepath.Join(root, "z_del.go")); err != nil {
		t.Fatal(err)
	}

	// Sliced CmdReviewReload (foldLoad=true): doc2 introduces cidDel (Reviewed)
	// while snap.Doc is still doc1 (missing cidDel).
	defer func(n int) { codeStep = n }(codeStep)
	codeStep = 128

	w.setFocus(s.h, paneRight)
	w.Run(s.h, CmdReviewReload)
	s.until("doc2 with cidDel landed mid-build", func() bool {
		if w.rv.shown == nil || w.ReviewComposite().Doc == nil {
			return false
		}
		_, inNew := w.rv.shown.Item(cidDel)
		_, inOld := w.ReviewComposite().Doc.Item(cidDel)
		return inNew && !inOld && w.codeBuilding()
	})

	// Finish the sliced build with no further edits to z_del.go.
	codeStep = 512 * 64
	s.until("doc2 committed", func() bool {
		return !w.codeBuilding() && w.ReviewComposite().Doc == w.rv.shown
	})
	for range 3 {
		s.frame()
	}

	snap := w.ReviewComposite()
	if !w.tabs["z_del.go"].doc.Modified() || !w.changedFolded()[cidDel] || !snap.IsCopy(cidDel) {
		t.Fatalf("premise: mod=%v changedFolded=%v isCopy=%v",
			w.tabs["z_del.go"].doc.Modified(), w.changedFolded()[cidDel], snap.IsCopy(cidDel))
	}
	hd := coItemHead(t, w, cidDel)
	if hd.Head.Folded || w.rv.code.fold[cidDel] {
		t.Fatalf("new reload deleted-file item cidDel auto-folded during CmdReviewReload over unsaved edits stayed folded after commit (Head.Folded=%v cv.fold=%v stored=%+v now=%+v)",
			hd.Head.Folded, w.rv.code.fold[cidDel], "parked", "parked")
	}
}

// TestZZCR4TwoReloadsInFlightUnfoldsCleanCopy checks Question 2 (two reloads in
// flight): doc1 has no cidB; reload 1 (doc2, load H1, has cidB) starts a sliced
// build; before doc2 commits, reload 2 (doc3, load H2, same cidB) lands in
// w.rv.shown while z_two.go's tab is clean at H2. Folding cidB mid-build records
// foldCopy[cidB] against w.rv.shown (doc3, load H2). When doc2 commits (load H1)
// while doc3 builds, dropDriftedFolds compares stored load H2 against doc2's
// load H1 and spuriously unfolds the clean, untouched copy.
func TestZZCR4TwoReloadsInFlightUnfoldsCleanCopy(t *testing.T) {
	l, s, root := cr4Surface(t, true, false, false, false)
	w := l.W

	doc1 := w.ReviewComposite().Doc

	defer func(n int) { codeStep = n }(codeStep)
	codeStep = 1

	// Reload 1 (H1): edit OtherB on disk -> introduces cidB; CmdReviewReload forces
	// a sliced build of doc2 over doc1.
	if err := os.WriteFile(filepath.Join(root, "z_two.go"), []byte(cr4ThreeFuncFile(true, true, false)), 0o644); err != nil {
		t.Fatal(err)
	}
	w.setFocus(s.h, paneRight)
	w.Run(s.h, CmdReviewReload)

	var cidB reviewdoc.ContentID
	var doc2 *reviewdoc.Doc
	s.until("doc2 building with cidB", func() bool {
		if !w.codeBuilding() || w.rv.shown == nil || w.rv.shown == doc1 {
			return false
		}
		it := cr4FindZItem(w.rv.shown, "return 20")
		if it == nil {
			return false
		}
		cidB = it.Content
		doc2 = w.rv.code.doc
		return doc2 == w.rv.shown && w.ReviewComposite().Doc == doc1
	})
	if _, inOld := doc1.Item(cidB); inOld {
		t.Fatal("premise: doc1 should not contain cidB")
	}

	// Reload 2 (H2): while doc2 is still building, edit ThirdC on disk (OtherB unchanged
	// -> same cidB), open z_two.go clean at H2, and trigger reload so doc3 lands in w.rv.shown.
	if err := os.WriteFile(filepath.Join(root, "z_two.go"), []byte(cr4ThreeFuncFile(true, true, true)), 0o644); err != nil {
		t.Fatal(err)
	}
	w.setFocus(s.h, paneLeft)
	if err := w.Open(s.h, "z_two.go", nil); err != nil {
		t.Fatal(err)
	}
	w.reviewDirty.Store(true)

	s.until("doc3 landed in w.rv.shown and z_two.go open clean at H2 while doc2 still building", func() bool {
		if !w.codeBuilding() || w.rv.code.doc != doc2 || w.ReviewComposite().Doc != doc1 {
			return false
		}
		if w.tabs["z_two.go"] == nil || w.tabs["z_two.go"].doc == nil || w.tabs["z_two.go"].doc.Modified() {
			return false
		}
		if w.rv.shown == nil || w.rv.shown == doc2 || w.rv.shown == doc1 {
			return false
		}
		_, hasB := w.rv.shown.Item(cidB)
		return hasB && cr4FindZItem(w.rv.shown, "return 200") != nil
	})
	doc3 := w.rv.shown

	// Fold all while doc2 is still building and w.rv.shown == doc3; z_two.go is clean at H2.
	w.setFocus(s.h, paneRight)
	w.Run(s.h, CmdFoldCloseAll)
	s.until("cidB folded mid-build", func() bool {
		return w.rv.code.fold[cidB]
	})
	if !w.codeBuilding() || w.rv.code.doc != doc2 || w.rv.shown != doc3 || w.ReviewComposite().Doc != doc1 {
		t.Fatalf("premise: build state shifted during fold (building=%v cv.doc==doc2:%v shown==doc3:%v snap==doc1:%v)",
			w.codeBuilding(), w.rv.code.doc == doc2, w.rv.shown == doc3, w.ReviewComposite().Doc == doc1)
	}
	revAtFold := w.tabs["z_two.go"].doc.Buf.Snapshot().Rev()
	storedAtFold := "parked"

	// Let doc2 commit while doc3 begins a sliced build (so poll runs dropDriftedFolds on doc2).
	codeStep = 256
	s.until("doc2 committed and doc3 building", func() bool {
		return w.ReviewComposite().Doc == doc2
	})
	s.frame()
	foldedOnDoc2 := w.rv.code.fold[cidB]

	// Let doc3 finish building and commit.
	codeStep = 512 * 64
	s.until("doc3 committed", func() bool {
		return !w.codeBuilding() && w.rv.code.foldJob == nil && w.ReviewComposite().Doc == doc3
	})
	for range 3 {
		s.frame()
	}

	if w.tabs["z_two.go"].doc.Modified() || w.tabs["z_two.go"].doc.Buf.Snapshot().Rev() != revAtFold {
		t.Fatal("premise: z_two.go changed after fold")
	}
	snap := w.ReviewComposite()
	if !snap.IsCopy(cidB) {
		t.Fatal("premise: cidB should be a past-cap copy")
	}
	hd := coItemHead(t, w, cidB)
	if !foldedOnDoc2 || !hd.Head.Folded || !w.rv.code.fold[cidB] {
		t.Fatalf("clean untouched past-cap copy cidB spuriously unfolded with two reloads in flight (foldedOnDoc2=%v Head.Folded=%v cv.fold=%v stored=%+v doc2=%+v doc3=%+v)",
			foldedOnDoc2, hd.Head.Folded, w.rv.code.fold[cidB], storedAtFold, "parked", "parked")
	}
}

// TestZZCR4SupersededReloadNeverPaintedUnfoldsJobBCopy checks Question 2 (reload
// superseded/dropped before commit): doc2 (no cidB) is building over doc1; doc3
// (load H1, introduces cidB) lands in w.rv.shown; disk already moves to H2 (same
// cidB, ThirdC changed) while the tab holds an unsaved edit H_tab. Folding cidB
// (job B) before doc4 lands records foldCopy[cidB] against w.rv.shown (doc3,
// load H1). Then doc4 (load H2) replaces doc3 in w.rv.shown before doc2 commits,
// so doc3 is never built or painted. Neither disk nor tab changes after the fold,
// yet when doc4 commits, foldCopy[cidB] still points at never-painted doc3
// (H1 != H2) and dropDriftedFolds spuriously unfolds cidB.
func TestZZCR4SupersededReloadNeverPaintedUnfoldsJobBCopy(t *testing.T) {
	l, s, root := cr4Surface(t, true, false, false, false)
	w := l.W

	w.setFocus(s.h, paneLeft)
	if err := w.Open(s.h, "z_two.go", nil); err != nil {
		t.Fatal(err)
	}
	s.until("z_two.go open", func() bool { return w.cur != nil && w.cur.path == "z_two.go" })

	// Make an unsaved edit on ThirdC so subsequent disk writes to ThirdC conflict
	// and never auto-merge into the tab buffer.
	if err := s.driver().GoTo("return 100"); err != nil {
		t.Fatal(err)
	}
	s.driver().Type("/*local-unsaved*/ ")
	for range 3 {
		s.frame()
	}
	if !w.tabs["z_two.go"].doc.Modified() {
		t.Fatal("premise: z_two.go should be modified")
	}

	doc1 := w.ReviewComposite().Doc

	defer func(n int) { codeStep = n }(codeStep)
	codeStep = 1

	// Reload 1 (doc2): touch m00.go only (z_two.go still has no cidB), start sliced build.
	if err := os.WriteFile(filepath.Join(root, "m00.go"), []byte("package p\n\nfunc M00() int { return 3 } //nolint\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	w.reviewDirty.Store(true)
	var doc2 *reviewdoc.Doc
	s.until("doc2 building", func() bool {
		if !w.codeBuilding() || w.rv.shown == nil || w.rv.shown == doc1 {
			return false
		}
		doc2 = w.rv.code.doc
		return doc2 == w.rv.shown && w.ReviewComposite().Doc == doc1
	})

	// Reload 2 (doc3, load H1): write OtherB change to z_two.go on disk -> introduces cidB in w.rv.shown.
	if err := os.WriteFile(filepath.Join(root, "z_two.go"), []byte(cr4ThreeFuncFile(true, true, false)), 0o644); err != nil {
		t.Fatal(err)
	}
	w.reviewDirty.Store(true)
	var cidB reviewdoc.ContentID
	var doc3 *reviewdoc.Doc
	s.until("doc3 with cidB landed in w.rv.shown while doc2 still building", func() bool {
		if !w.codeBuilding() || w.rv.code.doc != doc2 || w.ReviewComposite().Doc != doc1 {
			return false
		}
		if w.rv.shown == nil || w.rv.shown == doc2 || w.rv.shown == doc1 {
			return false
		}
		it := cr4FindZItem(w.rv.shown, "return 20")
		if it == nil {
			return false
		}
		cidB = it.Content
		doc3 = w.rv.shown
		return true
	})

	// Write H2 (ThirdC changed on disk, OtherB unchanged -> same cidB) BEFORE folding
	// so neither disk nor tab changes after the fold. Let any disk poll settle first.
	if err := os.WriteFile(filepath.Join(root, "z_two.go"), []byte(cr4ThreeFuncFile(true, true, true)), 0o644); err != nil {
		t.Fatal(err)
	}
	for range 3 {
		s.frame()
	}

	// Fold all (job B over unsaved tab) while doc2 is building and w.rv.shown is still doc3 (load H1).
	w.setFocus(s.h, paneRight)
	w.Run(s.h, CmdFoldCloseAll)
	s.until("cidB folded mid-build", func() bool {
		return w.rv.code.fold[cidB]
	})
	if !w.codeBuilding() || w.rv.code.doc != doc2 || w.rv.shown != doc3 {
		t.Fatalf("premise: expected doc2 building with w.rv.shown==doc3")
	}
	revAtFold := w.tabs["z_two.go"].doc.Buf.Snapshot().Rev()
	storedAtFold := "parked"

	// Reload 3 (doc4, load H2): reload picks up H2 already on disk and supersedes doc3
	// in w.rv.shown before doc2 commits (doc3 is never built or painted).
	w.reviewDirty.Store(true)
	var doc4 *reviewdoc.Doc
	s.until("doc4 superseded doc3 while doc2 still building", func() bool {
		if !w.codeBuilding() || w.rv.code.doc != doc2 || w.ReviewComposite().Doc != doc1 {
			return false
		}
		if w.rv.shown == nil || w.rv.shown == doc3 || w.rv.shown == doc2 || w.rv.shown == doc1 {
			return false
		}
		_, hasB := w.rv.shown.Item(cidB)
		if !hasB || cr4FindZItem(w.rv.shown, "return 200") == nil {
			return false
		}
		doc4 = w.rv.shown
		return true
	})

	// Finish doc2 and then doc4 (doc3 is never built or painted).
	codeStep = 512 * 64
	s.until("doc4 committed", func() bool {
		return !w.codeBuilding() && w.rv.code.foldJob == nil && w.ReviewComposite().Doc == doc4
	})
	for range 3 {
		s.frame()
	}

	if w.tabs["z_two.go"].doc.Buf.Snapshot().Rev() != revAtFold {
		t.Fatalf("premise: tab rev changed after fold (%d -> %d)", revAtFold, w.tabs["z_two.go"].doc.Buf.Snapshot().Rev())
	}
	snap := w.ReviewComposite()
	if !snap.IsCopy(cidB) {
		t.Fatal("premise: cidB should be a past-cap copy in doc4")
	}
	hd := coItemHead(t, w, cidB)
	if !hd.Head.Folded || !w.rv.code.fold[cidB] {
		t.Fatalf("job-B folded copy cidB spuriously unfolded because foldCopy pointed at never-painted doc3 (Head.Folded=%v cv.fold=%v stored=%+v doc4=%+v)",
			hd.Head.Folded, w.rv.code.fold[cidB], storedAtFold, "parked")
	}
}

// TestZZCR4FoldNotesClearsUnsavedOnPaintedFoldMidBuild checks Question 3:
// foldNotes reads w.rv.shown (byName[w.rv.shown.Ledger]) while foldDoc,
// changedFolded, and dropDriftedFolds operate on snap.Doc (doc1). When doc2
// (keeping cidA) is building over doc1 (where cidA is folded over unsaved
// edits with an "unsaved" note), and doc3 (replacing cidA with a new ContentID)
// lands in w.rv.shown before doc2 finishes, keepFolds has not run for doc3 so
// cidA stays folded in snap.Doc, yet foldNotes drops "unsaved" from cidA's
// painted head.
func TestZZCR4FoldNotesClearsUnsavedOnPaintedFoldMidBuild(t *testing.T) {
	l, s, root := cr4Surface(t, true, false, false, false)
	w := l.W

	itemA := cr4FindZItem(w.rv.shown, "return 2")
	if itemA == nil {
		t.Fatal("premise: missing ChangedA item")
	}
	cidA := itemA.Content

	w.setFocus(s.h, paneLeft)
	if err := w.Open(s.h, "z_two.go", nil); err != nil {
		t.Fatal(err)
	}
	s.until("z_two.go open", func() bool { return w.cur != nil && w.cur.path == "z_two.go" })

	// Edit ChangedA unsaved (so disk writes to ChangedA conflict and leave tab modified),
	// then fold ChangedA by hand (job B): its folded head carries "unsaved".
	if err := s.driver().GoTo("return 2"); err != nil {
		t.Fatal(err)
	}
	s.driver().Type("/*unsaved*/ ")
	for range 3 {
		s.frame()
	}
	w.setFolds(true, cidA)
	for range 3 {
		s.frame()
	}
	if !w.rv.code.fold[cidA] || !strings.Contains(w.rv.code.notes[cidA], "unsaved") {
		t.Fatalf("premise: folded ChangedA missing unsaved note (fold=%v note=%q)", w.rv.code.fold[cidA], w.rv.code.notes[cidA])
	}

	doc1 := w.ReviewComposite().Doc
	defer func(n int) { codeStep = n }(codeStep)
	codeStep = 1

	// Reload 1 (doc2): touch m00.go only (cidA still in doc2), start sliced build.
	if err := os.WriteFile(filepath.Join(root, "m00.go"), []byte("package p\n\nfunc M00() int { return 3 } //nolint\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	w.reviewDirty.Store(true)
	var doc2 *reviewdoc.Doc
	s.until("doc2 building", func() bool {
		if !w.codeBuilding() || w.rv.shown == nil || w.rv.shown == doc1 {
			return false
		}
		doc2 = w.rv.code.doc
		return doc2 == w.rv.shown && w.ReviewComposite().Doc == doc1
	})

	// Reload 2 (doc3): change ChangedA on disk so cidA is absent from doc3 (w.rv.shown),
	// while doc2 is still building over snap.Doc == doc1 (which still paints cidA folded).
	disk3 := strings.Replace(cr4ThreeFuncFile(true, false, false), "\treturn 2\n", "\treturn 3\n", 1)
	if err := os.WriteFile(filepath.Join(root, "z_two.go"), []byte(disk3), 0o644); err != nil {
		t.Fatal(err)
	}
	w.reviewDirty.Store(true)
	s.until("doc3 without cidA landed in w.rv.shown while doc2 still building", func() bool {
		if !w.codeBuilding() || w.rv.code.doc != doc2 || w.ReviewComposite().Doc != doc1 {
			return false
		}
		if w.rv.shown == nil || w.rv.shown == doc2 || w.rv.shown == doc1 {
			return false
		}
		_, hasA := w.rv.shown.Item(cidA)
		return !hasA
	})

	// Step one frame: snap.Doc is still doc1 and cidA is still folded over unsaved edits.
	s.frame()
	if w.ReviewComposite().Doc != doc1 || !w.tabs["z_two.go"].doc.Modified() || !w.rv.code.fold[cidA] {
		t.Fatalf("premise: doc1=%v mod=%v fold=%v",
			w.ReviewComposite().Doc == doc1, w.tabs["z_two.go"].doc.Modified(), w.rv.code.fold[cidA])
	}
	hd := coItemHead(t, w, cidA)
	hasUnsaved := false
	for _, c := range hd.Head.Cells {
		if strings.Contains(c.Text, "unsaved") {
			hasUnsaved = true
			break
		}
	}
	if !hd.Head.Folded || !hasUnsaved {
		t.Fatalf("foldNotes read w.rv.shown (doc3) and stripped \"unsaved\" from painted folded head cidA in snap.Doc (doc1) (Head.Folded=%v hasUnsaved=%v note=%q)",
			hd.Head.Folded, hasUnsaved, w.rv.code.notes[cidA])
	}
}
