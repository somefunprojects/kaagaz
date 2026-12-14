package ui

import (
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

// Attack 3.1 (BIG): Show Generated mid-build, then press Generated's box
// while the show build is in flight. Because the painted snapshot still hides
// gen/g.go while o.Hide no longer hides Generated, Source.Patch refuses and
// cur.Doc stays on the pre-tick doc while w.rv.shown advances to the all-ticked
// doc (same load, NOT a reload). If gen/g.go's open tab then gains unsaved
// edits or merges a clean disk write while the show build is still in flight,
// w.progressNow() reads w.rv.shown.Progress() (all reviewed -> Done true) and
// cur.ReviewedDrifted() (checks cur.Doc where gen/g.go is still Open -> 0),
// so progressNow().Done() stands TRUE over a changed tab of a no-Head item.
func TestZZHtnh1ShowMidBuildSectionBoxThenTabChangesFalseDone(t *testing.T) {
	for _, mode := range []string{"unsaved_edit", "clean_merged_write"} {
		t.Run(mode, func(t *testing.T) {
			l, s := hstRig(t)
			w := l.W
			if err := w.Open(s.h, "gen/g.go", nil); err != nil {
				t.Fatal(err)
			}
			s.until("gen/g.go tab open", func() bool { return w.tabs["gen/g.go"] != nil })
			hstTickA(w, s)

			g := hstItems(w, "gen/g.go")
			if len(g) != 2 {
				t.Fatalf("premise: expected 2 items in gen/g.go, got %d", len(g))
			}

			// Slice the Show Generated rebuild so it stays in flight across frames.
			prevStep := codeStep
			codeStep = 50
			defer func() { codeStep = prevStep }()

			w.hideSection(reviewdoc.SectionGenerated, false)
			if !w.codeBuilding() {
				t.Fatal("premise: showing Generated finished in one slice")
			}

			// Press Generated's box mid-build while gen/g.go is still clean.
			secID, _ := hsSectionRow(t, w, reviewdoc.SectionGenerated)
			w.codeAction(s.h, secID, reviewcomp.ActMarkLane+strconv.Itoa(int(reviewdoc.SectionGenerated)))

			// Verify all items are now Reviewed in w.rv.shown, while the painted snapshot
			// still hides gen/g.go (no Head) and the show build is still in flight.
			if !w.rv.shown.Progress().Done() {
				t.Fatalf("premise: pressing Generated box mid-build did not tick all items (open=%v msg=%q)", hstOpen(w), w.Message())
			}
			if !w.codeBuilding() {
				t.Fatal("premise: show build already finished")
			}
			if _, shown := w.ReviewComposite().Head(g[0].Content); shown {
				t.Fatal("premise: painted snapshot already shows gen/g.go Head")
			}

			if mode == "unsaved_edit" {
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
			} else {
				_, release := p10finHoldReloads(t)
				defer release()
				nhMergeWrite(t, w, hstGen+"func g0() int {\n\treturn 77\n}\n\nfunc g1() int {\n\treturn 77\n}\n")
			}

			// Still mid-build, gen/g.go still has no Head in the painted snapshot,
			// same load (no reload), yet gen/g.go's open tab differs from what the load read.
			if _, shown := w.ReviewComposite().Head(g[0].Content); shown {
				t.Fatal("premise: painted snapshot now has Head for gen/g.go")
			}
			if w.ReviewComposite().Doc.Ledger != w.rv.shown.Ledger {
				t.Fatal("premise: expected same load (not a reload)")
			}

			if p := w.progressNow(); p.Done() {
				cov, _ := w.coverage()
				t.Errorf("FALSE DONE: progressNow().Done() is true over %s in no-Head gen/g.go during show mid-build (Lapsed=%d ReviewedDrifted=%d coverage=%q)",
					mode, p.Lapsed, w.ReviewComposite().ReviewedDrifted(), cov)
			}
		})
	}
}

// Attack 3.3: a file in a hidden section with one Kept item (shown, has Head)
// and one hidden item (no Head). A change in the hidden item's lines must lapse
// the hidden item, open the section box, flip the file head box, and make Done false.
func TestZZHtnh1KeptAndHiddenInSameFile(t *testing.T) {
	dir := t.TempDir()
	root := filepath.Join(dir, "ws")
	// g0 gains //nolint:all in the diff -> Kept(g0) == true; g1 has no suspicion -> hidden.
	gBase := hstGen + "func g0() int {\n\treturn 1\n}\n\nfunc g1() int {\n\treturn 1\n}\n"
	gMod := hstGen + "//nolint:all\nfunc g0() int {\n\treturn 2\n}\n\nfunc g1() int {\n\treturn 2\n}\n"
	if _, err := NewScratchWorkspace(root, map[string]string{
		"open.txt": "open\n",
		"gen/g.go": gBase,
		"gen/h.go": hstGen + "func h0() int {\n\treturn 1\n}\n",
		"a/a.go":   "package a\n\nfunc a0() int {\n\treturn 1\n}\n",
	}); err != nil {
		t.Fatal(err)
	}
	fcWrite(t, root, "gen/g.go", gMod)
	fcWrite(t, root, "gen/h.go", hstGen+"func h0() int {\n\treturn 2\n}\n")
	fcWrite(t, root, "a/a.go", "package a\n\nfunc a0() int {\n\treturn 2\n}\n")

	l, err := OpenLoop(LoopOptions{Root: root, Base: "HEAD", StateDir: filepath.Join(dir, "state"), Open: "gen/g.go",
		Font: testFont(), ManualAgent: true, Strict: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	w := l.W
	s := newSurface(t, w)
	s.until("loaded", func() bool {
		return !w.Busy() && !w.rv.loading && !w.codeBuilding() && w.rv.shown != nil && w.rv.code.doc == w.rv.shown && w.tabs["gen/g.go"] != nil
	})
	if !w.rv.hide.Has(reviewdoc.SectionGenerated) {
		t.Fatal("premise: Generated not hidden")
	}

	g := hstItems(w, "gen/g.go")
	if len(g) != 2 {
		t.Fatalf("premise: expected 2 items in gen/g.go, got %d", len(g))
	}
	var keptIt, hidIt *reviewdoc.Item
	for _, it := range g {
		if reviewcomp.Kept(it) {
			keptIt = it
		} else {
			hidIt = it
		}
	}
	if keptIt == nil || hidIt == nil {
		t.Fatalf("premise: want 1 Kept + 1 hidden item in gen/g.go (kept=%v hid=%v)", keptIt != nil, hidIt != nil)
	}
	if _, shown := w.ReviewComposite().Head(keptIt.Content); !shown {
		t.Fatal("premise: Kept item has no Head")
	}
	if _, shown := w.ReviewComposite().Head(hidIt.Content); shown {
		t.Fatal("premise: hidden item unexpectedly has Head")
	}

	// Tick a/a.go and Generated (both Kept g0 and hidden g1 + h0).
	hstTickA(w, s)
	hstPress(t, w, s, false)
	if !w.progressNow().Done() {
		t.Fatalf("premise: not Done (open=%v)", hstOpen(w))
	}

	// Hold reloads and merge a disk write touching ONLY g1's lines (g0 unchanged).
	_, release := p10finHoldReloads(t)
	defer release()
	nhMergeWrite(t, w, hstGen+"//nolint:all\nfunc g0() int {\n\treturn 2\n}\n\nfunc g1() int {\n\treturn 555\n}\n")
	for range 2 {
		s.frame()
	}

	if w.ReviewComposite().Drifted(keptIt.Content) {
		t.Fatal("premise: g0 drifted though only g1 changed")
	}
	if !w.changedFolded()[hidIt.Content] {
		t.Errorf("changedFolded missed hidden g1 after disk write to g1")
	}
	if n := w.ReviewComposite().ReviewedDrifted(); n != 1 {
		t.Errorf("ReviewedDrifted = %d, want 1 (only hidden g1)", n)
	}
	if w.progressNow().Done() {
		t.Errorf("FALSE DONE: Done true over changed hidden g1 beside Kept g0")
	}
	if box := sectionBoxOf(t, w, reviewdoc.SectionGenerated); box == view.MarkDone {
		t.Errorf("FALSE MarkDone: Generated box MarkDone over changed hidden g1 beside Kept g0")
	}

	// Untick Kept g0 via markItem; verify g0 (whose own live lines did not drift)
	// can be unticked and re-ticked cleanly.
	keptNow, _ := w.rv.shown.Item(keptIt.Content)
	w.markItem(keptNow)
	hstSettle(w, s)
	if nhState(w, keptIt.Content) == reviewdoc.Reviewed {
		t.Fatal("premise: untick of Kept g0 failed")
	}
	keptNow, _ = w.rv.shown.Item(keptIt.Content)
	w.markItem(keptNow)
	hstSettle(w, s)
	if nhState(w, keptIt.Content) != reviewdoc.Reviewed {
		t.Errorf("Kept g0 refused tick though its own live lines did not drift (msg=%q)", w.Message())
	}
}

// Attack 3.4: FoldFile of a file in a hidden section, then show Generated
// (mid-build and after build), then unfold the file: changed clean tab must
// keep Done false and box open throughout.
func TestZZHtnh1FoldFileInHiddenSectionThenShow(t *testing.T) {
	l, s := hstRig(t)
	w := l.W
	if err := w.Open(s.h, "gen/g.go", nil); err != nil {
		t.Fatal(err)
	}
	s.until("gen/g.go tab open", func() bool { return w.tabs["gen/g.go"] != nil })

	// Fold gen/g.go while Generated is hidden.
	w.foldFile(true, "gen/g.go")
	hstSettle(w, s)
	if !w.fileFoldedNow("gen/g.go") {
		t.Fatal("premise: gen/g.go not folded")
	}
	hstTickA(w, s)
	hstPress(t, w, s, false)
	if !w.progressNow().Done() {
		t.Fatalf("premise: not Done after ticking hidden folded gen/g.go")
	}

	_, release := p10finHoldReloads(t)
	defer release()
	nhMergeWrite(t, w, hstGen+"func g0() int {\n\treturn 33\n}\n\nfunc g1() int {\n\treturn 33\n}\n")
	for range 2 {
		s.frame()
	}

	checkLapsed := func(where string) {
		t.Helper()
		if w.progressNow().Done() {
			t.Errorf("%s: FALSE DONE over changed gen/g.go", where)
		}
		if box := sectionBoxOf(t, w, reviewdoc.SectionGenerated); box == view.MarkDone {
			t.Errorf("%s: FALSE MarkDone over changed gen/g.go", where)
		}
		if n := w.ReviewComposite().ReviewedDrifted(); n != 2 {
			t.Errorf("%s: ReviewedDrifted = %d, want 2", where, n)
		}
	}

	checkLapsed("hidden+folded")

	// Show Generated with sliced build: check mid-build and after build lands.
	prevStep := codeStep
	codeStep = 50
	w.hideSection(reviewdoc.SectionGenerated, false)
	if w.codeBuilding() {
		checkLapsed("show mid-build")
	}
	codeStep = prevStep
	hstSettle(w, s)
	if !w.fileFoldedNow("gen/g.go") {
		t.Fatal("premise: gen/g.go unfolded by showing Generated")
	}
	checkLapsed("shown+folded")

	// Unfold gen/g.go (cv.opened stamp) while reload is still held.
	w.foldFile(false, "gen/g.go")
	hstSettle(w, s)
	checkLapsed("shown+opened-from-fold")
}

// Attack 3.5: PatchReload while Generated is hidden must keep hidden items
// checked against their open tabs.
func TestZZHtnh1PatchReloadWhileHidden(t *testing.T) {
	l, s := hstRig(t)
	w := l.W
	if err := w.Open(s.h, "gen/g.go", nil); err != nil {
		t.Fatal(err)
	}
	s.until("gen/g.go tab open", func() bool { return w.tabs["gen/g.go"] != nil })
	hstTickA(w, s)
	hstPress(t, w, s, false)
	if !w.progressNow().Done() {
		t.Fatalf("premise: not Done before reload")
	}
	beforeLedger := w.rv.shown.Ledger

	// Change a/a.go on disk so a reload runs and PatchReload patches the composite
	// while Generated stays hidden and gen/g.go stays ticked.
	const aNew = "package a\n\nfunc a0() int {\n\treturn 3\n}\n"
	fcWrite(t, w.cfg.Root, "a/a.go", aNew)
	w.loadReview()
	s.until("reloaded", func() bool {
		return !w.rv.loading && !w.codeBuilding() && w.rv.shown != nil && w.rv.shown.Ledger != beforeLedger &&
			w.ReviewComposite().Doc == w.rv.shown
	})
	if why := w.rv.code.src.Refusal(); why != "" {
		t.Fatalf("premise: expected PatchReload to succeed, refused: %s", why)
	}
	for range 2 {
		s.frame()
	}
	aTabSure := func() bool {
		tb := w.tabs["a/a.go"]
		if tb == nil || tb.doc == nil {
			return false
		}
		text, _, mod, _, sure := tb.doc.StampSure()
		return sure && !mod && text.Text().String() == aNew
	}
	s.until("a/a.go tab sure for new bytes", func() bool {
		return aTabSure() && !w.Busy() && !w.rv.loading && !w.codeBuilding() && w.ReviewComposite().Doc == w.rv.shown
	})
	// Re-tick a/a.go so everything is Done again after the PatchReload.
	hstTickA(w, s)
	if !w.progressNow().Done() {
		t.Fatalf("premise: not Done after PatchReload + re-tick a/a.go (open=%v)", hstOpen(w))
	}
	if _, shown := w.ReviewComposite().Head(hstItems(w, "gen/g.go")[0].Content); shown {
		t.Fatal("premise: gen/g.go not hidden after PatchReload")
	}

	_, release := p10finHoldReloads(t)
	defer release()
	nhMergeWrite(t, w, hstGen+"func g0() int {\n\treturn 88\n}\n\nfunc g1() int {\n\treturn 88\n}\n")
	for range 2 {
		s.frame()
	}
	s.until("a/a.go tab sure before count", aTabSure)

	if w.progressNow().Done() {
		t.Errorf("FALSE DONE after PatchReload while hidden over changed gen/g.go")
	}
	if box := sectionBoxOf(t, w, reviewdoc.SectionGenerated); box == view.MarkDone {
		t.Errorf("FALSE MarkDone after PatchReload while hidden over changed gen/g.go")
	}
	if n := w.ReviewComposite().ReviewedDrifted(); n != 2 {
		t.Errorf("ReviewedDrifted = %d, want 2 after PatchReload while hidden", n)
	}
}

// Attack 3.2: Hide Generated mid-build from Hide == 0, then mark an item in Code
// (Patch succeeds while gen/g.go still has rows in the patched snapshot) and also
// test hide mid-build where gen/g.go is changed after its rows are dropped.
func TestZZHtnh1HideMidBuildMarkInCodeThenTabChanges(t *testing.T) {
	l, s := hstRig(t)
	w := l.W
	w.hideSection(reviewdoc.SectionGenerated, false)
	w.hideSection(reviewdoc.SectionBinary, false)
	s.until("all shown", func() bool {
		return !w.codeBuilding() && w.rv.hide == 0 && w.ReviewComposite().Doc == w.rv.shown
	})
	if err := w.Open(s.h, "gen/g.go", nil); err != nil {
		t.Fatal(err)
	}
	s.until("gen/g.go open", func() bool { return w.tabs["gen/g.go"] != nil })
	hstPress(t, w, s, false) // tick Generated while shown
	a := hstItems(w, "a/a.go")

	prevStep := codeStep
	codeStep = 50
	defer func() { codeStep = prevStep }()

	w.hideSection(reviewdoc.SectionGenerated, true)
	if !w.codeBuilding() {
		t.Fatal("premise: hide build finished in one slice")
	}
	// Mark a0 mid-build: Patch succeeds, updating cur.Doc to all-Reviewed while hide build runs.
	w.markItem(a[0])
	if !w.progressNow().Done() {
		t.Fatalf("premise: not Done after marking a0 mid-build")
	}

	_, release := p10finHoldReloads(t)
	defer release()
	nhMergeWrite(t, w, hstGen+"func g0() int {\n\treturn 61\n}\n\nfunc g1() int {\n\treturn 61\n}\n")

	if w.progressNow().Done() {
		t.Errorf("FALSE DONE after hide mid-build + mark a0 + merged write in gen/g.go")
	}
	if box := sectionBoxOf(t, w, reviewdoc.SectionGenerated); box == view.MarkDone {
		t.Errorf("FALSE MarkDone after hide mid-build + mark a0 + merged write in gen/g.go")
	}
}
