package ui

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/review/reviewdoc"
)

// TestZZHodr1OvercountLimitDuringBuild measures and bounds the new safe-side
// limit of t3/head-one-doc-reload (d7f4acb59): while a sliced reload build is
// in flight (cur.Doc is old load L1, w.rv.shown is new load L2), changedFolded
// still compares open tabs against L1's bytes. An untouched ticked item (same
// ContentID in L1 and L2, still Reviewed in L2) in a folded file or hidden
// section whose open tab already holds L2's bytes (e.g. via dsd1MergeWrite)
// transiently counts lapsed in the head during the build frames, and must
// return to w.rv.shown.Progress() once the build commits (within 10 frames,
// never outlasting the build, and never producing a false Done).
func TestZZHodr1OvercountLimitDuringBuild(t *testing.T) {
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
	bBody := func(v0, v1 string) string {
		return fmt.Sprintf("package b\n\nfunc b0() int {\n\treturn %s\n}\n\n%s\nfunc b1() int {\n\treturn %s\n}\n", v0, filler("b"), v1)
	}
	gBody := func(v0, v1 string) string {
		return fmt.Sprintf("%sfunc g0() int {\n\treturn %s\n}\n\n%s\nfunc g1() int {\n\treturn %s\n}\n", hstGen, v0, filler("g"), v1)
	}

	for _, kind := range []string{"folded_file", "hidden_section", "both_folded_and_hidden"} {
		t.Run(kind, func(t *testing.T) {
			dir := t.TempDir()
			root := filepath.Join(dir, "ws")
			if _, err := NewScratchWorkspace(root, map[string]string{
				"open.txt": "open\n",
				"a/a.go":   aBody("1"),
				"b/b.go":   bBody("1", "1"),
				"c/c.go":   "package c\n\nfunc c0() int {\n\treturn 1\n}\n",
				"gen/g.go": gBody("1", "1"),
			}); err != nil {
				t.Fatal(err)
			}
			// L1: b0 and g0 changed; b1 and g1 match HEAD.
			fcWrite(t, root, "a/a.go", aBody("2"))
			fcWrite(t, root, "b/b.go", bBody("2", "1"))
			fcWrite(t, root, "c/c.go", "package c\n\nfunc c0() int {\n\treturn 2\n}\n")
			fcWrite(t, root, "gen/g.go", gBody("2", "1"))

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
			if !w.rv.hide.Has(reviewdoc.SectionGenerated) {
				t.Fatal("premise: SectionGenerated not hidden")
			}

			b0Items := hstItems(w, "b/b.go")
			g0Items := hstItems(w, "gen/g.go")
			if len(b0Items) != 1 || len(g0Items) != 1 {
				t.Fatalf("premise: expected 1 item each for b/b.go and gen/g.go, got %d and %d", len(b0Items), len(g0Items))
			}
			b0ID, g0ID := b0Items[0].Content, g0Items[0].Content

			var tickList []*reviewdoc.Item
			wantOvercount := 0
			switch kind {
			case "folded_file":
				tickList = b0Items
				wantOvercount = 1
			case "hidden_section":
				tickList = g0Items
				wantOvercount = 1
			case "both_folded_and_hidden":
				tickList = append(b0Items, g0Items...)
				wantOvercount = 2
			}
			var c tickCount
			if err := w.tickSome(tickList, true, &c); err != nil {
				t.Fatal(err)
			}
			hstSettle(w, s)
			if kind == "folded_file" || kind == "both_folded_and_hidden" {
				ffFold(t, w, s, "b/b.go", true)
			}

			// L2: modify b1 and/or g1 (leaving b0/g0 untouched -> same ContentID and still
			// Reviewed in L2!) and merge the new bytes into the clean open tabs before reload.
			oldDoc := w.rv.shown
			_, release := p10finHoldReloads(t)
			if kind == "folded_file" || kind == "both_folded_and_hidden" {
				dsd1MergeWrite(t, w, "b/b.go", bBody("2", "2"))
			}
			if kind == "hidden_section" || kind == "both_folded_and_hidden" {
				dsd1MergeWrite(t, w, "gen/g.go", gBody("2", "2"))
			}
			fcWrite(t, root, "c/c.go", "package c\n\nfunc c0() int {\n\treturn 3\n}\n")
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
			if !w.codeBuilding() || w.ReviewComposite().Doc.Ledger == w.rv.shown.Ledger {
				t.Fatal("premise: expected sliced reload build in flight")
			}

			// Verify untouched items kept their ContentID and Reviewed state in L2.
			if kind == "folded_file" || kind == "both_folded_and_hidden" {
				if it, ok := w.rv.shown.Item(b0ID); !ok || it.State != reviewdoc.Reviewed {
					t.Fatalf("premise: b0 did not stay Reviewed with same ContentID in L2 (ok=%v state=%v)", ok, it)
				}
			}
			if kind == "hidden_section" || kind == "both_folded_and_hidden" {
				if it, ok := w.rv.shown.Item(g0ID); !ok || it.State != reviewdoc.Reviewed {
					t.Fatalf("premise: g0 did not stay Reviewed with same ContentID in L2 (ok=%v state=%v)", ok, it)
				}
			}

			sp := w.rv.shown.Progress()
			if sp.Reviewed != wantOvercount || sp.LapsedItems != 0 {
				t.Fatalf("premise: expected L2 shownProg Reviewed=%d LapsedItems=0, got %+v", wantOvercount, sp)
			}

			mismatchFrames := 0
			overcountFrames := 0
			maxExtra := 0
			postCommitFrames := 0
			committed := false
			for f := 0; f < 400; f++ {
				cur := w.ReviewComposite()
				sameLedger := cur.Doc != nil && cur.Doc.Ledger == w.rv.shown.Ledger
				p := w.progressNow()

				// Invariants on every frame: never negative, sums to Total, never false Done.
				if p.Reviewed < 0 || p.Unreviewed < 0 || p.LapsedItems < 0 || p.Lapsed < 0 {
					t.Errorf("%s frame %d: negative count: %+v", kind, f, p)
				}
				if p.Reviewed+p.Unreviewed+p.LapsedItems+p.Unmarkable != p.Total {
					t.Errorf("%s frame %d: counts do not sum to Total: %+v", kind, f, p)
				}
				if p.Done() {
					t.Errorf("%s frame %d: FALSE DONE during sliced reload: %+v", kind, f, p)
				}
				if p.Reviewed+p.LapsedItems != sp.Reviewed+sp.LapsedItems {
					t.Errorf("%s frame %d: Reviewed+LapsedItems (%d) != shown (%d)", kind, f, p.Reviewed+p.LapsedItems, sp.Reviewed+sp.LapsedItems)
				}

				if !sameLedger {
					mismatchFrames++
					if extra := p.LapsedItems - sp.LapsedItems; extra > 0 {
						overcountFrames++
						if extra > maxExtra {
							maxExtra = extra
						}
					}
				} else {
					committed = true
					// Must settle to shownProg within 10 frames after the build ends,
					// with never a false Done in any of them.
					const settleBound = 10
					pNow := p
					for postCommitFrames < settleBound && (pNow.LapsedItems != sp.LapsedItems || pNow.Lapsed != sp.Lapsed || pNow.Reviewed != sp.Reviewed) {
						s.frame()
						postCommitFrames++
						pNow = w.progressNow()
						if pNow.Done() {
							t.Errorf("%s frame %d+%d (post-commit): FALSE DONE: %+v", kind, f, postCommitFrames, pNow)
						}
						if pNow.Reviewed < 0 || pNow.Unreviewed < 0 || pNow.LapsedItems < 0 || pNow.Lapsed < 0 || pNow.Reviewed+pNow.Unreviewed+pNow.LapsedItems+pNow.Unmarkable != pNow.Total {
							t.Errorf("%s frame %d+%d (post-commit): broken invariant: %+v", kind, f, postCommitFrames, pNow)
						}
					}
					if pNow.LapsedItems != sp.LapsedItems || pNow.Lapsed != sp.Lapsed || pNow.Reviewed != sp.Reviewed {
						t.Errorf("BIG: %s over-count outlasted build after %d post-commit frames: got=%+v want=%+v", kind, postCommitFrames, pNow, sp)
					}
					break
				}
				if !w.codeBuilding() {
					t.Fatalf("%s: build stopped without matching ledger on frame %d", kind, f)
				}
				s.frame()
			}
			if !committed {
				t.Fatalf("%s: build did not commit in 400 frames", kind)
			}
			t.Logf("OVERCOUNT %s: mismatchFrames=%d overcountFrames=%d maxExtraLapsed=%d postCommitFrames=%d (wantOvercount=%d)",
				kind, mismatchFrames, overcountFrames, maxExtra, postCommitFrames, wantOvercount)
			if mismatchFrames == 0 {
				t.Fatalf("%s: premise: observed 0 mismatch frames", kind)
			}
			if overcountFrames == 0 || maxExtra != wantOvercount {
				t.Fatalf("%s: expected over-count of %d during mismatch frames, got overcountFrames=%d/%d maxExtra=%d",
					kind, wantOvercount, overcountFrames, mismatchFrames, maxExtra)
			}
		})
	}
}
