package ui

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/view"
)

// TestZZCFCopyFoldRevCollisionOnTickedCloseReopen shows that cv.foldCopy records
// only {open, rev} without document identity: closing and reopening a file tab
// resets buffer.Rev to 0, so new unsaved edits that land on the stored rev
// collide with foldCopy and leave a ticked past-cap copy folded (violating R115).
func TestZZCFCopyFoldRevCollisionOnTickedCloseReopen(t *testing.T) {
	r := newCLLateRig(t)
	r.w.setFocus(r.s.h, paneLeft)
	if err := r.w.Open(r.s.h, r.modPath, nil); err != nil {
		t.Fatal(err)
	}
	r.s.until("modPath open", func() bool { return r.w.cur != nil && r.w.cur.path == r.modPath })

	// Edit once (rev=1), then undo back to clean (rev=2).
	r.s.driver().Type("a")
	r.s.frame()
	r.s.tap("cmd-Z")
	for range 3 {
		r.s.frame()
	}
	tab := r.w.tabs[r.modPath]
	if tab.doc.Modified() {
		t.Fatal("premise: tab still modified after undo")
	}
	revAtFold := tab.doc.Buf.Snapshot().Rev()
	if revAtFold != 2 {
		t.Fatalf("premise: want rev=2 after edit+undo, got %d", revAtFold)
	}

	// Tick the clean past-cap copy item -> auto-folds with foldCopy={open:true, rev:2}.
	var item *reviewdoc.Item
	for _, it := range r.w.rv.shown.Items {
		if it.Content == r.modContent {
			item = it
			break
		}
	}
	r.w.markItem(item)
	for range 3 {
		r.s.frame()
	}
	if !r.w.rv.code.fold[r.modContent] || !coItemHead(t, r.w, r.modContent).Head.Folded {
		t.Fatalf("premise: ticked item did not auto-fold (msg=%q)", r.w.Message())
	}

	// Close the clean tab and reopen it -> new document starts at rev=0.
	if err := r.w.CloseFile(r.s.h, r.modPath); err != nil {
		t.Fatalf("CloseFile: %v", err)
	}
	r.s.until("modPath closed", func() bool { return r.w.tabs[r.modPath] == nil })
	if err := r.w.Open(r.s.h, r.modPath, nil); err != nil {
		t.Fatal(err)
	}
	r.s.until("modPath reopened", func() bool { return r.w.cur != nil && r.w.cur.path == r.modPath })
	if rev := r.w.tabs[r.modPath].doc.Buf.Snapshot().Rev(); rev != 0 {
		t.Fatalf("premise: want rev=0 after reopen, got %d", rev)
	}

	// Two edits in one frame advance rev 0 -> 1 -> 2, colliding with stored foldCopy rev=2.
	r.s.driver().Type("X")
	r.s.driver().Key(port.KeyEnter, 0)
	for range 3 {
		r.s.frame()
	}
	if rev := r.w.tabs[r.modPath].doc.Buf.Snapshot().Rev(); rev != revAtFold {
		t.Fatalf("premise: want rev=%d after 2 edits, got %d", revAtFold, rev)
	}
	if !r.w.tabs[r.modPath].doc.Modified() {
		t.Fatal("premise: reopened tab is not modified")
	}

	hd := coItemHead(t, r.w, r.modContent)
	if hd.Head.Folded || r.w.rv.code.fold[r.modContent] {
		t.Fatalf("ticked past-cap copy stayed folded after close+reopen+edit (Head.Folded=%v cv.fold=%v stored=%+v now=%+v)",
			hd.Head.Folded, r.w.rv.code.fold[r.modContent], "parked", "parked")
	}
}

// TestZZCFCopyFoldRevCollisionOnDiscardReopen shows the same rev collision with
// a single keystroke after closing a dirty tab with Discard and reopening it:
// foldCopy still holds {open:true, rev:1} from the discarded document, so a
// brand-new single edit (rev=1) in the reopened tab fails to unfold the item.
func TestZZCFCopyFoldRevCollisionOnDiscardReopen(t *testing.T) {
	r := newCLLateRig(t)
	r.w.setFocus(r.s.h, paneLeft)
	if err := r.w.Open(r.s.h, r.modPath, nil); err != nil {
		t.Fatal(err)
	}
	r.s.until("modPath open", func() bool { return r.w.cur != nil && r.w.cur.path == r.modPath })

	// One edit (rev=1), then fold the copy item after the edit (job B).
	r.s.driver().Type("A")
	for range 3 {
		r.s.frame()
	}
	r.w.setFolds(true, r.modContent)
	for range 3 {
		r.s.frame()
	}
	if !coItemHead(t, r.w, r.modContent).Head.Folded {
		t.Fatal("premise: copy did not stay folded after job-B fold")
	}

	// Close the tab and discard unsaved edits, then reopen (fresh buffer at rev=0).
	_ = r.w.CloseFile(r.s.h, r.modPath)
	r.s.frame()
	if r.w.CloseModalOpen() {
		r.s.tap("cmd-D")
	}
	r.s.until("modPath closed", func() bool { return r.w.tabs[r.modPath] == nil })
	if err := r.w.Open(r.s.h, r.modPath, nil); err != nil {
		t.Fatal(err)
	}
	r.s.until("modPath reopened", func() bool { return r.w.cur != nil && r.w.cur.path == r.modPath })

	// One single edit in the reopened tab lands on rev=1, colliding with stored foldCopy.
	r.s.driver().Type("Z")
	for range 3 {
		r.s.frame()
	}
	hd := coItemHead(t, r.w, r.modContent)
	if hd.Head.Folded || r.w.rv.code.fold[r.modContent] {
		t.Fatalf("job-B folded copy stayed folded after discard+reopen+new edit (Head.Folded=%v cv.fold=%v stored=%+v now=%+v)",
			hd.Head.Folded, r.w.rv.code.fold[r.modContent], "parked", "parked")
	}
}

// TestZZCFCopyFoldMidReloadBuildDropsJobBFold shows that foldNow queries snap.Doc
// (the previous document) instead of w.rv.shown while a sliced reload build is in
// flight. For a newly changed dirty copy item in w.rv.shown, d.Item(c) misses in
// snap.Doc and records {open:false, rev:0}, causing dropDriftedFolds to immediately
// unfold the item once the reload build completes even though no new edit occurred.
func TestZZCFCopyFoldMidReloadBuildDropsJobBFold(t *testing.T) {
	r := newCLLateRig(t)
	r.w.setFocus(r.s.h, paneLeft)
	if err := r.w.Open(r.s.h, r.modPath, nil); err != nil {
		t.Fatal(err)
	}
	r.s.until("modPath open", func() bool { return r.w.cur != nil && r.w.cur.path == r.modPath })

	// Modify r.modPath on disk so reload produces a new ContentID not in snap.Doc,
	// and make a conflicting unsaved edit on the changed line so the reloaded item
	// binds as a copy (IsCopy == true).
	diskPath := filepath.Join(r.root, r.modPath)
	body := "package p\n\nfunc M65() int {\n\t// disk-version\n\treturn 99\n}\n"
	if err := os.WriteFile(diskPath, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	r.s.driver().Key(port.KeyDown, 0)
	r.s.driver().Key(port.KeyDown, 0)
	r.s.driver().Key(port.KeyDown, 0)
	r.s.driver().Type("/*unsaved-local*/ ")
	r.s.frame()
	if !r.w.tabs[r.modPath].doc.Modified() {
		t.Fatal("premise: tab not modified")
	}

	// Lower codeStep so the full reload build spans multiple frames (as on a 600+ file review).
	defer func(n int) { codeStep = n }(codeStep)
	codeStep = 128

	r.w.setFocus(r.s.h, paneRight)
	r.w.Run(r.s.h, CmdReviewReload)
	var newID reviewdoc.ContentID
	r.s.until("reload doc landed mid-build", func() bool {
		if r.w.rv.shown == nil {
			return false
		}
		for _, it := range r.w.rv.shown.Items {
			if it.NewPath == r.modPath && it.Content != r.modContent {
				newID = it.Content
				return true
			}
		}
		return false
	})
	if _, inOld := r.w.ReviewComposite().Doc.Item(newID); inOld {
		t.Fatalf("premise: snap.Doc already has newID; building=%v", r.w.codeBuilding())
	}
	if !r.w.codeBuilding() {
		t.Fatalf("premise: expected codeBuilding=true while snap.Doc != w.rv.shown")
	}

	// Fold all items (job B: after the unsaved edit) while the reload build is in flight.
	r.w.Run(r.s.h, CmdFoldCloseAll)
	for range 10 {
		if r.w.rv.code.fold[newID] {
			break
		}
		r.s.frame()
	}
	if !r.w.rv.code.fold[newID] {
		t.Fatal("premise: foldJob did not fold newID while build was in flight")
	}
	storedDuringBuild := "parked"

	// Finish the reload build with no further edits to r.modPath.
	codeStep = 512 * 64
	r.s.until("build and foldJob finished", func() bool {
		return !r.w.codeBuilding() && r.w.rv.code.foldJob == nil && r.w.ReviewComposite().Doc == r.w.rv.shown
	})
	for range 3 {
		r.s.frame()
	}
	snap := r.w.ReviewComposite()
	if !snap.IsCopy(newID) {
		t.Fatal("premise: expected newID to be a copy after reload with conflicting unsaved buffer")
	}
	hd := coItemHead(t, r.w, newID)
	if !hd.Head.Folded || !r.w.rv.code.fold[newID] {
		t.Fatalf("dirty copy folded via CmdFoldCloseAll mid-reload-build spuriously unfolded when build finished (Head.Folded=%v cv.fold=%v stored=%+v now=%+v)",
			hd.Head.Folded, r.w.rv.code.fold[newID], storedDuringBuild, "parked")
	}
}

// TestZZCFZeroTextItemHeadStaysTickedAfterUnsavedEdit shows that requiring
// len(st.sto.texts[st.it.Content]) > 0 in Snapshot.copyChanged leaves a ticked
// zero-text item's own head showing MarkDone (Reviewed=true) alongside an
// "unsaved" badge while changedFolded, fileNow, and sectionNow/ReviewedDrifted
// all report it changed/lapsed.
func TestZZCFZeroTextItemHeadStaysTickedAfterUnsavedEdit(t *testing.T) {
	l, s := fcSurface(t, 6)
	defer l.Close()
	w := l.W
	fcTabsCaughtUp(t, l, s, 6)

	var zeroIt *reviewdoc.Item
	snap := w.ReviewComposite()
	for _, it := range w.rv.shown.Items {
		if it.Header.Title == "gen/g.go" && len(snap.Texts(it.Content)) == 0 {
			zeroIt = it
			break
		}
	}
	if zeroIt == nil {
		t.Fatal("premise: no zero-text item in gen/g.go")
	}

	// Tick while clean, fold and reopen gen/g.go (setting cv.opened), then edit unsaved.
	w.markItem(zeroIt)
	for range 3 {
		s.frame()
	}
	if cur, _ := w.rv.shown.Item(zeroIt.Content); cur.State != reviewdoc.Reviewed {
		t.Fatalf("premise: could not tick zero-text item (msg=%q)", w.Message())
	}
	ffFold(t, w, s, "gen/g.go", true)
	ffFold(t, w, s, "gen/g.go", false)

	w.setFocus(s.h, paneLeft)
	if err := w.Open(s.h, "gen/g.go", nil); err != nil {
		t.Fatal(err)
	}
	s.until("gen/g.go open", func() bool { return w.cur != nil && w.cur.path == "gen/g.go" })
	s.driver().Type("// unsaved\n")
	for range 3 {
		s.frame()
	}

	if !w.changedFolded()[zeroIt.Content] {
		t.Fatal("premise: zero-text item not in changedFolded()")
	}
	hd := coItemHead(t, w, zeroIt.Content)
	if mark := coHeadMark(hd); mark == view.MarkDone || hd.Head.Reviewed {
		t.Fatalf("ticked zero-text item head still shows MarkDone/Reviewed=%v after unsaved edit while changedFolded=true and ReviewedDrifted=%d",
			hd.Head.Reviewed, w.ReviewComposite().ReviewedDrifted())
	}
}
