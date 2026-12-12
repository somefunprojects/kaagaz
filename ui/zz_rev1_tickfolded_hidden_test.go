package ui

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/ui/reviewcomp"
	"github.com/somefunprojects/kaagaz/view"
)

// TestZZRev1TickFoldedHiddenSectionUnsavedMidBuildFalseTick checks that
// pressing a hidden section's box while an unsaved edit in a folded file of
// that section is waiting for its unsavedHidden rebuild refuses and counts the
// file's items as unsaved.
//
// In ui/foldfile.go, computeChangedFolded's shut() checks snap.FoldedHead(id)
// and cv.openedIn but omits snap.FoldsFile(it.Header.Title) (which
// foldedUnseen checks). Because a hidden section's folded file has no
// FoldedHead while snap.FoldsFile is true, removing foldedUnseen from tickPlan
// causes tickSection to false-tick the folded file over unsaved edits.
func TestZZRev1TickFoldedHiddenSectionUnsavedMidBuildFalseTick(t *testing.T) {
	l, s := hstRig(t)
	w := l.W

	if err := w.Open(s.h, "gen/g.go", nil); err != nil {
		t.Fatal(err)
	}
	s.until("gen/g.go tab open", func() bool { return w.tabs["gen/g.go"] != nil })

	// Show Generated, fold gen/g.go, then hide Generated again.
	hstShow(t, w, s, true)
	ffFold(t, w, s, "gen/g.go", true)
	hstShow(t, w, s, false)
	hstTickA(w, s)

	if !w.ReviewComposite().FoldsFile("gen/g.go") {
		t.Fatal("premise: snapshot does not report FoldsFile(gen/g.go)")
	}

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
		t.Errorf("FALSE TICK: ticking hidden Generated section mid-build ticked %d item(s) of folded gen/g.go over unsaved edits (msg=%q)", ticked, w.Message())
	}
	if !strings.Contains(w.Message(), "unsaved skipped") {
		t.Errorf("strip does not count unsaved items of folded gen/g.go: %q", w.Message())
	}
	if w.rv.shown.Progress().Done() {
		t.Errorf("FALSE DONE: Progress().Done() is true over unsaved edits in hidden folded gen/g.go")
	}
}

// TestZZRev1TickFoldedHiddenSectionPendingDiskChangeAtRestFalseTick checks
// that a folded file in a hidden section whose open clean tab already knows
// the file changed or was deleted on disk (CheckDisk -> SaveDiskChanged,
// StampSure sure==false, completely at rest because !Modified never triggers
// unsavedHidden) is refused by the hidden section's box.
func TestZZRev1TickFoldedHiddenSectionPendingDiskChangeAtRestFalseTick(t *testing.T) {
	for _, del := range []bool{false, true} {
		name := "pending_write"
		if del {
			name = "deleted"
		}
		t.Run(name, func(t *testing.T) {
			l, s := hstRig(t)
			w := l.W

			if err := w.Open(s.h, "gen/g.go", nil); err != nil {
				t.Fatal(err)
			}
			s.until("gen/g.go tab open", func() bool { return w.tabs["gen/g.go"] != nil && w.tabs["gen/g.go"].doc != nil })

			hstShow(t, w, s, true)
			ffFold(t, w, s, "gen/g.go", true)
			hstShow(t, w, s, false)
			hstTickA(w, s)

			if !w.ReviewComposite().FoldsFile("gen/g.go") {
				t.Fatal("premise: snapshot does not report FoldsFile(gen/g.go)")
			}

			gPath := filepath.Join(w.cfg.Root, "gen", "g.go")
			if del {
				if err := os.Remove(gPath); err != nil {
					t.Fatal(err)
				}
			} else {
				newText := hstGen + "func g0() int {\n\treturn 99\n}\n\nfunc g1() int {\n\treturn 99\n}\n"
				if err := os.WriteFile(gPath, []byte(newText), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			tb := w.tabs["gen/g.go"]
			tb.doc.CheckDisk()
			st, _ := tb.doc.Status()
			if st != view.SaveDiskChanged {
				t.Fatalf("premise: expected SaveDiskChanged, got %v", st)
			}
			// At rest (no build in flight; !Modified means unsavedHidden never unhides it).
			if w.codeBuilding() {
				t.Fatal("premise: unexpected composite build in flight")
			}

			hstPress(t, w, s, false)
			ticked := 0
			for _, it := range w.rv.shown.Items {
				if it.Header.Title == "gen/g.go" && it.State == reviewdoc.Reviewed {
					ticked++
				}
			}
			if ticked > 0 {
				t.Errorf("FALSE TICK: hidden Generated section box ticked %d item(s) of folded gen/g.go at rest while open tab has SaveDiskChanged (%s, msg=%q)", ticked, name, w.Message())
			}
			if w.rv.shown.Progress().Done() {
				t.Errorf("FALSE DONE: Progress().Done() is true over hidden folded gen/g.go with SaveDiskChanged (%s)", name)
			}
		})
	}
}
