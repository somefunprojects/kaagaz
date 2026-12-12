package ui

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/view"
)

// TestZZXfamTfrDeletedFileReloadedMissingFalseTick checks that a within-cap
// copy or zero-text item refuses ticks (and drops MarkDone) after its file is
// deleted on disk and its open tab reloads (or opens) the missing file
// (!onDisk, !mod, sure=true).
//
// tabMoved starts with `if !e.hashed || !e.onDisk { return false, false, false }`,
// and computeChangedFolded's copy guard only runs on `e.mod || unsure || IsPastCap`,
// so a clean tab holding a missing file (!onDisk) is treated as unchanged.
func TestZZXfamTfrDeletedFileReloadedMissingFalseTick(t *testing.T) {
	t.Run("WithinCapCopyReloadedMissing", func(t *testing.T) {
		r, it, cPath := xfamtfbWithinCapCopyRig(t)
		painted := r.w.ReviewComposite().Doc
		_, release := p10finHoldReloads(t)
		defer release()

		if err := os.Remove(cPath); err != nil {
			t.Fatal(err)
		}
		doc := r.w.tabs["c.go"].doc
		doc.CheckDisk()
		doc.Reload()
		r.s.until("c.go reloaded missing", func() bool {
			_, onDisk, mod, _, sure := doc.StampSure()
			return !onDisk && !mod && sure && !doc.Busy()
		})
		for range 3 {
			r.s.frame()
		}
		if r.w.ReviewComposite().Doc != painted {
			t.Fatal("premise: held reload was painted")
		}

		r.w.markItem(it)
		if cur, ok := r.w.rv.shown.Item(it.Content); ok && cur.State == reviewdoc.Reviewed {
			t.Errorf("FALSE TICK: within-cap copy item c.go ticked after disk deletion and tab Reload (!onDisk) (%q)", r.w.Message())
		}
	})

	t.Run("TickedWithinCapCopyReloadedMissingKeepsMarkDone", func(t *testing.T) {
		r, it, cPath := xfamtfbWithinCapCopyRig(t)
		sec := it.Section()
		ff3PressSectionBox(t, r.w, r.s, sec)
		if box := sectionBoxOf(t, r.w, sec); box != view.MarkDone {
			t.Fatalf("premise: section box is %v, want MarkDone", box)
		}
		painted := r.w.ReviewComposite().Doc
		_, release := p10finHoldReloads(t)
		defer release()

		if err := os.Remove(cPath); err != nil {
			t.Fatal(err)
		}
		doc := r.w.tabs["c.go"].doc
		doc.CheckDisk()
		doc.Reload()
		r.s.until("c.go reloaded missing", func() bool {
			_, onDisk, mod, _, sure := doc.StampSure()
			return !onDisk && !mod && sure && !doc.Busy()
		})
		for range 3 {
			r.s.frame()
		}
		if r.w.ReviewComposite().Doc != painted {
			t.Fatal("premise: held reload was painted")
		}

		if box := sectionBoxOf(t, r.w, sec); box == view.MarkDone {
			t.Errorf("FALSE MarkDone: ticked within-cap copy item c.go kept MarkDone after disk deletion and tab Reload (!onDisk)")
		}
	})

	t.Run("ZeroTextReloadedMissing", func(t *testing.T) {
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

		painted := r.w.ReviewComposite().Doc
		_, release := p10finHoldReloads(t)
		defer release()

		if err := os.Remove(mPath); err != nil {
			t.Fatal(err)
		}
		doc := r.w.tabs["m.go"].doc
		doc.CheckDisk()
		doc.Reload()
		r.s.until("m.go reloaded missing", func() bool {
			_, onDisk, mod, _, sure := doc.StampSure()
			return !onDisk && !mod && sure && !doc.Busy()
		})
		for range 3 {
			r.s.frame()
		}
		if r.w.ReviewComposite().Doc != painted {
			t.Fatal("premise: held reload was painted")
		}

		r.w.markItem(it)
		if cur, ok := r.w.rv.shown.Item(it.Content); ok && cur.State == reviewdoc.Reviewed {
			t.Errorf("FALSE TICK: zero-text item m.go ticked after disk deletion and tab Reload (!onDisk) (%q)", r.w.Message())
		}
	})
}
