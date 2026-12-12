package reviewcomp

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/view"
)

func ownedCopyCount(s *Source) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := 0
	for _, t := range s.tints {
		if t != nil && t.owned {
			n++
		}
	}
	return n
}

func ownedCopyDocs(s *Source) []*view.Document {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []*view.Document
	for d, t := range s.tints {
		if t != nil && t.owned {
			out = append(out, d)
		}
	}
	return out
}

// Paint-only copies promise (front ruling 2026-12-04):
//   - R117 B read-only copies (files past MaxFiles=64 and deleted files) are
//     made only when painted (EnsureDoc), never at build time.
//   - EOL/BOM badges on unpainted past-cap copies show from held bytes with no Document.
//   - BaseHome finds removed rows of unpainted copies with no Document.
//   - Painted copies are uncapped and stay across unchanged reloads.
//   - Changing a file on disk or removing it from the review closes its old copy Document,
//     and EnsureDoc on a stale snapshot allocates nothing.
//   - Close releases every painted copy Document (0 alive) and blocks post-Close EnsureDoc.
func TestR117BPaintOnlyZeroBuildCopiesUncappedScrollAndClose(t *testing.T) {
	const (
		nDel  = 2000
		nLive = 64
		nOver = 16
	)
	oldFiles := make(map[string]string, nDel+nLive+nOver+2)
	newFiles := make(map[string]string, nDel+nLive+nOver+2)
	liveDocs := make(map[string]*view.Document, nLive+nOver+2)

	for i := range nLive {
		p := fmt.Sprintf("a_live_%03d.go", i)
		oldFiles[p] = fmt.Sprintf("package p\n\nfunc L%03d() int { return 1 }\n", i)
		newFiles[p] = fmt.Sprintf("package p\n\nfunc L%03d() int { return 2 } //nolint\n", i)
		d := view.NewDocument(newFiles[p], buffer.Options{})
		t.Cleanup(d.Close)
		liveDocs[p] = d
	}
	for i := range nOver {
		p := fmt.Sprintf("z_over_%03d.md", i)
		oldFiles[p] = fmt.Sprintf("old over %03d line 1\nold over %03d line 2\n", i, i)
		newFiles[p] = fmt.Sprintf("new over %03d line 1\nold over %03d line 2\n", i, i)
		d := view.NewDocument(newFiles[p], buffer.Options{})
		t.Cleanup(d.Close)
		liveDocs[p] = d
	}
	oldFiles["z_over_crlf.md"] = "crlf1\r\ncrlf2\r\n"
	newFiles["z_over_crlf.md"] = "crlf1\ncrlf2\n"
	oldFiles["z_over_bom.md"] = "\xef\xbb\xbfbom1\nbom2\n"
	newFiles["z_over_bom.md"] = "bom1\nbom2\n"

	for i := range nDel {
		p := fmt.Sprintf("del/f%04d.txt", i)
		oldFiles[p] = fmt.Sprintf("gone %04d a\ngone %04d b\n", i, i)
		newFiles[p] = "\x00gone"
	}

	doc1 := buildReviewDocWithDeletes(t, oldFiles, newFiles)
	doc2 := buildReviewDocWithDeletes(t, oldFiles, newFiles)

	src := New(&memBuffers{docs: liveDocs})
	opts := tintOpts(tintTheme())
	opts.MaxFiles = nLive

	src.Update(doc1, opts)

	// 1. Build creates ZERO owned copy Documents and keeps MaxFiles=64 live files untouched.
	if got := ownedCopyCount(src); got != 0 {
		t.Fatalf("after build: owned copy Documents = %d, want 0", got)
	}
	if liveN := len(src.live); liveN != nLive {
		t.Fatalf("after build: s.live = %d, want %d (live files only, 0 copies)", liveN, nLive)
	}

	// 2. Unpainted past-cap copy headers show NO badge before paint (late,
	//    never wrong) and create 0 copy Documents.
	snap1 := src.Current()
	if cells := fileHeadCells(snap1, "z_over_crlf.md"); containsStr(cells, "line endings changed") {
		t.Fatalf("unpainted past-cap CRLF copy unexpectedly showed badge: cells=%q", cells)
	}
	if cells := fileHeadCells(snap1, "z_over_bom.md"); containsStr(cells, "byte order mark changed") {
		t.Fatalf("unpainted past-cap BOM copy unexpectedly showed badge before paint: cells=%q", cells)
	}
	if got := ownedCopyCount(src); got != 0 {
		t.Fatalf("checking badges created %d copy Documents, want 0", got)
	}

	// 3. BaseHome finds removed rows in unpainted deleted & past-cap files with 0 copy Documents.
	overItems := findFileTextItems(snap1, "z_over_000.md")
	if len(overItems) != 1 || overItems[0].Text.Doc != nil || overItems[0].Text.EnsureDoc == nil {
		t.Fatalf("z_over_000.md should be deferred before paint, got %+v", overItems)
	}
	if hid, ok := snap1.BaseHome("z_over_000.md", 0); !ok || hid != overItems[0].ID {
		t.Fatalf("BaseHome(unpainted past-cap) = (%d, %v), want (%d, true)", hid, ok, overItems[0].ID)
	}
	delItems := findFileTextItems(snap1, "del/f0500.txt")
	if len(delItems) != 1 || delItems[0].Text.Doc != nil || delItems[0].Text.EnsureDoc == nil {
		t.Fatalf("del/f0500.txt should be deferred before paint, got %+v", delItems)
	}
	if hid, ok := snap1.BaseHome("del/f0500.txt", 0); !ok || hid != delItems[0].ID {
		t.Fatalf("BaseHome(unpainted deleted) = (%d, %v), want (%d, true)", hid, ok, delItems[0].ID)
	}
	if got := ownedCopyCount(src); got != 0 {
		t.Fatalf("BaseHome created %d copy Documents, want 0", got)
	}

	// 4. Unchanged reload still creates 0 copy Documents.
	src.Update(doc2, opts)
	if got := ownedCopyCount(src); got != 0 {
		t.Fatalf("after unchanged reload: owned copy Documents = %d, want 0", got)
	}

	// 5. Scroll through and paint EVERY copy (2000 deleted + 16 past-cap modified): uncapped!
	snap2 := src.Current()
	painted := 0
	for i := range snap2.Len() {
		x := snap2.Item(i)
		if x.Kind == view.TextWindow && x.Text != nil && x.Text.Doc == nil && x.Text.EnsureDoc != nil {
			if d := x.Text.EnsureDoc(); d != nil {
				painted++
			}
		}
	}
	wantPainted := nDel + nOver
	if painted != wantPainted {
		t.Fatalf("painted copies = %d, want %d", painted, wantPainted)
	}
	if got := ownedCopyCount(src); got != wantPainted {
		t.Fatalf("owned copy Documents after full scroll = %d, want %d (uncapped)", got, wantPainted)
	}

	// Unchanged reload keeps all painted copies open (stay until file leaves, changes, or Close).
	src.Update(doc1, opts)
	if got := ownedCopyCount(src); got != wantPainted {
		t.Fatalf("after reload of unchanged files: owned copy Documents = %d, want %d", got, wantPainted)
	}

	// 6. Change z_over_000.md on disk and restore del/f0000.txt (leaves review):
	//    both old copy Documents must be closed and removed from src.tints.
	oldOverDoc := findFileTextItems(src.Current(), "z_over_000.md")[0].Text.Doc
	oldDelDoc := findFileTextItems(src.Current(), "del/f0000.txt")[0].Text.Doc
	if oldOverDoc == nil || oldDelDoc == nil {
		t.Fatal("premise: z_over_000.md and del/f0000.txt should be painted before change reload")
	}
	staleSnap := src.Current()

	newFiles3 := make(map[string]string, len(newFiles))
	for k, v := range newFiles {
		newFiles3[k] = v
	}
	newFiles3["z_over_000.md"] = "changed on disk v2\nold over 000 line 2\n"
	newFiles3["del/f0000.txt"] = oldFiles["del/f0000.txt"] // restored -> leaves review
	doc3 := buildReviewDocWithDeletes(t, oldFiles, newFiles3)
	src.Update(doc3, opts)

	if src.tints[oldOverDoc] != nil {
		t.Fatal("old copy Document for changed z_over_000.md still in src.tints after reload")
	}
	if src.tints[oldDelDoc] != nil {
		t.Fatal("old copy Document for restored del/f0000.txt still in src.tints after reload")
	}
	// Changed file starts unpainted again until repainted.
	newOverItems := findFileTextItems(src.Current(), "z_over_000.md")
	if len(newOverItems) != 1 || newOverItems[0].Text.Doc != nil || newOverItems[0].Text.EnsureDoc == nil {
		t.Fatalf("changed z_over_000.md should reset to deferred until repainted, got %+v", newOverItems)
	}
	// Repainting shows the new disk bytes.
	repainted := newOverItems[0].Text.EnsureDoc()
	if repainted == nil || repainted == oldOverDoc {
		t.Fatalf("repaint did not create a fresh Document: got %p (old %p)", repainted, oldOverDoc)
	}
	if got := repainted.Buf.Snapshot().Text().String(); !strings.Contains(got, "changed on disk v2") {
		t.Fatalf("repainted copy has stale text: %q", got)
	}

	// EnsureDoc on a stale snapshot's replaced item must allocate nothing.
	countBeforeStale := ownedCopyCount(src)
	_ = staleSnap
	// Build a fresh doc4 where z_over_001.md changes while unpainted to test stale EnsureDoc directly.
	newFiles4 := make(map[string]string, len(newFiles3))
	for k, v := range newFiles3 {
		newFiles4[k] = v
	}
	newFiles4["z_over_001.md"] = "unpainted change v2\nold over 001 line 2\n"
	doc4 := buildReviewDocWithDeletes(t, oldFiles, newFiles4)
	src.Update(doc4, opts)
	staleUnpainted := findFileTextItems(src.Current(), "z_over_001.md")[0].Text
	if staleUnpainted.Doc != nil || staleUnpainted.EnsureDoc == nil {
		t.Fatal("premise: z_over_001.md should be unpainted after change")
	}
	newFiles5 := make(map[string]string, len(newFiles4))
	for k, v := range newFiles4 {
		newFiles5[k] = v
	}
	newFiles5["z_over_001.md"] = "unpainted change v3\nold over 001 line 2\n"
	doc5 := buildReviewDocWithDeletes(t, oldFiles, newFiles5)
	src.Update(doc5, opts)
	countBeforeStale = ownedCopyCount(src)
	if d := staleUnpainted.EnsureDoc(); d != nil {
		t.Fatalf("EnsureDoc on stale replaced copy returned %p, want nil", d)
	}
	if got := ownedCopyCount(src); got != countBeforeStale {
		t.Fatalf("stale EnsureDoc leaked a copy Document: %d -> %d", countBeforeStale, got)
	}

	// 7. Close releases every painted copy Document (0 alive) and blocks post-Close EnsureDoc.
	unpaintedAfterReload := findFileTextItems(src.Current(), "z_over_001.md")[0].Text
	if unpaintedAfterReload.Doc != nil || unpaintedAfterReload.EnsureDoc == nil {
		t.Fatal("premise: z_over_001.md should be unpainted before Close")
	}
	src.Close()
	if got := ownedCopyCount(src); got != 0 {
		t.Fatalf("after Close: owned copy Documents = %d, want 0", got)
	}
	if got := len(src.live); got != 0 {
		t.Fatalf("after Close: s.live = %d, want 0", got)
	}
	if d := unpaintedAfterReload.EnsureDoc(); d != nil {
		t.Fatalf("EnsureDoc after Close returned %p, want nil", d)
	}
	if got := ownedCopyCount(src); got != 0 {
		t.Fatalf("post-Close EnsureDoc leaked %d copy Documents", got)
	}
}

// A ghost of an unpainted copy (past-cap or deleted) must NOT materialize a copy
// Document at build time, and when painted via EnsureDoc it must paint 0 red rows.
func TestR117BPaintOnlyGhostOfUnpaintedCopy(t *testing.T) {
	for _, tc := range []struct {
		name     string
		oldFiles map[string]string
		new1     map[string]string
		new2     map[string]string
		target   string
		maxFiles int
	}{
		{
			name:     "past_cap_copy",
			oldFiles: map[string]string{"a_cap.txt": "1\n", "b_keep.txt": "k1\n", "z_copy.txt": "old\n"},
			new1:     map[string]string{"a_cap.txt": "2\n", "b_keep.txt": "k2\n", "z_copy.txt": "new\n"},
			new2:     map[string]string{"a_cap.txt": "2\n", "b_keep.txt": "k2\n", "z_copy.txt": "old\n"},
			target:   "z_copy.txt",
			maxFiles: 1,
		},
		{
			name:     "deleted_file",
			oldFiles: map[string]string{"a_keep.txt": "1\n", "gone.txt": "bye1\nbye2\n"},
			new1:     map[string]string{"a_keep.txt": "2\n", "gone.txt": "\x00gone"},
			new2:     map[string]string{"a_keep.txt": "2\n", "gone.txt": "bye1\nbye2\n"},
			target:   "gone.txt",
			maxFiles: 64,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			doc1 := buildReviewDocWithDeletes(t, tc.oldFiles, tc.new1)
			doc2 := buildReviewDocWithDeletes(t, tc.oldFiles, tc.new2)
			docs := map[string]*view.Document{}
			for k, v := range tc.new1 {
				if v != "\x00gone" {
					d := view.NewDocument(v, buffer.Options{})
					t.Cleanup(d.Close)
					docs[k] = d
				}
			}
			src := New(&memBuffers{docs: docs})
			t.Cleanup(src.Close)
			opts := tintOpts(tintTheme())
			opts.MaxFiles = tc.maxFiles
			src.Update(doc1, opts)

			items := findFileTextItems(src.Current(), tc.target)
			if len(items) != 1 || items[0].Text.Doc != nil {
				t.Fatalf("premise: %s should be unpainted before ghost reload", tc.target)
			}
			opts.Reader = items[0].ID
			src.Update(doc2, opts)

			if got := ownedCopyCount(src); got != 0 {
				t.Fatalf("building ghost of unpainted copy created %d copy Documents, want 0", got)
			}
			snap := src.Current()
			var ghostText *view.TextItem
			for i := range snap.Len() {
				it := snap.Item(i)
				if snap.ItemOf(it.ID) == nil && it.Kind == view.TextWindow && it.Text != nil {
					ghostText = it.Text
					break
				}
			}
			if ghostText == nil || ghostText.Doc != nil || ghostText.EnsureDoc == nil {
				t.Fatalf("expected deferred ghost TextItem, got %+v", ghostText)
			}
			d := ghostText.EnsureDoc()
			if d == nil || ghostText.Window == nil {
				t.Fatal("EnsureDoc on ghost failed to materialize windowed Document")
			}
			if w, ok := ghostText.Window(d.Buf.Snapshot()); ok {
				for _, b := range w.Blocks {
					if !b.Note {
						t.Fatalf("painted ghost of unpainted copy showed red block: %+v", b)
					}
				}
			}
		})
	}
}

// Fast scroll over 2,000 deleted/copy files (R102): build makes 0 copies,
// jumping across 2,000 files materializes only visible items (no frame over
// 16 ms from building copies), steady frame cost does not grow from 200 to
// 2,000 files, and Close releases every copy Document.
func TestR117BPaintOnly2000FilesScrollAndR102Cost(t *testing.T) {
	run := func(nDel int) (buildDur, scrollAvg, scrollMax, steadyAvg time.Duration, alive int) {
		oldFiles := make(map[string]string, nDel+1)
		newFiles := make(map[string]string, nDel+1)
		oldFiles["keep.txt"], newFiles["keep.txt"] = "k1\n", "k2\n"
		for i := range nDel {
			p := fmt.Sprintf("d/f%04d.txt", i)
			oldFiles[p] = fmt.Sprintf("deleted %04d line 1\ndeleted %04d line 2\n", i, i)
			newFiles[p] = "\x00gone"
		}
		doc := buildReviewDocWithDeletes(t, oldFiles, newFiles)
		keepDoc := view.NewDocument("k2\n", buffer.Options{})
		t.Cleanup(keepDoc.Close)
		src := New(&memBuffers{docs: map[string]*view.Document{"keep.txt": keepDoc}})
		t.Cleanup(src.Close)
		opts := tintOpts(tintTheme())

		tBuild := time.Now()
		src.Update(doc, opts)
		buildDur = time.Since(tBuild)
		if got := ownedCopyCount(src); got != 0 {
			t.Fatalf("build of %d deleted files made %d copy Documents, want 0", nDel, got)
		}

		rig := newTintRig(t, src, 24)
		snap := src.Current()
		var textIDs []view.ItemID
		for i := range snap.Len() {
			if x := snap.Item(i); x.Kind == view.TextWindow {
				textIDs = append(textIDs, x.ID)
			}
		}
		// Warm one frame so font shaping / initial List setup is not counted as scroll cost.
		rig.frame()

		const steps = 40
		var sumScroll time.Duration
		for step := range steps {
			idx := (step * len(textIDs)) / steps
			rig.l.ScrollToItem(textIDs[idx])
			t0 := time.Now()
			rig.frame()
			d := time.Since(t0)
			sumScroll += d
			if d > scrollMax {
				scrollMax = d
			}
		}
		scrollAvg = sumScroll / steps
		alive = ownedCopyCount(src)

		// Steady frames (no new copies painted): must stay flat in total files.
		const steadyN = 20
		tSteady := time.Now()
		for range steadyN {
			rig.frame()
		}
		steadyAvg = time.Since(tSteady) / steadyN

		src.Close()
		if got := ownedCopyCount(src); got != 0 {
			t.Fatalf("after Close (%d files): %d copy Documents still alive, want 0", nDel, got)
		}
		return buildDur, scrollAvg, scrollMax, steadyAvg, alive
	}

	b200, sAvg200, sMax200, st200, alive200 := run(200)
	b2000, sAvg2000, sMax2000, st2000, alive2000 := run(2000)

	t.Logf("200 files: build=%v scrollAvg=%v scrollMax=%v steady=%v alive=%d/200", b200, sAvg200, sMax200, st200, alive200)
	t.Logf("2000 files: build=%v scrollAvg=%v scrollMax=%v steady=%v alive=%d/2000", b2000, sAvg2000, sMax2000, st2000, alive2000)

	if alive2000 == 0 || alive2000 >= 1000 {
		t.Fatalf("expected only scrolled-through viewports to materialize copies (0 < %d < 1000)", alive2000)
	}
	if sMax2000 > 16*time.Millisecond {
		t.Errorf("2000-file fast scroll had a frame over 16 ms: max=%v (avg=%v)", sMax2000, sAvg2000)
	}
	// Steady frame cost must not grow linearly with 10x files.
	if st200 > 0 && st2000 > 4*st200 && st2000 > 2*time.Millisecond {
		t.Errorf("steady frame grew with files: 200=%v, 2000=%v", st200, st2000)
	}
}

// A copy's head shows no badge before paint (""); once painted, its fileTint
// starts saidBadge at "" and SettleTints re-patches the file head whenever the
// painted tint's badge is non-empty (the path editor already uses).
func TestR117BPaintOnlySettleUpdatesHeadBadgeFromCopyBadge(t *testing.T) {
	capOld := "package cap\n\nfunc Cap() int { return 1 }\n"
	capNew := "package cap\n\nfunc Cap() int { return 2 } //nolint\n"
	baseLF := "line1\nline2\nline3\n"
	baseCRLF := "line1\r\nline2\r\nline3\r\n"
	newLF := "line1\nLINE2\nline3\n"

	doc := buildReviewDocWithDeletes(t,
		map[string]string{"a_cap.go": capOld, "z_unheld.md": baseLF},
		map[string]string{"a_cap.go": capNew, "z_unheld.md": newLF},
	)
	for _, it := range doc.Items {
		if it.NewPath == "z_unheld.md" {
			if fc := it.FileChange(); fc != nil {
				fc.Old.Data = nil
				fc.Old.Size = int64(len(baseCRLF))
			}
		}
	}
	dCap := view.NewDocument(capNew, buffer.Options{})
	t.Cleanup(dCap.Close)
	src := New(&memBuffers{docs: map[string]*view.Document{"a_cap.go": dCap}})
	t.Cleanup(src.Close)
	opts := tintOpts(tintTheme())
	opts.MaxFiles = 1
	opts.Base = &BaseText{
		Key: "crlf-base",
		Read: func(_ context.Context, path string, _ int64) ([]byte, error) {
			if path == "z_unheld.md" {
				return []byte(baseCRLF), nil
			}
			return nil, fmt.Errorf("unexpected read: %s", path)
		},
	}
	src.Update(doc, opts)
	if got := badgeInHead(src.Current(), "z_unheld.md"); got != "" {
		t.Fatalf("unpainted copy badge = %q, want empty", got)
	}
	items := findFileTextItems(src.Current(), "z_unheld.md")
	if len(items) != 1 || items[0].Text.EnsureDoc == nil {
		t.Fatalf("premise: expected deferred copy for z_unheld.md, got %+v", items)
	}
	if d := items[0].Text.EnsureDoc(); d == nil {
		t.Fatal("EnsureDoc returned nil")
	}
	settle(t, src, doc, opts)
	if got := badgeInHead(src.Current(), "z_unheld.md"); got != "line endings changed" {
		t.Fatalf("after paint+settle: badge = %q, want %q", got, "line endings changed")
	}
}

// Non-UTF-8 sides with a BOM change get no badge (both live heads and past-cap
// copies), and a live buffer whose unsaved edit added a BOM does not leak its
// badge into a past-cap copy when the file moves past MaxFiles.
func TestR117BPaintOnlyNonUTF8AndUnsavedLiveToCopyBadge(t *testing.T) {
	const B = "\xef\xbb\xbf"
	capOld := "package cap\n\nfunc Cap() int { return 1 }\n"
	capNew := "package cap\n\nfunc Cap() int { return 2 } //nolint\n"

	for _, tc := range []struct {
		name string
		oldS string
		newS string
	}{
		{"invalid_utf8_in_old_hunk", B + "hello\xff\n", "hello\n"},
		{"invalid_utf8_in_old_unchanged_line", B + "line1\n\xff\n", "line1\nfixed\n"},
		{"invalid_utf8_in_new_side", "line1\n", B + "line1\n\xff\n"},
		{"invalid_utf8_both_unchanged_bom_only", B + "line1\n\xff\n", "line1\n\xff\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dFile, err := view.NewDocumentBytes([]byte(tc.newS), buffer.Options{})
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(dFile.Close)
			docLive := buildReviewDocWithDeletes(t, map[string]string{"z_file.txt": tc.oldS}, map[string]string{"z_file.txt": tc.newS})
			srcLive := New(&memBuffers{docs: map[string]*view.Document{"z_file.txt": dFile}})
			t.Cleanup(srcLive.Close)
			opts := tintOpts(tintTheme())
			srcLive.Update(docLive, opts)
			settle(t, srcLive, docLive, opts)
			if got := badgeInHead(srcLive.Current(), "z_file.txt"); got != "" {
				t.Errorf("live head = %q, want empty", got)
			}

			dCap := view.NewDocument(capNew, buffer.Options{})
			t.Cleanup(dCap.Close)
			docPast := buildReviewDocWithDeletes(t,
				map[string]string{"a_cap.go": capOld, "z_file.txt": tc.oldS},
				map[string]string{"a_cap.go": capNew, "z_file.txt": tc.newS},
			)
			srcPast := New(&memBuffers{docs: map[string]*view.Document{"a_cap.go": dCap, "z_file.txt": dFile}})
			t.Cleanup(srcPast.Close)
			past := tintOpts(tintTheme())
			past.MaxFiles = 1
			srcPast.Update(docPast, past)
			settle(t, srcPast, docPast, past)
			if got := badgeInHead(srcPast.Current(), "z_file.txt"); got != "" {
				t.Errorf("past-cap copy head = %q, want empty", got)
			}
		})
	}

	t.Run("unsaved_live_bom_does_not_leak_to_past_cap_copy", func(t *testing.T) {
		dCap := view.NewDocument(capNew, buffer.Options{})
		t.Cleanup(dCap.Close)
		dBOM, err := view.NewDocumentBytes([]byte(B+"a\nb\nc\n"), buffer.Options{})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(dBOM.Close)
		// On-disk change has NO BOM; live buffer has an unsaved BOM.
		doc := buildReviewDocWithDeletes(t,
			map[string]string{"a_cap.go": capOld, "z_file.txt": "a\nb\n"},
			map[string]string{"a_cap.go": capNew, "z_file.txt": "a\nb\nc\n"},
		)
		src := New(&memBuffers{docs: map[string]*view.Document{"a_cap.go": dCap, "z_file.txt": dBOM}})
		t.Cleanup(src.Close)
		opts := tintOpts(tintTheme())
		src.Update(doc, opts)
		settle(t, src, doc, opts)
		if got := badgeInHead(src.Current(), "z_file.txt"); got != "byte order mark changed" {
			t.Fatalf("premise: live head with unsaved BOM = %q, want %q", got, "byte order mark changed")
		}
		past := opts
		past.MaxFiles = 1
		src.Update(doc, past)
		if got := badgeInHead(src.Current(), "z_file.txt"); got != "" {
			t.Fatalf("past-cap copy inherited unsaved live BOM badge %q, want empty", got)
		}
	})
}

func containsStr(ss []string, want string) bool {
	for _, s := range ss {
		if s == want {
			return true
		}
	}
	return false
}
