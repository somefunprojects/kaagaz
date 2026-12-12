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
	"github.com/somefunprojects/kaagaz/view"
)

func xfamtfb3EncodeUTF16LEBOM(s string) []byte {
	var buf bytes.Buffer
	d := view.NewDocument(s, buffer.Options{})
	if err := view.EncodeAs(&buf, d.Buf.Snapshot(), buffer.Format{Encoding: buffer.UTF16LE, BOM: true}); err != nil {
		panic(err)
	}
	return buf.Bytes()
}

func xfamtfb3EncodeUTF16LENoBOM(s string) []byte {
	var buf bytes.Buffer
	d := view.NewDocument(s, buffer.Options{})
	if err := view.EncodeAs(&buf, d.Buf.Snapshot(), buffer.Format{Encoding: buffer.UTF16LE, BOM: false}); err != nil {
		panic(err)
	}
	return buf.Bytes()
}

func xfamtfb3MergeClean(t *testing.T, doc *view.Document, path string, data []byte) {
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

func xfamtfb3WithinCapCopyRig(t *testing.T) (*r77Rig, *reviewdoc.Item, string) {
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
	return r, it, cPath
}

// TestZZXfamtfb3FormatABAGrantsFalseTick attacks formatMovedSinceOpen(text, format):
// when a tab opened in format X, the file moved to format Y and the review
// loaded Y, and then format X merged back into the clean tab before the review
// reloaded, text.Format() (open-time X) equals StampSure's format (current X),
// so formatMovedSinceOpen returns false. Plain files, within-cap copies, and
// within-cap zero-text items all skip tabLoaded and grant a false tick (and a
// ticked item keeps MarkDone) over X bytes while the painted review saw Y.
func TestZZXfamtfb3FormatABAGrantsFalseTick(t *testing.T) {
	t.Run("PlainFileBOMAddedThenRemoved", func(t *testing.T) {
		r := newR77(t, func(r *r77Rig) {
			r.write("a.go", "package p\n\nfunc A() int {\n\treturn 1\n}\n")
		})
		aPath := filepath.Join(r.w.cfg.Root, "a.go")
		plain := []byte("package p\n\nfunc A() int {\n\treturn 2\n}\n")
		bom := append([]byte{0xEF, 0xBB, 0xBF}, plain...)
		if err := os.WriteFile(aPath, plain, 0o644); err != nil {
			t.Fatal(err)
		}
		r.reload()

		// Open tab in X (no BOM).
		if err := r.w.Open(r.s.h, aPath, nil); err != nil {
			t.Fatal(err)
		}
		r.s.until("a.go open in X", func() bool {
			tb := r.w.tabs["a.go"]
			return tb != nil && tb.doc != nil && tb.doc.OnDisk() && !tb.doc.Modified()
		})
		tb := r.w.tabs["a.go"]

		// Move X -> Y (UTF-8 BOM), merge into tab, and let the review load Y.
		xfamtfb3MergeClean(t, tb.doc, aPath, bom)
		r.reload()
		var it *reviewdoc.Item
		for _, x := range r.w.rv.shown.Items {
			if x.NewPath == "a.go" {
				it = x
				break
			}
		}
		if it == nil {
			t.Fatal("premise: no a.go item")
		}
		if snap := r.w.rv.code.src.Current(); snap.IsPastCap(it.Content) {
			t.Fatal("premise: expected within-cap item (!IsPastCap)")
		}
		painted := r.w.ReviewComposite().Doc
		_, release := p10finHoldReloads(t)
		defer release()

		// Move Y -> X (BOM removed) cleanly before review reloads.
		xfamtfb3MergeClean(t, tb.doc, aPath, plain)
		for range 3 {
			r.s.frame()
		}
		if r.w.ReviewComposite().Doc != painted {
			t.Fatal("premise: held reload was painted")
		}

		r.w.markItem(it)
		if cur, ok := r.w.rv.shown.Item(it.Content); ok && cur.State == reviewdoc.Reviewed {
			t.Errorf("FALSE TICK: a.go ticked after format moved X(no-BOM)->Y(BOM, loaded)->X(no-BOM) (%q)", r.w.Message())
		}
	})

	t.Run("TickedPlainFileABAKeepsMarkDone", func(t *testing.T) {
		r := newR77(t, func(r *r77Rig) {
			r.write("a.go", "package p\n\nfunc A() int {\n\treturn 1\n}\n")
		})
		aPath := filepath.Join(r.w.cfg.Root, "a.go")
		plain := []byte("package p\n\nfunc A() int {\n\treturn 2\n}\n")
		bom := append([]byte{0xEF, 0xBB, 0xBF}, plain...)
		if err := os.WriteFile(aPath, plain, 0o644); err != nil {
			t.Fatal(err)
		}
		r.reload()
		if err := r.w.Open(r.s.h, aPath, nil); err != nil {
			t.Fatal(err)
		}
		r.s.until("a.go open in X", func() bool {
			tb := r.w.tabs["a.go"]
			return tb != nil && tb.doc != nil && tb.doc.OnDisk() && !tb.doc.Modified()
		})
		tb := r.w.tabs["a.go"]

		xfamtfb3MergeClean(t, tb.doc, aPath, bom)
		r.reload()
		var it *reviewdoc.Item
		for _, x := range r.w.rv.shown.Items {
			if x.NewPath == "a.go" {
				it = x
				break
			}
		}
		if it == nil {
			t.Fatal("premise: no a.go item")
		}
		sec := it.Section()
		ff3PressSectionBox(t, r.w, r.s, sec)
		if box := sectionBoxOf(t, r.w, sec); box != view.MarkDone {
			t.Fatalf("premise: section box is %v, want MarkDone", box)
		}
		painted := r.w.ReviewComposite().Doc
		_, release := p10finHoldReloads(t)
		defer release()

		xfamtfb3MergeClean(t, tb.doc, aPath, plain)
		for range 3 {
			r.s.frame()
		}
		if r.w.ReviewComposite().Doc != painted {
			t.Fatal("premise: held reload was painted")
		}
		if box := sectionBoxOf(t, r.w, sec); box == view.MarkDone {
			t.Errorf("FALSE MarkDone: section box stayed MarkDone after X->Y(loaded)->X format return on a.go")
		}
	})

	t.Run("WithinCapCopyItemBOMAddedThenRemoved", func(t *testing.T) {
		r, _, cPath := xfamtfb3WithinCapCopyRig(t)
		tb := r.w.tabs["c.go"]
		plain := []byte(tb.doc.Buf.Snapshot().Text().String())
		bom := append([]byte{0xEF, 0xBB, 0xBF}, plain...)

		// Move X (CRLF no BOM) -> Y (CRLF + BOM) and let the review load Y.
		xfamtfb3MergeClean(t, tb.doc, cPath, bom)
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
		snap := r.w.rv.code.src.Current()
		if !snap.NeedsTabGuard(it.Content) || !snap.HasCopy(it.Content) || snap.IsPastCap(it.Content) {
			t.Fatalf("premise: expected within-cap copy item, got guard=%v copy=%v pastCap=%v",
				snap.NeedsTabGuard(it.Content), snap.HasCopy(it.Content), snap.IsPastCap(it.Content))
		}
		painted := r.w.ReviewComposite().Doc
		_, release := p10finHoldReloads(t)
		defer release()

		// Move Y -> X cleanly before review reloads.
		xfamtfb3MergeClean(t, tb.doc, cPath, plain)
		for range 3 {
			r.s.frame()
		}
		if r.w.ReviewComposite().Doc != painted {
			t.Fatal("premise: held reload was painted")
		}

		r.w.markItem(it)
		if cur, ok := r.w.rv.shown.Item(it.Content); ok && cur.State == reviewdoc.Reviewed {
			t.Errorf("FALSE TICK: within-cap copy item c.go ticked after X->Y(loaded)->X format return (%q)", r.w.Message())
		}
	})

	t.Run("ZeroTextItemBOMAddedThenRemoved", func(t *testing.T) {
		r := newR77(t, func(r *r77Rig) {
			r.write("m.go", "package p\n\nfunc M() int {\n\treturn 1\n}\n")
		})
		mPath := filepath.Join(r.w.cfg.Root, "m.go")
		if err := os.Chmod(mPath, 0o755); err != nil {
			t.Fatal(err)
		}
		r.reload()
		if err := r.w.Open(r.s.h, mPath, nil); err != nil {
			t.Fatal(err)
		}
		r.s.until("m.go open in X", func() bool {
			tb := r.w.tabs["m.go"]
			return tb != nil && tb.doc != nil && tb.doc.OnDisk() && !tb.doc.Modified()
		})
		tb := r.w.tabs["m.go"]
		plain := []byte(tb.doc.Buf.Snapshot().Text().String())
		bom := append([]byte{0xEF, 0xBB, 0xBF}, plain...)

		// Move X -> Y and let the review load Y.
		xfamtfb3MergeClean(t, tb.doc, mPath, bom)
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
		snap := r.w.rv.code.src.Current()
		if !snap.NeedsTabGuard(it.Content) || snap.HasCopy(it.Content) || snap.IsPastCap(it.Content) {
			t.Fatalf("premise: expected within-cap zero-text item, got guard=%v copy=%v pastCap=%v",
				snap.NeedsTabGuard(it.Content), snap.HasCopy(it.Content), snap.IsPastCap(it.Content))
		}
		painted := r.w.ReviewComposite().Doc
		_, release := p10finHoldReloads(t)
		defer release()

		xfamtfb3MergeClean(t, tb.doc, mPath, plain)
		for range 3 {
			r.s.frame()
		}
		if r.w.ReviewComposite().Doc != painted {
			t.Fatal("premise: held reload was painted")
		}

		r.w.markItem(it)
		if cur, ok := r.w.rv.shown.Item(it.Content); ok && cur.State == reviewdoc.Reviewed {
			t.Errorf("FALSE TICK: zero-text item m.go ticked after X->Y(loaded)->X format return (%q)", r.w.Message())
		}
	})

	t.Run("UTF16NoBOMToUTF16BOMToUTF8", func(t *testing.T) {
		// Tab opens UTF-16LE without BOM (decoded as UTF-8, BOM=false),
		// moves to UTF-16LE with BOM (review loads it), then moves to plain
		// UTF-8 (same decoded text, UTF-8, BOM=false) before review reloads.
		text := "hello\n"
		u16NoBOM := xfamtfb3EncodeUTF16LENoBOM(text)
		u16BOM := xfamtfb3EncodeUTF16LEBOM(text)

		r := newR77(t, func(r *r77Rig) {
			r.write("u.txt", "base\n")
		})
		uPath := filepath.Join(r.w.cfg.Root, "u.txt")
		if err := os.WriteFile(uPath, u16NoBOM, 0o644); err != nil {
			t.Fatal(err)
		}
		r.reload()
		if err := r.w.Open(r.s.h, uPath, nil); err != nil {
			t.Fatal(err)
		}
		r.s.until("u.txt open in UTF-16LE no-BOM", func() bool {
			tb := r.w.tabs["u.txt"]
			return tb != nil && tb.doc != nil && tb.doc.OnDisk() && !tb.doc.Modified()
		})
		tb := r.w.tabs["u.txt"]

		xfamtfb3MergeClean(t, tb.doc, uPath, u16BOM)
		r.reload()
		var it *reviewdoc.Item
		for _, x := range r.w.rv.shown.Items {
			if x.NewPath == "u.txt" {
				it = x
				break
			}
		}
		if it == nil {
			t.Fatal("premise: no u.txt item")
		}
		painted := r.w.ReviewComposite().Doc
		_, release := p10finHoldReloads(t)
		defer release()

		xfamtfb3MergeClean(t, tb.doc, uPath, []byte(text))
		for range 3 {
			r.s.frame()
		}
		if r.w.ReviewComposite().Doc != painted {
			t.Fatal("premise: held reload was painted")
		}

		r.w.markItem(it)
		if cur, ok := r.w.rv.shown.Item(it.Content); ok && cur.State == reviewdoc.Reviewed {
			t.Errorf("FALSE TICK: u.txt ticked after UTF-16LE(no-BOM)->UTF-16LE(BOM, loaded)->UTF-8(no-BOM) (%q)", r.w.Message())
		}
	})
}
