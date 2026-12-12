package ui

import (
	"bytes"
	"crypto/sha256"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/view"
)

func xfamtfbMergeClean(t *testing.T, doc *view.Document, path string, data []byte) {
	t.Helper()
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}
	want := sha256.Sum256(data)
	for end := time.Now().Add(20 * time.Second); ; {
		h, _, ok := doc.SeenAs()
		text, _, mod, f, sure := doc.StampSure()
		var enc bytes.Buffer
		if ok && h == want && !mod && sure && view.EncodeAs(&enc, text, f) == nil && sha256.Sum256(enc.Bytes()) == want {
			return
		}
		if time.Now().After(end) {
			t.Fatalf("premise: tab never merged write (ok=%v mod=%v sure=%v)", ok, mod, sure)
		}
		doc.CheckDisk()
		doc.MergeDisk(view.Agent)
		time.Sleep(5 * time.Millisecond)
	}
}

func xfamtfbWithinCapCopyRig(t *testing.T) (*r77Rig, *reviewdoc.Item, string) {
	t.Helper()
	r := newR77(t, func(r *r77Rig) {
		r.write("c.go", "package p\n\nfunc C() int {\n\treturn 1\n}\n")
	})
	cPath := filepath.Join(r.w.cfg.Root, "c.go")
	if err := os.WriteFile(cPath, []byte("package p\r\n\r\nfunc C() int {\r\n\treturn 2\r\n}\r\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	r.reload()

	var it *reviewdoc.Item
	for _, x := range r.w.rv.shown.Items {
		if x.NewPath == "c.go" {
			it = x
			break
		}
	}
	if it == nil {
		t.Fatal("premise: no c.go item")
	}
	if err := r.w.Open(r.s.h, cPath, nil); err != nil {
		t.Fatal(err)
	}
	r.s.until("c.go open and clean", func() bool {
		tb := r.w.tabs["c.go"]
		return tb != nil && tb.doc != nil && tb.doc.OnDisk() && !tb.doc.Modified()
	})
	r.s.frame()

	snap := r.w.rv.code.src.Current()
	if !snap.NeedsTabGuard(it.Content) || !snap.HasCopy(it.Content) || snap.IsPastCap(it.Content) {
		t.Fatalf("premise: expected unfolded within-cap copy item, got guard=%v copy=%v pastCap=%v",
			snap.NeedsTabGuard(it.Content), snap.HasCopy(it.Content), snap.IsPastCap(it.Content))
	}
	if snap.Drifted(it.Content) {
		t.Fatal("premise: expected !Drifted on copy item")
	}
	return r, it, cPath
}

// TestZZXfamtfbWithinCapCopyItemMergedOrSavedFalseTick checks that an unfolded
// within-cap copy item (NeedsTabGuard=true, HasCopy=true, IsPastCap=false)
// refuses ticks once its clean open tab holds bytes different from the painted
// review load: after a UTF-8 BOM merge, a CRLF-to-LF merge, an edited-and-saved
// tab, or deletion on disk followed by opening the missing file (!onDisk).
//
// In ui/foldfile.go, computeChangedFolded gates the NeedsTabGuard branch on
// `e.mod || unsure[name] || snap.IsPastCap(id)`, and zeroTextTabChanged returns
// false for `copied || !mod && !snap.IsPastCap(it.Content)`. As soon as a disk
// merge or save completes (or a deleted file is opened missing), mod==false and
// sure==true, so neither guard calls tabLoaded and markItem grants a false tick.
func TestZZXfamtfbWithinCapCopyItemMergedOrSavedFalseTick(t *testing.T) {
	t.Run("BOMMerged", func(t *testing.T) {
		r, it, cPath := xfamtfbWithinCapCopyRig(t)
		painted := r.w.ReviewComposite().Doc
		_, release := p10finHoldReloads(t)
		defer release()

		tb := r.w.tabs["c.go"]
		loadText := tb.doc.Buf.Snapshot().Text().String()
		bomBytes := append([]byte{0xEF, 0xBB, 0xBF}, []byte(loadText)...)
		xfamtfbMergeClean(t, tb.doc, cPath, bomBytes)
		for range 3 {
			r.s.frame()
		}
		if r.w.ReviewComposite().Doc != painted {
			t.Fatal("premise: held reload was painted")
		}

		if !r.w.changedFolded()[it.Content] {
			t.Errorf("within-cap copy item c.go counts unchanged in changedFolded after UTF-8 BOM merged into its tab")
		}
		r.w.markItem(it)
		if cur, ok := r.w.rv.shown.Item(it.Content); ok && cur.State == reviewdoc.Reviewed {
			t.Errorf("FALSE TICK: markItem ticked within-cap copy item c.go after UTF-8 BOM merged (%q)", r.w.Message())
		}
	})

	t.Run("CRLFToLFMerged", func(t *testing.T) {
		r, it, cPath := xfamtfbWithinCapCopyRig(t)
		painted := r.w.ReviewComposite().Doc
		_, release := p10finHoldReloads(t)
		defer release()

		tb := r.w.tabs["c.go"]
		lfBytes := bytes.ReplaceAll([]byte(tb.doc.Buf.Snapshot().Text().String()), []byte("\r\n"), []byte("\n"))
		xfamtfbMergeClean(t, tb.doc, cPath, lfBytes)
		for range 3 {
			r.s.frame()
		}
		if r.w.ReviewComposite().Doc != painted {
			t.Fatal("premise: held reload was painted")
		}

		if !r.w.changedFolded()[it.Content] {
			t.Errorf("within-cap copy item c.go counts unchanged in changedFolded after CRLF->LF merged into its tab")
		}
		r.w.markItem(it)
		if cur, ok := r.w.rv.shown.Item(it.Content); ok && cur.State == reviewdoc.Reviewed {
			t.Errorf("FALSE TICK: markItem ticked within-cap copy item c.go after CRLF->LF merged (%q)", r.w.Message())
		}
	})

	t.Run("EditAndSaveBeforeReload", func(t *testing.T) {
		r, it, _ := xfamtfbWithinCapCopyRig(t)
		painted := r.w.ReviewComposite().Doc
		_, release := p10finHoldReloads(t)
		defer release()

		tb := r.w.tabs["c.go"]
		s0 := tb.doc.Buf.Snapshot()
		newText := "package p\r\n\r\nfunc C() int {\r\n\treturn 999\r\n}\r\n"
		cs, err := change.New(s0.Text().Len(), change.Replace{Start: 0, End: s0.Text().Len(), Text: newText})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := tb.doc.Buf.Apply(buffer.Tx{Actor: view.Human, Base: s0.Rev(), Changes: cs}); err != nil {
			t.Fatal(err)
		}
		tb.doc.Save(false)
		r.s.until("save landed clean and sure", func() bool {
			_, _, mod, _, sure := tb.doc.StampSure()
			return !mod && sure && !tb.doc.Busy()
		})
		for range 3 {
			r.s.frame()
		}
		if r.w.ReviewComposite().Doc != painted {
			t.Fatal("premise: held reload was painted")
		}

		if !r.w.changedFolded()[it.Content] {
			t.Errorf("within-cap copy item c.go counts unchanged in changedFolded after edit+save before reload")
		}
		r.w.markItem(it)
		if cur, ok := r.w.rv.shown.Item(it.Content); ok && cur.State == reviewdoc.Reviewed {
			t.Errorf("FALSE TICK: markItem ticked within-cap copy item c.go after edit+save before reload (%q)", r.w.Message())
		}
	})

	t.Run("ReadOnlyReloadedBeforeReviewReload", func(t *testing.T) {
		bad := []byte("package a\n// bad \xff\nfunc A() int { return 111 }\n")
		changed := []byte("package a\n// changed\nfunc A() int { return 999 }\n")

		r := newR77(t, func(r *r77Rig) {
			r.write("a.go", "package a\n\nfunc A() int { return 0 }\n")
		})
		aPath := filepath.Join(r.w.cfg.Root, "a.go")
		if err := os.WriteFile(aPath, bad, 0o644); err != nil {
			t.Fatal(err)
		}
		r.reload()

		var it *reviewdoc.Item
		for _, x := range r.w.rv.shown.Items {
			if x.Header.Title == "a.go" {
				it = x
				break
			}
		}
		if it == nil {
			t.Fatal("premise: no a.go item")
		}
		if err := r.w.Open(r.s.h, aPath, nil); err != nil {
			t.Fatal(err)
		}
		r.s.until("a.go open read-only", func() bool {
			tb := r.w.tabs["a.go"]
			return tb != nil && tb.doc != nil && tb.doc.Buf.Snapshot().ReadOnly()
		})
		r.s.frame()

		snap := r.w.rv.code.src.Current()
		if !snap.NeedsTabGuard(it.Content) || !snap.HasCopy(it.Content) || snap.IsPastCap(it.Content) {
			t.Fatalf("premise: expected unfolded within-cap copy item, got guard=%v copy=%v pastCap=%v",
				snap.NeedsTabGuard(it.Content), snap.HasCopy(it.Content), snap.IsPastCap(it.Content))
		}
		painted := r.w.ReviewComposite().Doc
		_, release := p10finHoldReloads(t)
		defer release()

		if err := os.WriteFile(aPath, changed, 0o644); err != nil {
			t.Fatal(err)
		}
		doc := r.w.tabs["a.go"].doc
		doc.CheckDisk()
		doc.Reload()
		want := sha256.Sum256(changed)
		r.s.until("a.go reloaded clean and sure", func() bool {
			h, _, ok := doc.SeenAs()
			_, onDisk, mod, _, sure := doc.StampSure()
			return ok && h == want && onDisk && !mod && sure && !doc.Busy()
		})
		for range 3 {
			r.s.frame()
		}
		if r.w.ReviewComposite().Doc != painted {
			t.Fatal("premise: held reload was painted")
		}

		if !r.w.changedFolded()[it.Content] {
			t.Errorf("within-cap read-only copy item a.go counts unchanged in changedFolded after Reload before review reload")
		}
		r.w.markItem(it)
		if cur, ok := r.w.rv.shown.Item(it.Content); ok && cur.State == reviewdoc.Reviewed {
			t.Errorf("FALSE TICK: markItem ticked within-cap read-only copy item a.go after Reload brought in new bytes (%q)", r.w.Message())
		}
	})
}

// TestZZXfamtfbTickedWithinCapCopyItemBOMMergeKeepsMarkDone checks that an
// already-ticked unfolded within-cap copy item drops MarkDone on its section
// box once a UTF-8 BOM merges cleanly into its open tab before the review reloads.
func TestZZXfamtfbTickedWithinCapCopyItemBOMMergeKeepsMarkDone(t *testing.T) {
	r, it, cPath := xfamtfbWithinCapCopyRig(t)
	sec := it.Section()
	ff3PressSectionBox(t, r.w, r.s, sec)
	if box := sectionBoxOf(t, r.w, sec); box != view.MarkDone {
		t.Fatalf("premise: section box is %v, want MarkDone", box)
	}
	painted := r.w.ReviewComposite().Doc
	_, release := p10finHoldReloads(t)
	defer release()

	tb := r.w.tabs["c.go"]
	bomBytes := append([]byte{0xEF, 0xBB, 0xBF}, []byte(tb.doc.Buf.Snapshot().Text().String())...)
	xfamtfbMergeClean(t, tb.doc, cPath, bomBytes)
	for range 3 {
		r.s.frame()
	}
	if r.w.ReviewComposite().Doc != painted {
		t.Fatal("premise: held reload was painted")
	}

	if box := sectionBoxOf(t, r.w, sec); box == view.MarkDone {
		t.Errorf("FALSE MarkDone: section box stayed MarkDone after UTF-8 BOM merged into ticked copy item c.go")
	}
}
