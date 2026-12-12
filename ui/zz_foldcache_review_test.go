package ui

import (
	"os"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/view"
)

// Reviewer attacks on the one-stamp fold cache (foldfile.go
// computeChangedFolded): no "unchanged" for text it did not hash.

// A merge into a DIRTY folded tab, landing between the decision and the
// store: the items stay changed and markMany ticks none.
func TestZZFCReviewMergeIntoDirtyTab(t *testing.T) {
	f := newFCOneSnap(t)
	snap := f.at.doc.Buf.Snapshot()
	end := snap.Text().Len()
	cs, err := change.New(end, change.Replace{Start: end, End: end, Text: "// edit\n"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.at.doc.Buf.Apply(buffer.Tx{Actor: view.Human, Base: snap.Rev(), Changes: cs}); err != nil {
		t.Fatal(err)
	}
	if !f.at.doc.Modified() {
		t.Fatal("premise: a/a.go not dirty after an edit")
	}
	f.changedAll("dirty, before the merge")
	if err := os.WriteFile(f.aPath, []byte(f.changed), 0o644); err != nil {
		t.Fatal(err)
	}
	ran := 0
	changedFoldedDecided = func() {
		if ran++; ran == 1 {
			for range 400 {
				f.at.doc.CheckDisk()
				f.at.doc.MergeDisk(view.Agent)
				if strings.Contains(f.at.doc.Buf.Snapshot().Text().String(), "return 333") {
					return
				}
			}
		}
	}
	defer func() { changedFoldedDecided = nil }()
	f.w.rv.code.changed.snap = nil
	f.w.changedFolded()
	changedFoldedDecided = nil
	f.changedAll("after a merge into the dirty tab")
	f.w.markMany(f.items, "a/a.go")
	if n := f.ticked(); n > 0 {
		t.Fatalf("FALSE TICK: markMany ticked %d items of a dirty, merged a/a.go", n)
	}
}

// The tab is closed between the decision and the store; the file then
// changes on disk and is opened again: the new tab's text is hashed, not
// answered from the store.
func TestZZFCReviewTabClosedInWindow(t *testing.T) {
	f := newFCOneSnap(t)
	ran := 0
	changedFoldedDecided = func() {
		if ran++; ran == 1 {
			f.w.closeTab(f.s.h, "a/a.go")
		}
	}
	defer func() { changedFoldedDecided = nil }()
	f.w.rv.code.changed.snap = nil
	f.w.changedFolded()
	changedFoldedDecided = nil
	if ran != 1 {
		t.Fatalf("premise: seam ran %d times", ran)
	}
	// The review may hold a/a.go's tab (w.tabs keeps it): then the close
	// shut only its view; what follows holds either way.
	if err := os.WriteFile(f.aPath, []byte(f.changed), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := f.w.Open(f.s.h, f.aPath, nil); err != nil {
		t.Fatal(err)
	}
	f.s.until("a/a.go open again with the change", func() bool {
		nt := f.w.tabs["a/a.go"]
		if nt != nil && nt.doc != nil {
			nt.doc.CheckDisk()
			nt.doc.MergeDisk(view.Agent)
		}
		return nt != nil && nt.doc != nil && strings.Contains(nt.doc.Buf.Snapshot().Text().String(), "return 333")
	})
	if !f.w.fileFoldedNow("a/a.go") {
		t.Skip("premise: a/a.go no longer folded after the reopen")
	}
	f.changedAll("reopened over a changed file")
	f.w.markMany(f.items, "a/a.go")
	if n := f.ticked(); n > 0 {
		t.Fatalf("FALSE TICK: markMany ticked %d items of a reopened, changed a/a.go", n)
	}
}

// Many rounds (map order differs each run): changed after each merge to
// the change, unchanged and cached after each merge back.
func TestZZFCReviewManyRoundsMapOrder(t *testing.T) {
	f := newFCOneSnap(t)
	if len(f.w.tabs) < 3 {
		t.Fatalf("premise: %d tabs", len(f.w.tabs))
	}
	for i := range 8 {
		f.computeWithMerge(f.changed)
		f.changedAll("round change")
		f.computeWithMerge(f.loadText)
		if got := f.w.changedFolded(); len(got) != 0 {
			t.Fatalf("round %d: back at the load's text counts changed: %v", i, got)
		}
		n := 0
		changedFoldedDecided = func() { n++ }
		f.w.changedFolded()
		changedFoldedDecided = nil
		if n != 0 {
			t.Fatalf("round %d: recomputed with nothing moved", i)
		}
	}
	f.computeWithMerge(f.changed)
	f.w.Run(f.s.h, CmdMarkReviewed)
	if n := f.ticked(); n > 0 {
		t.Fatalf("FALSE TICK: the mark key on folded a/a.go's head ticked %d changed items (%q)", n, f.w.Message())
	}
}

// A mix: a/a.go and b/b.go both folded; a/a.go merged in the window. The
// section box and markMany tick b's unchanged items and none of a's.
func TestZZFCReviewMixedFolded(t *testing.T) {
	f := newFCOneSnap(t)
	w, s := f.w, f.s
	if err := w.CodeGoTo(s.h, "func B"); err != nil {
		t.Skipf("premise: no b/b.go excerpt to fold: %v", err)
	}
	s.frame()
	w.Run(s.h, CmdFoldFile)
	s.frame()
	if !w.fileFoldedNow("b/b.go") || !w.fileFoldedNow("a/a.go") {
		t.Fatalf("premise: folded a=%v b=%v", w.fileFoldedNow("a/a.go"), w.fileFoldedNow("b/b.go"))
	}
	var bItems []*reviewdoc.Item
	for _, it := range w.rv.shown.Items {
		if it.Header.Title == "b/b.go" {
			bItems = append(bItems, it)
		}
	}
	if len(bItems) == 0 {
		t.Fatal("premise: no b/b.go items")
	}
	f.computeWithMerge(f.changed)
	f.changedAll("mixed")
	for _, it := range bItems {
		if w.changedFolded()[it.Content] {
			t.Fatalf("b/b.go unchanged but counts changed (useless cache)")
		}
	}
	for _, it := range f.items {
		sec := it.Section()
		id, _ := hsSectionRow(t, w, sec)
		w.tickSection(id, sec)
	}
	if n := f.ticked(); n > 0 {
		t.Fatalf("FALSE TICK: section box ticked %d changed a/a.go items", n)
	}
	w.markMany(bItems, "b/b.go")
	nb := 0
	for _, it := range w.rv.shown.Items {
		if it.Header.Title == "b/b.go" && it.State == reviewdoc.Reviewed {
			nb++
		}
	}
	if nb != len(bItems) {
		t.Fatalf("markMany ticked %d of %d unchanged b/b.go items (%q)", nb, len(bItems), w.Message())
	}
	w.markMany(f.items, "a/a.go")
	if n := f.ticked(); n > 0 {
		t.Fatalf("FALSE TICK: markMany ticked %d changed a/a.go items", n)
	}
}
