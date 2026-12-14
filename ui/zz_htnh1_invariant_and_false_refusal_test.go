package ui

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"github.com/somefunprojects/kaagaz/agentport/fake"
	"github.com/somefunprojects/kaagaz/comments"
	"github.com/somefunprojects/kaagaz/review/changeset"
	"github.com/somefunprojects/kaagaz/review/diffcore"
	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/review/wsfacts"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/ui/reviewcomp"
	"github.com/somefunprojects/kaagaz/view"
)

// Attack 4: check the invariant "no Head means the item has no rows of its own
// in the snapshot judged" across item kinds: code, generated, binary, deleted,
// past the 64-file cap, empty/zero-text, and mode-only.
func TestZZHtnh1HeadInvariantAcrossItemKinds(t *testing.T) {
	dir := t.TempDir()
	root := filepath.Join(dir, "ws")
	files := map[string]string{
		"open.txt": "open\n",
		"a/a.go":   "package a\n\nfunc a0() int {\n\treturn 1\n}\n",
		"gen/g.go": hstGen + "func g0() int {\n\treturn 1\n}\n",
		"del/d.go": "package del\n\nfunc d0() int {\n\treturn 1\n}\n",
		"exec.sh":  "#!/bin/sh\necho hi\n",
	}
	// Add 68 files so several land past the 64-file MaxFiles cap.
	for i := range 68 {
		files[fmt.Sprintf("cap/f%02d.go", i)] = fmt.Sprintf("package cap\n\nfunc F%02d() int { return 1 }\n", i)
	}
	if _, err := NewScratchWorkspace(root, files); err != nil {
		t.Fatal(err)
	}
	fcWrite(t, root, "a/a.go", "package a\n\nfunc a0() int {\n\treturn 2\n}\n")
	fcWrite(t, root, "gen/g.go", hstGen+"func g0() int {\n\treturn 2\n}\n")
	if err := os.Remove(filepath.Join(root, "del", "d.go")); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(filepath.Join(root, "exec.sh"), 0o755); err != nil {
		t.Fatal(err)
	}
	// Added empty (zero-text) file.
	fcWrite(t, root, "empty.txt", "")
	// Added binary file (NUL bytes).
	if err := os.MkdirAll(filepath.Join(root, "bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "bin", "b.bin"), []byte{0, 1, 2, 3, 0, 255}, 0o644); err != nil {
		t.Fatal(err)
	}
	for i := range 68 {
		fcWrite(t, root, fmt.Sprintf("cap/f%02d.go", i), fmt.Sprintf("package cap\n\nfunc F%02d() int { return 2 }\n", i))
	}

	l, err := OpenLoop(LoopOptions{Root: root, Base: "HEAD", StateDir: filepath.Join(dir, "state"), Open: "open.txt",
		Font: testFont(), ManualAgent: true, Strict: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	w := l.W
	s := newSurface(t, w)
	s.until("loaded", func() bool {
		return !w.Busy() && !w.rv.loading && !w.codeBuilding() && w.rv.shown != nil && w.rv.code.doc == w.rv.shown
	})

	checkInvariant := func(label string, expectAllHeads bool) {
		t.Helper()
		snap := w.ReviewComposite()
		// Collect every ContentID that has a HeadItem row in the snapshot.
		rowHeads := map[reviewdoc.ContentID]bool{}
		for i := range snap.Len() {
			row := snap.Item(i)
			if row.Head != nil && row.Head.Kind == view.HeadItem {
				if it := snap.ItemOf(row.ID); it != nil {
					rowHeads[it.Content] = true
				}
			}
		}
		pastCapCount := 0
		for _, it := range snap.Doc.Items {
			id, hasHead := snap.Head(it.Content)
			hasRow := rowHeads[it.Content]
			if hasHead != hasRow {
				t.Errorf("%s: item %s (%s) hasHead=%v but hasOwnHeadRow=%v", label, it.Header.Title, it.Header.Status, hasHead, hasRow)
			}
			if hasHead {
				if _, ok := snap.Index(id); !ok {
					t.Errorf("%s: item %s Head(%v) not in snapshot Index", label, it.Header.Title, id)
				}
			}
			if expectAllHeads && !hasHead {
				t.Errorf("%s: item %s (%s) has no Head with nothing hidden or folded", label, it.Header.Title, it.Header.Status)
			}
			if snap.IsPastCap(it.Content) {
				pastCapCount++
			}
		}
		if expectAllHeads && pastCapCount == 0 {
			t.Errorf("%s: premise: expected past-cap items (>64 files)", label)
		}
	}

	// Default hidden (Generated + Binary hidden).
	checkInvariant("default-hidden", false)

	// Show everything: nothing hidden, nothing folded.
	w.hideSection(reviewdoc.SectionGenerated, false)
	w.hideSection(reviewdoc.SectionBinary, false)
	w.hideSection(reviewdoc.SectionTests, false)
	s.until("all shown", func() bool {
		return !w.codeBuilding() && w.rv.hide == 0 && w.ReviewComposite().Doc == w.rv.shown
	})
	s.frame()
	checkInvariant("nothing-hidden", true)

	// Also check unexamined, .git internals (KindNested), coarse, and torn loads.
	t.Run("unexamined_nested_coarse_torn", func(t *testing.T) {
		dir2 := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir2, "main.go"), []byte("package main\n\nfunc main() {}\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir2, "a.go"), []byte("package a\n\nfunc f() int { return 2 }\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		coarseFC := xfamDiffFC(t, "a.go", "package a\n\nfunc f() int { return 1 }\n", "package a\n\nfunc f() int { return 2 }\n")
		coarseFC.Precision = diffcore.Coarse
		cs := &changeset.ChangeSet{
			Dir:  dir2,
			Torn: true,
			Base: changeset.Rev{Spec: "HEAD", ID: "0000000000000000000000000000000000000001", Tree: "0000000000000000000000000000000000000001", Source: changeset.SourceRepository},
			Files: []*changeset.FileChange{
				coarseFC,
				{
					NewPath: "bigdir/",
					Status:  changeset.WorktreeOnly,
					Changes: []changeset.Change{{Kind: changeset.KindUnexamined, Path: "bigdir/", Detail: "untracked folder (500 files, over cap)"}},
				},
				{
					NewPath: "sub/.git",
					Status:  changeset.WorktreeOnly,
					Changes: []changeset.Change{{Kind: changeset.KindNested, Path: "sub/.git", Detail: "nested git directory"}},
				},
			},
		}
		book, err := comments.OpenBook(&comments.MemJournal{}, comments.Options{})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = book.Close() })
		w2, err := New(Config{
			Root: dir2, Base: "HEAD", Font: testFont(), Book: book, Marks: reviewdoc.NewMemStore(),
			Port: fake.New(), Strict: true,
			ReviewLoad: func(context.Context, string, changeset.Options) (*changeset.ChangeSet, *wsfacts.Facts, error) {
				return cs, nil, nil
			},
		}, "main.go")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(w2.Close)
		w2.SetWake(func() {})
		s2 := newSurface(t, w2)
		s2.until("special kinds loaded", func() bool {
			return !w2.rv.loading && !w2.codeBuilding() && w2.rv.shown != nil && w2.ReviewComposite().Doc == w2.rv.shown
		})
		w2.hideSection(reviewdoc.SectionGenerated, false)
		w2.hideSection(reviewdoc.SectionBinary, false)
		s2.until("all shown", func() bool { return !w2.codeBuilding() && w2.rv.hide == 0 && w2.ReviewComposite().Doc == w2.rv.shown })
		s2.frame()

		snap := w2.ReviewComposite()
		if len(snap.Doc.Items) < 3 {
			t.Fatalf("premise: expected >=3 items, got %d", len(snap.Doc.Items))
		}
		rowHeads := map[reviewdoc.ContentID]bool{}
		for i := range snap.Len() {
			row := snap.Item(i)
			if row.Head != nil && row.Head.Kind == view.HeadItem {
				if it := snap.ItemOf(row.ID); it != nil {
					rowHeads[it.Content] = true
				}
			}
		}
		for _, it := range snap.Doc.Items {
			id, hasHead := snap.Head(it.Content)
			if !hasHead || !rowHeads[it.Content] {
				t.Errorf("special item %s (%s): hasHead=%v hasRow=%v", it.Header.Title, it.Header.Status, hasHead, rowHeads[it.Content])
			}
			if hasHead {
				if _, ok := snap.Index(id); !ok {
					t.Errorf("special item %s: Head(%v) not in Index", it.Header.Title, id)
				}
			}
		}
	})
}

// Attack 4 (deleted hidden file with open tab) & Attack 5 (false refusals):
// With nothing hidden and nothing folded, clean tabs equal to the load across
// normal, generated, zero-text, and mode-only files must never be skipped,
// lapse, or lose Done. Also a clean tab equal to the load of a hidden file
// must never be skipped; a deleted hidden file with an unsaved open tab must
// refuse tick, while a deleted hidden file with a clean gone tab must tick.
func TestZZHtnh1NoFalseRefusalCleanTabsAndDeletedHidden(t *testing.T) {
	t.Run("nothing_hidden_clean_tabs_all_tick_and_done", func(t *testing.T) {
		dir := t.TempDir()
		root := filepath.Join(dir, "ws")
		if _, err := NewScratchWorkspace(root, map[string]string{
			"open.txt": "open\n",
			"a/a.go":   "package a\n\nfunc a0() int {\n\treturn 1\n}\n",
			"gen/g.go": hstGen + "func g0() int {\n\treturn 1\n}\n",
			"exec.sh":  "#!/bin/sh\necho hi\n",
		}); err != nil {
			t.Fatal(err)
		}
		fcWrite(t, root, "a/a.go", "package a\n\nfunc a0() int {\n\treturn 2\n}\n")
		fcWrite(t, root, "gen/g.go", hstGen+"func g0() int {\n\treturn 2\n}\n")
		fcWrite(t, root, "empty.txt", "")
		if err := os.Chmod(filepath.Join(root, "exec.sh"), 0o755); err != nil {
			t.Fatal(err)
		}

		l, err := OpenLoop(LoopOptions{Root: root, Base: "HEAD", StateDir: filepath.Join(dir, "state"), Open: "a/a.go",
			Font: testFont(), ManualAgent: true, Strict: true})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { l.Close() })
		w := l.W
		s := newSurface(t, w)
		s.until("loaded", func() bool {
			return !w.Busy() && !w.rv.loading && !w.codeBuilding() && w.rv.shown != nil && w.rv.code.doc == w.rv.shown
		})
		// Show all sections (nothing hidden, nothing folded).
		w.hideSection(reviewdoc.SectionGenerated, false)
		w.hideSection(reviewdoc.SectionBinary, false)
		s.until("all shown", func() bool { return !w.codeBuilding() && w.rv.hide == 0 && w.ReviewComposite().Doc == w.rv.shown })

		for _, p := range []string{"gen/g.go", "empty.txt", "exec.sh"} {
			if err := w.Open(s.h, p, nil); err != nil {
				t.Fatal(err)
			}
		}
		s.until("all tabs open", func() bool {
			return w.tabs["a/a.go"] != nil && w.tabs["gen/g.go"] != nil && w.tabs["empty.txt"] != nil && w.tabs["exec.sh"] != nil
		})
		for range 3 {
			s.frame()
		}

		// Tick every section via its box.
		for _, sec := range []reviewdoc.Section{reviewdoc.SectionCode, reviewdoc.SectionGenerated} {
			id, _ := hsSectionRow(t, w, sec)
			w.codeAction(s.h, id, reviewcomp.ActMarkLane+strconv.Itoa(int(sec)))
			hstSettle(w, s)
		}
		if open := hstOpen(w); len(open) != 0 {
			t.Errorf("FALSE REFUSAL: open items %v after ticking clean tabs with nothing hidden (msg=%q)", open, w.Message())
		}
		if !w.progressNow().Done() {
			t.Errorf("FALSE NOT-DONE: progressNow().Done() is false with nothing hidden and clean tabs")
		}
		if n := w.ReviewComposite().ReviewedDrifted(); n != 0 {
			t.Errorf("FALSE LAPSE: ReviewedDrifted = %d, want 0", n)
		}
		for _, sec := range []reviewdoc.Section{reviewdoc.SectionCode, reviewdoc.SectionGenerated} {
			if box := sectionBoxOf(t, w, sec); box != view.MarkDone {
				t.Errorf("FALSE OPEN BOX: section %v box = %v, want MarkDone", sec, box)
			}
		}
	})

	t.Run("hidden_clean_tab_equal_to_load_ticks_and_done", func(t *testing.T) {
		l, s := hstRig(t)
		w := l.W
		if err := w.Open(s.h, "gen/g.go", nil); err != nil {
			t.Fatal(err)
		}
		s.until("gen/g.go open", func() bool { return w.tabs["gen/g.go"] != nil })
		for range 2 {
			s.frame()
		}
		hstTickA(w, s)
		hstPress(t, w, s, false)
		if open := hstOpen(w); len(open) != 0 {
			t.Errorf("FALSE REFUSAL: hidden clean gen/g.go equal to load left open %v (msg=%q)", open, w.Message())
		}
		if !w.progressNow().Done() {
			t.Errorf("FALSE NOT-DONE over hidden clean gen/g.go equal to load")
		}
		if box := sectionBoxOf(t, w, reviewdoc.SectionGenerated); box != view.MarkDone {
			t.Errorf("FALSE OPEN BOX: Generated box = %v, want MarkDone", box)
		}
	})

	t.Run("deleted_hidden_file_with_unsaved_tab_refuses", func(t *testing.T) {
		dir := t.TempDir()
		root := filepath.Join(dir, "ws")
		if _, err := NewScratchWorkspace(root, map[string]string{
			"open.txt": "open\n",
			"a/a.go":   "package a\n\nfunc a0() int {\n\treturn 1\n}\n",
			"gen/g.go": hstGen + "func g0() int {\n\treturn 1\n}\n",
		}); err != nil {
			t.Fatal(err)
		}
		fcWrite(t, root, "a/a.go", "package a\n\nfunc a0() int {\n\treturn 2\n}\n")

		l, err := OpenLoop(LoopOptions{Root: root, Base: "HEAD", StateDir: filepath.Join(dir, "state"), Open: "gen/g.go",
			Font: testFont(), ManualAgent: true, Strict: true})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { l.Close() })
		w := l.W
		s := newSurface(t, w)
		s.until("loaded", func() bool {
			return !w.Busy() && !w.rv.loading && !w.codeBuilding() && w.rv.shown != nil && w.tabs["gen/g.go"] != nil
		})
		hstTickA(w, s)

		// Delete gen/g.go on disk, reload so it becomes a deleted item in hidden Generated,
		// while gen/g.go's tab has unsaved text.
		tb := w.tabs["gen/g.go"]
		bs := tb.doc.Buf.Snapshot()
		cs, err := change.New(bs.Text().Len(), change.Replace{Start: 0, End: 0, Text: "// still editing\n"})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := tb.doc.Buf.Apply(buffer.Tx{Actor: view.Human, Base: bs.Rev(), Changes: cs}); err != nil {
			t.Fatal(err)
		}
		if err := os.Remove(filepath.Join(root, "gen", "g.go")); err != nil {
			t.Fatal(err)
		}
		prevStep := codeStep
		codeStep = 1
		defer func() { codeStep = prevStep }()
		prevLedger := w.rv.shown.Ledger
		w.loadReview()
		s.until("reloaded with deleted gen/g.go", func() bool {
			return !w.rv.loading && w.rv.shown != nil && w.rv.shown.Ledger != prevLedger
		})
		codeStep = prevStep
		hstSettle(w, s)

		g := hstItems(w, "gen/g.go")
		if len(g) == 0 {
			t.Fatal("premise: deleted gen/g.go not in review")
		}
		// Press Generated's box: must NOT tick deleted gen/g.go while its tab holds unsaved text.
		hstPress(t, w, s, false)
		for _, it := range hstItems(w, "gen/g.go") {
			if it.State == reviewdoc.Reviewed {
				t.Errorf("FALSE TICK: deleted gen/g.go ticked while its open tab held unsaved text")
			}
		}
		if w.progressNow().Done() {
			t.Errorf("FALSE DONE over deleted gen/g.go with unsaved tab")
		}
	})
}
