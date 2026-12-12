package ui

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/view"
)

// TestZZXfamTfrCopyOpenedAfterSameFormatDiskWriteFalseTick checks that a
// within-cap copy item (NeedsTabGuard=true, HasCopy=true, IsPastCap=false)
// refuses ticks and drops MarkDone when its tab is opened after a same-format
// disk write while the painted review still shows the earlier load.
//
// tabMoved only sets held=true if a tab was previously observed holding the
// load's bytes. When no tab was open at load (or the tab never ran a frame
// holding the load's bytes), opening the tab over new same-format bytes gives
// moved=true, held=false, formatMoved=false, so computeChangedFolded skips the
// item and markItem grants a false tick (and a ticked item keeps MarkDone).
func TestZZXfamTfrCopyOpenedAfterSameFormatDiskWriteFalseTick(t *testing.T) {
	setupCopyNoTab := func(t *testing.T) (*r77Rig, *reviewdoc.Item, string) {
		t.Helper()
		r := newR77(t, func(r *r77Rig) {
			r.write("c.txt", "line 1\n")
		})
		cPath := filepath.Join(r.w.cfg.Root, "c.txt")
		if err := os.WriteFile(cPath, []byte("line 2 \xff\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		r.reload()

		var it *reviewdoc.Item
		for _, x := range r.w.rv.shown.Items {
			if x.NewPath == "c.txt" {
				it = x
				break
			}
		}
		if it == nil {
			t.Fatal("premise: no c.txt item")
		}
		if r.w.tabs["c.txt"] != nil {
			t.Fatal("premise: c.txt tab should not be open yet")
		}
		snap := r.w.rv.code.src.Current()
		if !snap.NeedsTabGuard(it.Content) || !snap.HasCopy(it.Content) || snap.IsPastCap(it.Content) {
			t.Fatalf("premise: expected within-cap copy item, got guard=%v copy=%v pastCap=%v",
				snap.NeedsTabGuard(it.Content), snap.HasCopy(it.Content), snap.IsPastCap(it.Content))
		}
		return r, it, cPath
	}

	t.Run("UntickedFalseTick", func(t *testing.T) {
		r, it, cPath := setupCopyNoTab(t)
		painted := r.w.ReviewComposite().Doc
		_, release := p10finHoldReloads(t)
		defer release()

		// Disk changes in the same format (UTF-8 LF, no BOM) before the review reloads.
		if err := os.WriteFile(cPath, []byte("line 999\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		// User opens c.txt after the disk write: the tab holds the new bytes cleanly.
		if err := r.w.Open(r.s.h, cPath, nil); err != nil {
			t.Fatal(err)
		}
		r.s.until("c.txt open with new bytes", func() bool {
			tb := r.w.tabs["c.txt"]
			return tb != nil && tb.doc != nil && tb.doc.OnDisk() && !tb.doc.Modified()
		})
		for range 3 {
			r.s.frame()
		}
		if r.w.ReviewComposite().Doc != painted {
			t.Fatal("premise: held reload was painted")
		}

		r.w.markItem(it)
		if cur, ok := r.w.rv.shown.Item(it.Content); ok && cur.State == reviewdoc.Reviewed {
			t.Errorf("FALSE TICK: within-cap copy item c.txt ticked when tab opened after same-format disk write (%q)", r.w.Message())
		}
	})

	t.Run("TickedKeepsMarkDone", func(t *testing.T) {
		r, it, cPath := setupCopyNoTab(t)
		sec := it.Section()
		ff3PressSectionBox(t, r.w, r.s, sec)
		if box := sectionBoxOf(t, r.w, sec); box != view.MarkDone {
			t.Fatalf("premise: section box is %v, want MarkDone", box)
		}
		painted := r.w.ReviewComposite().Doc
		_, release := p10finHoldReloads(t)
		defer release()

		if err := os.WriteFile(cPath, []byte("line 999\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := r.w.Open(r.s.h, cPath, nil); err != nil {
			t.Fatal(err)
		}
		r.s.until("c.txt open with new bytes", func() bool {
			tb := r.w.tabs["c.txt"]
			return tb != nil && tb.doc != nil && tb.doc.OnDisk() && !tb.doc.Modified()
		})
		for range 3 {
			r.s.frame()
		}
		if r.w.ReviewComposite().Doc != painted {
			t.Fatal("premise: held reload was painted")
		}

		if box := sectionBoxOf(t, r.w, sec); box == view.MarkDone {
			t.Errorf("FALSE MarkDone: ticked within-cap copy item c.txt kept MarkDone after tab opened over new same-format bytes")
		}
	})
}
