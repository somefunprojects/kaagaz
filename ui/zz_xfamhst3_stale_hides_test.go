package ui

import (
	"crypto/sha256"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/ui/reviewcomp"
	"github.com/somefunprojects/kaagaz/view"
)

// TestZZXfamHst3HideMidBuildPatchStaleHidesFalseTick checks that hiding a
// section while no section was hidden (cur.HidesItems() == false) and marking
// an item mid sliced build never leaves a snapshot that dropped hidden items
// with a stale HidesItems() == false.
//
// In beginCode, cv.hide is updated to w.rv.hide when the sliced build starts.
// While that build is in flight, a mark sees cv.hide == w.rv.hide (same == true)
// and calls patchCode -> Source.Patch with the new o.Hide on cur (built with
// Hide == 0). Source.Patch does not reject a mismatched o.Hide: it rebuilds the
// marked segment with o.Hide, drops gen/g.go's rows (Head == false, Drifted ==
// false), and splice copies ns.hides = cur.hides (false). computeChangedFolded
// then sees foldedAny == false and skips gen/g.go: ReviewedDrifted() is 0 for
// ticked g0 over unsaved edits, and pressing Generated's box false-ticks g1
// over unsaved edits and sets Done true.
func TestZZXfamHst3HideMidBuildPatchStaleHidesFalseTick(t *testing.T) {
	l, s := hstRig(t)
	w := l.W

	// Show every section so the painted composite has Hide == 0 (HidesItems == false).
	w.hideSection(reviewdoc.SectionGenerated, false)
	w.hideSection(reviewdoc.SectionBinary, false)
	s.until("all sections shown", func() bool {
		return !w.codeBuilding() && w.rv.hide == 0 && w.ReviewComposite().Doc == w.rv.shown
	})
	for range 2 {
		s.frame()
	}
	if w.rv.hide != 0 || w.ReviewComposite().Doc != w.rv.shown {
		t.Fatal("premise: rv.hide == 0 and the composite is painted")
	}

	if err := w.Open(s.h, "gen/g.go", nil); err != nil {
		t.Fatal(err)
	}
	s.until("gen/g.go tab open", func() bool { return w.tabs["gen/g.go"] != nil })

	// Tick a/a.go and gen/h.go; leave gen/g.go's two items (g0, g1) open.
	hstTickA(w, s)
	w.markMany(hstItems(w, "gen/h.go"), "h")
	hstSettle(w, s)

	gItems := hstItems(w, "gen/g.go")
	if len(gItems) != 2 {
		t.Fatalf("premise: expected 2 items in gen/g.go, got %d", len(gItems))
	}
	// Tick g0 before the hide (restated: a tick during the hide's build now
	// waits for it, and every tick after it is refused till the build lands,
	// reading(); so the box below reaches tickPlan only with g0 ticked first).
	w.markItem(gItems[0])
	hstSettle(w, s)

	// Keep the full rebuild sliced (>1 frame) while a single-file Patch fits
	// inside PatchBudget = codeStep (as happens naturally on larger reviews).
	prevStep := codeStep
	codeStep = 150
	defer func() { codeStep = prevStep }()

	w.hideSection(reviewdoc.SectionGenerated, true)
	if !w.codeBuilding() {
		t.Fatal("premise: hideSection finished in one slice")
	}

	// Paint one frame while the rebuild is in flight: the painted snapshot
	// is the one built with Generated shown (the stale hide).
	s.frame()
	if !w.codeBuilding() {
		t.Fatal("premise: the hide's build ended")
	}

	// Make an unsaved edit inside both g0 and g1's bodies.
	tb := w.tabs["gen/g.go"]
	bs := tb.doc.Buf.Snapshot()
	edited := strings.ReplaceAll(bs.Text().String(), "return 2", "return 999")
	cs, err := change.New(bs.Text().Len(), change.Replace{Start: 0, End: bs.Text().Len(), Text: edited})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tb.doc.Buf.Apply(buffer.Tx{Actor: view.Human, Base: bs.Rev(), Changes: cs}); err != nil {
		t.Fatal(err)
	}
	if !tb.doc.Modified() {
		t.Fatal("premise: gen/g.go not modified")
	}

	// Restated: the painted snapshot's own ReviewedDrifted is not asked; it
	// was non-zero only while a faulty patch dropped gen/g.go from it. The
	// head (progressNow) is what says g0 lapsed.
	if p := w.progressNow(); p.LapsedItems == 0 {
		t.Errorf("FALSE CLEAN: progressNow lapses nothing over unsaved edits in ticked g0 (hide=%v, %+v)", w.rv.hide, p)
	}

	secID, _ := hsSectionRow(t, w, reviewdoc.SectionGenerated)
	if !w.codeBuilding() || w.ReviewComposite().Doc != w.rv.shown {
		t.Fatalf("premise: the box would not reach tickPlan in the stale hide (building %v, painted doc is shown %v)",
			w.codeBuilding(), w.ReviewComposite().Doc == w.rv.shown)
	}
	w.codeAction(s.h, secID, reviewcomp.ActMarkLane+strconv.Itoa(int(reviewdoc.SectionGenerated)))
	if strings.Contains(w.Message(), "mark again after") {
		t.Fatalf("premise: the box bounced at reading(): %q", w.Message())
	}

	for _, it := range hstItems(w, "gen/g.go") {
		if it.Content == gItems[1].Content && it.State == reviewdoc.Reviewed {
			t.Errorf("FALSE TICK: ticking Generated mid-build ticked g1 over unsaved edits (msg=%q)", w.Message())
		}
	}
	if w.progressNow().Done() {
		t.Errorf("FALSE DONE: progressNow().Done() is true over unsaved edits in gen/g.go")
	}
}

// TestZZXfamHst3HideMidBuildPatchStaleHidesFalseDone checks the clean-tab
// half of the same mid-build Patch stale-hides fault: hiding Generated from
// Hide == 0 starts a sliced build; ticking Generated mid-build lets Patch drop
// gen/g.go's rows while keeping ns.hides == false. A disk write merged into
// clean open tab gen/g.go (reload held) then leaves progressNow().Done() true
// and the Generated section box MarkDone.
func TestZZXfamHst3HideMidBuildPatchStaleHidesFalseDone(t *testing.T) {
	l, s := hstRig(t)
	w := l.W

	w.hideSection(reviewdoc.SectionGenerated, false)
	w.hideSection(reviewdoc.SectionBinary, false)
	s.until("all sections shown", func() bool {
		return !w.codeBuilding() && w.rv.hide == 0 && w.ReviewComposite().Doc == w.rv.shown
	})
	for range 2 {
		s.frame()
	}
	if w.rv.hide != 0 || w.ReviewComposite().Doc != w.rv.shown {
		t.Fatal("premise: rv.hide == 0 and the composite is painted")
	}

	if err := w.Open(s.h, "gen/g.go", nil); err != nil {
		t.Fatal(err)
	}
	s.until("gen/g.go tab open", func() bool { return w.tabs["gen/g.go"] != nil })
	hstTickA(w, s)

	prevStep := codeStep
	codeStep = 150
	defer func() { codeStep = prevStep }()

	w.hideSection(reviewdoc.SectionGenerated, true)
	if !w.codeBuilding() {
		t.Fatal("premise: hideSection finished in one slice")
	}

	secID, _ := hsSectionRow(t, w, reviewdoc.SectionGenerated)
	w.codeAction(s.h, secID, reviewcomp.ActMarkLane+strconv.Itoa(int(reviewdoc.SectionGenerated)))

	_, release := p10finHoldReloads(t)
	defer release()

	tb := w.tabs["gen/g.go"]
	newText := hstGen + "func g0() int {\n\treturn 88\n}\n\nfunc g1() int {\n\treturn 88\n}\n"
	wantHash := sha256.Sum256([]byte(newText))
	if err := os.WriteFile(filepath.Join(w.cfg.Root, "gen", "g.go"), []byte(newText), 0o644); err != nil {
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

	if w.progressNow().Done() {
		t.Errorf("FALSE DONE: progressNow().Done() is true over changed clean tab gen/g.go (hide=%v ReviewedDrifted=%d)",
			w.rv.hide, w.ReviewComposite().ReviewedDrifted())
	}
	if box := sectionBoxOf(t, w, reviewdoc.SectionGenerated); box == view.MarkDone {
		t.Errorf("FALSE MarkDone: Generated box stayed MarkDone over changed clean tab gen/g.go (hide=%v)",
			w.rv.hide)
	}
}
