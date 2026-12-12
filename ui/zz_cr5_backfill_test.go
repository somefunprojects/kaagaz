package ui

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/review/reviewdoc"
)

// cr5Surface is cr4Surface with z_del.go modified on disk (not deleted), so
// the first review has a z_del.go item whose file can be folded.
func cr5Surface(t *testing.T) (*Loop, *surface, string) {
	t.Helper()
	dir := t.TempDir()
	root := filepath.Join(dir, "ws")
	files := map[string]string{
		"open.txt": "open\n",
		"z_del.go": "package p\n\nfunc DeletedFunc() int { return 7 }\n",
		"z_two.go": cr4ThreeFuncFile(false, false, false),
	}
	for i := range 65 {
		files[fmt.Sprintf("m%02d.go", i)] = fmt.Sprintf("package p\n\nfunc M%02d() int { return 1 }\n", i)
	}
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
	if err := os.WriteFile(filepath.Join(root, "z_two.go"), []byte(cr4ThreeFuncFile(true, false, false)), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "z_del.go"), []byte("package p\n\nfunc DeletedFunc() int { return 8 }\n"), 0o644); err != nil {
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
		return w.CodeView() && !w.Busy() && !w.codeBuilding() && w.rv.shown != nil && len(w.ReviewItems()) >= 67
	})
	for range 3 {
		s.frame()
	}
	return l, s, root
}

// TestZZCR5FoldedFileBackfillMasksEditAfterFold: a read-only copy (the
// deleted file z_del.go) is folded by fold-all while a sliced reload builds,
// before it is painted, with its tab clean; so it has no foldCopy record. The
// person then edits the tab. When the reload lands, z_del.go's file is folded,
// so its item is fileOnly, NeedsTabGuard is false and the changedFolded check
// in dropDriftedFolds passes it by; the backfill then records the EDITED tab as
// "the tab when it folded". Opening the file, the record matches the tab and
// the copy stays folded over an unsaved edit made after its fold (R115, R69a;
// job B keeps only a fold made after the edit).
func TestZZCR5FoldedFileBackfillMasksEditAfterFold(t *testing.T) {
	l, s, root := cr5Surface(t)
	w := l.W

	var modItem *reviewdoc.Item
	for _, it := range w.rv.shown.Items {
		if it.NewPath == "z_del.go" {
			modItem = it
		}
	}
	if modItem == nil {
		t.Fatal("premise: no z_del.go item in the first review")
	}
	title := modItem.Header.Title
	ffFold(t, w, s, title, true)

	// Open z_del.go clean, then delete it on disk: the next load shows it as a
	// deleted file (a read-only copy whatever its tab holds).
	w.setFocus(s.h, paneLeft)
	if err := w.Open(s.h, "z_del.go", nil); err != nil {
		t.Fatal(err)
	}
	s.until("z_del.go open", func() bool { return w.cur != nil && w.cur.path == "z_del.go" })
	if err := os.Remove(filepath.Join(root, "z_del.go")); err != nil {
		t.Fatal(err)
	}
	for range 3 {
		s.frame()
	}
	if w.tabs["z_del.go"] == nil || w.tabs["z_del.go"].doc.Modified() {
		t.Fatal("premise: z_del.go tab should be open and unmodified")
	}

	doc1 := w.ReviewComposite().Doc
	defer func(n int) { codeStep = n }(codeStep)
	codeStep = 1
	w.reviewDirty.Store(true)
	var cidDel reviewdoc.ContentID
	s.until("doc2 with the deleted z_del.go building over doc1", func() bool {
		if !w.codeBuilding() || w.rv.shown == nil || w.rv.shown == doc1 || w.ReviewComposite().Doc != doc1 {
			return false
		}
		for _, it := range w.rv.shown.Items {
			if it.OldPath == "z_del.go" && it.NewPath == "" {
				cidDel = it.Content
				return true
			}
		}
		return false
	})
	if _, in := doc1.Item(cidDel); in {
		t.Fatal("premise: doc1 should not hold the deleted item")
	}

	// Fold all (by hand) while the tab is clean; cidDel is not painted yet.
	w.setFocus(s.h, paneRight)
	w.Run(s.h, CmdFoldCloseAll)
	s.until("cidDel folded mid-build", func() bool { return w.rv.code.fold[cidDel] })
	if rec := false; rec || w.tabs["z_del.go"].doc.Modified() {
		t.Fatalf("premise: cidDel recorded=%v at its fold, tab modified=%v", rec, w.tabs["z_del.go"].doc.Modified())
	}

	// The person's edit, after the fold.
	w.setFocus(s.h, paneLeft)
	s.driver().Type("// typed after the fold\n")
	for range 3 {
		s.frame()
	}
	if !w.tabs["z_del.go"].doc.Modified() {
		t.Fatal("premise: z_del.go tab should be modified")
	}

	codeStep = 512 * 64
	s.until("doc2 painted", func() bool {
		return !w.codeBuilding() && w.rv.code.foldJob == nil && w.ReviewComposite().Doc == w.rv.shown
	})
	for range 3 {
		s.frame()
	}
	if !w.fileFoldedNow(title) {
		t.Fatal("premise: z_del.go's file should still be folded")
	}

	// Open the file: the copy shows; it was folded before the edit, so it opens.
	w.setFocus(s.h, paneRight)
	ffFold(t, w, s, title, false)
	for range 3 {
		s.frame()
	}
	snap := w.ReviewComposite()
	if !snap.NeedsTabGuard(cidDel) || !w.changedFolded()[cidDel] || !w.tabs["z_del.go"].doc.Modified() {
		t.Fatalf("premise: guard=%v changedFolded=%v modified=%v", snap.NeedsTabGuard(cidDel), w.changedFolded()[cidDel], w.tabs["z_del.go"].doc.Modified())
	}
	if w.rv.code.fold[cidDel] || coItemHead(t, w, cidDel).Head.Folded {
		t.Fatalf("copy folded (tab clean) before an unsaved edit stayed folded after its file opened: the backfill recorded the edited tab while the file was folded (stored=%+v now=%+v)",
			"parked", "parked")
	}
}

// TestZZCR5LiveTickBecomesCopyStaysFoldedOverUnsaved: z_two.go is open with an
// unsaved edit outside ChangedA's lines, so the build keeps it live (a file
// with unsaved edits is not counted against the cap) and ChangedA ticks (live
// rule: its own lines did not change); its fold records the dirty tab. The
// person undoes the edit and the review reloads: z_two.go, clean, is past the
// cap now, and ChangedA is a read-only copy, still ticked and folded with the
// dirty-tab record. Redo puts the same edit back: the copy is changed
// (changedFolded names it, its head says so) but the record matches, so it
// stays folded over unsaved edits (R115: a changed item un-ticks and comes
// back open).
func TestZZCR5LiveTickBecomesCopyStaysFoldedOverUnsaved(t *testing.T) {
	l, s, _ := cr4Surface(t, true, false, false, false)
	w := l.W

	w.setFocus(s.h, paneLeft)
	if err := w.Open(s.h, "z_two.go", nil); err != nil {
		t.Fatal(err)
	}
	s.until("z_two.go open", func() bool { return w.cur != nil && w.cur.path == "z_two.go" })
	if err := s.driver().GoTo("return 100"); err != nil {
		t.Fatal(err)
	}
	s.driver().Type("/*e*/ ")
	for range 3 {
		s.frame()
	}
	tab := w.tabs["z_two.go"]
	if !tab.doc.Modified() {
		t.Fatal("premise: z_two.go should be modified")
	}

	settle := func(what string) {
		w.reviewDirty.Store(true)
		s.frame()
		s.until(what, func() bool {
			return !w.Busy() && !w.rv.loading && !w.codeBuilding() && w.rv.shown != nil && w.ReviewComposite().Doc == w.rv.shown
		})
		for range 3 {
			s.frame()
		}
	}
	settle("reload with z_two.go dirty")
	itemA := cr4FindZItem(w.rv.shown, "return 2")
	if itemA == nil {
		t.Fatal("premise: no ChangedA item")
	}
	cidA := itemA.Content
	if w.ReviewComposite().NeedsTabGuard(cidA) {
		t.Fatal("premise: ChangedA should be live while z_two.go has unsaved edits")
	}

	w.setFocus(s.h, paneRight)
	w.markItem(itemA)
	for range 3 {
		s.frame()
	}
	if cur, ok := w.rv.shown.Item(cidA); !ok || cur.State != reviewdoc.Reviewed || !w.rv.code.fold[cidA] {
		t.Fatalf("premise: live ChangedA not ticked and folded (msg=%q)", w.Message())
	}

	// Undo the edit: clean tab. Reload: z_two.go past the cap, a copy.
	w.setFocus(s.h, paneLeft)
	undos := 0
	for tab.doc.Modified() && undos < 10 {
		s.tap("cmd-Z")
		s.frame()
		undos++
	}
	if tab.doc.Modified() {
		t.Fatal("premise: undo did not bring z_two.go back to clean")
	}
	settle("reload with z_two.go clean")
	snap := w.ReviewComposite()
	if !snap.NeedsTabGuard(cidA) || !w.rv.code.fold[cidA] {
		t.Fatalf("premise: ChangedA guard=%v (want a copy) folded=%v", snap.NeedsTabGuard(cidA), w.rv.code.fold[cidA])
	}

	// Redo: the same unsaved edit is back.
	w.setFocus(s.h, paneLeft)
	for range undos {
		s.tap("cmd-shift-Z")
		s.frame()
	}
	for range 3 {
		s.frame()
	}
	if !tab.doc.Modified() || !w.changedFolded()[cidA] {
		t.Fatalf("premise: modified=%v changedFolded=%v", tab.doc.Modified(), w.changedFolded()[cidA])
	}
	if w.rv.code.fold[cidA] || coItemHead(t, w, cidA).Head.Folded {
		t.Fatalf("ticked copy ChangedA stayed folded over unsaved edits (record taken while it was live: stored=%+v now=%+v)",
			"parked", "parked")
	}
}
