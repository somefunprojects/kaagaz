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

func dsd1ShowMidBuild(t *testing.T, w *Workspace) {
	t.Helper()
	prev := codeStep
	codeStep = 50
	t.Cleanup(func() { codeStep = prev })
	w.hideSection(reviewdoc.SectionGenerated, false)
	if !w.codeBuilding() {
		t.Fatal("premise: showing Generated finished in one slice")
	}
}

func dsd1MidBuild(t *testing.T, w *Workspace) {
	t.Helper()
	cur := w.ReviewComposite()
	if !w.codeBuilding() || cur.Doc == w.rv.shown || cur.Doc.Ledger != w.rv.shown.Ledger {
		t.Fatalf("premise: no build in flight on the load painted (building=%v same doc=%v)", w.codeBuilding(), cur.Doc == w.rv.shown)
	}
}

func dsd1PressGenerated(t *testing.T, w *Workspace, s *surface) {
	t.Helper()
	id, _ := hsSectionRow(t, w, reviewdoc.SectionGenerated)
	w.codeAction(s.h, id, reviewcomp.ActMarkLane+strconv.Itoa(int(reviewdoc.SectionGenerated)))
}

func dsd1OpenG(t *testing.T, w *Workspace, s *surface) {
	t.Helper()
	if err := w.Open(s.h, "gen/g.go", nil); err != nil {
		t.Fatal(err)
	}
	s.until("gen/g.go tab open", func() bool { return w.tabs["gen/g.go"] != nil })
}

func dsd1EditG(t *testing.T, w *Workspace) {
	t.Helper()
	tb := w.tabs["gen/g.go"]
	bs := tb.doc.Buf.Snapshot()
	cs, err := change.New(bs.Text().Len(), change.Replace{Start: 0, End: 0, Text: "// unsaved\n"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tb.doc.Buf.Apply(buffer.Tx{Actor: view.Human, Base: bs.Rev(), Changes: cs}); err != nil {
		t.Fatal(err)
	}
}

func dsd1EditTab(t *testing.T, w *Workspace, path, oldStr, newStr string) {
	t.Helper()
	tb := w.tabs[path]
	if tb == nil {
		t.Fatalf("premise: tab %q not open", path)
	}
	bs := tb.doc.Buf.Snapshot()
	txt := bs.Text().String()
	edited := strings.Replace(txt, oldStr, newStr, 1)
	if edited == txt {
		t.Fatalf("premise: %q not found in %q", oldStr, path)
	}
	cs, err := change.New(bs.Text().Len(), change.Replace{Start: 0, End: bs.Text().Len(), Text: edited})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tb.doc.Buf.Apply(buffer.Tx{Actor: view.Human, Base: bs.Rev(), Changes: cs}); err != nil {
		t.Fatal(err)
	}
}

func dsd1MergeWrite(t *testing.T, w *Workspace, rel, text string) {
	t.Helper()
	tb := w.tabs[rel]
	if tb == nil {
		t.Fatalf("premise: tab %q not open", rel)
	}
	want := sha256.Sum256([]byte(text))
	if err := os.WriteFile(filepath.Join(w.cfg.Root, filepath.FromSlash(rel)), []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
	for end := time.Now().Add(20 * time.Second); ; {
		h, _, ok := tb.doc.SeenAs()
		_, _, mod, _, sure := tb.doc.StampSure()
		if ok && h == want && !mod && sure {
			return
		}
		if time.Now().After(end) {
			t.Fatalf("premise: %q tab never merged write (ok=%v mod=%v sure=%v)", rel, ok, mod, sure)
		}
		tb.doc.CheckDisk()
		tb.doc.MergeDisk(view.Agent)
		time.Sleep(5 * time.Millisecond)
	}
}

// BIG: A SHOWN, unfolded live item (it has rows in the painted snapshot) ticked
// through ordinary UI actions while a build is in flight on the same load
// (patch refused or skipped), whose open tab then drifts at its own lines
// (unsaved edit or clean merged write of same format): cur.ReviewedDrifted()
// ignores it because cur.Doc still has it Open, and w.changedFoldedList() omits
// it because it is shown, unfolded and live, so progressNow(), coverage(), and
// Summary() count it reviewed / Done over changed lines.
func TestZZDsd1ShownUnfoldedLiveItemMidBuildTickThenDrift(t *testing.T) {
	// 1. Show Generated mid-build, press Generated's box ONCE where Generated
	// holds a Kept (shown, unfolded, live) file gen/k.go and a hidden file gen/h.go.
	// Patch refuses because gen/h.go is absent from the painted snapshot while
	// o.Hide unhides Generated. Then gen/k.go drifts at its own lines (unsaved edit
	// or clean merged write).
	for _, mode := range []string{"kept_in_section_unsaved_edit", "kept_in_section_clean_merged_write"} {
		t.Run(mode, func(t *testing.T) {
			dir := t.TempDir()
			root := filepath.Join(dir, "ws")
			kBase := hstGen + "func k0() int {\n\treturn 1\n}\n"
			kMod := hstGen + "//nolint:all\nfunc k0() int {\n\treturn 2\n}\n" // Kept -> shown, unfolded, live even while Generated is hidden
			hBase := hstGen + "func h0() int {\n\treturn 1\n}\n"
			hMod := hstGen + "func h0() int {\n\treturn 2\n}\n"
			aBase := "package a\n\nfunc a0() int {\n\treturn 1\n}\n"
			aMod := "package a\n\nfunc a0() int {\n\treturn 2\n}\n"
			if _, err := NewScratchWorkspace(root, map[string]string{
				"open.txt": "open\n",
				"gen/k.go": kBase,
				"gen/h.go": hBase,
				"a/a.go":   aBase,
			}); err != nil {
				t.Fatal(err)
			}
			fcWrite(t, root, "gen/k.go", kMod)
			fcWrite(t, root, "gen/h.go", hMod)
			fcWrite(t, root, "a/a.go", aMod)

			l, err := OpenLoop(LoopOptions{Root: root, Base: "HEAD", StateDir: filepath.Join(dir, "state"), Open: "gen/k.go",
				Font: testFont(), ManualAgent: true, Strict: true})
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { l.Close() })
			w := l.W
			s := newSurface(t, w)
			s.until("loaded", func() bool {
				return !w.Busy() && !w.rv.loading && !w.codeBuilding() && w.rv.shown != nil && w.rv.code.doc == w.rv.shown && w.tabs["gen/k.go"] != nil
			})
			hstTickA(w, s)

			k := hstItems(w, "gen/k.go")
			if len(k) != 1 {
				t.Fatalf("premise: expected 1 item in gen/k.go, got %d", len(k))
			}
			if _, shown := w.ReviewComposite().Head(k[0].Content); !shown {
				t.Fatal("premise: Kept item gen/k.go has no Head")
			}

			// Start sliced show build of Generated, then ONE press on Generated's box.
			dsd1ShowMidBuild(t, w)
			secID, _ := hsSectionRow(t, w, reviewdoc.SectionGenerated)
			w.codeAction(s.h, secID, reviewcomp.ActMarkLane+strconv.Itoa(int(reviewdoc.SectionGenerated)))
			dsd1MidBuild(t, w)
			if !w.rv.shown.Progress().Done() {
				t.Fatalf("premise: not all items reviewed (open=%v msg=%q)", hstOpen(w), w.Message())
			}
			if was, _ := w.ReviewComposite().Doc.Item(k[0].Content); was != nil && was.State == reviewdoc.Reviewed {
				t.Fatal("premise: painted doc already holds k0 Reviewed")
			}

			if mode == "kept_in_section_unsaved_edit" {
				dsd1EditTab(t, w, "gen/k.go", "return 2", "return 999")
			} else {
				_, release := p10finHoldReloads(t)
				defer release()
				dsd1MergeWrite(t, w, "gen/k.go", hstGen+"//nolint:all\nfunc k0() int {\n\treturn 888\n}\n")
			}
			dsd1MidBuild(t, w)
			if !w.ReviewComposite().Drifted(k[0].Content) {
				t.Fatal("premise: painted snapshot did not detect drift on k0")
			}

			p := w.progressNow()
			cov, _ := w.coverage()
			sum := w.Summary()
			if p.Done() || p.LapsedItems < 1 || p.Reviewed >= p.Total {
				t.Errorf("FALSE DONE on shown unfolded live item gen/k.go (%s): Done=%v Reviewed=%d/%d LapsedItems=%d Lapsed=%d coverage=%q summary=%+v",
					mode, p.Done(), p.Reviewed, p.Total, p.LapsedItems, p.Lapsed, cov, sum)
			}
		})
	}

	// 2. Generated is SHOWN (gen/g.go unfolded, live). User hides Generated (build
	// starts), toggles show back before it finishes (same == false in beginCode),
	// then presses Generated's box ONCE via codeAction (w.reading() is false!).
	// Edit gen/g.go at g0's lines -> FALSE DONE.
	t.Run("hide_then_show_toggle_midbuild", func(t *testing.T) {
		l, s := hstRig(t)
		w := l.W
		dsd1OpenG(t, w, s)
		hstTickA(w, s)
		hstShow(t, w, s, true) // Generated is SHOWN (gen/g.go unfolded, live)

		prev := codeStep
		codeStep = 50
		defer func() { codeStep = prev }()

		w.hideSection(reviewdoc.SectionGenerated, true)
		if !w.codeBuilding() {
			t.Fatal("premise: hide build finished in one slice")
		}
		w.hideSection(reviewdoc.SectionGenerated, false)

		dsd1PressGenerated(t, w, s) // ordinary UI section box press (w.reading() is false)
		dsd1MidBuild(t, w)
		if !w.rv.shown.Progress().Done() {
			t.Fatalf("premise: not all reviewed (open=%v msg=%q)", hstOpen(w), w.Message())
		}

		dsd1EditTab(t, w, "gen/g.go", "return 2", "return 777")
		dsd1MidBuild(t, w)
		g := hstItems(w, "gen/g.go")
		if !w.ReviewComposite().Drifted(g[0].Content) {
			t.Fatal("premise: painted snapshot did not detect drift on shown g0")
		}

		p := w.progressNow()
		cov, _ := w.coverage()
		if p.Done() || p.LapsedItems < 1 || p.Reviewed >= p.Total {
			t.Errorf("FALSE DONE after hide+show toggle mid-build on shown g0: Done=%v Reviewed=%d/%d LapsedItems=%d coverage=%q",
				p.Done(), p.Reviewed, p.Total, p.LapsedItems, cov)
		}
	})

	// 3. Generated is hidden. User starts Show build 1, presses Generated's box
	// ONCE mid-build, then hides Generated before build 1 lands. Build 1 commits
	// the pre-tick doc with gen/g.go SHOWN/unfolded/live and starts Hide build 2.
	// Editing gen/g.go during build 2 -> FALSE DONE.
	t.Run("show_tick_hide_second_build", func(t *testing.T) {
		l, s := hstRig(t)
		w := l.W
		dsd1OpenG(t, w, s)
		hstTickA(w, s)

		prev := codeStep
		codeStep = 50
		defer func() { codeStep = prev }()

		w.hideSection(reviewdoc.SectionGenerated, false)
		if !w.codeBuilding() {
			t.Fatal("premise: show build finished in one slice")
		}
		dsd1PressGenerated(t, w, s)
		dsd1MidBuild(t, w)
		w.hideSection(reviewdoc.SectionGenerated, true)

		g := hstItems(w, "gen/g.go")
		s.until("build 1 committed showing gen/g.go while build 2 is in flight", func() bool {
			s.frame()
			_, hasHead := w.ReviewComposite().Head(g[0].Content)
			return hasHead && w.codeBuilding()
		})
		dsd1MidBuild(t, w)

		dsd1EditTab(t, w, "gen/g.go", "return 2", "return 555")
		dsd1MidBuild(t, w)
		if !w.ReviewComposite().Drifted(g[0].Content) {
			t.Fatal("premise: painted snapshot did not detect drift on g0")
		}

		p := w.progressNow()
		cov, _ := w.coverage()
		if p.Done() || p.LapsedItems < 1 || p.Reviewed >= p.Total {
			t.Errorf("FALSE DONE during build 2 (show -> tick -> hide -> build 1 commits -> edit): Done=%v Reviewed=%d/%d LapsedItems=%d coverage=%q",
				p.Done(), p.Reviewed, p.Total, p.LapsedItems, cov)
		}
	})

	// 4. Single shown unfolded live item ticked via markItem while a build is in
	// flight and Patch refuses (3rd tick hits maxRestarts, OR single tick when
	// Patch refuses due to a standing build owning live excerpts).
	t.Run("mark_item_midbuild_patch_refused", func(t *testing.T) {
		dir := t.TempDir()
		root := filepath.Join(dir, "ws")
		aBase := "package a\n\nfunc a0() int {\n\treturn 1\n}\n\nfunc a1() int {\n\treturn 1\n}\n\nfunc a2() int {\n\treturn 1\n}\n"
		aMod := "package a\n\nfunc a0() int {\n\treturn 2\n}\n\nfunc a1() int {\n\treturn 2\n}\n\nfunc a2() int {\n\treturn 2\n}\n"
		gBase := hstGen + "func g0() int {\n\treturn 1\n}\n\nfunc g1() int {\n\treturn 1\n}\n"
		gMod := hstGen + "func g0() int {\n\treturn 2\n}\n\nfunc g1() int {\n\treturn 2\n}\n"
		if _, err := NewScratchWorkspace(root, map[string]string{
			"open.txt": "open\n",
			"a/a.go":   aBase,
			"gen/g.go": gBase,
		}); err != nil {
			t.Fatal(err)
		}
		fcWrite(t, root, "a/a.go", aMod)
		fcWrite(t, root, "gen/g.go", gMod)

		l, err := OpenLoop(LoopOptions{Root: root, Base: "HEAD", StateDir: filepath.Join(dir, "state"), Open: "a/a.go",
			Font: testFont(), ManualAgent: true, Strict: true})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { l.Close() })
		w := l.W
		s := newSurface(t, w)
		s.until("loaded", func() bool {
			return !w.Busy() && !w.rv.loading && !w.codeBuilding() && w.rv.shown != nil && w.rv.code.doc == w.rv.shown && w.tabs["a/a.go"] != nil
		})

		// Tick Generated + a0 + a1 while settled, leaving ONLY a2 open.
		hstPress(t, w, s, false)
		a := hstItems(w, "a/a.go")
		if len(a) != 3 {
			t.Fatalf("premise: expected 3 items in a/a.go, got %d", len(a))
		}
		w.markItem(a[0])
		w.markItem(a[1])
		hstSettle(w, s)

		// Start a sliced show build of Generated, toggle hide back (same == false),
		// then ONE markItem(a[2]) (w.reading() is false!).
		prev := codeStep
		codeStep = 50
		defer func() { codeStep = prev }()
		w.hideSection(reviewdoc.SectionGenerated, false)
		if !w.codeBuilding() {
			t.Fatal("premise: show build finished in one slice")
		}
		w.hideSection(reviewdoc.SectionGenerated, true)
		w.markItem(a[2])
		dsd1MidBuild(t, w)
		if !w.rv.shown.Progress().Done() {
			t.Fatalf("premise: not all reviewed (open=%v msg=%q)", hstOpen(w), w.Message())
		}

		tb := w.tabs["a/a.go"]
		bs := tb.doc.Buf.Snapshot()
		txt := bs.Text().String()
		idx := strings.LastIndex(txt, "return 2")
		if idx < 0 {
			t.Fatal("premise: return 2 not found")
		}
		cs, err := change.New(bs.Text().Len(), change.Replace{Start: idx, End: idx + len("return 2"), Text: "return 999"})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := tb.doc.Buf.Apply(buffer.Tx{Actor: view.Human, Base: bs.Rev(), Changes: cs}); err != nil {
			t.Fatal(err)
		}
		dsd1MidBuild(t, w)
		if !w.ReviewComposite().Drifted(a[2].Content) {
			t.Fatal("premise: painted snapshot did not detect drift on a2")
		}

		p := w.progressNow()
		cov, _ := w.coverage()
		if p.Done() || p.LapsedItems < 1 || p.Reviewed >= p.Total {
			t.Errorf("FALSE DONE after single markItem mid-build on shown live a2: Done=%v Reviewed=%d/%d LapsedItems=%d coverage=%q",
				p.Done(), p.Reviewed, p.Total, p.LapsedItems, cov)
		}
	})
}
