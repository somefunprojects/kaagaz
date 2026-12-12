package ui

import (
	"crypto/sha256"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/review/changeset"
	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/view"
)

// Cross-family review of 882489d8f (ui/foldfile.go): the folded-items cache
// must never answer "unchanged" (a tick) for text it did not hash, and a
// folded file in the review must show changed/unchanged truly across a save,
// a reload, and an edit.

// TestZZXfamFoldCacheBOMFormatChange checks both directions when a folded
// file's encoding/BOM changes on disk and merges cleanly into its open tab
// (Document.format changes while buffer.Snapshot.Format stays the open format):
//
//  1. MergeFalseTick: adding a UTF-8 BOM on disk with the same decoded text
//     merges with 0 buffer edits (Rev, OnDisk, Modified all stay identical).
//     changedFoldedCached hits its cache, and even on a cache miss tabLoaded
//     hashes snap.Encode (no BOM) instead of Document.format (with BOM), so
//     changedFolded answers "unchanged" and markMany ticks a file whose bytes
//     changed.
//  2. ReloadStuckChanged: after reloading the review so TargetSum holds the
//     BOM bytes, the clean open tab matches the disk file and what Save would
//     write, yet tabLoaded still hashes snap.Encode (no BOM) != TargetSum and
//     permanently refuses to tick the clean folded file.
func TestZZXfamFoldCacheBOMFormatChange(t *testing.T) {
	mergeBOM := func(t *testing.T, f *fcOneSnap, bomBytes []byte) {
		t.Helper()
		wantHash := sha256.Sum256(bomBytes)
		if err := os.WriteFile(f.aPath, bomBytes, 0o644); err != nil {
			t.Fatal(err)
		}
		for end := time.Now().Add(20 * time.Second); ; {
			h, fmt_, ok := f.at.doc.SeenAs()
			if ok && h == wantHash && fmt_.BOM && !f.at.doc.Modified() {
				return
			}
			if time.Now().After(end) {
				t.Fatalf("a/a.go's tab never merged the BOM write (ok=%v bom=%v mod=%v)", ok, fmt_.BOM, f.at.doc.Modified())
			}
			f.at.doc.CheckDisk()
			f.at.doc.MergeDisk(view.Agent)
			time.Sleep(5 * time.Millisecond)
		}
	}

	t.Run("MergeFalseTick", func(t *testing.T) {
		f := newFCOneSnap(t)
		bomBytes := append([]byte{0xEF, 0xBB, 0xBF}, []byte(f.loadText)...)
		mergeBOM(t, f, bomBytes)

		// withdrawn 2026-12-08 (front): "a folded unseen item ticks from the cache"; changedFolded is display only and is not asserted here
		f.w.markMany(f.items, "a/a.go")
		if n := f.ticked(); n > 0 {
			t.Errorf("FALSE TICK: markMany ticked %d items of folded a/a.go after a UTF-8 BOM was added on disk and merged (%q)", n, f.w.Message())
		}
	})

	t.Run("ReloadStuckChanged", func(t *testing.T) {
		f := newFCOneSnap(t)
		// Keep a/a.go open as a real file-pane tab so it stays in w.tabs across the review reload.
		if err := f.w.Open(f.s.h, f.aPath, nil); err != nil {
			t.Fatal(err)
		}
		f.s.until("a/a.go open in file pane", func() bool { return f.w.cur != nil && f.w.cur.path == "a/a.go" })
		bomBytes := append([]byte{0xEF, 0xBB, 0xBF}, []byte(f.loadText)...)
		mergeBOM(t, f, bomBytes)

		// Reload the review so the review now holds the BOM bytes on disk.
		f.w.Run(f.s.h, CmdReviewReload)
		f.s.until("review reloaded with BOM target sum", func() bool {
			d := f.w.rv.shown
			if d == nil || d.Ledger == nil || d.Ledger.ChangeSet == nil || f.w.Busy() {
				return false
			}
			sum, ok := d.Ledger.ChangeSet.TargetSum("a/a.go")
			return ok && sum == changeset.SumOf(bomBytes) && f.w.rv.code.src.Current().Doc == d
		})
		if !f.w.fileFoldedNow("a/a.go") {
			t.Fatal("premise: a/a.go no longer folded after reload")
		}
		if f.at.doc.Modified() {
			t.Fatal("premise: a/a.go tab is not clean after BOM merge")
		}
		var items []*reviewdoc.Item
		for _, it := range f.w.rv.shown.Items {
			if it.Header.Title == "a/a.go" {
				items = append(items, it)
			}
		}
		if len(items) == 0 {
			t.Fatal("premise: no a/a.go items after reload")
		}
		// withdrawn 2026-12-08 (front): "a folded unseen item ticks from the cache"; changedFolded is display only and is not asserted here
		f.w.markMany(items, "a/a.go")
		ticked := 0
		for _, it := range f.w.rv.shown.Items {
			if it.Header.Title == "a/a.go" && it.State == reviewdoc.Reviewed {
				ticked++
			}
		}
		if ticked != len(items) {
			t.Errorf("markMany ticked %d of %d items of clean, freshly reloaded folded a/a.go (%q)", ticked, len(items), f.w.Message())
		}
	})
}

// TestZZXfamFoldCacheRenamedFileOldTabOpenCountsChanged checks that a clean,
// unchanged folded renamed file ("old.go → new.go") is reported unchanged when
// the pre-rename tab ("old.go") is still open in the workspace.
//
// Today computeChangedFolded puts the renamed item into shutCS when walking
// w.tabs["old.go"] (because itemsByName indexes both NewPath and OldPath, and
// the shut(id) branch omits itemAt(id, name), unlike the NeedsTabGuard branch
// right below it); loadRead then skips the item because it.NewPath != "old.go",
// returning there=false, and tabLoaded sees old.go's tab is non-empty so it
// marks the clean renamed file as changed and refuses to tick it while folded.
func TestZZXfamFoldCacheRenamedFileOldTabOpenCountsChanged(t *testing.T) {
	body := strings.Repeat("func renamedLine() int { return 42 }\n", 12)
	r := newR77(t, func(r *r77Rig) {
		r.write("old.go", "package main\n\n"+body)
	})
	// Open old.go before the rename (e.g. reader was looking at it when an agent renamed it).
	oldPath := filepath.Join(r.w.cfg.Root, "old.go")
	if err := r.w.Open(r.s.h, oldPath, nil); err != nil {
		t.Fatal(err)
	}
	r.s.until("old.go open in tab", func() bool {
		tb := r.w.tabs["old.go"]
		return tb != nil && tb.doc != nil && !tb.doc.Modified()
	})
	// Rename old.go -> new.go on disk and reload the review.
	if err := os.Remove(oldPath); err != nil {
		t.Fatal(err)
	}
	r.write("new.go", "package main\n\n"+body+"// moved\n")
	r.reload()

	var renItems []*reviewdoc.Item
	var title string
	for _, it := range r.w.rv.shown.Items {
		if fc := it.FileChange(); fc != nil && fc.Status == changeset.Renamed && it.OldPath == "old.go" && it.NewPath == "new.go" {
			renItems = append(renItems, it)
			title = it.Header.Title
		}
	}
	if len(renItems) == 0 {
		t.Fatalf("premise: expected Renamed item old.go -> new.go, got items: %+v", r.w.ReviewItems())
	}

	// Fold "old.go → new.go". new.go matches the review load byte-for-byte.
	r.w.foldFile(true, title)
	r.s.settle()
	if !r.w.fileFoldedNow(title) {
		t.Fatalf("premise: %q not folded", title)
	}

	got := r.w.changedFolded()
	for _, it := range renItems {
		if got[it.Content] {
			t.Errorf("clean folded renamed file %q falsely counts changed because pre-rename tab old.go is still open", title)
		}
	}
	r.w.markMany(renItems, title)
	ticked := 0
	for _, it := range r.w.rv.shown.Items {
		if it.Header.Title == title && it.State == reviewdoc.Reviewed {
			ticked++
		}
	}
	if ticked != len(renItems) {
		t.Errorf("markMany ticked %d of %d items of clean folded renamed file %q (%q)", ticked, len(renItems), title, r.w.Message())
	}
}
