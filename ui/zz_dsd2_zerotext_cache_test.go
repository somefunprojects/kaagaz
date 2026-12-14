package ui

import (
	"path/filepath"
	"testing"

	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/view"
)

func TestZZDsd2ZeroTextCacheAndDisagreements(t *testing.T) {
	setup := func(t *testing.T) (*Workspace, *surface, string) {
		t.Helper()
		dir := t.TempDir()
		root := filepath.Join(dir, "ws")
		if _, err := NewScratchWorkspace(root, map[string]string{
			"open.txt": "open\n",
			"gen/g.go": hstGen + "func g0() int {\n\treturn 1\n}\n\nfunc g1() int {\n\treturn 1\n}\n",
		}); err != nil {
			t.Fatal(err)
		}
		fcWrite(t, root, "gen/g.go", hstGen+"func g0() int {\n\treturn 2\n}\n\nfunc g1() int {\n\treturn 2\n}\n")
		fcWrite(t, root, "empty.txt", "") // zero-text added file: NeedsTabGuard && !HasCopy

		l, err := OpenLoop(LoopOptions{
			Root: root, Base: "HEAD", StateDir: filepath.Join(dir, "state"), Open: "empty.txt",
			Font: testFont(), ManualAgent: true, Strict: true,
		})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { l.Close() })
		w := l.W
		s := newSurface(t, w)
		s.until("loaded", func() bool {
			return !w.Busy() && !w.rv.loading && !w.codeBuilding() && w.rv.shown != nil && w.rv.code.doc == w.rv.shown && w.tabs["empty.txt"] != nil
		})
		return w, s, root
	}

	editEmpty := func(t *testing.T, w *Workspace, text string) {
		t.Helper()
		tb := w.tabs["empty.txt"]
		bs := tb.doc.Buf.Snapshot()
		cs, err := change.New(bs.Text().Len(), change.Replace{Start: 0, End: bs.Text().Len(), Text: text})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := tb.doc.Buf.Apply(buffer.Tx{Actor: view.Human, Base: bs.Rev(), Changes: cs}); err != nil {
			t.Fatal(err)
		}
	}

	t.Run("rv_shown_nil_fallback_in_computeChangedFolded", func(t *testing.T) {
		w, s, _ := setup(t)
		z := hstItems(w, "empty.txt")[0]
		w.markItem(z)
		hstSettle(w, s)
		w.setFolds(false, z.Content)
		editEmpty(t, w, "unsaved\n")

		origShown := w.rv.shown
		w.rv.shown = nil
		defer func() { w.rv.shown = origShown }()

		cf := w.changedFolded()
		if !cf[z.Content] {
			t.Errorf("with w.rv.shown==nil, computeChangedFolded did not fall back to painted doc d for reviewed unfolded zero-text item")
		}
	})

	t.Run("shown_and_painted_disagree_untick_midbuild_after_cache", func(t *testing.T) {
		w, s, _ := setup(t)
		hstPress(t, w, s, false) // tick Generated
		z := hstItems(w, "empty.txt")[0]
		w.markItem(z)
		hstSettle(w, s)
		// Unfold z0 so !cv.fold[z0], then edit empty.txt so changedFolded caches {z0}.
		w.setFolds(false, z.Content)
		editEmpty(t, w, "unsaved\n")
		if !w.changedFolded()[z.Content] {
			t.Fatal("premise: changedFolded did not include reviewed unfolded zero-text item over unsaved edits")
		}
		if p := w.progressNow(); p.Done() || p.LapsedItems != 1 {
			t.Fatalf("premise: expected LapsedItems=1 before mid-build untick, got %+v", p)
		}

		// Start sliced build (show Generated, toggle back so Patch refuses), then untick z0 mid-build.
		prev := codeStep
		codeStep = 20
		defer func() { codeStep = prev }()
		w.hideSection(reviewdoc.SectionGenerated, false)
		if !w.codeBuilding() {
			t.Fatal("premise: show build finished in one slice")
		}
		w.hideSection(reviewdoc.SectionGenerated, true)
		curZ := hstItems(w, "empty.txt")[0]
		if curZ.State != reviewdoc.Reviewed {
			t.Fatalf("premise: empty.txt not Reviewed before untick (%v)", curZ.State)
		}
		w.markItem(curZ) // unticks z0 mid-build (patch refused; cur.Doc still has z0 Reviewed, w.rv.shown has z0 Open)
		dsd1MidBuild(t, w)

		p := w.progressNow()
		shown := w.rv.shown.Progress()
		if p.LapsedItems != 0 || p.Lapsed != 0 || p.Reviewed != shown.Reviewed || p.Unreviewed != shown.Unreviewed {
			t.Errorf("unticked zero-text item mid-build still counted lapsed or wrong: progressNow=%+v shown=%+v", p, shown)
		}
		if p.Reviewed+p.Unreviewed+p.LapsedItems+p.Unmarkable != p.Total {
			t.Errorf("counts do not sum to Total: %+v", p)
		}
	})

	t.Run("open_cached_then_clean_merged_write_cannot_tick", func(t *testing.T) {
		w, _, _ := setup(t)
		z := hstItems(w, "empty.txt")[0]
		// Cache changedFolded while empty.txt is clean and z0 is Open.
		_ = w.changedFoldedList()

		_, release := p10finHoldReloads(t)
		defer release()
		dsd1MergeWrite(t, w, "empty.txt", "clean disk write\n")

		// Attempt to tick z0 over clean merged write: must refuse!
		w.markItem(z)
		if curIt, ok := w.rv.shown.Item(z.Content); ok && curIt.State == reviewdoc.Reviewed {
			t.Errorf("FALSE TICK: zero-text item z0 ticked over clean merged write")
		}
	})
}
