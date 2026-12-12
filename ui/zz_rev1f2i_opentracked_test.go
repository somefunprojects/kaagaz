package ui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// SERIOUS: A first write to a tracked file with no row in the review that
// happens to be open in a file tab (n.txt) bypasses lookForUnaccounted because
// CheckDisk only calls lookForUnaccounted in the !ok (unopened tab) branch.
// With the review pane hidden, checkTabDisk merges into the tab and pollTab
// sets reviewDirty (which waits for the pane to be shown and does NOT reload
// or mark rv.moved). Coverage() and ReviewText() still say "1 reviewed · 0 open"
// with no WITHDRAWN line and no "changed since loaded".
func TestZZRev1F2iOpenTrackedFileNoRowHiddenPaneStaysReviewed(t *testing.T) {
	r := unaccOpen(t, map[string]string{})
	w := r.l.W
	if w.tabs["n.txt"] == nil {
		t.Fatal("premise: n.txt must be open in a tab")
	}
	if w.inReview("n.txt") {
		t.Fatal("premise: n.txt must have no row in the loaded review")
	}
	w.cfg.Layout = LayoutFile
	w.Run(r.s.h, CmdFilePane)
	r.s.settle()
	if w.reviewShown() {
		t.Fatal("premise: review pane must be hidden")
	}

	uiMBWrite(t, r.root, "n.txt", "one\ntwo by agent\n")
	w.CheckDisk(filepath.Join(r.root, "n.txt"))
	r.rest(1500 * time.Millisecond)

	cov := r.cov()
	txt := w.ReviewText()
	hasRow := strings.Contains(txt, "] n.txt")
	if !hasRow && (!strings.Contains(cov, "changed since loaded") || !strings.Contains(txt, "WITHDRAWN")) {
		t.Fatalf("open tracked file (no row) written while review pane hidden: cov=%q (want 'changed since loaded'), reviewText first line=%q",
			cov, rev1f2iFirstLine(txt))
	}
}

// SERIOUS: Same root cause even with the review pane VISIBLE! If an open
// tracked file with no row (n.txt) is deleted on disk (a DiskConflict where
// CanMergeDisk is false), CheckDisk routes to checkTabDisk(inReview=false).
// DiskConflict prevents MergeDisk (so SeenHash does not change and pollTab
// does not set reviewDirty), inReview is false (so checkTabDisk does not set
// reviewDirty), and lookForUnaccounted is never called. Even with the review
// pane visible, Coverage() stays "1 reviewed · 0 open" and ReviewText() has
// no WITHDRAWN line.
func TestZZRev1F2iOpenTrackedFileNoRowDeletedVisibleStaysReviewed(t *testing.T) {
	r := unaccOpen(t, map[string]string{})
	w := r.l.W
	tab := w.tabs["n.txt"]
	if tab == nil {
		t.Fatal("premise: n.txt must be open in a tab")
	}
	if w.inReview("n.txt") {
		t.Fatal("premise: n.txt must have no row in the loaded review")
	}

	// Agent deletes the open tracked file n.txt on disk and host reports it.
	if err := os.Remove(filepath.Join(r.root, "n.txt")); err != nil {
		t.Fatal(err)
	}
	w.CheckDisk(filepath.Join(r.root, "n.txt"))
	r.rest(1500 * time.Millisecond)

	if !tab.doc.DiskConflict() {
		t.Fatalf("premise: expected DiskConflict on deleted n.txt")
	}
	cov := r.cov()
	txt := w.ReviewText()
	hasRow := strings.Contains(txt, "] n.txt")
	if !hasRow && (!strings.Contains(cov, "changed since loaded") || !strings.Contains(txt, "WITHDRAWN")) {
		t.Fatalf("open tracked file (no row) deleted on disk while review pane visible: cov=%q (want 'changed since loaded'), reviewText first line=%q",
			cov, rev1f2iFirstLine(txt))
	}
}

func rev1f2iFirstLine(s string) string {
	l, _, _ := strings.Cut(s, "\n")
	return l
}
