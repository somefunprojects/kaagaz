package ui

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/view"
)

// Navigating back to a review item that was folded leaves a pending selection
// armed in view.List (view/viewundo.go applyPend returns without clearing
// l.pend when l.editor returns nil for a folded item). Later, when the person
// has their caret and selection in another item and unfolds the first item
// with a plain press on its folded header, the stale pending selection steals
// focus and overwrites their caret and selection.
func TestZZNeonNavBackFoldedHeaderPressStealsCaret(t *testing.T) {
	l, _ := newLoop(t)
	defer l.Close()
	s := newSurface(t, l.W)
	d := s.driver()
	s.settle()
	w := l.W

	if err := os.WriteFile(filepath.Join(w.cfg.Root, "first_item.txt"), []byte("alpha_one\nalpha_two\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(w.cfg.Root, "second_item.txt"), []byte("beta_one\nbeta_two\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	d.Press("ctrl-alt-L")
	s.settle()

	// Put caret in the first item and jump to its file so nav.back records it.
	if err := w.CodeGoTo(s.h, "alpha_one"); err != nil {
		t.Fatal(err)
	}
	s.frame()
	firstID, _ := w.ReviewList().Focused()
	firstItem := w.ReviewComposite().ItemOf(firstID)
	if firstItem == nil {
		t.Fatal("caret not in first item")
	}
	w.itemToFile(s.h)
	s.settle()

	// Fold the first item while away, then navigate back to the review pane.
	w.setFolds(true, firstItem.Content)
	s.frame()
	if !w.rv.code.fold[firstItem.Content] {
		t.Fatal("first item did not fold")
	}
	if !w.navStep(s.h, false) {
		t.Fatal("navStep back returned false")
	}
	s.frame()

	// Now move the caret into the second item and make a selection there.
	if err := w.CodeGoTo(s.h, "beta_one"); err != nil {
		t.Fatal(err)
	}
	s.frame()
	secondID, secondEd := w.ReviewList().Focused()
	if secondID == 0 || secondID == firstID || secondEd == nil {
		t.Fatalf("expected caret in second item, got %v (first=%v)", secondID, firstID)
	}
	secondEd.SelectRange(paneHost{s.h}, 0, 4)
	s.frame()

	// Plain press on the middle of the first item's folded header to unfold it:
	// must keep caret and selection in the second item.
	hd, ok := w.ReviewComposite().Head(firstItem.Content)
	if !ok {
		t.Fatal("first item head missing")
	}
	w.ReviewList().ScrollToItem(hd)
	s.frame()
	rc, ok := w.ReviewList().ItemRect(hd)
	if !ok {
		t.Fatal("first item head not painted")
	}
	click := port.Point{X: w.reviewRect().Min.X + (rc.Min.X+rc.Max.X)/2, Y: w.reviewRect().Min.Y + (rc.Min.Y+rc.Max.Y)/2}
	s.click(click, 1)
	s.frame()
	s.frame()
	if w.rv.code.fold[firstItem.Content] {
		t.Fatal("plain press on folded header did not unfold first item")
	}

	gotID, gotEd := w.ReviewList().Focused()
	if gotID != secondID {
		t.Fatalf("plain press on folded header stole caret from item %v to item %v", secondID, gotID)
	}
	sel := gotEd.Selections().Main()
	if sel.Anchor != 0 || sel.Head != 4 {
		t.Fatalf("selection changed from [0,4] to [%d,%d]", sel.Anchor, sel.Head)
	}
}

// Folding is display only: a folded item's header says how many lines it hides.
// If the person edits a file in its file tab (leaving an unsaved edit outside
// the item and adding lines inside the item), folds the item, and then undoes
// the edit inside the item from the file tab, the item's live text returns to
// disk so Drifted becomes false. dropDriftedFolds neither unfolds it nor
// rebuilds, and foldNotes sees "unsaved" unchanged, so the folded header keeps
// reporting the stale line count.
func TestZZNeonFoldedLineCountStaleAfterUndoInFileTab(t *testing.T) {
	dir := t.TempDir()
	root := filepath.Join(dir, "ws")
	var sb strings.Builder
	for i := 1; i <= 20; i++ {
		fmt.Fprintf(&sb, "line_%02d\n", i)
	}
	sb.WriteString("target_old\n")
	files := ScratchFiles("")
	files["tall.txt"] = sb.String()
	if _, err := NewScratchWorkspace(root, files); err != nil {
		t.Fatal(err)
	}
	tallPath := filepath.Join(root, "tall.txt")
	l, err := OpenLoop(LoopOptions{Root: root, StateDir: filepath.Join(dir, "state"), Open: Sample, Font: testFont(), ManualAgent: true, Strict: true})
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	s := newSurface(t, l.W)
	d := s.driver()
	s.settle()
	w := l.W

	// Modify only the last line so line 1 is well outside the item's hunk and context.
	modified := strings.Replace(sb.String(), "target_old\n", "target_line\n", 1)
	if err := os.WriteFile(tallPath, []byte(modified), 0o644); err != nil {
		t.Fatal(err)
	}
	d.Press("ctrl-alt-L")
	s.settle()

	// Locate the review item for tall.txt and open tall.txt in the file tab.
	if err := w.CodeGoTo(s.h, "target_line"); err != nil {
		t.Fatal(err)
	}
	s.frame()
	itemID, _ := w.ReviewList().Focused()
	it := w.ReviewComposite().ItemOf(itemID)
	if it == nil {
		t.Fatal("caret not in tall.txt item")
	}
	w.itemToFile(s.h)
	s.settle()

	// Make an unsaved edit at line 1 (outside the item's context) so the file
	// stays Modified() even after we undo the second edit.
	tab := w.cur
	if tab == nil || !strings.HasSuffix(tab.path, "tall.txt") {
		t.Fatalf("expected tall.txt tab, got %v", tab)
	}
	tab.ed.SelectRange(paneHost{s.h}, 0, 0)
	d.Type("top_")
	s.frame()

	// Now insert 5 lines inside target_line (drifting the item), then fold it.
	endOff := tab.doc.Buf.Snapshot().Text().Len()
	tab.ed.SelectRange(paneHost{s.h}, endOff, endOff)
	d.Type("extra1\nextra2\nextra3\nextra4\nextra5\n")
	s.frame()

	w.setFolds(true, it.Content)
	s.frame()
	beforeHeader := foldedHeaderLinesCell(w, it.Content)
	if beforeHeader == "" {
		t.Fatal("folded item header missing line count cell")
	}

	// Undo the 5-line insertion in the file tab. Now the item hides 5 fewer lines,
	// while the file is still Modified() from "top_" at line 1.
	w.setFocus(s.h, paneLeft)
	d.Press("cmd-Z")
	s.frame()
	s.frame()

	if !w.rv.code.fold[it.Content] {
		return // if it unfolded on change, the promise holds
	}
	afterHeader := foldedHeaderLinesCell(w, it.Content)
	if afterHeader == beforeHeader {
		t.Fatalf("folded header still says %q after 5 hidden lines were undone in the file tab", afterHeader)
	}
}

func foldedHeaderLinesCell(w *Workspace, c [32]byte) string {
	snap := w.ReviewComposite()
	hd, ok := snap.Head(c)
	if !ok {
		return ""
	}
	for i := 0; i < snap.Len(); i++ {
		if x := snap.Item(i); x.ID == hd && x.Head != nil {
			for _, cell := range x.Head.Cells {
				if cell.Role == view.CellDim && strings.HasSuffix(cell.Text, " lines") {
					return cell.Text
				}
			}
		}
	}
	return ""
}
