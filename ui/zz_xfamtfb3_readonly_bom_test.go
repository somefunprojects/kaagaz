package ui

import (
	"crypto/sha256"
	"os"
	"path/filepath"
	"testing"

	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/view"
)

// TestZZXfamtfb3ReadOnlyReloadWithBOMOrEncodingChangeFalseTick checks that a
// within-cap copy item whose open tab is read-only (invalid UTF-8 without BOM)
// refuses ticks (and drops MarkDone) after the disk file changes encoding or
// gains a BOM and the tab reloads before the review reloads.
//
// Document.Reload on a read-only buffer calls Buffer.ReloadReadOnly(ns), which
// replaces Snapshot.format with ns.Format() as well as Document.format.
// formatMovedSinceOpen(text, format) then compares equal formats and returns
// false, so computeChangedFolded and zeroTextTabChanged skip tabLoaded and
// markItem grants a false tick over the new BOM/encoding bytes.
func TestZZXfamtfb3ReadOnlyReloadWithBOMOrEncodingChangeFalseTick(t *testing.T) {
	bad := []byte("package a\n// bad \xff\nfunc A() int { return 111 }\n")
	for _, tc := range []struct {
		name string
		next []byte
	}{
		{
			name: "ValidUTF8WithBOM",
			next: []byte("\xEF\xBB\xBFpackage a\n// clean\nfunc A() int { return 999 }\n"),
		},
		{
			name: "InvalidUTF8WithBOM",
			next: []byte("\xEF\xBB\xBFpackage a\n// bad \xff\nfunc A() int { return 111 }\n"),
		},
		{
			name: "UTF16LEWithBOM",
			next: xfamtfb3EncodeUTF16LEBOM("package a\n// utf16\nfunc A() int { return 999 }\n"),
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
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
				t.Fatalf("premise: expected within-cap copy item, got guard=%v copy=%v pastCap=%v",
					snap.NeedsTabGuard(it.Content), snap.HasCopy(it.Content), snap.IsPastCap(it.Content))
			}
			painted := r.w.ReviewComposite().Doc
			_, release := p10finHoldReloads(t)
			defer release()

			if err := os.WriteFile(aPath, tc.next, 0o644); err != nil {
				t.Fatal(err)
			}
			doc := r.w.tabs["a.go"].doc
			doc.CheckDisk()
			doc.Reload()
			want := sha256.Sum256(tc.next)
			r.s.until("a.go reloaded with new format", func() bool {
				h, _, ok := doc.SeenAs()
				_, onDisk, mod, f, sure := doc.StampSure()
				return ok && h == want && onDisk && !mod && sure && f.BOM && !doc.Busy()
			})
			for range 3 {
				r.s.frame()
			}
			if r.w.ReviewComposite().Doc != painted {
				t.Fatal("premise: held reload was painted")
			}

			r.w.markItem(it)
			if cur, ok := r.w.rv.shown.Item(it.Content); ok && cur.State == reviewdoc.Reviewed {
				t.Errorf("FALSE TICK (%s): markItem ticked within-cap copy item a.go after read-only Reload changed BOM/encoding (%q)", tc.name, r.w.Message())
			}
		})
	}

	t.Run("TickedReadOnlyCopyKeepsMarkDoneOnBOMReload", func(t *testing.T) {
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

		sec := it.Section()
		ff3PressSectionBox(t, r.w, r.s, sec)
		if box := sectionBoxOf(t, r.w, sec); box != view.MarkDone {
			t.Fatalf("premise: section box is %v, want MarkDone", box)
		}
		painted := r.w.ReviewComposite().Doc
		_, release := p10finHoldReloads(t)
		defer release()

		bomNext := []byte("\xEF\xBB\xBFpackage a\n// bad \xff\nfunc A() int { return 111 }\n")
		if err := os.WriteFile(aPath, bomNext, 0o644); err != nil {
			t.Fatal(err)
		}
		doc := r.w.tabs["a.go"].doc
		doc.CheckDisk()
		doc.Reload()
		want := sha256.Sum256(bomNext)
		r.s.until("a.go reloaded with BOM", func() bool {
			h, _, ok := doc.SeenAs()
			_, onDisk, mod, f, sure := doc.StampSure()
			return ok && h == want && onDisk && !mod && sure && f.BOM && !doc.Busy()
		})
		for range 3 {
			r.s.frame()
		}
		if r.w.ReviewComposite().Doc != painted {
			t.Fatal("premise: held reload was painted")
		}

		if box := sectionBoxOf(t, r.w, sec); box == view.MarkDone {
			t.Errorf("FALSE MarkDone: section box stayed MarkDone after read-only Reload added a UTF-8 BOM")
		}
	})
}
