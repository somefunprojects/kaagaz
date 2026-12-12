package ui

import (
	"bytes"
	"context"
	"crypto/sha256"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/view"
	"github.com/somefunprojects/kaagaz/view/filestore"
)

type xfamtfb3HoldSaveStore struct {
	filestore.Store
	entered chan struct{}
	release chan struct{}
	once    sync.Once
}

func (s *xfamtfb3HoldSaveStore) Replace(ctx context.Context, name string, expect filestore.Expect, newHash filestore.Hash, content []byte, opt filestore.Options) (filestore.Result, error) {
	s.once.Do(func() { close(s.entered) })
	<-s.release
	return s.Store.Replace(ctx, name, expect, newHash, content, opt)
}

// TestZZXfamtfb3LiveFormatMovedDroppedWhenDirtyOrUnsure attacks the gate
// `clean := !e.mod && !unsure[name]; formatMoved := clean && formatMovedSinceOpen(e.text, e.format)`
// in ui/foldfile.go computeChangedFolded.
//
// When a BOM or encoding change has merged into an open tab of an unfolded live
// item (!NeedsTabGuard), making the tab modified (an unsaved edit on another
// line/item, or a pending/in-flight save) OR making the tab unsure
// (SaveDiskChanged: disk deleted or another write waiting) flips `clean` to
// false, disables `formatMoved`, empties `liveCS`, and UN-REFUSES the item:
// markItem grants a false tick and a ticked item's section box flips back to
// MarkDone.
func TestZZXfamtfb3LiveFormatMovedDroppedWhenDirtyOrUnsure(t *testing.T) {
	baseTwoFuncs := "package p\n\nfunc A() int {\n\treturn 1\n}\n" +
		strings.Repeat("\n", 25) +
		"func B() int {\n\treturn 10\n}\n"
	editedTwoFuncs := "package p\n\nfunc A() int {\n\treturn 2\n}\n" +
		strings.Repeat("\n", 25) +
		"func B() int {\n\treturn 10\n}\n"

	setupTwoFunc := func(t *testing.T) (*r77Rig, *reviewdoc.Item, string) {
		t.Helper()
		r := newR77(t, func(r *r77Rig) {
			r.write("a.go", baseTwoFuncs)
		})
		aPath := filepath.Join(r.w.cfg.Root, "a.go")
		if err := os.WriteFile(aPath, []byte(editedTwoFuncs), 0o644); err != nil {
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
		if snap := r.w.rv.code.src.Current(); snap.NeedsTabGuard(it.Content) {
			t.Fatal("premise: expected unfolded live item (!NeedsTabGuard)")
		}
		return r, it, aPath
	}

	editFuncB := func(t *testing.T, doc *view.Document) {
		t.Helper()
		s0 := doc.Buf.Snapshot()
		txt := s0.Text().String()
		pos := strings.Index(txt, "return 10")
		if pos < 0 {
			t.Fatal("premise: func B not found")
		}
		cs, err := change.New(s0.Text().Len(), change.Replace{Start: pos, End: pos + len("return 10"), Text: "return 99"})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := doc.Buf.Apply(buffer.Tx{Actor: view.Human, Base: s0.Rev(), Changes: cs}); err != nil {
			t.Fatal(err)
		}
	}

	t.Run("UnsavedEditOutsideExcerptAfterBOMMerge", func(t *testing.T) {
		r, it, aPath := setupTwoFunc(t)
		painted := r.w.ReviewComposite().Doc
		_, release := p10finHoldReloads(t)
		defer release()

		tb := r.w.tabs["a.go"]
		bom := append([]byte{0xEF, 0xBB, 0xBF}, []byte(tb.doc.Buf.Snapshot().Text().String())...)
		xfamtfb3MergeClean(t, tb.doc, aPath, bom)
		r.s.frame()

		// Edit func B (far outside func A's excerpt): e.mod becomes true,
		// !Drifted(func A), and clean:=!e.mod&&!unsure flips formatMoved off.
		editFuncB(t, tb.doc)
		for range 3 {
			r.s.frame()
		}
		if r.w.ReviewComposite().Doc != painted {
			t.Fatal("premise: held reload was painted")
		}
		if r.w.rv.code.src.Current().Drifted(it.Content) {
			t.Fatal("premise: editing func B drifted func A")
		}

		r.w.markItem(it)
		if cur, ok := r.w.rv.shown.Item(it.Content); ok && cur.State == reviewdoc.Reviewed {
			t.Errorf("FALSE TICK: live item func A ticked after BOM merge + unsaved edit outside its excerpt (%q)", r.w.Message())
		}
	})

	t.Run("PendingSaveAfterBOMMerge", func(t *testing.T) {
		r, it, aPath := setupTwoFunc(t)
		painted := r.w.ReviewComposite().Doc
		_, release := p10finHoldReloads(t)
		defer release()

		tb := r.w.tabs["a.go"]
		bom := append([]byte{0xEF, 0xBB, 0xBF}, []byte(tb.doc.Buf.Snapshot().Text().String())...)
		xfamtfb3MergeClean(t, tb.doc, aPath, bom)
		r.s.frame()

		origStore := tb.doc.Store
		hold := &xfamtfb3HoldSaveStore{
			Store:   origStore,
			entered: make(chan struct{}),
			release: make(chan struct{}),
		}
		tb.doc.Store = hold
		defer func() {
			close(hold.release)
			tb.doc.WaitSave()
			tb.doc.Store = origStore
		}()

		// Edit func B and start a save that stays in flight (SaveSaving):
		// StampSure reports mod=true, sure=true, format.BOM=true.
		editFuncB(t, tb.doc)
		if !tb.doc.Save(false) {
			t.Fatal("premise: Save did not start")
		}
		<-hold.entered
		st, _ := tb.doc.Status()
		_, _, mod, f, sure := tb.doc.StampSure()
		if st != view.SaveSaving || !mod || !sure || !f.BOM {
			t.Fatalf("premise: expected SaveSaving mod=true sure=true BOM=true, got st=%v mod=%v sure=%v fmt=%+v", st, mod, sure, f)
		}
		for range 3 {
			r.s.frame()
		}
		if r.w.ReviewComposite().Doc != painted {
			t.Fatal("premise: held reload was painted")
		}

		r.w.markItem(it)
		if cur, ok := r.w.rv.shown.Item(it.Content); ok && cur.State == reviewdoc.Reviewed {
			t.Errorf("FALSE TICK: live item func A ticked while save is in flight over BOM-merged a.go (%q)", r.w.Message())
		}
	})

	t.Run("BOMMergeBesideExistingUnsavedEdit", func(t *testing.T) {
		r, it, aPath := setupTwoFunc(t)
		painted := r.w.ReviewComposite().Doc
		_, release := p10finHoldReloads(t)
		defer release()

		tb := r.w.tabs["a.go"]
		origText := tb.doc.Buf.Snapshot().Text().String()
		// Make an unsaved edit outside func A FIRST.
		editFuncB(t, tb.doc)
		r.s.frame()

		// Now merge a UTF-8 BOM on disk beside the unsaved edit.
		bom := append([]byte{0xEF, 0xBB, 0xBF}, []byte(origText)...)
		if err := os.WriteFile(aPath, bom, 0o644); err != nil {
			t.Fatal(err)
		}
		wantHash := sha256.Sum256(bom)
		for end := time.Now().Add(20 * time.Second); ; {
			h, f, ok := tb.doc.SeenAs()
			_, _, mod, sf, sure := tb.doc.StampSure()
			if ok && h == wantHash && f.BOM && sf.BOM && mod && sure {
				break
			}
			if time.Now().After(end) {
				t.Fatalf("premise: BOM never merged beside unsaved edit (ok=%v bom=%v mod=%v sure=%v)", ok, f.BOM, mod, sure)
			}
			tb.doc.CheckDisk()
			tb.doc.MergeDisk(view.Agent)
			time.Sleep(5 * time.Millisecond)
		}
		for range 3 {
			r.s.frame()
		}
		if r.w.ReviewComposite().Doc != painted {
			t.Fatal("premise: held reload was painted")
		}
		if r.w.rv.code.src.Current().Drifted(it.Content) {
			t.Fatal("premise: func A drifted")
		}

		r.w.markItem(it)
		if cur, ok := r.w.rv.shown.Item(it.Content); ok && cur.State == reviewdoc.Reviewed {
			t.Errorf("FALSE TICK: live item func A ticked after UTF-8 BOM merged beside an unsaved edit (%q)", r.w.Message())
		}
	})

	t.Run("UnsureStampAfterBOMMergeUnrefusesAndRestoresMarkDone", func(t *testing.T) {
		r, it, aPath := setupTwoFunc(t)
		sec := it.Section()
		ff3PressSectionBox(t, r.w, r.s, sec)
		if box := sectionBoxOf(t, r.w, sec); box != view.MarkDone {
			t.Fatalf("premise: section box is %v, want MarkDone", box)
		}
		painted := r.w.ReviewComposite().Doc
		_, release := p10finHoldReloads(t)
		defer release()

		tb := r.w.tabs["a.go"]
		bom := append([]byte{0xEF, 0xBB, 0xBF}, []byte(tb.doc.Buf.Snapshot().Text().String())...)
		xfamtfb3MergeClean(t, tb.doc, aPath, bom)
		for range 3 {
			r.s.frame()
		}

		// Delete a.go on disk so CheckDisk sets SaveDiskChanged (sure=false):
		// unsure[name] turns true, clean flips false, formatMoved flips false,
		// and MarkDone comes back!
		if err := os.Remove(aPath); err != nil {
			t.Fatal(err)
		}
		tb.doc.CheckDisk()
		if _, _, _, f, sure := tb.doc.StampSure(); sure || !f.BOM {
			t.Fatalf("premise: expected !sure && BOM, got sure=%v bom=%v", sure, f.BOM)
		}
		for range 3 {
			r.s.frame()
		}
		if r.w.ReviewComposite().Doc != painted {
			t.Fatal("premise: held reload was painted")
		}

		if box := sectionBoxOf(t, r.w, sec); box == view.MarkDone {
			t.Errorf("FALSE MarkDone: deleting disk file (!sure) restored MarkDone on BOM-changed live item a.go")
		}
	})

	t.Run("UnsureStampAfterBOMMergeAllowsFalseTick", func(t *testing.T) {
		r, it, aPath := setupTwoFunc(t)
		painted := r.w.ReviewComposite().Doc
		_, release := p10finHoldReloads(t)
		defer release()

		tb := r.w.tabs["a.go"]
		bom := append([]byte{0xEF, 0xBB, 0xBF}, []byte(tb.doc.Buf.Snapshot().Text().String())...)
		xfamtfb3MergeClean(t, tb.doc, aPath, bom)
		r.s.frame()

		// Deleting a.go on disk makes StampSure return sure=false -> unsure=true
		// -> clean=false -> formatMoved=false -> changedFolded drops a.go!
		if err := os.Remove(aPath); err != nil {
			t.Fatal(err)
		}
		tb.doc.CheckDisk()
		if _, _, _, f, sure := tb.doc.StampSure(); sure || !f.BOM {
			t.Fatalf("premise: expected !sure && BOM, got sure=%v bom=%v", sure, f.BOM)
		}
		for range 3 {
			r.s.frame()
		}
		if r.w.ReviewComposite().Doc != painted {
			t.Fatal("premise: held reload was painted")
		}

		r.w.markItem(it)
		if cur, ok := r.w.rv.shown.Item(it.Content); ok && cur.State == reviewdoc.Reviewed {
			t.Errorf("FALSE TICK: live item a.go ticked after BOM merge + deleted disk (!sure) (%q)", r.w.Message())
		}
	})

	t.Run("UTF16LEMergePlusUnsavedEditOutsideExcerpt", func(t *testing.T) {
		r, it, aPath := setupTwoFunc(t)
		painted := r.w.ReviewComposite().Doc
		_, release := p10finHoldReloads(t)
		defer release()

		tb := r.w.tabs["a.go"]
		u16 := xfamtfb3EncodeUTF16LEBOM(tb.doc.Buf.Snapshot().Text().String())
		xfamtfb3MergeClean(t, tb.doc, aPath, u16)
		r.s.frame()

		editFuncB(t, tb.doc)
		var enc bytes.Buffer
		text, _, mod, f, sure := tb.doc.StampSure()
		if !mod || !sure || f.Encoding != buffer.UTF16LE || view.EncodeAs(&enc, text, f) != nil {
			t.Fatalf("premise: unexpected stamp mod=%v sure=%v fmt=%+v", mod, sure, f)
		}
		for range 3 {
			r.s.frame()
		}
		if r.w.ReviewComposite().Doc != painted {
			t.Fatal("premise: held reload was painted")
		}

		r.w.markItem(it)
		if cur, ok := r.w.rv.shown.Item(it.Content); ok && cur.State == reviewdoc.Reviewed {
			t.Errorf("FALSE TICK: live item func A ticked after UTF-16LE merge + unsaved edit outside its excerpt (%q)", r.w.Message())
		}
	})
}
