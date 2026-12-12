package ui

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/view"
)

// TestZZXfamTfrZeroTextSameFormatBytesMovedFalseTick checks that an unfolded
// within-cap zero-text item (NeedsTabGuard=true, HasCopy=false, IsPastCap=false,
// e.g. a mode-only file change) refuses ticks and drops MarkDone when its clean
// open tab takes in new bytes of the same format before the review reloads.
//
// computeChangedFolded defines `copied := snap.NeedsTabGuard(id) && (snap.HasCopy(id) || snap.IsPastCap(id))`,
// excluding zero-text items from the `held && copied` refusal even when the tab
// was seen holding the load's bytes and then moved to different bytes.
func TestZZXfamTfrZeroTextSameFormatBytesMovedFalseTick(t *testing.T) {
	setupZeroText := func(t *testing.T) (*r77Rig, *reviewdoc.Item, string) {
		t.Helper()
		r := newR77(t, func(r *r77Rig) {
			r.write("m.go", "package p\n\nfunc M() int {\n\treturn 1\n}\n")
		})
		mPath := filepath.Join(r.w.cfg.Root, "m.go")
		if err := os.Chmod(mPath, 0o755); err != nil {
			t.Fatal(err)
		}
		r.reload()

		var it *reviewdoc.Item
		for _, x := range r.w.rv.shown.Items {
			if x.NewPath == "m.go" {
				it = x
				break
			}
		}
		if it == nil {
			t.Fatal("premise: no m.go item")
		}
		if err := r.w.Open(r.s.h, mPath, nil); err != nil {
			t.Fatal(err)
		}
		r.s.until("m.go open and clean", func() bool {
			tb := r.w.tabs["m.go"]
			return tb != nil && tb.doc != nil && tb.doc.OnDisk() && !tb.doc.Modified()
		})
		r.s.frame()

		snap := r.w.rv.code.src.Current()
		if !snap.NeedsTabGuard(it.Content) || snap.HasCopy(it.Content) || snap.IsPastCap(it.Content) {
			t.Fatalf("premise: expected within-cap zero-text item, got guard=%v copy=%v pastCap=%v",
				snap.NeedsTabGuard(it.Content), snap.HasCopy(it.Content), snap.IsPastCap(it.Content))
		}
		return r, it, mPath
	}

	t.Run("UntickedCleanMergeFalseTick", func(t *testing.T) {
		r, it, mPath := setupZeroText(t)
		painted := r.w.ReviewComposite().Doc
		_, release := p10finHoldReloads(t)
		defer release()

		tb := r.w.tabs["m.go"]
		xfamtfbMergeClean(t, tb.doc, mPath, []byte("package p\n\nfunc M() int {\n\treturn 999\n}\n"))
		for range 3 {
			r.s.frame()
		}
		if r.w.ReviewComposite().Doc != painted {
			t.Fatal("premise: held reload was painted")
		}

		r.w.markItem(it)
		if cur, ok := r.w.rv.shown.Item(it.Content); ok && cur.State == reviewdoc.Reviewed {
			t.Errorf("FALSE TICK: zero-text item m.go ticked after clean same-format merge replaced its text (%q)", r.w.Message())
		}
	})

	t.Run("TickedCleanMergeKeepsMarkDone", func(t *testing.T) {
		r, it, mPath := setupZeroText(t)
		sec := it.Section()
		ff3PressSectionBox(t, r.w, r.s, sec)
		if box := sectionBoxOf(t, r.w, sec); box != view.MarkDone {
			t.Fatalf("premise: section box is %v, want MarkDone", box)
		}
		painted := r.w.ReviewComposite().Doc
		_, release := p10finHoldReloads(t)
		defer release()

		tb := r.w.tabs["m.go"]
		xfamtfbMergeClean(t, tb.doc, mPath, []byte("package p\n\nfunc M() int {\n\treturn 999\n}\n"))
		for range 3 {
			r.s.frame()
		}
		if r.w.ReviewComposite().Doc != painted {
			t.Fatal("premise: held reload was painted")
		}

		if box := sectionBoxOf(t, r.w, sec); box == view.MarkDone {
			t.Errorf("FALSE MarkDone: ticked zero-text item m.go kept MarkDone after clean same-format merge replaced its text")
		}
	})
}
