package ui

import (
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/review/changeset"
	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/view"
)

// TestZZXfamUnsureCopyItemFalseTickOnSaveDiskChanged checks that an unfolded
// copy item (NeedsTabGuard=true, HasCopy=true, IsPastCap=false) whose clean
// open tab is unsure per Document.StampSure (SaveDiskChanged: read-only file
// modified on disk, file deleted on disk, or disk write pending merge) is
// reported changed by changedFolded and refused by markItem.
//
// In ui/foldfile.go computeChangedFolded, the NeedsTabGuard branch checks
// `e.mod || snap.IsPastCap(id)` without checking `unsure[name]`, so copyCS
// stays empty and `unsure[name]` is dropped; zeroTextTabChanged returns false
// for HasCopy items. markItem then grants a tick even though StampSure()
// returned sure=false.
func TestZZXfamUnsureCopyItemFalseTickOnSaveDiskChanged(t *testing.T) {
	t.Run("ReadOnlyBadUTF8ModifiedOnDisk", func(t *testing.T) {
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
			t.Fatalf("premise: expected review item for a.go, got %+v", r.w.ReviewItems())
		}
		if sum, ok := r.w.rv.shown.Ledger.ChangeSet.TargetSum("a.go"); !ok || sum != changeset.SumOf(bad) {
			t.Fatalf("premise: unexpected TargetSum for a.go: ok=%v", ok)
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
		if snap.Drifted(it.Content) {
			t.Fatal("premise: expected !Drifted on copy item")
		}

		if err := os.WriteFile(aPath, changed, 0o644); err != nil {
			t.Fatal(err)
		}
		doc := r.w.tabs["a.go"].doc
		doc.CheckDisk()
		st, _ := doc.Status()
		_, _, mod, _, sure := doc.StampSure()
		if st != view.SaveDiskChanged || doc.CanMergeDisk() || sure || mod {
			t.Fatalf("premise: expected SaveDiskChanged !CanMergeDisk !sure !mod, got st=%v canMerge=%v sure=%v mod=%v",
				st, doc.CanMergeDisk(), sure, mod)
		}
		// pollTab watches SeenHash, so even after frames the review stays stale.
		r.s.frame()

		if got := r.w.changedFolded(); !got[it.Content] {
			t.Errorf("unfolded copy item a.go with SaveDiskChanged (!sure) counts unchanged in changedFolded()")
		}
		r.w.markItem(it)
		if cur, ok := r.w.rv.shown.Item(it.Content); ok && cur.State == reviewdoc.Reviewed {
			t.Errorf("FALSE TICK: markItem ticked unfolded read-only copy item a.go after CheckDisk detected disk modification (%q)", r.w.Message())
		}
	})

	for _, tc := range []struct {
		name   string
		delete bool
	}{
		{"EditableCopyDeletedOnDisk", true},
		{"EditableCopyPendingDiskWrite", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// A CRLF line-ending change on an editable file binds as a within-cap copy
			// (NeedsTabGuard=true, HasCopy=true, IsPastCap=false, ReadOnly=false).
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
				t.Fatalf("premise: expected review item for c.go, got %+v", r.w.ReviewItems())
			}
			if err := r.w.Open(r.s.h, cPath, nil); err != nil {
				t.Fatal(err)
			}
			r.s.until("c.go open and clean", func() bool {
				tb := r.w.tabs["c.go"]
				return tb != nil && tb.doc != nil && tb.doc.OnDisk() && !tb.doc.Modified() && !tb.doc.Buf.Snapshot().ReadOnly()
			})
			r.s.frame()

			snap := r.w.rv.code.src.Current()
			if !snap.NeedsTabGuard(it.Content) || !snap.HasCopy(it.Content) || snap.IsPastCap(it.Content) {
				t.Fatalf("premise: expected unfolded within-cap copy item, got guard=%v copy=%v pastCap=%v",
					snap.NeedsTabGuard(it.Content), snap.HasCopy(it.Content), snap.IsPastCap(it.Content))
			}
			if snap.Drifted(it.Content) {
				t.Fatal("premise: expected !Drifted on CRLF copy item")
			}

			if tc.delete {
				if err := os.Remove(cPath); err != nil {
					t.Fatal(err)
				}
			} else {
				if err := os.WriteFile(cPath, []byte("package p\r\n\r\nfunc C() int {\r\n\treturn 999\r\n}\r\n"), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			doc := r.w.tabs["c.go"].doc
			doc.CheckDisk()
			st, why := doc.Status()
			_, _, mod, _, sure := doc.StampSure()
			if st != view.SaveDiskChanged || sure || mod {
				t.Fatalf("premise: expected SaveDiskChanged !sure !mod, got st=%v why=%q sure=%v mod=%v", st, why, sure, mod)
			}
			if tc.delete {
				r.s.frame()
			}

			if got := r.w.changedFolded(); !got[it.Content] {
				t.Errorf("%s: unfolded copy item c.go with SaveDiskChanged (!sure) counts unchanged in changedFolded()", tc.name)
			}
			r.w.markItem(it)
			if cur, ok := r.w.rv.shown.Item(it.Content); ok && cur.State == reviewdoc.Reviewed {
				t.Errorf("FALSE TICK (%s): markItem ticked unfolded copy item c.go while StampSure is unsure (%q)", tc.name, r.w.Message())
			}
		})
	}
}

// TestZZXfamUnsureTickedCopyItemKeepsMarkDoneOnDeletedDisk checks that an
// already-ticked unfolded copy item drops MarkDone on its section box when its
// clean open tab detects deletion on disk (SaveDiskChanged, StampSure sure=false).
func TestZZXfamUnsureTickedCopyItemKeepsMarkDoneOnDeletedDisk(t *testing.T) {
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
		t.Fatalf("premise: expected review item for c.go")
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

	sec := it.Section()
	ff3PressSectionBox(t, r.w, r.s, sec)
	if box := sectionBoxOf(t, r.w, sec); box != view.MarkDone {
		t.Fatalf("premise: section box is %v, want MarkDone", box)
	}

	if err := os.Remove(cPath); err != nil {
		t.Fatal(err)
	}
	doc := r.w.tabs["c.go"].doc
	doc.CheckDisk()
	if _, _, _, _, sure := doc.StampSure(); sure {
		t.Fatal("premise: StampSure returned sure=true after CheckDisk detected deletion")
	}
	r.s.frame()

	if box := sectionBoxOf(t, r.w, sec); box == view.MarkDone {
		t.Errorf("FALSE MarkDone: section box stayed MarkDone after CheckDisk detected deletion of ticked copy item c.go")
	}
}

// TestZZXfamPastCapFormatBOMMergeFalseTick checks that an unfolded past-cap
// file (IsPastCap=true, NeedsTabGuard=true, HasCopy=true) is not false-ticked
// after a UTF-8 BOM is added on disk and merges cleanly into its open tab
// before the review reloads. Because changedFoldedCached ignores StampSure's
// format and tabLoaded hashes snap.Encode(h) (the buffer's open no-BOM format)
// instead of view.EncodeAs(h, snap, format), both the cache hit and a fresh
// compute report the file unchanged and markItem grants a tick.
func TestZZXfamPastCapFormatBOMMergeFalseTick(t *testing.T) {
	dir := t.TempDir()
	root := filepath.Join(dir, "ws")
	files := map[string]string{"open.txt": "open\n"}
	for i := range 66 {
		p := fmt.Sprintf("m%02d.go", i)
		files[p] = fmt.Sprintf("package p\n\nfunc M%02d() int { return 1 }\n", i)
	}
	if _, err := NewScratchWorkspace(root, files); err != nil {
		t.Fatal(err)
	}
	for i := range 66 {
		p := fmt.Sprintf("m%02d.go", i)
		body := fmt.Sprintf("package p\n\nfunc M%02d() int { return 2 }\n", i)
		if err := os.WriteFile(filepath.Join(root, p), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	l, err := OpenLoop(LoopOptions{
		Root:        root,
		Base:        "HEAD",
		StateDir:    filepath.Join(dir, "state"),
		Open:        "open.txt",
		Font:        testFont(),
		ManualAgent: true,
		Strict:      true,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	w := l.W
	s := newSurface(t, w)
	s.size = port.Point{X: 1100, Y: 500}
	s.settle()
	s.until("review loaded with past-cap items", func() bool {
		return w.CodeView() && !w.Busy() && !w.codeBuilding() && w.rv.shown != nil && len(w.ReviewItems()) >= 66
	})
	for range 3 {
		s.frame()
	}

	snap := w.rv.code.src.Current()
	var it *reviewdoc.Item
	for _, x := range w.rv.shown.Items {
		if snap.IsPastCap(x.Content) && snap.NeedsTabGuard(x.Content) && snap.HasCopy(x.Content) {
			it = x
			break
		}
	}
	if it == nil {
		t.Fatal("premise: no unfolded past-cap copy item found")
	}
	pPath := filepath.Join(w.cfg.Root, filepath.FromSlash(it.NewPath))
	if err := w.Open(s.h, pPath, nil); err != nil {
		t.Fatal(err)
	}
	s.until("past-cap file tab open and clean", func() bool {
		tb := w.tabs[it.NewPath]
		return tb != nil && tb.doc != nil && tb.doc.OnDisk() && !tb.doc.Modified()
	})
	s.frame()

	tb := w.tabs[it.NewPath]
	loadText := tb.doc.Buf.Snapshot().Text().String()
	// Warm the fold cache while clean and matching the load.
	if got := w.changedFolded(); got[it.Content] {
		t.Fatalf("premise: clean past-cap %s counts changed before BOM write", it.NewPath)
	}

	// Add a UTF-8 BOM on disk and merge into the tab (with no frame, so the
	// review still holds the pre-BOM load).
	bomBytes := append([]byte{0xEF, 0xBB, 0xBF}, []byte(loadText)...)
	wantHash := sha256.Sum256(bomBytes)
	if err := os.WriteFile(pPath, bomBytes, 0o644); err != nil {
		t.Fatal(err)
	}
	for end := time.Now().Add(20 * time.Second); ; {
		h, fmt_, ok := tb.doc.SeenAs()
		_, _, mod, sf, sure := tb.doc.StampSure()
		if ok && h == wantHash && fmt_.BOM && sf.BOM && !mod && sure {
			break
		}
		if time.Now().After(end) {
			t.Fatalf("premise: %s tab never merged BOM write (ok=%v bom=%v mod=%v sure=%v)", it.NewPath, ok, fmt_.BOM, mod, sure)
		}
		tb.doc.CheckDisk()
		tb.doc.MergeDisk(view.Agent)
		time.Sleep(5 * time.Millisecond)
	}

	// Cache-hit path (rev, onDisk, mod all unchanged).
	if got := w.changedFolded(); !got[it.Content] {
		t.Errorf("past-cap %s counts unchanged on cache hit after UTF-8 BOM merged into its tab", it.NewPath)
	}
	// Cache-miss path (tabLoaded hashes snap.Encode instead of view.EncodeAs with format).
	w.rv.code.changed.snap = nil
	if got := w.changedFolded(); !got[it.Content] {
		t.Errorf("past-cap %s counts unchanged on fresh compute after UTF-8 BOM merged into its tab", it.NewPath)
	}
	w.markItem(it)
	if cur, ok := w.rv.shown.Item(it.Content); ok && cur.State == reviewdoc.Reviewed {
		t.Errorf("FALSE TICK: markItem ticked unfolded past-cap %s after a UTF-8 BOM was added on disk and merged (%q)", it.NewPath, w.Message())
	}
}

// TestZZXfamTickedFoldedFileFormatBOMMergeKeepsMarkDone checks that a file
// ticked while unfolded and then folded drops MarkDone on its file head and
// section box when a UTF-8 BOM is added on disk and merges cleanly into its
// open tab while the review reload is held.
func TestZZXfamTickedFoldedFileFormatBOMMergeKeepsMarkDone(t *testing.T) {
	l, s := fcSurface(t, 2)
	defer l.Close()
	w := l.W
	fcTabsCaughtUp(t, l, s, 2)

	if err := w.Open(s.h, "b/b.go", nil); err != nil {
		t.Fatal(err)
	}
	s.until("b/b.go tab open", func() bool { return w.tabs["b/b.go"] != nil })

	ff3PressSectionBox(t, w, s, reviewdoc.SectionCode)
	ffFold(t, w, s, "b/b.go", true)
	if box := lateFileBox(t, w, "b/b.go"); box != view.MarkDone {
		t.Fatalf("premise: folded b/b.go box is %v, want MarkDone", box)
	}
	if box := sectionBoxOf(t, w, reviewdoc.SectionCode); box != view.MarkDone {
		t.Fatalf("premise: SectionCode box is %v, want MarkDone", box)
	}
	painted := w.ReviewComposite().Doc

	_, release := p10finHoldReloads(t)
	defer release()

	tb := w.tabs["b/b.go"]
	loadText := tb.doc.Buf.Snapshot().Text().String()
	bomBytes := append([]byte{0xEF, 0xBB, 0xBF}, []byte(loadText)...)
	wantHash := sha256.Sum256(bomBytes)
	bPath := filepath.Join(w.cfg.Root, "b", "b.go")
	if err := os.WriteFile(bPath, bomBytes, 0o644); err != nil {
		t.Fatal(err)
	}
	for end := time.Now().Add(20 * time.Second); ; {
		h, fmt_, ok := tb.doc.SeenAs()
		_, _, mod, sf, sure := tb.doc.StampSure()
		if ok && h == wantHash && fmt_.BOM && sf.BOM && !mod && sure {
			break
		}
		if time.Now().After(end) {
			t.Fatalf("premise: b/b.go tab never merged BOM write (ok=%v bom=%v mod=%v sure=%v)", ok, fmt_.BOM, mod, sure)
		}
		tb.doc.CheckDisk()
		tb.doc.MergeDisk(view.Agent)
		time.Sleep(5 * time.Millisecond)
	}
	for range 3 {
		s.frame()
	}
	if w.ReviewComposite().Doc != painted {
		t.Fatal("premise: held reload was painted")
	}

	if box := lateFileBox(t, w, "b/b.go"); box == view.MarkDone {
		t.Errorf("FALSE MarkDone: folded b/b.go box stayed MarkDone after UTF-8 BOM merged into its tab")
	}
	if box := sectionBoxOf(t, w, reviewdoc.SectionCode); box == view.MarkDone {
		t.Errorf("FALSE MarkDone: SectionCode box stayed MarkDone after UTF-8 BOM merged into folded b/b.go's tab")
	}
}
