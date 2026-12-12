package ui

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/review/changeset"
	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/text/rope"
	"github.com/somefunprojects/kaagaz/view"
)

func xfamr2UTF16(s string, enc buffer.Encoding, bom bool) []byte {
	var buf bytes.Buffer
	b := buffer.New(rope.FromString(s), buffer.Options{})
	_ = view.EncodeAs(&buf, b.Snapshot(), buffer.Format{Encoding: enc, BOM: bom})
	return buf.Bytes()
}

// TestZZXfamr2FoldCacheFalseTickDuringMergeFormatChange attacks the
// folded-items cache through Document.Stamp's torn-snapshot window during a
// disk merge that changes both text and format (BOM or UTF-16 encoding):
//
//  1. Review loads folded a/a.go with loadText (UTF-8, no BOM).
//  2. Disk moves to changed (UTF-8, no BOM) and merges into a/a.go's tab.
//  3. Disk moves to BOM + loadText (or UTF-16LE BOM + loadText): same decoded
//     text as the review, DIFFERENT bytes/format on disk.
//  4. During MergeDisk, d.applyExact updates d.Buf to loadText (and d.bringing
//     sets Modified=false) BEFORE commitMergeLocked takes d.mu and updates
//     d.format. Observing that window (pausing synchronously in Buf.Subscribe),
//     w.changedFolded() stamps (loadText, onDisk=true, mod=false, old no-BOM
//     format), EncodeAs hashes loadText without BOM == TargetSum, and markMany
//     FALSE-TICKS every item of folded a/a.go over bytes that differ from the
//     review.
func TestZZXfamr2FoldCacheFalseTickDuringMergeFormatChange(t *testing.T) {
	cases := []struct {
		name  string
		bytes func(loadText string) []byte
	}{
		{"UTF8BOM", func(s string) []byte { return append([]byte{0xEF, 0xBB, 0xBF}, []byte(s)...) }},
		{"UTF16LEBOM", func(s string) []byte { return xfamr2UTF16(s, buffer.UTF16LE, true) }},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newFCOneSnap(t)
			// Move a/a.go to changed text (no BOM) so the next merge applies a real edit.
			f.mergeTo(f.changed)
			f.changedAll("premise: after text change")

			// Write loadText with a different format (BOM / UTF-16LE) to disk.
			newDisk := tc.bytes(f.loadText)
			if err := os.WriteFile(f.aPath, newDisk, 0o644); err != nil {
				t.Fatal(err)
			}

			inWindow := make(chan struct{})
			release := make(chan struct{})
			paused := false
			cancel := f.at.doc.Buf.Subscribe(func(ev buffer.Event) {
				if ev.Entry.Actor != view.Agent || paused {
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

			// Drive CheckDisk + MergeDisk in a helper goroutine until the merge
			// pauses inside d.applyExact (after Buf.Apply, before commitMergeLocked).
			stopDriver := make(chan struct{})
			driverDone := make(chan struct{})
			go func() {
				defer close(driverDone)
				for {
					select {
					case <-stopDriver:
						return
					default:
					}
					f.at.doc.CheckDisk()
					f.at.doc.MergeDisk(view.Agent)
					time.Sleep(5 * time.Millisecond)
				}
			}()

			select {
			case <-inWindow:
			case <-time.After(15 * time.Second):
				close(stopDriver)
				<-driverDone
				t.Fatal("premise: merge never entered Buf.Apply window")
			}
			close(stopDriver)

			// Inside the torn window: Stamp() pairs new text (loadText) with stale
			// no-BOM format, so changedFolded returns empty and markMany false-ticks.
			// withdrawn 2026-12-08 (front): "a folded unseen item ticks from the cache"; changedFolded is display only and is not asserted here
			f.w.markMany(f.items, "a/a.go")
			if n := f.ticked(); n > 0 {
				t.Errorf("FALSE TICK: markMany ticked %d items of folded a/a.go during %s merge window (%q)", n, tc.name, f.w.Message())
			}

			close(release)
			<-driverDone
		})
	}
}

// TestZZXfamr2FoldCacheFalseTickDuringReloadFormatChange checks the same
// false tick via Document.Reload (cmd-alt-R): a dirty folded tab reloads a
// disk file whose text matches the review but whose format (UTF-8 BOM)
// differs. Between d.Buf.Apply and reloadFn's d.mu lock updating d.format,
// changedFolded stamps (loadText, no-BOM) and markMany false-ticks a/a.go.
func TestZZXfamr2FoldCacheFalseTickDuringReloadFormatChange(t *testing.T) {
	f := newFCOneSnap(t)

	// Make an unsaved edit in a/a.go so Reload applies a buffer edit.
	cur := f.at.doc.Buf.Snapshot()
	cs, err := change.New(cur.Text().Len(), change.Replace{Start: cur.Text().Len(), End: cur.Text().Len(), Text: "// dirty\n"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.at.doc.Buf.Apply(buffer.Tx{Actor: view.Human, Base: cur.Rev(), Changes: cs}); err != nil {
		t.Fatal(err)
	}
	f.changedAll("premise: dirty tab")

	// Disk holds loadText WITH a UTF-8 BOM (different bytes from the review).
	bomBytes := append([]byte{0xEF, 0xBB, 0xBF}, []byte(f.loadText)...)
	if err := os.WriteFile(f.aPath, bomBytes, 0o644); err != nil {
		t.Fatal(err)
	}

	inWindow := make(chan struct{})
	release := make(chan struct{})
	paused := false
	cancel := f.at.doc.Buf.Subscribe(func(ev buffer.Event) {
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

	if !f.at.doc.Reload() {
		t.Fatal("premise: Reload did not start")
	}
	select {
	case <-inWindow:
	case <-time.After(10 * time.Second):
		t.Fatal("premise: Reload never entered Buf.Apply window")
	}

	// withdrawn 2026-12-08 (front): "a folded unseen item ticks from the cache"; changedFolded is display only and is not asserted here
	f.w.markMany(f.items, "a/a.go")
	if n := f.ticked(); n > 0 {
		t.Errorf("FALSE TICK: markMany ticked %d items of folded a/a.go during Reload of BOM file (%q)", n, f.w.Message())
	}

	close(release)
}

// TestZZXfamr2FoldedRenameDirtyOldTabHeaderSaysUnsavedWhileTicked checks that
// after 78cd8886b (which makes computeChangedFolded ignore another file's
// pre-rename tab via fileOf), fileNotesNow in ui/foldfile.go still walks raw
// byName[name] without fileOf. With a dirty pre-rename old.go tab open, the
// folded header of clean "old.go → new.go" displays "unsaved" even while
// changedFolded counts it unchanged and markMany ticks it as reviewed.
func TestZZXfamr2FoldedRenameDirtyOldTabHeaderSaysUnsavedWhileTicked(t *testing.T) {
	body := strings.Repeat("func renamedLine() int { return 42 }\n", 12)
	r := newR77(t, func(r *r77Rig) {
		r.write("old.go", "package main\n\n"+body)
	})
	oldPath := filepath.Join(r.w.cfg.Root, "old.go")
	if err := r.w.Open(r.s.h, oldPath, nil); err != nil {
		t.Fatal(err)
	}
	r.s.until("old.go open in tab", func() bool {
		tb := r.w.tabs["old.go"]
		return tb != nil && tb.doc != nil && !tb.doc.Modified()
	})
	// Dirty the old.go tab (e.g. unsaved edits before/after rename).
	oldDoc := r.w.tabs["old.go"].doc
	cur := oldDoc.Buf.Snapshot()
	cs, err := change.New(cur.Text().Len(), change.Replace{Start: cur.Text().Len(), End: cur.Text().Len(), Text: "// unsaved in old.go\n"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := oldDoc.Buf.Apply(buffer.Tx{Actor: view.Human, Base: cur.Rev(), Changes: cs}); err != nil {
		t.Fatal(err)
	}
	if !oldDoc.Modified() {
		t.Fatal("premise: old.go tab not dirty")
	}

	// Rename old.go -> new.go on disk and reload the review.
	if err := os.Remove(oldPath); err != nil {
		t.Fatal(err)
	}
	r.write("new.go", "package main\n\n"+body+"// moved\n")
	r.reload()

	var renItems []*reviewdoc.Item
	var title string
	for _, it := range r.w.rv.shown.Items {
		if fc := it.FileChange(); fc != nil && fc.Status == changeset.Renamed && it.OldPath == "old.go" && it.NewPath == "new.go" {
			renItems = append(renItems, it)
			title = it.Header.Title
		}
	}
	if len(renItems) == 0 {
		t.Fatalf("premise: expected Renamed item old.go -> new.go")
	}

	r.w.foldFile(true, title)
	r.s.settle()
	r.s.frame()
	if !r.w.fileFoldedNow(title) {
		t.Fatalf("premise: %q not folded", title)
	}

	// 78cd8886b skips old.go in computeChangedFolded, so markMany ticks it.
	r.w.markMany(renItems, title)
	r.s.frame()
	ticked := 0
	for _, it := range r.w.rv.shown.Items {
		if it.Header.Title == title && it.State == reviewdoc.Reviewed {
			ticked++
		}
	}
	if ticked != len(renItems) {
		t.Fatalf("premise: expected markMany to tick clean rename %q, got %d/%d", title, ticked, len(renItems))
	}

	// Contradiction: fileNotesNow still marks the folded rename header "unsaved"
	// from old.go's tab even though new.go is clean and ticked.
	if note := r.w.rv.code.fileNotes[title]; strings.Contains(note, "unsaved") {
		t.Errorf("clean folded renamed file %q is ticked (%d/%d) yet its folded header note says %q because of dirty pre-rename tab old.go", title, ticked, len(renItems), note)
	}
}
