package ui

import (
	"os"
	"testing"

	"github.com/somefunprojects/kaagaz/view"
)

// An unsure tab (a change on disk waiting) counts changed and is never
// cached: when the wait ends with the tab's text unmoved (the file written
// back), a/a.go counts unchanged at once, not changed until its rev moves.
func TestFoldCacheUnsureNeverCached(t *testing.T) {
	f := newFCOneSnap(t)
	rev := f.at.doc.Buf.Snapshot().Rev()
	if err := os.WriteFile(f.aPath, []byte(f.changed), 0o644); err != nil {
		t.Fatal(err)
	}
	f.at.doc.CheckDisk()
	if _, _, _, _, sure := f.at.doc.StampSure(); sure {
		t.Fatal("premise: a change on disk waiting, the tab is sure")
	}
	f.changedAll("a change on disk waiting")

	if err := os.WriteFile(f.aPath, []byte(f.loadText), 0o644); err != nil {
		t.Fatal(err)
	}
	f.at.doc.CheckDisk()
	_, _, _, _, sure := f.at.doc.StampSure()
	if st, _ := f.at.doc.Status(); !sure || st == view.SaveDiskChanged || f.at.doc.Buf.Snapshot().Rev() != rev {
		t.Fatalf("premise: the file back at the load's text, sure %v, status %v, rev moved %v", sure, st, f.at.doc.Buf.Snapshot().Rev() != rev)
	}
	if got := f.w.changedFolded(); len(got) != 0 {
		t.Fatalf("a/a.go back at the load's text, its rev unmoved, counts changed (an unsure result cached): %v", got)
	}
}
