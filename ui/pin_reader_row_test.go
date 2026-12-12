package ui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/view"
)

// ScrollToItem to a one-line review item under the pinned file/item headers
// must report that item's row as ReaderRow (not its file head), so a reload
// keeps its place and keeps a ghost when the file is reverted.
func TestPinReaderRowOneLineItemReloadKeepsGhostAndPlace(t *testing.T) {
	oldA := "package a // BASE\n"
	newA := "package a // ADDED\n"
	base := map[string]string{
		"a/a.go": oldA,
		"b/b.go": tintFile(1, false),
	}
	now := map[string]string{
		"a/a.go": newA,
		"b/b.go": tintFile(1, true),
	}
	r := newTintRigFiles(t, base, now, 2)
	r.toTop()

	ta := r.w.tabs["a/a.go"]
	if ta == nil {
		t.Fatal("premise: a/a.go is not open for the review")
	}
	comp := r.w.ReviewComposite()
	var aTextID, aFileHead view.ItemID
	for i := range comp.Len() {
		it := comp.Item(i)
		if it.Kind == view.Header && it.Head != nil && it.Head.Kind == view.HeadFile {
			if ci := comp.ItemOf(it.ID); ci != nil && ci.Header.Title == "a/a.go" {
				aFileHead = it.ID
			}
		}
		if it.Text != nil && it.Text.Doc == ta.doc {
			aTextID = it.ID
		}
	}
	if aTextID == 0 || aFileHead == 0 {
		t.Fatalf("premise: missing a/a.go rows (text=%v fileHead=%v)", aTextID, aFileHead)
	}

	r.w.ReviewList().ScrollToItem(aTextID)
	r.frame()
	r.frame()

	rr, ok := r.w.ReviewList().ReaderRow()
	if !ok || rr != aTextID {
		t.Fatalf("after ScrollToItem(aTextID): ReaderRow = %v (%v), want %v (fileHead=%v)", rr, ok, aTextID, aFileHead)
	}
	rectBefore, ok := r.w.ReviewList().ItemRect(aTextID)
	if !ok {
		t.Fatal("premise: aTextID not painted")
	}

	// Modify b/b.go (the other file) and reload: aTextID stays in place.
	loads := r.w.rv.loads
	grownB := strings.Replace(now["b/b.go"], "x5 := 6 // ADDED changed\n", "x5 := 6 // ADDED changed\n\textra1 := 1\n\textra2 := 2\n\textra3 := 3\n", 1)
	if err := os.WriteFile(filepath.Join(r.root, "b", "b.go"), []byte(grownB), 0o644); err != nil {
		t.Fatal(err)
	}
	r.w.CheckDisk("b/b.go")
	deadline := time.Now().Add(10 * time.Second)
	for !(r.w.rv.loads > loads && !r.w.Busy() && !r.w.codeBuilding()) {
		r.frame()
		if time.Now().After(deadline) {
			t.Fatal("reload after b/b.go edit timed out")
		}
		time.Sleep(time.Millisecond)
	}
	r.frame()
	rectAfter, ok := r.w.ReviewList().ItemRect(aTextID)
	if !ok || rectAfter.Min.Y != rectBefore.Min.Y {
		t.Errorf("after reload of b/b.go: a/a.go item moved %v -> %v (ok=%v)", rectBefore, rectAfter, ok)
	}
	if rr, ok := r.w.ReviewList().ReaderRow(); !ok || rr != aTextID {
		t.Errorf("after reload of b/b.go: ReaderRow = %v (%v), want %v", rr, ok, aTextID)
	}

	// Revert a/a.go back to base and reload: a/a.go stays as a ghost.
	loads = r.w.rv.loads
	if err := os.WriteFile(filepath.Join(r.root, "a", "a.go"), []byte(oldA), 0o644); err != nil {
		t.Fatal(err)
	}
	r.w.CheckDisk("a/a.go")
	deadline = time.Now().Add(10 * time.Second)
	for !(r.w.rv.loads > loads && !r.w.Busy() && !r.w.codeBuilding()) {
		r.frame()
		if time.Now().After(deadline) {
			t.Fatal("reload after a/a.go revert timed out")
		}
		time.Sleep(time.Millisecond)
	}
	r.frame()
	hasGhost := false
	snap := r.w.ReviewComposite()
	for i := range snap.Len() {
		it := snap.Item(i)
		if it.Kind == view.Header && it.Head != nil {
			for _, cl := range it.Head.Cells {
				if strings.Contains(cl.Text, "removed from review since last viewed") {
					hasGhost = true
					break
				}
			}
		}
	}
	if !hasGhost {
		t.Fatalf("after reverting a/a.go, expected a ghost in snapshot (ReaderRow before reload was %v)", aTextID)
	}
	if _, ok := r.w.ReviewList().ItemRect(aTextID); !ok {
		t.Error("after reverting a/a.go, ghost excerpt is not painted in view")
	}
}
