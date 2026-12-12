package ui

import (
	"crypto/sha256"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/ui/reviewcomp"
	"github.com/somefunprojects/kaagaz/view"
)

// TestZZXfamHstUnfoldedHiddenSectionUnsavedMidBuildFalseTick checks that
// ticking a hidden section while an unsaved edit in one of its unfolded files
// is waiting for its sliced rebuild (unsavedHidden) never ticks over unsaved
// edits and never sets Done true.
func TestZZXfamHstUnfoldedHiddenSectionUnsavedMidBuildFalseTick(t *testing.T) {
	l, s := hstRig(t)
	w := l.W

	if err := w.Open(s.h, "gen/g.go", nil); err != nil {
		t.Fatal(err)
	}
	s.until("gen/g.go tab open", func() bool { return w.tabs["gen/g.go"] != nil })
	hstTickA(w, s)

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

	secID, _ := hsSectionRow(t, w, reviewdoc.SectionGenerated)
	w.codeAction(s.h, secID, reviewcomp.ActMarkLane+strconv.Itoa(int(reviewdoc.SectionGenerated)))

	ticked := 0
	for _, it := range w.rv.shown.Items {
		if it.Header.Title == "gen/g.go" && it.State == reviewdoc.Reviewed {
			ticked++
		}
	}
	if ticked > 0 {
		t.Errorf("FALSE TICK: ticking hidden Generated section mid-build ticked %d item(s) of gen/g.go over unsaved edits (msg=%q)", ticked, w.Message())
	}
	if w.rv.shown.Progress().Done() {
		t.Errorf("FALSE DONE: Progress().Done() is true over unsaved edits in hidden gen/g.go")
	}
}

// TestZZXfamHstUnfoldedHiddenSectionChangedCleanTabFalseTick checks that a
// hidden section's box gives the same answer as a visible section's box when
// an unfolded file in it has an open clean tab whose text moved past the load
// (e.g. saved or merged from disk before the review reloads).
func TestZZXfamHstUnfoldedHiddenSectionChangedCleanTabFalseTick(t *testing.T) {
	l, s := hstRig(t)
	w := l.W

	if err := w.Open(s.h, "gen/g.go", nil); err != nil {
		t.Fatal(err)
	}
	s.until("gen/g.go tab open", func() bool { return w.tabs["gen/g.go"] != nil })
	hstTickA(w, s)
	painted := w.ReviewComposite().Doc

	_, release := p10finHoldReloads(t)
	defer release()

	tb := w.tabs["gen/g.go"]
	newText := hstGen + "func g0() int {\n\treturn 77\n}\n\nfunc g1() int {\n\treturn 77\n}\n"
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

	hstPress(t, w, s, false)
	ticked := 0
	for _, it := range w.rv.shown.Items {
		if it.Header.Title == "gen/g.go" && it.State == reviewdoc.Reviewed {
			ticked++
		}
	}
	if ticked > 0 {
		t.Errorf("FALSE TICK: ticking hidden Generated section ticked %d item(s) of gen/g.go over changed text in its open tab (msg=%q)", ticked, w.Message())
	}
	if w.rv.shown.Progress().Done() {
		t.Errorf("FALSE DONE: Progress().Done() is true over changed text in hidden gen/g.go's open tab")
	}
}
