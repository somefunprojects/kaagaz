package ui

import (
	"fmt"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/ui/reviewcomp"
	"github.com/somefunprojects/kaagaz/view"
)

func dsd2AssertFrameInvariants(t *testing.T, w *Workspace, stepLabel string) {
	t.Helper()
	if w.rv.shown == nil {
		return
	}
	shown := w.rv.shown.Progress()
	p := w.progressNow()
	sum := w.Summary()
	cov, _ := w.coverage()
	counts, _ := w.coverageCounts()

	if p.Reviewed < 0 || p.Unreviewed < 0 || p.LapsedItems < 0 || p.Lapsed < 0 {
		t.Errorf("%s: negative count in progressNow: %+v (cov=%q counts=%q)", stepLabel, p, cov, counts)
	}
	open := p.Unreviewed + p.LapsedItems
	if open < 0 || p.Reviewed+open+p.Unmarkable != p.Total {
		t.Errorf("%s: counts do not sum to Total (%d): Reviewed=%d + Open=%d + Unmarkable=%d = %d (cov=%q)",
			stepLabel, p.Total, p.Reviewed, open, p.Unmarkable, p.Reviewed+open+p.Unmarkable, cov)
	}
	if sum.Reviewed != p.Reviewed || sum.Total != p.Total || sum.Lapsed != p.Lapsed {
		t.Errorf("%s: Summary %+v disagrees with progressNow %+v", stepLabel, sum, p)
	}
	if strings.Contains(cov, "-") || strings.Contains(counts, "-") {
		t.Errorf("%s: negative sign in header string: cov=%q counts=%q", stepLabel, cov, counts)
	}

	cur := w.ReviewComposite()
	if cur.Doc != nil && cur.Doc.Ledger != nil && cur.Doc.Ledger == w.rv.shown.Ledger {
		cf := w.changedFolded()
		trueLapsed := map[reviewdoc.ContentID]bool{}
		for _, it := range w.rv.shown.Items {
			if it == nil || it.State != reviewdoc.Reviewed {
				continue
			}
			if cur.Drifted(it.Content) || cf[it.Content] {
				trueLapsed[it.Content] = true
			}
		}
		wantLapsedItems := shown.LapsedItems + len(trueLapsed)
		wantReviewed := shown.Reviewed - len(trueLapsed)
		if p.LapsedItems != wantLapsedItems || p.Reviewed != wantReviewed {
			t.Errorf("%s: progressNow {Reviewed:%d LapsedItems:%d} != true {Reviewed:%d LapsedItems:%d} (trueSet=%d shown=%+v)",
				stepLabel, p.Reviewed, p.LapsedItems, wantReviewed, wantLapsedItems, len(trueLapsed), shown)
		}
	}
}

func dsd2WalkBuild(t *testing.T, w *Workspace, s *surface, label string, onFrame func(frame int)) {
	t.Helper()
	dsd2AssertFrameInvariants(t, w, label+" initial")
	for f := 0; f < 400; f++ {
		if onFrame != nil {
			onFrame(f)
		}
		dsd2AssertFrameInvariants(t, w, fmt.Sprintf("%s frame %d pre", label, f))
		if !w.codeBuilding() && len(w.rv.code.ticks) == 0 {
			break
		}
		s.frame()
		dsd2AssertFrameInvariants(t, w, fmt.Sprintf("%s frame %d post", label, f))
	}
	if w.codeBuilding() || len(w.rv.code.ticks) > 0 {
		t.Fatalf("%s: build/ticks did not finish in 400 frames (building=%v ticks=%d)", label, w.codeBuilding(), len(w.rv.code.ticks))
	}
}

func TestZZDsd2WalkFramesEveryTickKind(t *testing.T) {
	filler := func(tag string) string {
		var b strings.Builder
		for i := range 30 {
			fmt.Fprintf(&b, "// %s filler %d\n", tag, i)
		}
		return b.String()
	}
	aBody := func(v string) string {
		return "package a\n\nfunc a0() int {\n\treturn " + v + "\n}\n\n" + filler("p") +
			"\nfunc a1() int {\n\treturn " + v + "\n}\n\n" + filler("q") +
			"\nfunc a2() int {\n\treturn " + v + "\n}\n"
	}

	setup := func(t *testing.T) (*Workspace, *surface) {
		t.Helper()
		dir := t.TempDir()
		root := filepath.Join(dir, "ws")
		if _, err := NewScratchWorkspace(root, map[string]string{
			"open.txt": "open\n",
			"a/a.go":   aBody("1"),
			"gen/g.go": hstGen + "func g0() int {\n\treturn 1\n}\n\nfunc g1() int {\n\treturn 1\n}\n",
			"gen/h.go": hstGen + "func h0() int {\n\treturn 1\n}\n",
		}); err != nil {
			t.Fatal(err)
		}
		fcWrite(t, root, "a/a.go", aBody("2"))
		fcWrite(t, root, "gen/g.go", hstGen+"func g0() int {\n\treturn 2\n}\n\nfunc g1() int {\n\treturn 2\n}\n")
		fcWrite(t, root, "gen/h.go", hstGen+"func h0() int {\n\treturn 2\n}\n")

		l, err := OpenLoop(LoopOptions{
			Root: root, Base: "HEAD", StateDir: filepath.Join(dir, "state"), Open: "a/a.go",
			Font: testFont(), ManualAgent: true, Strict: true,
		})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { l.Close() })
		w := l.W
		s := newSurface(t, w)
		s.until("loaded", func() bool {
			return !w.Busy() && !w.rv.loading && !w.codeBuilding() && w.rv.shown != nil && w.rv.code.doc == w.rv.shown && w.tabs["a/a.go"] != nil
		})
		dsd1OpenG(t, w, s)
		return w, s
	}

	for _, kind := range []string{"box", "mark_key", "file_tick", "section_tick"} {
		t.Run(kind, func(t *testing.T) {
			w, s := setup(t)
			// Pre-edit a0 before build starts; leave a1, a2, g0, g1, h0 clean.
			dsd1EditTab(t, w, "a/a.go", "func a0() int {\n\treturn 2", "func a0() int {\n\treturn 100")

			prev := codeStep
			codeStep = 40
			defer func() { codeStep = prev }()

			// Start sliced build (show Generated, then toggle back so patch refuses or build stays sliced).
			w.hideSection(reviewdoc.SectionGenerated, false)
			if !w.codeBuilding() {
				t.Fatal("premise: show build finished in one slice")
			}
			if kind != "section_tick" {
				w.hideSection(reviewdoc.SectionGenerated, true)
			}

			a := hstItems(w, "a/a.go")
			switch kind {
			case "box":
				// Box tick a1 and a2 mid-build.
				for _, it := range a[1:] {
					hd, ok := w.ReviewComposite().Head(it.Content)
					if !ok {
						t.Fatalf("no head for %v", it.Header.Title)
					}
					w.codeAction(s.h, hd, reviewcomp.ActMark)
				}
			case "mark_key":
				w.markItem(a[1])
				w.markItem(a[2])
			case "file_tick":
				hd := fileHeadID(t, w, "a/a.go")
				w.codeAction(s.h, hd, reviewcomp.ActMarkFile)
			case "section_tick":
				dsd1PressGenerated(t, w, s)
			}

			editedDuring := false
			untickedDuring := false
			dsd2WalkBuild(t, w, s, kind+"_tick_build", func(frame int) {
				if frame == 1 && !editedDuring {
					editedDuring = true
					if kind == "section_tick" {
						dsd1EditTab(t, w, "gen/g.go", "func g0() int {\n\treturn 2", "func g0() int {\n\treturn 200")
					} else {
						dsd1EditTab(t, w, "a/a.go", "func a2() int {\n\treturn 2", "func a2() int {\n\treturn 200")
					}
				}
				if frame == 2 && !untickedDuring {
					untickedDuring = true
					if kind == "section_tick" {
						g := hstItems(w, "gen/g.go")
						w.markItem(g[1]) // untick g1 mid-build
					} else {
						w.markItem(a[1]) // untick a1 mid-build
					}
				}
			})

			// Edit after build settles too, then walk untick build.
			if kind == "section_tick" {
				dsd1EditTab(t, w, "gen/g.go", "func g1() int {\n\treturn 2", "func g1() int {\n\treturn 300")
			} else {
				dsd1EditTab(t, w, "a/a.go", "func a1() int {\n\treturn 2", "func a1() int {\n\treturn 300")
			}
			dsd2AssertFrameInvariants(t, w, kind+" after_settled_edit")

			// Start another sliced build and untick remaining items via the same mechanism.
			w.hideSection(reviewdoc.SectionGenerated, false)
			if kind != "section_tick" {
				w.hideSection(reviewdoc.SectionGenerated, true)
			}
			switch kind {
			case "box":
				for _, it := range a {
					if curIt, ok := w.rv.shown.Item(it.Content); ok && curIt.State == reviewdoc.Reviewed {
						if hd, ok := w.ReviewComposite().Head(it.Content); ok {
							w.codeAction(s.h, hd, reviewcomp.ActMark)
						}
					}
				}
			case "mark_key":
				for _, it := range a {
					if curIt, ok := w.rv.shown.Item(it.Content); ok && curIt.State == reviewdoc.Reviewed {
						w.markItem(curIt)
					}
				}
			case "file_tick":
				hd := fileHeadID(t, w, "a/a.go")
				w.codeAction(s.h, hd, reviewcomp.ActMarkFile)
			case "section_tick":
				// Untick remaining reviewed items in Generated via section box if MarkDone, or markItem.
				for _, it := range append(hstItems(w, "gen/g.go"), hstItems(w, "gen/h.go")...) {
					if curIt, ok := w.rv.shown.Item(it.Content); ok && curIt.State == reviewdoc.Reviewed {
						w.markItem(curIt)
					}
				}
			}
			dsd2WalkBuild(t, w, s, kind+"_untick_build", nil)
		})
	}

	t.Run("bulk_tick_in_slices_over_512", func(t *testing.T) {
		dir := t.TempDir()
		root := filepath.Join(dir, "ws")
		var genA, genB strings.Builder
		genA.WriteString(hstGen)
		genB.WriteString(hstGen)
		for i := range 530 {
			fmt.Fprintf(&genA, "func G%03d() int {\n\treturn 1\n}\n\n", i)
			fmt.Fprintf(&genB, "func G%03d() int {\n\treturn 2\n}\n\n", i)
		}
		if _, err := NewScratchWorkspace(root, map[string]string{
			"open.txt": "open\n",
			"a/a.go":   aBody("1"),
			"gen/g.go": genA.String(),
		}); err != nil {
			t.Fatal(err)
		}
		fcWrite(t, root, "a/a.go", aBody("2"))
		fcWrite(t, root, "gen/g.go", genB.String())

		l, err := OpenLoop(LoopOptions{
			Root: root, Base: "HEAD", StateDir: filepath.Join(dir, "state"), Open: "a/a.go",
			Font: testFont(), ManualAgent: true, Strict: true,
		})
		if err != nil {
			t.Fatal(err)
		}
		defer l.Close()
		w := l.W
		s := newSurface(t, w)
		s.until("loaded", func() bool {
			return !w.Busy() && !w.rv.loading && !w.codeBuilding() && w.rv.shown != nil && w.rv.code.doc == w.rv.shown && w.tabs["a/a.go"] != nil
		})
		dsd1OpenG(t, w, s)

		prev := codeStep
		codeStep = 2000
		defer func() { codeStep = prev }()

		// Start sliced show of Generated (530 items -> many slices), then press Generated box (>512 items -> tickJob slices too!).
		w.hideSection(reviewdoc.SectionGenerated, false)
		if !w.codeBuilding() {
			t.Fatal("premise: show build finished in one slice")
		}
		secID, _ := hsSectionRow(t, w, reviewdoc.SectionGenerated)
		w.codeAction(s.h, secID, reviewcomp.ActMarkLane+strconv.Itoa(int(reviewdoc.SectionGenerated)))
		if len(w.rv.code.ticks) == 0 {
			t.Fatal("premise: >512 item section tick did not slice via tickJob")
		}

		edited := false
		dsd2WalkBuild(t, w, s, "bulk_tick_530", func(frame int) {
			if frame == 1 && !edited {
				edited = true
				// Edit gen/g.go while tickJob and codeBuild are both mid-flight!
				dsd1EditTab(t, w, "gen/g.go", "func G000() int {\n\treturn 2", "func G000() int {\n\treturn 999")
			}
		})

		// Now untick all 530 items in slices by pressing Generated box? (Not Done because G000 changed -> press again won't untick if box is Open).
		// Revert G000 edit first, wait or tick G000? Wait: let's untick via untickSome or edit G000 back and press section box!
		dsd1EditTab(t, w, "gen/g.go", "func G000() int {\n\treturn 999", "func G000() int {\n\treturn 2")
		s.frame()
		if box := sectionBoxOf(t, w, reviewdoc.SectionGenerated); box != view.MarkDone {
			t.Fatalf("premise: after reverting gen/g.go, Generated box is %v, want MarkDone", box)
		}
		// Start sliced hide build, then press Generated box (untick > 512 items in slices!) and edit gen/g.go mid-untick.
		w.hideSection(reviewdoc.SectionGenerated, true)
		secID, _ = hsSectionRow(t, w, reviewdoc.SectionGenerated)
		w.codeAction(s.h, secID, reviewcomp.ActMarkLane+strconv.Itoa(int(reviewdoc.SectionGenerated)))
		if len(w.rv.code.ticks) == 0 {
			t.Fatal("premise: >512 item section untick did not slice via tickJob")
		}
		edited2 := false
		dsd2WalkBuild(t, w, s, "bulk_untick_530", func(frame int) {
			if frame == 1 && !edited2 {
				edited2 = true
				dsd1EditTab(t, w, "gen/g.go", "func G001() int {\n\treturn 2", "func G001() int {\n\treturn 888")
			}
		})
	})
}
