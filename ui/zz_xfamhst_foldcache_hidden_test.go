package ui

import (
	"crypto/sha256"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/view"
)

// TestZZXfamHstTickedFoldedFileInHiddenSectionChangedTabFalseDone checks that
// computeChangedFolded (shut) still guards a folded file when its section is
// hidden (no FoldedHead, only Snapshot.FoldsFile).
//
// When gen/g.go is ticked before folding, folded, hidden in SectionGenerated,
// and its open tab receives a disk write (clean tab, !Modified, review reload
// held):
//   - Visible Generated: changedFolded contains gen/g.go's items,
//     ReviewedDrifted == 2, progressNow().Done() == false, section box is
//     MarkOpen, and pressing the box does not untick gen/h.go.
//   - Hidden Generated: shut checks only FoldedHead (false for hidden items)
//     and not FoldsFile, so changedFolded is empty, ReviewedDrifted == 0,
//     progressNow().Done() is falsely true over changed code, the section box
//     stays MarkDone, and pressing the box unticks the whole section.
func TestZZXfamHstTickedFoldedFileInHiddenSectionChangedTabFalseDone(t *testing.T) {
	l, s := hstRig(t)
	w := l.W

	if err := w.Open(s.h, "gen/g.go", nil); err != nil {
		t.Fatal(err)
	}
	s.until("gen/g.go tab open", func() bool { return w.tabs["gen/g.go"] != nil })

	// Show Generated, tick everything, fold gen/g.go, then hide Generated.
	hstShow(t, w, s, true)
	hstTickA(w, s)
	hstPress(t, w, s, false)
	if !w.progressNow().Done() {
		t.Fatalf("premise: not Done after ticking all items: %+v", w.progressNow())
	}
	ffFold(t, w, s, "gen/g.go", true)
	hstShow(t, w, s, false)

	if !w.ReviewComposite().FoldsFile("gen/g.go") {
		t.Fatal("premise: snapshot does not report FoldsFile(gen/g.go)")
	}
	if box := sectionBoxOf(t, w, reviewdoc.SectionGenerated); box != view.MarkDone {
		t.Fatalf("premise: hidden Generated box is %v, want MarkDone", box)
	}
	painted := w.ReviewComposite().Doc

	_, release := p10finHoldReloads(t)
	defer release()

	// Write new bytes to gen/g.go and merge into its clean open tab while the
	// review reload is held (not Modified -> stays hidden in the composite).
	tb := w.tabs["gen/g.go"]
	newText := hstGen + "func g0() int {\n\treturn 99\n}\n\nfunc g1() int {\n\treturn 99\n}\n"
	wantHash := sha256.Sum256([]byte(newText))
	gPath := filepath.Join(w.cfg.Root, "gen", "g.go")
	if err := os.WriteFile(gPath, []byte(newText), 0o644); err != nil {
		t.Fatal(err)
	}
	for end := time.Now().Add(20 * time.Second); ; {
		h, _, ok := tb.doc.SeenAs()
		_, _, mod, _, sure := tb.doc.StampSure()
		if ok && h == wantHash && !mod && sure {
			break
		}
		if time.Now().After(end) {
			t.Fatalf("premise: gen/g.go tab never merged write (ok=%v mod=%v sure=%v)", ok, mod, sure)
		}
		tb.doc.CheckDisk()
		tb.doc.MergeDisk(view.Agent)
		time.Sleep(5 * time.Millisecond)
	}
	for range 3 {
		s.frame()
	}
	if w.ReviewComposite().Doc != painted {
		t.Fatal("premise: held reload was painted")
	}

	cf := w.changedFolded()
	for _, it := range hstItems(w, "gen/g.go") {
		if !cf[it.Content] {
			t.Errorf("changedFolded missed hidden folded item of gen/g.go after tab text changed")
		}
	}
	if w.progressNow().Done() {
		t.Errorf("FALSE DONE: progressNow().Done() stayed true over changed hidden folded gen/g.go (ReviewedDrifted=%d)", w.ReviewComposite().ReviewedDrifted())
	}
	if box := sectionBoxOf(t, w, reviewdoc.SectionGenerated); box == view.MarkDone {
		t.Errorf("FALSE MarkDone: hidden Generated section box stayed MarkDone over changed folded gen/g.go")
	}

	// Pressing the hidden Generated box should match the visible Generated box:
	// when visible, box is MarkOpen so pressing does not untick gen/h.go.
	hstPress(t, w, s, false)
	for _, it := range hstItems(w, "gen/h.go") {
		if it.State != reviewdoc.Reviewed {
			t.Errorf("hidden Generated box unticked clean gen/h.go because MarkDone stayed true over changed folded gen/g.go (msg=%q)", w.Message())
		}
	}
}

// TestZZXfamHstTickedFoldedFileInHiddenSectionUnsavedMidBuildFalseDone checks
// that typing an unsaved edit into a ticked folded file of a hidden section
// immediately clears MarkDone and progressNow().Done() via changedFolded even
// while the sliced rebuild to unhide it (unsavedHidden) is still in flight.
func TestZZXfamHstTickedFoldedFileInHiddenSectionUnsavedMidBuildFalseDone(t *testing.T) {
	l, s := hstRig(t)
	w := l.W

	if err := w.Open(s.h, "gen/g.go", nil); err != nil {
		t.Fatal(err)
	}
	s.until("gen/g.go tab open", func() bool { return w.tabs["gen/g.go"] != nil })

	hstShow(t, w, s, true)
	hstTickA(w, s)
	hstPress(t, w, s, false)
	ffFold(t, w, s, "gen/g.go", true)
	hstShow(t, w, s, false)

	// Slow the composite build so unsavedHidden's rebuild spans frames.
	prevStep := codeStep
	codeStep = 1
	defer func() { codeStep = prevStep }()

	tb := w.tabs["gen/g.go"]
	snap := tb.doc.Buf.Snapshot()
	cs, err := change.New(snap.Text().Len(), change.Replace{Start: 0, End: 0, Text: "// unsaved edit\n"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tb.doc.Buf.Apply(buffer.Tx{Actor: view.Human, Base: snap.Rev(), Changes: cs}); err != nil {
		t.Fatal(err)
	}
	if !tb.doc.Modified() {
		t.Fatal("premise: gen/g.go not modified")
	}
	s.frame()
	if !w.codeBuilding() {
		t.Fatal("premise: unsavedHidden rebuild finished in one slice")
	}
	if !w.ReviewComposite().FoldsFile("gen/g.go") {
		t.Fatal("premise: painted composite does not fold gen/g.go")
	}

	if w.progressNow().Done() {
		t.Errorf("FALSE DONE: progressNow().Done() is true over unsaved edits in hidden folded gen/g.go during sliced rebuild")
	}
	if box := sectionBoxOf(t, w, reviewdoc.SectionGenerated); box == view.MarkDone {
		t.Errorf("FALSE MarkDone: hidden Generated section box stayed MarkDone over unsaved edits in folded gen/g.go during sliced rebuild")
	}
}
