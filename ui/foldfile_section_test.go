package ui

import (
	"strconv"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/ui/reviewcomp"
	"github.com/somefunprojects/kaagaz/view"
)

// sectionBoxOf is the box of section sec's row as painted now.
func sectionBoxOf(t *testing.T, w *Workspace, sec reviewdoc.Section) view.MarkState {
	t.Helper()
	id, _ := hsSectionRow(t, w, sec)
	snap := w.ReviewComposite()
	for i := 0; i < snap.Len(); i++ {
		if x := snap.Item(i); x.ID == id {
			for _, c := range x.Head.Cells {
				if c.Role == view.CellMark {
					return c.Mark
				}
			}
		}
	}
	t.Fatalf("the %v row has no box", sec)
	return 0
}

// pressSectionBox presses section sec's box where it is painted.
func pressSectionBox(t *testing.T, r *foldRig, sec reviewdoc.Section) {
	t.Helper()
	w, s := r.w, r.s
	id, _ := hsSectionRow(t, w, sec)
	p, ok := w.ReviewList().ActionPoint(id, reviewcomp.ActMarkLane+strconv.Itoa(int(sec)))
	if !ok {
		t.Fatalf("the %v row has no box", sec)
	}
	at := reviewPoint(w, p)
	w.Event(s.h, port.PointerEvent{Kind: port.PointerPress, Pos: at, Clicks: 1})
	w.Event(s.h, port.PointerEvent{Kind: port.PointerRelease, Pos: at})
	s.until("the section's tick", func() bool { return !w.codeBuilding() && !w.bulkFolding() && w.rv.code.doc == w.rv.shown })
	r.frames()
}

// A section's box ticks the items of a folded file in it, and unticks
// them, the file staying folded to its head, whose box follows (piece 10
// with the section boxes).
func TestSectionBoxTicksAFoldedFilesItems(t *testing.T) {
	r := threeItems(t, -1)
	w, s := r.w, r.s
	title := w.rv.shown.Items[0].Header.Title
	sec := w.rv.shown.Items[0].Section()
	ffFold(t, w, s, title, true)
	if len(ffItemsOf(w, title)) != 0 {
		t.Fatal("premise: the folded file shows item heads")
	}
	pressSectionBox(t, r, sec)
	for _, it := range w.rv.shown.Items {
		if it.State != reviewdoc.Reviewed {
			t.Fatalf("the section's box left %v of the folded file unticked (%q)", it.Content, w.Message())
		}
	}
	if !w.fileFoldedNow(title) || len(ffItemsOf(w, title)) != 0 {
		t.Fatal("the section's tick opened the folded file")
	}
	if b := sectionBoxOf(t, w, sec); b != view.MarkDone {
		t.Fatalf("the section's box is %v after it ticked every item", b)
	}
	if b := r.fileBox(); b != view.MarkDone {
		t.Fatalf("the folded file's box is %v after the section ticked its items", b)
	}
	pressSectionBox(t, r, sec)
	for _, it := range w.rv.shown.Items {
		if it.State == reviewdoc.Reviewed {
			t.Fatalf("the section's box pressed again left %v ticked (%q)", it.Content, w.Message())
		}
	}
	if !w.fileFoldedNow(title) || len(ffItemsOf(w, title)) != 0 {
		t.Fatal("the section's untick opened the folded file")
	}
	if b := sectionBoxOf(t, w, sec); b != view.MarkOpen {
		t.Fatalf("the section's box is %v after it unticked every item", b)
	}
}

// Folding a file keeps its section's count of items changed since their
// tick: a ticked item with an unsaved edit under it keeps the section's box
// open while its file is folded (its excerpt is not shown, so it counts
// unsaved: piece 10), and after the file opens again.
func TestFoldedFileKeepsSectionDriftCount(t *testing.T) {
	r := threeItems(t, -1)
	w, s := r.w, r.s
	title := w.rv.shown.Items[0].Header.Title
	sec := w.rv.shown.Items[0].Section()
	pressSectionBox(t, r, sec)
	if b := sectionBoxOf(t, w, sec); b != view.MarkDone {
		t.Fatalf("premise: the section's box is %v after it ticked every item", b)
	}
	// the edit in the file's tab (the ticked items are folded)
	w.setFocus(s.h, paneLeft)
	d := s.driver()
	if err := d.GoTo("// Point is"); err != nil {
		t.Fatal(err)
	}
	d.Type("/*unsaved*/ ")
	w.setFocus(s.h, paneRight)
	r.frames()
	if !w.ReviewComposite().Drifted(r.content(1)) {
		t.Fatal("premise: item 1 did not drift after an unsaved edit")
	}
	if b := sectionBoxOf(t, w, sec); b != view.MarkOpen {
		t.Fatalf("premise: the section's box is %v with a ticked item changed under its tick", b)
	}
	ffFold(t, w, s, title, true)
	r.frames()
	if !w.fileFoldedNow(title) {
		t.Fatal("premise: the file did not fold")
	}
	if b := sectionBoxOf(t, w, sec); b != view.MarkOpen {
		t.Fatalf("folding the file with an unsaved edit under a ticked item ticked its section's box (%v)", b)
	}
	if n := w.ReviewComposite().ReviewedDrifted(); n == 0 {
		t.Fatal("folding the file took its changed item out of the review's count of changed items")
	}
	ffFold(t, w, s, title, false)
	r.frames()
	if b := sectionBoxOf(t, w, sec); b != view.MarkOpen {
		t.Fatalf("opening the file again ticked its section's box (%v)", b)
	}
}
