package ui

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/view"
)

func xfamtfbEncodeUTF16LEBOM(s string) []byte {
	var buf bytes.Buffer
	d := view.NewDocument(s, buffer.Options{})
	if err := view.EncodeAs(&buf, d.Buf.Snapshot(), buffer.Format{Encoding: buffer.UTF16LE, BOM: true}); err != nil {
		panic(err)
	}
	return buf.Bytes()
}

// TestZZXfamtfbUnfoldedLiveItemBOMOrEncodingMergeFalseTick checks that an
// ordinary unfolded live review item (NeedsTabGuard=false) refuses ticks after
// a UTF-8 BOM or UTF-16LE encoding change with identical text merges cleanly
// into its open tab while the painted review still holds the pre-change bytes.
//
// excerpt.drifted() compares only decoded snap.Text() (ignoring BOM and
// encoding), computeChangedFolded skips unfolded live items, and
// zeroTextTabChanged returns false for !NeedsTabGuard, so markItem grants a
// false tick over bytes that will be saved with a different BOM or encoding.
func TestZZXfamtfbUnfoldedLiveItemBOMOrEncodingMergeFalseTick(t *testing.T) {
	for _, tc := range []struct {
		name  string
		bytes func(text string) []byte
	}{
		{
			name:  "UTF8BOMAdded",
			bytes: func(text string) []byte { return append([]byte{0xEF, 0xBB, 0xBF}, []byte(text)...) },
		},
		{
			name:  "UTF16LEWithBOM",
			bytes: xfamtfbEncodeUTF16LEBOM,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newR77(t, func(r *r77Rig) {
				r.write("a.go", "package p\n\nfunc A() int {\n\treturn 1\n}\n")
			})
			aPath := filepath.Join(r.w.cfg.Root, "a.go")
			if err := os.WriteFile(aPath, []byte("package p\n\nfunc A() int {\n\treturn 2\n}\n"), 0o644); err != nil {
				t.Fatal(err)
			}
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
			if err := r.w.Open(r.s.h, aPath, nil); err != nil {
				t.Fatal(err)
			}
			r.s.until("a.go open and clean", func() bool {
				tb := r.w.tabs["a.go"]
				return tb != nil && tb.doc != nil && tb.doc.OnDisk() && !tb.doc.Modified()
			})
			r.s.frame()

			snap := r.w.rv.code.src.Current()
			if snap.NeedsTabGuard(it.Content) {
				t.Fatalf("premise: expected unfolded live item (!NeedsTabGuard)")
			}
			painted := r.w.ReviewComposite().Doc
			_, release := p10finHoldReloads(t)
			defer release()

			tb := r.w.tabs["a.go"]
			loadText := tb.doc.Buf.Snapshot().Text().String()
			xfamtfbMergeClean(t, tb.doc, aPath, tc.bytes(loadText))
			for range 3 {
				r.s.frame()
			}
			if r.w.ReviewComposite().Doc != painted {
				t.Fatal("premise: held reload was painted")
			}

			r.w.markItem(it)
			if cur, ok := r.w.rv.shown.Item(it.Content); ok && cur.State == reviewdoc.Reviewed {
				t.Errorf("FALSE TICK (%s): markItem ticked unfolded live item a.go after format/BOM change merged into its tab (%q)", tc.name, r.w.Message())
			}
		})
	}
}

// TestZZXfamtfbTickedUnfoldedLiveItemBOMMergeKeepsMarkDone checks that an
// already-ticked unfolded live item drops MarkDone on its section box when a
// UTF-8 BOM merges cleanly into its open tab before the review reloads.
func TestZZXfamtfbTickedUnfoldedLiveItemBOMMergeKeepsMarkDone(t *testing.T) {
	r := newR77(t, func(r *r77Rig) {
		r.write("a.go", "package p\n\nfunc A() int {\n\treturn 1\n}\n")
	})
	aPath := filepath.Join(r.w.cfg.Root, "a.go")
	if err := os.WriteFile(aPath, []byte("package p\n\nfunc A() int {\n\treturn 2\n}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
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
	if err := r.w.Open(r.s.h, aPath, nil); err != nil {
		t.Fatal(err)
	}
	r.s.until("a.go open and clean", func() bool {
		tb := r.w.tabs["a.go"]
		return tb != nil && tb.doc != nil && tb.doc.OnDisk() && !tb.doc.Modified()
	})
	r.s.frame()

	sec := it.Section()
	ff3PressSectionBox(t, r.w, r.s, sec)
	if box := sectionBoxOf(t, r.w, sec); box != view.MarkDone {
		t.Fatalf("premise: section box is %v, want MarkDone", box)
	}
	painted := r.w.ReviewComposite().Doc
	_, release := p10finHoldReloads(t)
	defer release()

	tb := r.w.tabs["a.go"]
	bomBytes := append([]byte{0xEF, 0xBB, 0xBF}, []byte(tb.doc.Buf.Snapshot().Text().String())...)
	xfamtfbMergeClean(t, tb.doc, aPath, bomBytes)
	for range 3 {
		r.s.frame()
	}
	if r.w.ReviewComposite().Doc != painted {
		t.Fatal("premise: held reload was painted")
	}

	if box := sectionBoxOf(t, r.w, sec); box == view.MarkDone {
		t.Errorf("FALSE MarkDone: section box stayed MarkDone after UTF-8 BOM merged into ticked unfolded live item a.go")
	}
}
