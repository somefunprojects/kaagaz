package ui

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/review/changeset"
	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/view"
)

// TestZZXfamr3FoldCacheFalseTickDuringReloadOfDeletedFile attacks the
// folded-items cache through the !id.Hashed Reload window (view/document.go
// reloadFn skips defer d.bringing(text)() when the file on disk is deleted):
//
//  1. Review loads folded a.go as an existing empty file (or BOM-only file) on
//     disk (there=true, TargetSum=sha256(diskBytes)).
//  2. Open tab a.go has unsaved edits ("// draft\n"), while a.go is deleted on
//     disk.
//  3. User triggers Reload (cmd-alt-R). Because id.Hashed is false for a missing
//     file, reloadFn does not set d.ext.isLanding.
//  4. Between d.Buf.Apply (text becomes "") and reloadFn's d.mu commit (which
//     sets d.seen.Exists=false and d.format), StampSure returns (text="",
//     onDisk=true, mod=true, stale format, sure=true). tabLoaded encodes "" in
//     the stale format == TargetSum, so changedFolded answers "unchanged" and
//     markMany / tickSection FALSE-TICK the folded file over a deleted file.
func TestZZXfamr3FoldCacheFalseTickDuringReloadOfDeletedFile(t *testing.T) {
	cases := []struct {
		name       string
		diskBytes  []byte
		useSection bool
	}{
		{"EmptyFile_MarkMany", nil, false},
		{"BOMOnlyFile_MarkMany", []byte{0xEF, 0xBB, 0xBF}, false},
		{"EmptyFile_SectionBox", nil, true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := newR77(t, func(r *r77Rig) {
				r.write("a.go", "package a\n\nfunc A() int { return 111 }\n")
			})
			aPath := filepath.Join(r.w.cfg.Root, "a.go")
			if err := os.WriteFile(aPath, tc.diskBytes, 0o644); err != nil {
				t.Fatal(err)
			}
			r.reload()

			var items []*reviewdoc.Item
			for _, it := range r.w.rv.shown.Items {
				if it.Header.Title == "a.go" {
					items = append(items, it)
				}
			}
			if len(items) == 0 {
				t.Fatalf("premise: expected review items for a.go, got %+v", r.w.ReviewItems())
			}
			if sum, ok := r.w.rv.shown.Ledger.ChangeSet.TargetSum("a.go"); !ok || sum != changeset.SumOf(tc.diskBytes) {
				t.Fatalf("premise: unexpected TargetSum for a.go: ok=%v", ok)
			}

			if err := r.w.Open(r.s.h, aPath, nil); err != nil {
				t.Fatal(err)
			}
			r.s.until("a.go open and clean", func() bool {
				tb := r.w.tabs["a.go"]
				return tb != nil && tb.doc != nil && tb.doc.OnDisk() && !tb.doc.Modified()
			})

			r.w.foldFile(true, "a.go")
			r.s.settle()
			r.s.frame()
			if !r.w.fileFoldedNow("a.go") {
				t.Fatal("premise: a.go not folded")
			}
			if got := r.w.changedFolded(); len(got) != 0 {
				t.Fatalf("premise: clean folded a.go counts changed: %v", got)
			}

			doc := r.w.tabs["a.go"].doc
			cur := doc.Buf.Snapshot()
			cs, err := change.New(cur.Text().Len(), change.Replace{Start: cur.Text().Len(), End: cur.Text().Len(), Text: "// draft\n"})
			if err != nil {
				t.Fatal(err)
			}
			if _, err := doc.Buf.Apply(buffer.Tx{Actor: view.Human, Base: cur.Rev(), Changes: cs}); err != nil {
				t.Fatal(err)
			}
			if got := r.w.changedFolded(); !got[items[0].Content] {
				t.Fatal("premise: dirty folded a.go does not count changed")
			}

			// Delete a.go on disk, then Reload and pause inside Buf.Apply.
			if err := os.Remove(aPath); err != nil {
				t.Fatal(err)
			}

			inWindow := make(chan struct{})
			release := make(chan struct{})
			paused := false
			cancel := doc.Buf.Subscribe(func(ev buffer.Event) {
				if paused {
					return
				}
				paused = true
				close(inWindow)
				<-release
			})
			defer func() {
				cancel()
				select {
				case <-release:
				default:
					close(release)
				}
			}()

			if !doc.Reload() {
				t.Fatal("premise: Reload did not start")
			}
			select {
			case <-inWindow:
			case <-time.After(10 * time.Second):
				t.Fatal("premise: Reload never entered Buf.Apply window")
			}

			// withdrawn 2026-12-08 (front): "a folded unseen item ticks from the cache"; changedFolded is display only and is not asserted here

			if tc.useSection {
				sec := items[0].Section()
				secID, _ := hsSectionRow(t, r.w, sec)
				r.w.tickSection(secID, sec)
			} else {
				r.w.markMany(items, "a.go")
			}

			ticked := 0
			for _, it := range r.w.rv.shown.Items {
				if it.Header.Title == "a.go" && it.State == reviewdoc.Reviewed {
					ticked++
				}
			}
			if ticked > 0 {
				t.Errorf("FALSE TICK: %s ticked %d item(s) of folded a.go during Reload of deleted file (%q)", tc.name, ticked, r.w.Message())
			}

			close(release)
		})
	}
}

// TestZZXfamr3ZeroTextFalseTickDuringReloadOfDeletedFile checks the same
// !id.Hashed Reload window on an unfolded, unticked zero-text item (an empty
// added file guarded at tick time by zeroTextTabChanged). During Reload after
// the file is deleted on disk, StampSure returns (text="", onDisk=true,
// mod=true, sure=true); tabLoaded hashes "" with stale onDisk=true == TargetSum,
// so zeroTextTabChanged returns false and markItem FALSE-TICKS the item over a
// deleted file.
func TestZZXfamr3ZeroTextFalseTickDuringReloadOfDeletedFile(t *testing.T) {
	r := newR77(t, nil)
	emptyPath := filepath.Join(r.w.cfg.Root, "empty.go")
	if err := os.WriteFile(emptyPath, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	r.reload()

	var emptyIt *reviewdoc.Item
	for _, it := range r.w.rv.shown.Items {
		if it.NewPath == "empty.go" {
			emptyIt = it
			break
		}
	}
	if emptyIt == nil {
		t.Fatalf("premise: expected review item for empty.go, got %+v", r.w.ReviewItems())
	}
	snap := r.w.rv.code.src.Current()
	if !snap.NeedsTabGuard(emptyIt.Content) || snap.HasCopy(emptyIt.Content) {
		t.Fatalf("premise: expected zero-text item (NeedsTabGuard=true, HasCopy=false), got guard=%v copy=%v",
			snap.NeedsTabGuard(emptyIt.Content), snap.HasCopy(emptyIt.Content))
	}

	if err := r.w.Open(r.s.h, emptyPath, nil); err != nil {
		t.Fatal(err)
	}
	r.s.until("empty.go open and clean", func() bool {
		tb := r.w.tabs["empty.go"]
		return tb != nil && tb.doc != nil && tb.doc.OnDisk() && !tb.doc.Modified()
	})

	doc := r.w.tabs["empty.go"].doc
	cur := doc.Buf.Snapshot()
	cs, err := change.New(0, change.Replace{Start: 0, End: 0, Text: "// draft\n"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := doc.Buf.Apply(buffer.Tx{Actor: view.Human, Base: cur.Rev(), Changes: cs}); err != nil {
		t.Fatal(err)
	}
	if !r.w.zeroTextTabChanged(emptyIt) {
		t.Fatal("premise: dirty empty.go tab did not report zeroTextTabChanged=true")
	}

	// Delete empty.go on disk, then Reload and pause inside Buf.Apply.
	if err := os.Remove(emptyPath); err != nil {
		t.Fatal(err)
	}

	inWindow := make(chan struct{})
	release := make(chan struct{})
	paused := false
	cancel := doc.Buf.Subscribe(func(ev buffer.Event) {
		if paused {
			return
		}
		paused = true
		close(inWindow)
		<-release
	})
	defer func() {
		cancel()
		select {
		case <-release:
		default:
			close(release)
		}
	}()

	if !doc.Reload() {
		t.Fatal("premise: Reload did not start")
	}
	select {
	case <-inWindow:
	case <-time.After(10 * time.Second):
		t.Fatal("premise: Reload never entered Buf.Apply window")
	}

	if !r.w.zeroTextTabChanged(emptyIt) {
		t.Errorf("during Reload of deleted empty.go, zeroTextTabChanged returned false even though file is deleted on disk")
	}
	r.w.markItem(emptyIt)
	if curIt, ok := r.w.rv.shown.Item(emptyIt.Content); ok && curIt.State == reviewdoc.Reviewed {
		t.Errorf("FALSE TICK: markItem ticked zero-text empty.go during Reload of deleted file (%q)", r.w.Message())
	}

	close(release)
}
