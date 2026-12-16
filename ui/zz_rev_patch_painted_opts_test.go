package ui

import (
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/ui/reviewcomp"
	"github.com/somefunprojects/kaagaz/view"
)

// TestZZRevPatchOptsDismissStaleShownDropsRows checks that ActDismiss during a
// sliced build with a changed Hide never leaves cv.shown.Hide out of sync with
// the painted composite.
//
// ActDismiss calls cv.src.Dismiss(w.codeOptions()) directly without updating
// cv.building or cv.hide: when Dismiss's build commits, stepCode sets
// cv.shown = cv.building (stale). After settling with Generated requested
// hidden, the painted composite still shows Generated open while cv.shown.Hide
// and w.rv.hide both say Generated is hidden; a mark then passes patchCode
// (!cv.src.Building() and o.Hide == cv.shown.Hide) and drops gen/g.go's rows
// permanently under the still-open Generated section row.
func TestZZRevPatchOptsDismissStaleShownDropsRows(t *testing.T) {
	l, s := hstRig(t)
	w := l.W
	ppoSettle(t, w, s)
	if !w.rv.hide.Has(reviewdoc.SectionGenerated) {
		t.Fatal("premise: Generated should start hidden")
	}

	// Open gen/g.go and gen/h.go so Dismiss's build binds them synchronously
	// without triggering a subsequent async-read rebuild.
	if err := w.Open(s.h, "gen/g.go", nil); err != nil {
		t.Fatal(err)
	}
	if err := w.Open(s.h, "gen/h.go", nil); err != nil {
		t.Fatal(err)
	}
	s.until("gen tabs open", func() bool { return w.tabs["gen/g.go"] != nil && w.tabs["gen/h.go"] != nil })
	ppoSettle(t, w, s)

	// Trigger a reload so the "changed" banner (ActDismiss) is painted.
	// Ensure a/a.go's tab has already seen the disk write and any follow-up
	// full load (againNext) has finished before starting the mid-build sequence.
	was := w.rv.shown
	newA := "package a\n\nfunc a0() int {\n\treturn 99\n}\n"
	fcWrite(t, w.cfg.Root, "a/a.go", newA)
	w.reviewDirty.Store(true)
	s.until("reload with changed banner", func() bool {
		if tb := w.tabs["a/a.go"]; tb != nil {
			tb.doc.CheckDisk()
			if tb.doc.Buf.Snapshot().Text().String() != newA {
				return false
			}
		}
		return !w.Busy() && !w.rv.loading && !w.rv.again && !w.rv.againNext &&
			!w.rv.looking && !w.rv.lookAgain && !w.reviewDirty.Load() &&
			!w.codeBuilding() && w.rv.shown != nil && w.rv.shown != was &&
			w.ReviewComposite().Doc == w.rv.shown
	})
	for range 3 {
		s.frame()
	}

	var bannerID view.ItemID
	snap := w.ReviewComposite()
	for i := 0; i < snap.Len(); i++ {
		it := snap.Item(i)
		if it.Head != nil {
			for _, c := range it.Head.Cells {
				if c.Action == reviewcomp.ActDismiss {
					bannerID = it.ID
					break
				}
			}
		}
		if bannerID != 0 {
			break
		}
	}
	if bannerID == 0 {
		t.Fatal("premise: no ActDismiss banner painted after reload")
	}

	// Start a sliced build whose options still have Hide = Generated|Binary
	// (toggling the long claim).
	prevStep := codeStep
	codeStep = 150
	defer func() { codeStep = prevStep }()
	w.codeAction(s.h, 0, reviewcomp.ActClaim)
	if !w.codeBuilding() {
		t.Fatal("premise: ActClaim finished in one slice")
	}

	// Mid-build, unhide Generated: beginCode stands down while a build runs,
	// so cv.building.Hide and cv.hide stay Generated|Binary while w.rv.hide drops Generated.
	w.hideSection(reviewdoc.SectionGenerated, false)
	if w.rv.hide.Has(reviewdoc.SectionGenerated) {
		t.Fatal("premise: Generated still hidden in rv.hide")
	}

	// Click "OK" (ActDismiss) on the painted banner: Source.Dismiss drops the
	// ActClaim build and begins a new build with w.codeOptions() (Generated shown),
	// leaving cv.building.Hide and cv.hide stale (Generated hidden).
	w.codeAction(s.h, bannerID, reviewcomp.ActDismiss)
	if !w.codeBuilding() {
		t.Fatal("premise: Dismiss build finished in one slice")
	}

	// Mid-build, hide Generated again so w.rv.hide matches the stale cv.hide.
	w.hideSection(reviewdoc.SectionGenerated, true)

	// Settle: Dismiss's build (built with Generated SHOWN) commits, stepCode
	// sets cv.shown = cv.building (Generated HIDDEN), and refreshCode sees
	// cv.hide == w.rv.hide and starts no rebuild.
	ppoSettle(t, w, s)
	if w.rv.code.src.Changed(w.rv.shown) {
		t.Fatal("premise: ActDismiss did not dismiss the banner")
	}

	// Restore normal codeStep and mark gen/g.go[0] with no build under way:
	// patchCode sees !Building() and o.Hide == cv.shown.Hide == Generated|Binary,
	// so it patches the composite built with Generated open using Hide=Generated,
	// dropping gen/g.go and flipping the section header to "hidden" while
	// leaving gen/h.go dangling below it permanently.
	codeStep = prevStep
	if _, ok := w.ReviewComposite().Head(hstItems(w, "gen/g.go")[0].Content); ok {
		w.markItem(hstItems(w, "gen/g.go")[0])
		ppoSettle(t, w, s)
		_, secWords := hsSectionRow(t, w, reviewdoc.SectionGenerated)
		_, gShown := w.ReviewComposite().Head(hstItems(w, "gen/g.go")[0].Content)
		_, hShown := w.ReviewComposite().Head(hstItems(w, "gen/h.go")[0].Content)
		t.Errorf("Dismiss left cv.shown.Hide stale (rv.hide=%v, shown.Hide=%v, sec=%q, gShown=%v, hShown=%v): "+
			"settled composite disagreed with rv.hide and mark left broken rows permanently",
			w.rv.hide, w.rv.code.shown.Hide, secWords, gShown, hShown)
	}
}

// TestZZRevPatchOptsPatchLandedHiddenTabDropsRows checks that patchLanded never
// patches the painted composite with w.codeOptions() when Hide changed while
// the review tab was open behind another tab (!w.reviewShown()).
//
// Showing Generated finishes the composite in one slice and queues async disk
// reads for gen/g.go and gen/h.go (cv.bufs.Acquire). Covering the review tab
// with the Keys tab and hiding Generated starts no build (!w.reviewShown()).
// When the async reads land in Frame()'s runJobs, poll() skips refreshCode()
// (!w.reviewShown()), and frame() calls patchLanded(), which checks only
// w.reviewTab() != nil and passes w.codeOptions() (Hide=Generated) to
// Source.Patch on the composite built with Generated open, dropping gen/g.go
// and gen/h.go under the still-open Generated section row.
func TestZZRevPatchOptsPatchLandedHiddenTabDropsRows(t *testing.T) {
	l, s := hstRig(t)
	w := l.W
	ppoSettle(t, w, s)
	if !w.rv.hide.Has(reviewdoc.SectionGenerated) {
		t.Fatal("premise: Generated should start hidden so gen/g.go is not yet read")
	}

	// Open gen/h.go so only gen/g.go needs an async read (leaving gen/h.go
	// visible after patchLanded drops gen/g.go).
	if err := w.Open(s.h, "gen/h.go", nil); err != nil {
		t.Fatal(err)
	}
	s.until("gen/h.go open", func() bool { return w.tabs["gen/h.go"] != nil })
	ppoSettle(t, w, s)
	if w.tabs["gen/g.go"] != nil {
		t.Fatal("premise: gen/g.go already open")
	}

	// Show Generated: the build commits synchronously in one slice with
	// Generated open and kicks off an async read for gen/g.go (cannot land
	// until a Frame()'s runJobs runs).
	w.hideSection(reviewdoc.SectionGenerated, false)
	if w.codeBuilding() {
		t.Fatal("premise: showing Generated did not commit in one slice")
	}
	ppoHeads(t, w, "premise after show", "gen/g.go", "gen/h.go")

	// Before any Frame() runs runJobs, cover the review tab with Keys and hide
	// Generated: beginCode stands down (!w.reviewShown()), so no build starts.
	w.setFocus(s.h, paneRight)
	w.openKeys(s.h)
	if w.reviewTab() == nil || w.reviewShown() {
		t.Fatalf("premise: want review tab open but covered (tab=%v shown=%v)", w.reviewTab() != nil, w.reviewShown())
	}
	w.hideSection(reviewdoc.SectionGenerated, true)
	if w.codeBuilding() {
		t.Fatal("premise: hideSection began a build while review tab was covered")
	}

	// Pump frames until gen/g.go's async read lands in runJobs and frame()
	// drains cv.dirty via patchLanded(). Edited (t3/patch-painted-truth):
	// the wait also held for sweepAfter emptied, the landed read swept into
	// the composite painted; under the refusal (no patch with other options
	// than the composite painted) the read waits until the review is shown
	// again, which the end of this test holds.
	s.until("gen/g.go async read landed", func() bool {
		return !w.rv.code.bufs.waiting["gen/g.go"] && !w.rv.code.dirty
	})
	s.frame()

	// The painted composite was built with Generated shown (section row open):
	// gen/g.go's rows must not have been dropped while gen/h.go stays shown.
	_, secWords := hsSectionRow(t, w, reviewdoc.SectionGenerated)
	if !strings.Contains(secWords, "hidden") {
		ppoHeads(t, w, "patchLanded while review tab covered after hideSection", "gen/g.go", "gen/h.go")
	}

	// The review shown again: the landed read is swept and the composite is
	// a whole build of now (Generated hidden), the longer wait's promise.
	v := w.reviewTab()
	w.switchTo(s.h, w.whereIs(v), v)
	if !w.reviewShown() {
		t.Fatal("premise: review not shown again")
	}
	s.until("landed read swept once the review is shown", func() bool {
		return !w.codeBuilding() && !w.rv.code.dirty && len(w.rv.code.bufs.sweepAfter) == 0 &&
			w.rv.code.doc == w.rv.shown && w.ReviewComposite().Doc == w.rv.shown
	})
	if _, words := hsSectionRow(t, w, reviewdoc.SectionGenerated); !strings.Contains(words, "hidden") {
		t.Errorf("review shown again: Generated row %q, want hidden", words)
	}
	ppoSettledIsWhole(t, w, s)
}

// TestZZRevPatchOptsFoldFileAfterUndoUnsavedDropsRows checks that folding a
// hidden-section file that is currently shown for an unsaved edit, right after
// undoing that edit before the next Frame()/poll(), never passes Unsaved=nil
// to Source.FoldFile and drops the file's rows while the section head still
// reports "1 shown".
func TestZZRevPatchOptsFoldFileAfterUndoUnsavedDropsRows(t *testing.T) {
	l, s := hstRig(t)
	w := l.W
	if err := w.Open(s.h, "gen/g.go", nil); err != nil {
		t.Fatal(err)
	}
	s.until("gen/g.go tab open", func() bool { return w.tabs["gen/g.go"] != nil })
	ppoSettle(t, w, s)
	if !w.rv.hide.Has(reviewdoc.SectionGenerated) {
		t.Fatal("premise: Generated should be hidden")
	}

	// Make an unsaved edit in gen/g.go and settle so gen/g.go is shown under
	// hidden Generated (1 shown, 2 files total).
	tb := w.tabs["gen/g.go"]
	origText := tb.doc.Buf.Snapshot().Text().String()
	bs := tb.doc.Buf.Snapshot()
	at := strings.Index(origText, "return 2")
	cs, err := change.New(bs.Text().Len(), change.Replace{Start: at, End: at + len("return 2"), Text: "return 9"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tb.doc.Buf.Apply(buffer.Tx{Actor: view.Human, Base: bs.Rev(), Changes: cs}); err != nil {
		t.Fatal(err)
	}
	s.until("gen/g.go shown for unsaved edit", func() bool {
		if w.codeBuilding() {
			return false
		}
		_, ok := w.ReviewComposite().Head(hstItems(w, "gen/g.go")[0].Content)
		return ok && w.ReviewComposite().ShownFiles(reviewdoc.SectionGenerated) == 1
	})
	for range 2 {
		s.frame()
	}

	// Find gen/g.go's painted file head ID (for ActFoldFile).
	var fileHeadID view.ItemID
	snap := w.ReviewComposite()
	for i := 0; i < snap.Len(); i++ {
		it := snap.Item(i)
		if it.Head != nil && it.Head.Kind == view.HeadFile {
			if st := snap.ItemOf(it.ID); st != nil && st.Header.Title == "gen/g.go" {
				fileHeadID = it.ID
				break
			}
		}
	}
	if fileHeadID == 0 {
		t.Fatal("premise: no file head for unsaved gen/g.go")
	}

	// Undo the edit in gen/g.go (restoring saved rev so Modified() becomes false)
	// before the next Frame()/poll() runs.
	if _, err := tb.doc.Hist.Undo(view.Human); err != nil {
		t.Fatalf("premise: undo failed: %v", err)
	}
	if tb.doc.Modified() {
		t.Fatal("premise: gen/g.go still modified after undo")
	}
	if w.codeBuilding() {
		t.Fatal("premise: build already running before Frame")
	}

	// Click the file-fold chevron on gen/g.go before Frame()/poll() runs:
	// remakeFile calls Source.FoldFile(w.codeOptions(), "gen/g.go") with
	// Hide=Generated and Unsaved=nil, dropping gen/g.go completely (no folded
	// file head at all) while Generated's section head still says "1 shown".
	w.codeAction(s.h, fileHeadID, reviewcomp.ActFoldFile)

	cur := w.ReviewComposite()
	_, hasFolded := cur.FoldedHead(hstItems(w, "gen/g.go")[0].Content)
	_, hasOpen := cur.Head(hstItems(w, "gen/g.go")[0].Content)
	shownFiles := cur.ShownFiles(reviewdoc.SectionGenerated)
	if !hasFolded && !hasOpen && shownFiles > 0 {
		_, secWords := hsSectionRow(t, w, reviewdoc.SectionGenerated)
		t.Errorf("FoldFile after undoing unsaved edit dropped all rows of gen/g.go (folded=%v open=%v) while section head still says ShownFiles=%d (%q)",
			hasFolded, hasOpen, shownFiles, secWords)
	}
}
