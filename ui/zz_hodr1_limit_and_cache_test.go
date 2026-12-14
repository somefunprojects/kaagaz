package ui

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/review/reviewdoc"
)

// TestZZHodr1FoldedUnsavedCountsDuringBuild (restated from
// TestZZHodr1WrittenLimitFalseDoneShape after the front's 2026-12-13 ruling
// keeping both cur.DriftedItems() and w.changedFoldedList() in lapsedShown
// during a sliced reload): for every frame of a sliced reload build
// (cur.Doc.Ledger != w.rv.shown.Ledger), a ticked folded-file or hidden-section
// item whose open tab holds unsaved edits MUST count lapsed in the head and
// w.progressNow().Done() MUST remain false (never a false Done).
func TestZZHodr1FoldedUnsavedCountsDuringBuild(t *testing.T) {
	filler := func(tag string) string {
		var b strings.Builder
		for i := range 30 {
			fmt.Fprintf(&b, "// %s filler %d\n", tag, i)
		}
		return b.String()
	}
	aBody := func(v string) string {
		var b strings.Builder
		b.WriteString("package a\n\n")
		for i := range 15 {
			fmt.Fprintf(&b, "func a%d() int {\n\treturn %s\n}\n\n", i, v)
		}
		return b.String()
	}

	bBase := "package b\n\nfunc b0() int {\n\treturn 1\n}\n\n" + filler("b")
	bV2 := "package b\n\nfunc b0() int {\n\treturn 2\n}\n\n" + filler("b")
	cBase := "package c\n\nfunc c0() int {\n\treturn 1\n}\n"
	cV2 := "package c\n\nfunc c0() int {\n\treturn 2\n}\n"
	gBase := hstGen + "func g0() int {\n\treturn 1\n}\n\n" + filler("g")
	gV2 := hstGen + "func g0() int {\n\treturn 2\n}\n\n" + filler("g")

	for _, kind := range []string{"folded_file", "hidden_section"} {
		t.Run(kind, func(t *testing.T) {
			dir := t.TempDir()
			root := filepath.Join(dir, "ws")
			if _, err := NewScratchWorkspace(root, map[string]string{
				"open.txt": "open\n",
				"a/a.go":   aBody("1"),
				"b/b.go":   bBase,
				"c/c.go":   cBase,
				"gen/g.go": gBase,
			}); err != nil {
				t.Fatal(err)
			}
			fcWrite(t, root, "a/a.go", aBody("2"))
			fcWrite(t, root, "b/b.go", bV2)
			fcWrite(t, root, "c/c.go", cV2)
			fcWrite(t, root, "gen/g.go", gV2)

			l, err := OpenLoop(LoopOptions{
				Root: root, Base: "HEAD", StateDir: filepath.Join(dir, "state"), Open: "b/b.go",
				Font: testFont(), ManualAgent: true, Strict: true,
			})
			if err != nil {
				t.Fatal(err)
			}
			defer l.Close()
			w := l.W
			s := newSurface(t, w)
			s.until("loaded", func() bool {
				return !w.Busy() && !w.rv.loading && !w.codeBuilding() && w.rv.shown != nil && w.rv.code.doc == w.rv.shown && w.tabs["b/b.go"] != nil
			})
			if err := w.Open(s.h, "gen/g.go", nil); err != nil {
				t.Fatal(err)
			}
			s.until("gen/g.go tab open", func() bool { return w.tabs["gen/g.go"] != nil })

			// Tick all items of a/a.go, b/b.go, gen/g.go (leaving c/c.go unticked; c/c.go
			// will revert to HEAD in L2 so every item of L2 is ticked).
			var c tickCount
			all := append(hstItems(w, "a/a.go"), hstItems(w, "b/b.go")...)
			all = append(all, hstItems(w, "gen/g.go")...)
			if err := w.tickSome(all, true, &c); err != nil {
				t.Fatal(err)
			}
			hstSettle(w, s)

			if kind == "folded_file" {
				ffFold(t, w, s, "b/b.go", true)
				dsd1EditTab(t, w, "b/b.go", "return 2", "return 999")
				s.frame()
				if before := w.progressNow(); before.LapsedItems != 1 || before.Done() {
					t.Fatalf("premise: before reload expected LapsedItems=1 Done=false, got %+v", before)
				}
			} else {
				if !w.rv.hide.Has(reviewdoc.SectionGenerated) {
					t.Fatal("premise: SectionGenerated not hidden")
				}
			}

			// Revert c/c.go to HEAD so L2 has only a/a.go, b/b.go, gen/g.go (all ticked ->
			// shown.Progress().Done() == true) while the folded/hidden tab holds unsaved edits.
			oldDoc := w.rv.shown
			fcWrite(t, root, "c/c.go", cBase)

			prev := codeStep
			codeStep = 0 // the build is held until the load has landed: it cannot end before the test looks
			defer func() { codeStep = prev }()

			loadsBefore := w.ReviewLoads()
			w.Run(s.h, CmdReviewReload)
			s.until("L2 landed in w.rv.shown while sliced build is in flight", func() bool {
				w.poll(s.h)
				return w.ReviewLoads() > loadsBefore && !w.rv.loading && w.rv.shown != nil && w.rv.shown != oldDoc && w.rv.shown.Ledger != oldDoc.Ledger
			})
			codeStep = 20
			if !w.codeBuilding() || w.ReviewComposite().Doc.Ledger == w.rv.shown.Ledger {
				t.Fatal("premise: expected sliced reload build in flight")
			}
			if !w.rv.shown.Progress().Done() {
				t.Fatalf("premise: expected L2 shown.Progress().Done()==true, got %+v", w.rv.shown.Progress())
			}
			if kind == "hidden_section" {
				// Edit gen/g.go while L2's sliced build is in flight and cur (L1) still hides
				// SectionGenerated (editing before reload would un-hide gen/g.go via unsavedHidden
				// and bind a live excerpt in L1).
				dsd1EditTab(t, w, "gen/g.go", "return 2", "return 999")
			}

			buildFrames := 0
			for f := 0; f < 400; f++ {
				cur := w.ReviewComposite()
				sameLedger := cur.Doc != nil && cur.Doc.Ledger == w.rv.shown.Ledger
				p := w.progressNow()
				if p.Done() || p.LapsedItems != 1 {
					cov, _ := w.coverage()
					t.Errorf("%s frame %d (sameLedger=%v): expected Done=false LapsedItems=1 over unsaved edits, got Done=%v LapsedItems=%d Lapsed=%d Reviewed=%d Total=%d cov=%q",
						kind, f, sameLedger, p.Done(), p.LapsedItems, p.Lapsed, p.Reviewed, p.Total, cov)
				}
				if !sameLedger {
					buildFrames++
				} else {
					break
				}
				if !w.codeBuilding() {
					t.Fatalf("build stopped without matching ledger on frame %d", f)
				}
				s.frame()
			}
			if buildFrames == 0 {
				t.Fatal("premise: observed 0 mismatch frames")
			}
		})
	}
}

// TestZZHodr1ChangedFoldedCacheAcrossLoads checks that a changedFolded cache
// entry populated against the old load L1 does not leak into the head after L2's
// snapshot commits, even when the old load's cache was warmed both before L2
// landed and during L2's sliced build.
func TestZZHodr1ChangedFoldedCacheAcrossLoads(t *testing.T) {
	filler := func(tag string) string {
		var b strings.Builder
		for i := range 30 {
			fmt.Fprintf(&b, "// %s filler %d\n", tag, i)
		}
		return b.String()
	}
	aBody := func(v string) string {
		var b strings.Builder
		b.WriteString("package a\n\n")
		for i := range 15 {
			fmt.Fprintf(&b, "func a%d() int {\n\treturn %s\n}\n\n", i, v)
		}
		return b.String()
	}

	bBase := "package b\n\nfunc b0() int {\n\treturn 1\n}\n\n" + filler("b")
	bV2 := "package b\n\nfunc b0() int {\n\treturn 2\n}\n\n" + filler("b")
	cBase := "package c\n\nfunc c0() int {\n\treturn 1\n}\n"
	cV2 := "package c\n\nfunc c0() int {\n\treturn 2\n}\n"

	dir := t.TempDir()
	root := filepath.Join(dir, "ws")
	if _, err := NewScratchWorkspace(root, map[string]string{
		"open.txt": "open\n",
		"a/a.go":   aBody("1"),
		"b/b.go":   bBase,
		"c/c.go":   cBase,
	}); err != nil {
		t.Fatal(err)
	}
	fcWrite(t, root, "a/a.go", aBody("2"))
	fcWrite(t, root, "b/b.go", bV2)
	fcWrite(t, root, "c/c.go", cV2)

	l, err := OpenLoop(LoopOptions{
		Root: root, Base: "HEAD", StateDir: filepath.Join(dir, "state"), Open: "b/b.go",
		Font: testFont(), ManualAgent: true, Strict: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	w := l.W
	s := newSurface(t, w)
	s.until("loaded", func() bool {
		return !w.Busy() && !w.rv.loading && !w.codeBuilding() && w.rv.shown != nil && w.rv.code.doc == w.rv.shown && w.tabs["b/b.go"] != nil
	})

	// Tick b0 and fold b/b.go.
	var c tickCount
	if err := w.tickSome(hstItems(w, "b/b.go"), true, &c); err != nil {
		t.Fatal(err)
	}
	hstSettle(w, s)
	ffFold(t, w, s, "b/b.go", true)

	// Add a sibling function b1 to b/b.go and merge it into the open tab:
	// b0 stays Reviewed in L2, tab matches L2, tab differs from L1.
	bV3 := bV2 + "\nfunc b1() int {\n\treturn 3\n}\n"
	oldDoc := w.rv.shown
	_, release := p10finHoldReloads(t)
	dsd1MergeWrite(t, w, "b/b.go", bV3)
	// c/c.go's tab is open too: the test waits for it to take the write, as for
	// b/b.go. A bare write left the tab to notice it whenever its own look ran;
	// under load that was after the commit, the tab was then unsure (a change
	// on disk waiting) and its item listed changed for longer than the frames
	// counted below (red twice on 2026-12-14, "remaining=1", the item c0).
	dsd1MergeWrite(t, w, "c/c.go", "package c\n\nfunc c0() int {\n\treturn 3\n}\n")
	// Warm the changedFolded cache on L1 BEFORE reload lands: b0 is now cached as changed on L1.
	cfL1 := w.changedFoldedList()
	if len(cfL1) == 0 {
		t.Fatal("premise: expected L1 changedFoldedList non-empty after b/b.go changed")
	}
	release()

	prev := codeStep
	codeStep = 0 // the build is held until the load has landed: it cannot end before the test looks
	defer func() { codeStep = prev }()

	loadsBefore := w.ReviewLoads()
	w.Run(s.h, CmdReviewReload)
	s.until("L2 landed while sliced build is in flight", func() bool {
		w.poll(s.h)
		return w.ReviewLoads() > loadsBefore && !w.rv.loading && w.rv.shown != nil && w.rv.shown != oldDoc && w.rv.shown.Ledger != oldDoc.Ledger
	})
	codeStep = 20
	if !w.codeBuilding() {
		t.Fatal("premise: expected sliced reload build")
	}

	// During the mismatch, reviewcomp (painted L1) still warms/reads changedFoldedList
	// via sectionNow/fileNow, returning L1's cached list. The head must NOT leak it.
	if len(w.changedFoldedList()) == 0 {
		t.Fatal("premise: expected L1 changedFoldedList still non-empty during mismatch")
	}
	sp := w.rv.shown.Progress()
	for f := 0; f < 400; f++ {
		cur := w.ReviewComposite()
		p := w.progressNow()
		if p.Reviewed < 0 || p.LapsedItems > sp.LapsedItems {
			t.Errorf("frame %d: stale L1 changedFolded leaked into head: progressNow=%+v shown=%+v", f, p, sp)
		}
		if cur.Doc != nil && cur.Doc.Ledger == w.rv.shown.Ledger {
			// After commit, step frames until changedFoldedList empties (at most 10 frames;
			// the workspace may still be finishing async tab hashing on the commit frame).
			const settleBound = 10
			extra := 0
			for extra < settleBound && len(w.changedFoldedList()) != 0 {
				s.frame()
				extra++
				p2 := w.progressNow()
				if p2.Reviewed < 0 || p2.LapsedItems > sp.LapsedItems {
					t.Errorf("frame %d+%d (post-commit): stale changedFolded leaked into head: progressNow=%+v shown=%+v", f, extra, p2, sp)
				}
			}
			t.Logf("CACHE commit at frame %d: changedFoldedList cleared in %d post-commit frames (remaining=%d)", f, extra, len(w.changedFoldedList()))
			if cfL2 := w.changedFoldedList(); len(cfL2) != 0 {
				t.Errorf("frame %d+%d (committed): changedFoldedList still non-empty after %d post-commit frames: %v", f, extra, settleBound, cfL2)
			}
			break
		}
		s.frame()
	}
}
