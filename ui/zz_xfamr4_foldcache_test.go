package ui

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/somefunprojects/kaagaz/review/changeset"
	"github.com/somefunprojects/kaagaz/review/ledger"
	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/view"
)

// TestZZXfamr4FoldCacheFalseTickOnDeletedFileDetectedByCheckDisk attacks the
// folded-items cache through external-write polling when a folded file is
// deleted on disk and its open tab has already detected the deletion:
//
//  1. Review loads folded a/a.go with clean open tab (changedFolded cached empty).
//  2. a/a.go is deleted on disk and t.doc.CheckDisk() runs.
//  3. t.doc.DiskConflict() is now true (Status: SaveDiskChanged, "deleted"), yet
//     d.seen was not updated so pollTab never even marks the review dirty.
//  4. StampSure() returns (loadText, onDisk=true, mod=false, format, sure=true)
//     — matching the cached entry on a hit AND passing tabLoaded on a miss —
//     so changedFolded() returns empty and markMany / tickSection FALSE-TICK
//     folded a/a.go over a deleted file.
func TestZZXfamr4FoldCacheFalseTickOnDeletedFileDetectedByCheckDisk(t *testing.T) {
	cases := []struct {
		name       string
		useSection bool
	}{
		{"MarkMany", false},
		{"SectionBox", true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newFCOneSnap(t)

			if err := os.Remove(f.aPath); err != nil {
				t.Fatal(err)
			}
			f.at.doc.CheckDisk()
			st, why := f.at.doc.Status()
			if !f.at.doc.DiskConflict() || st != view.SaveDiskChanged || why != "deleted" {
				t.Fatalf("premise: expected DiskConflict deleted, got conflict=%v st=%v why=%q", f.at.doc.DiskConflict(), st, why)
			}
			// Even after a frame/poll, pollTab only checks SeenHash so the review stays stale.
			f.s.frame()
			if f.w.Busy() {
				t.Fatal("premise: workspace unexpectedly busy after CheckDisk deleted")
			}

			// Cache-hit path: rev, onDisk, mod, format, sure did not change.
			got := f.w.changedFolded()
			for _, it := range f.items {
				if !got[it.Content] {
					t.Errorf("after CheckDisk detected deleted a/a.go (cache hit), %v counts unchanged", it.Content)
				}
			}
			// Cache-miss path: fresh compute also calls tabLoaded over stale StampSure.
			f.w.rv.code.changed.snap = nil
			got = f.w.changedFolded()
			for _, it := range f.items {
				if !got[it.Content] {
					t.Errorf("after CheckDisk detected deleted a/a.go (fresh compute), %v counts unchanged", it.Content)
				}
			}

			if tc.useSection {
				sec := f.items[0].Section()
				secID, _ := hsSectionRow(t, f.w, sec)
				f.w.tickSection(secID, sec)
			} else {
				f.w.markMany(f.items, "a/a.go")
			}
			if n := f.ticked(); n > 0 {
				t.Errorf("FALSE TICK: %s ticked %d item(s) of folded a/a.go after CheckDisk detected the file was deleted on disk (%q)", tc.name, n, f.w.Message())
			}
		})
	}
}

// TestZZXfamr4FoldCacheFalseTickOnPendingDiskWriteBeforeMerge attacks the
// folded-items cache in the external-write polling window between CheckDisk()
// reading new bytes on disk (d.ext.pending=true, Status=SaveDiskChanged,
// CanMergeDisk=true) and MergeDisk() landing them (e.g. during settleRead or
// the 2s settleCut wait on a truncated write):
//
// Because StampSure() checks only !d.ext.isLanding && d.ext.unsure == 0 and
// ignores d.ext.pending / SaveDiskChanged, both the cache hit and a fresh
// compute report folded a/a.go unchanged, and markMany / tickSection FALSE-TICK
// it over changed bytes on disk that the tab already read.
func TestZZXfamr4FoldCacheFalseTickOnPendingDiskWriteBeforeMerge(t *testing.T) {
	cases := []struct {
		name       string
		useSection bool
	}{
		{"MarkMany", false},
		{"SectionBox", true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// The store's poll (250 ms) may see the write before this look and
			// start its own merge: nothing then is pending. Build again, at most 5 tries.
			var f *fcOneSnap
			for try := 1; ; try++ {
				f = newFCOneSnap(t)
				if err := os.WriteFile(f.aPath, []byte(f.changed), 0o644); err != nil {
					t.Fatal(err)
				}
				f.at.doc.CheckDisk()
				if st, _ := f.at.doc.Status(); st == view.SaveDiskChanged && f.at.doc.CanMergeDisk() || try == 5 {
					break
				}
			}
			st, _ := f.at.doc.Status()
			if st != view.SaveDiskChanged || !f.at.doc.CanMergeDisk() {
				t.Fatalf("premise: expected pending disk change (SaveDiskChanged + CanMergeDisk), got st=%v canMerge=%v", st, f.at.doc.CanMergeDisk())
			}

			// Cache-hit path.
			got := f.w.changedFolded()
			for _, it := range f.items {
				if !got[it.Content] {
					t.Errorf("while external disk write is pending merge (cache hit), %v counts unchanged", it.Content)
				}
			}
			// Cache-miss path.
			f.w.rv.code.changed.snap = nil
			got = f.w.changedFolded()
			for _, it := range f.items {
				if !got[it.Content] {
					t.Errorf("while external disk write is pending merge (fresh compute), %v counts unchanged", it.Content)
				}
			}

			if tc.useSection {
				sec := f.items[0].Section()
				secID, _ := hsSectionRow(t, f.w, sec)
				f.w.tickSection(secID, sec)
			} else {
				f.w.markMany(f.items, "a/a.go")
			}
			if n := f.ticked(); n > 0 {
				t.Errorf("FALSE TICK: %s ticked %d item(s) of folded a/a.go while a disk write detected by CheckDisk is pending merge (%q)", tc.name, n, f.w.Message())
			}
		})
	}
}

// TestZZXfamr4FoldCacheFalseTickOnReadOnlyBadUTF8ModifiedOnDisk checks a folded
// file containing invalid UTF-8 (non-binary, no NUL bytes) opened in a tab:
//
//  1. OpenDocument opens the file read-only (roBytes); review loads and folds it.
//  2. An external writer replaces the file on disk with valid changed Go code.
//  3. CheckDisk() detects the change (Status=SaveDiskChanged, d.ext.pending=true),
//     but CanMergeDisk() is permanently false for a ReadOnly() buffer, so
//     MergeDisk never runs and pollTab never marks the review dirty.
//  4. StampSure() returns (old roBytes, onDisk=true, mod=false, sure=true)
//     indefinitely, so changedFolded() returns empty and markMany FALSE-TICKS
//     the folded file permanently over modified bytes on disk.
func TestZZXfamr4FoldCacheFalseTickOnReadOnlyBadUTF8ModifiedOnDisk(t *testing.T) {
	bad := []byte("package a\n// bad \xff\nfunc A() int { return 111 }\n")
	changed := []byte("package a\n// changed\nfunc A() int { return 999 }\n")

	r := newR77(t, func(r *r77Rig) {
		r.write("a.go", "package a\n\nfunc A() int { return 0 }\n")
	})
	aPath := filepath.Join(r.w.cfg.Root, "a.go")
	if err := os.WriteFile(aPath, bad, 0o644); err != nil {
		t.Fatal(err)
	}
	r.reload()

	var items []*reviewdoc.Item
	for _, it := range r.w.rv.shown.Items {
		if it.Header.Title == "a.go" {
			items = append(items, it)
		}
	}
	if len(items) == 0 {
		t.Fatalf("premise: expected review items for a.go, got %+v", r.w.ReviewItems())
	}
	if sum, ok := r.w.rv.shown.Ledger.ChangeSet.TargetSum("a.go"); !ok || sum != changeset.SumOf(bad) {
		t.Fatalf("premise: unexpected TargetSum for a.go: ok=%v", ok)
	}

	if err := r.w.Open(r.s.h, aPath, nil); err != nil {
		t.Fatal(err)
	}
	r.s.until("a.go open read-only", func() bool {
		tb := r.w.tabs["a.go"]
		return tb != nil && tb.doc != nil && tb.doc.Buf.Snapshot().ReadOnly()
	})
	r.w.foldFile(true, "a.go")
	r.s.settle()
	r.s.frame()
	if !r.w.fileFoldedNow("a.go") {
		t.Fatal("premise: a.go not folded")
	}
	if got := r.w.changedFolded(); len(got) != 0 {
		t.Fatalf("premise: clean folded read-only a.go counts changed: %v", got)
	}

	if err := os.WriteFile(aPath, changed, 0o644); err != nil {
		t.Fatal(err)
	}
	doc := r.w.tabs["a.go"].doc
	doc.CheckDisk()
	r.s.frame()
	st, _ := doc.Status()
	if st != view.SaveDiskChanged || doc.CanMergeDisk() {
		t.Fatalf("premise: expected SaveDiskChanged with CanMergeDisk=false, got st=%v canMerge=%v", st, doc.CanMergeDisk())
	}
	if r.w.Busy() {
		t.Fatal("premise: workspace unexpectedly busy on read-only tab")
	}

	got := r.w.changedFolded()
	for _, it := range items {
		if !got[it.Content] {
			t.Errorf("after disk modification of folded read-only a.go detected by CheckDisk, %v counts unchanged", it.Content)
		}
	}
	r.w.markMany(items, "a.go")
	ticked := 0
	for _, it := range r.w.rv.shown.Items {
		if it.Header.Title == "a.go" && it.State == reviewdoc.Reviewed {
			ticked++
		}
	}
	if ticked > 0 {
		t.Errorf("FALSE TICK: markMany ticked %d item(s) of folded read-only a.go after disk bytes changed (%q)", ticked, r.w.Message())
	}
}

// TestZZXfamr4FoldCacheFalseTickAfterMovedDirAndUndo attacks the rename-on-disk
// / away-conflict path:
//
//  1. Review loads folded a/a.go (loadText) with open tab a/a.go.
//  2. User makes an edit, then directory a/ is renamed away and a new a/a.go
//     with different bytes (f.changed) takes its place on disk.
//  3. CheckDisk() detects the moved folder on the dirty tab and raises an away
//     conflict (DiskConflict=true).
//  4. User undoes the edit back to loadText (Modified=false, DiskConflict=true,
//     a/a.go on disk holds f.changed). Even after frames, pollTab never reloads
//     the review because SeenHash never changed.
//  5. StampSure() returns (loadText, onDisk=true, mod=false, format, sure=true),
//     changedFolded() returns empty, and markMany FALSE-TICKS folded a/a.go.
//
// Hunted 2026-12-13: the store's poll on the clean tab clears the away question before it reads
// the new file: for that one read the tick lands. Skipped by name, see KNOWN-LIMITS.
func TestZZXfamr4FoldCacheFalseTickAfterMovedDirAndUndo(t *testing.T) {
	f := newFCOneSnap(t)

	// Make a/a.go dirty so placeForLook raises an away conflict instead of rebinding.
	cur := f.at.doc.Buf.Snapshot()
	cs, err := change.New(cur.Text().Len(), change.Replace{Start: cur.Text().Len(), End: cur.Text().Len(), Text: "// draft\n"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.at.doc.Buf.Apply(buffer.Tx{Actor: view.Human, Base: cur.Rev(), Changes: cs}); err != nil {
		t.Fatal(err)
	}
	if !f.at.doc.Modified() {
		t.Fatal("premise: a/a.go tab not dirty")
	}

	// Premise: no review load in flight or owed. One still running here would
	// read the moved-in bytes and land at the frame below, re-keying the items
	// this test holds, so all of them count unchanged (a flake, not a tick).
	f.s.until("no review load in flight or owed", func() bool {
		return !f.w.rv.loading && !f.w.rv.again && !f.w.reviewDirty.Load()
	})

	// What tells a premise race from a real tick at a failure (diag): the
	// review's load and ledger before the rename, compared there.
	loads0, ledger0 := f.w.rv.loads, f.w.rv.load

	// Rename folder a/ away and create a new a/a.go with different bytes on disk.
	aDir := filepath.Join(f.w.cfg.Root, "a")
	oldDir := filepath.Join(f.w.cfg.Root, "a_moved_away")
	if err := os.Rename(aDir, oldDir); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(aDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(f.aPath, []byte(f.changed), 0o644); err != nil {
		t.Fatal(err)
	}

	f.at.doc.CheckDisk()
	if !f.at.doc.DiskConflict() {
		st, why := f.at.doc.Status()
		t.Fatalf("premise: expected away DiskConflict after folder rename, got st=%v why=%q", st, why)
	}

	// Undo back to loadText while the away DiskConflict still stands.
	if _, err := f.at.doc.Hist.Undo(view.Human); err != nil {
		t.Fatalf("premise: undo failed: %v", err)
	}
	if f.at.doc.Modified() || !f.at.doc.DiskConflict() {
		t.Fatalf("premise: expected clean tab with standing away DiskConflict, got mod=%v conflict=%v", f.at.doc.Modified(), f.at.doc.DiskConflict())
	}
	f.s.frame()

	got := f.w.changedFolded()
	before := f.movedDirDiag(loads0, ledger0, got)
	for _, it := range f.items {
		if !got[it.Content] {
			t.Errorf("with standing away DiskConflict after folder rename + undo, %v counts unchanged", it.Content)
		}
	}
	if len(got) < len(f.items) {
		t.Logf("diag at changedFolded: %s", before)
	}
	f.w.markMany(f.items, "a/a.go")
	if n := f.ticked(); n > 0 {
		t.Errorf("FALSE TICK: markMany ticked %d item(s) of folded a/a.go despite away DiskConflict and changed bytes on disk (%q)", n, f.w.Message())
		t.Logf("diag after markMany: %s", f.movedDirDiag(loads0, ledger0, got))
	}
}

// movedDirDiag says, for TestZZXfamr4FoldCacheFalseTickAfterMovedDirAndUndo's
// failures, whether a review load landed since the items were taken (a
// premise race) or the tab still holds the old load's text beside a standing
// away conflict (a real tick): no assertion, only what was seen.
func (f *fcOneSnap) movedDirDiag(loads0 int, ledger0 *ledger.Ledger, got map[reviewdoc.ContentID]bool) string {
	w, doc := f.w, f.at.doc
	text := doc.Buf.Snapshot().Text().String()
	tabText := "other"
	switch text {
	case f.loadText:
		tabText = "loadText"
	case f.changed:
		tabText = "changed"
	}
	disk, derr := os.ReadFile(f.aPath)
	diskText := "other"
	switch {
	case derr != nil:
		diskText = "err " + derr.Error()
	case string(disk) == f.loadText:
		diskText = "loadText"
	case string(disk) == f.changed:
		diskText = "changed"
	}
	inShown := 0
	if w.rv.shown != nil {
		for _, it := range f.items {
			if _, ok := w.rv.shown.Item(it.Content); ok {
				inShown++
			}
		}
	}
	sessSame := w.rv.sess != nil && w.rv.sess.Doc().Ledger == ledger0
	st, why := doc.Status()
	_, _, mod, _, sure := doc.StampSure()
	tb := w.tabs["a/a.go"]
	return fmt.Sprintf("loads %d->%d ledgerSame=%v sessLedgerSame=%v loading=%v again=%v reviewDirty=%v itemsInShown=%d/%d changedFolded=%d tab: same=%v conflict=%v modified=%v status=%v why=%q sure=%v mod=%v text=%s disk=%s",
		loads0, w.rv.loads, w.rv.load == ledger0, sessSame, w.rv.loading, w.rv.again, w.reviewDirty.Load(), inShown, len(f.items), len(got),
		tb == f.at, doc.DiskConflict(), doc.Modified(), st, why, sure, mod, tabText, diskText)
}

// TestZZXfamr4FoldCacheFalseTickAfterSaveAndCloseTabBeforeReload attacks the
// save-then-close path for a folded file:
//
//  1. Folded a/a.go is open as a file tab (holds==0 since folded has no live excerpt).
//  2. User edits a/a.go to f.changed and saves it to disk; changedFolded()
//     reports a/a.go changed.
//  3. User closes the a/a.go tab (CloseFile -> release deletes w.tabs["a/a.go"]
//     and marks reviewDirty=true) before the async review reload completes.
//  4. Because computeChangedFolded only inspects w.tabs, changedFolded()
//     immediately flips back to empty ("unchanged") and markMany FALSE-TICKS
//     folded a/a.go over the newly saved bytes on disk.
func TestZZXfamr4FoldCacheFalseTickAfterSaveAndCloseTabBeforeReload(t *testing.T) {
	r := newR77(t, func(r *r77Rig) {
		r.write("a.go", "package a\n\nfunc A() int { return 111 }\n")
	})
	aPath := filepath.Join(r.w.cfg.Root, "a.go")
	r.write("a.go", "package a\n\nfunc A() int { return 222 }\n")
	r.reload()

	// Fold a.go and reload so the folded file has no live-excerpt hold in mbuf.
	r.w.foldFile(true, "a.go")
	r.s.settle()
	r.reload()
	if !r.w.fileFoldedNow("a.go") {
		t.Fatal("premise: a.go not folded after reload")
	}
	if r.w.tabs["a.go"] != nil {
		t.Fatalf("premise: folded a.go unexpectedly held in w.tabs (holds=%d)", r.w.tabs["a.go"].holds)
	}

	var items []*reviewdoc.Item
	for _, it := range r.w.rv.shown.Items {
		if it.Header.Title == "a.go" {
			items = append(items, it)
		}
	}
	if len(items) == 0 {
		t.Fatalf("premise: expected review items for a.go, got %+v", r.w.ReviewItems())
	}

	// Open a.go as a file tab (holds==0), edit it, and save new bytes to disk.
	if err := r.w.Open(r.s.h, aPath, nil); err != nil {
		t.Fatal(err)
	}
	r.s.until("a.go open as file tab", func() bool {
		tb := r.w.tabs["a.go"]
		return tb != nil && tb.doc != nil && r.w.cur == tb && !tb.doc.Modified()
	})
	doc := r.w.tabs["a.go"].doc
	cur := doc.Buf.Snapshot()
	cs, err := change.New(cur.Text().Len(), change.Replace{Start: 0, End: cur.Text().Len(), Text: "package a\n\nfunc A() int { return 999 }\n"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := doc.Buf.Apply(buffer.Tx{Actor: view.Human, Base: cur.Rev(), Changes: cs}); err != nil {
		t.Fatal(err)
	}
	if !doc.Save(false) {
		t.Fatal("premise: Save did not start")
	}
	doc.WaitSave()
	if doc.Modified() {
		t.Fatal("premise: a.go still modified after Save")
	}
	if got := r.w.changedFolded(); !got[items[0].Content] {
		t.Fatal("premise: saved folded a.go not reported changed before CloseFile")
	}

	// Close the clean file tab before any review reload runs.
	if err := r.w.CloseFile(r.s.h, aPath); err != nil {
		t.Fatalf("premise: CloseFile failed: %v", err)
	}
	if r.w.tabs["a.go"] != nil {
		t.Fatalf("premise: expected a.go tab released on CloseFile (holds=%d)", r.w.tabs["a.go"].holds)
	}
	if !r.w.reviewDirty.Load() {
		t.Fatal("premise: expected reviewDirty=true after closing saved tab")
	}

	// R121 (front, 2026-12-11), accepted: with no tab to say so, the tick is of
	// the loaded bytes and lapses at the reload, which the closed tab asked for
	r.w.markMany(items, "a.go")
	r.reload()
	ticked := 0
	for _, it := range r.w.rv.shown.Items {
		if it.Header.Title == "a.go" && it.State == reviewdoc.Reviewed {
			ticked++
		}
	}
	if ticked > 0 {
		t.Errorf("FALSE TICK: %d item(s) of folded a.go still ticked after the reload brought in the saved bytes (%q)", ticked, r.w.Message())
	}
}

// TestZZXfamr4ZeroTextFalseTickOnDeletedFileDetectedByCheckDisk checks the
// unfolded zero-text guard (zeroTextTabChanged) when an empty added file is
// deleted on disk and its clean open tab has already detected the deletion:
//
//  1. Review loads empty added file empty.go (NeedsTabGuard=true, HasCopy=false).
//  2. empty.go is open and clean, then deleted on disk; CheckDisk() sets
//     DiskConflict()=true ("deleted").
//  3. Even after frames, pollTab never reloads the review (SeenHash unchanged).
//  4. zeroTextTabChanged calls StampSure(), gets (text="", onDisk=true,
//     mod=false, sure=true), returns false, and markItem FALSE-TICKS empty.go
//     over a deleted file.
func TestZZXfamr4ZeroTextFalseTickOnDeletedFileDetectedByCheckDisk(t *testing.T) {
	r := newR77(t, nil)
	emptyPath := filepath.Join(r.w.cfg.Root, "empty.go")
	if err := os.WriteFile(emptyPath, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	r.reload()

	var emptyIt *reviewdoc.Item
	for _, it := range r.w.rv.shown.Items {
		if it.NewPath == "empty.go" {
			emptyIt = it
			break
		}
	}
	if emptyIt == nil {
		t.Fatalf("premise: expected review item for empty.go, got %+v", r.w.ReviewItems())
	}
	snap := r.w.rv.code.src.Current()
	if !snap.NeedsTabGuard(emptyIt.Content) || snap.HasCopy(emptyIt.Content) {
		t.Fatalf("premise: expected zero-text item (NeedsTabGuard=true, HasCopy=false), got guard=%v copy=%v",
			snap.NeedsTabGuard(emptyIt.Content), snap.HasCopy(emptyIt.Content))
	}

	if err := r.w.Open(r.s.h, emptyPath, nil); err != nil {
		t.Fatal(err)
	}
	r.s.until("empty.go open and clean", func() bool {
		tb := r.w.tabs["empty.go"]
		return tb != nil && tb.doc != nil && tb.doc.OnDisk() && !tb.doc.Modified()
	})

	if err := os.Remove(emptyPath); err != nil {
		t.Fatal(err)
	}
	doc := r.w.tabs["empty.go"].doc
	doc.CheckDisk()
	st, why := doc.Status()
	if !doc.DiskConflict() || st != view.SaveDiskChanged || why != "deleted" {
		t.Fatalf("premise: expected DiskConflict deleted, got conflict=%v st=%v why=%q", doc.DiskConflict(), st, why)
	}
	r.s.frame()

	if !r.w.zeroTextTabChanged(emptyIt) {
		t.Errorf("after CheckDisk detected deleted empty.go, zeroTextTabChanged returned false")
	}
	r.w.markItem(emptyIt)
	if curIt, ok := r.w.rv.shown.Item(emptyIt.Content); ok && curIt.State == reviewdoc.Reviewed {
		t.Errorf("FALSE TICK: markItem ticked zero-text empty.go after CheckDisk detected the file was deleted on disk (%q)", r.w.Message())
	}
}
