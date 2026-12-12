package ui

import (
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/ui/reviewcomp"
)

// BIG (Attack 2 — section tick when section contains a folded file with unsaved edits):
// While unfolding a folded file with unsaved edits falls back to a multi-frame
// sliced build (e.g. a 100-item file), foldFile clears cv.foldFiles[title]
// immediately while Snapshot still shows the file folded (no live excerpts, so
// Snapshot.Drifted is false) and w.reading() is false (Doc == shown).
// Clicking the section box during that build calls tickPlan, which sees both
// Drifted == false and unsavedFolded == false, and ticks all 100+ unsaved items
// instead of skipping them.
func TestZZFF3SectionTickDuringUnfoldFallbackTicksUnsavedFoldedFile(t *testing.T) {
	l, s := fcSurface(t, 100)
	defer l.Close()
	w := l.W
	sec := reviewdoc.SectionGenerated

	// Make an unsaved edit in gen/g.go.
	w.setFocus(s.h, paneLeft)
	if err := w.Open(s.h, "gen/g.go", nil); err != nil {
		t.Fatal(err)
	}
	s.until("gen/g.go tab active", func() bool { return w.cur != nil && w.cur.path == "gen/g.go" })
	d := s.driver()
	if err := d.GoTo("func G0"); err != nil {
		t.Fatal(err)
	}
	d.Type("/*unsaved*/ ")
	w.setFocus(s.h, paneRight)
	for range 3 {
		s.frame()
	}

	// Fold gen/g.go.
	ffFold(t, w, s, "gen/g.go", true)

	// Start unfolding gen/g.go (exceeds codeStep -> falls back to sliced build).
	w.codeAction(s.h, fileHeadID(t, w, "gen/g.go"), reviewcomp.ActFoldFile)
	if !w.codeBuilding() {
		t.Fatal("premise: unfolding 100-item file did not fall back to a sliced build")
	}

	// Press Generated's section box while the unfold build is running.
	ff3PressSectionBox(t, w, s, sec)

	ticked := 0
	for _, it := range w.rv.shown.Items {
		if it.Header.Title == "gen/g.go" && it.State == reviewdoc.Reviewed {
			ticked++
		}
	}
	if ticked > 0 {
		t.Fatalf("section tick during unfold fallback ticked %d items of gen/g.go despite unsaved edits (%q)", ticked, strings.TrimSpace(w.Message()))
	}
}
