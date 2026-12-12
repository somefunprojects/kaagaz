package ui

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/ui/reviewcomp"
)

// TestZZCR7StepFoldPaintsGuardedItemFolded checks R115's "no read-only copy or
// zero-text item is ever folded or ticked over unsaved edits" during a
// multi-slice fold-all (CmdFoldCloseAll).
//
// In Frame(), w.poll(h) runs w.dropDriftedFolds() before w.stepFold(). When a
// review has more than foldSlice (64) items, slice 1 folds on the key press
// and later slices fold inside w.stepFold() during Frame() — after
// dropDriftedFolds() has already run. stepFold() folds guarded read-only copy
// and zero-text items with unsaved edits via foldNow/RefoldItems without
// running dropDriftedFolds(), so that Frame() paints them folded over unsaved
// edits.
func TestZZCR7StepFoldPaintsGuardedItemFolded(t *testing.T) {
	dir := t.TempDir()
	root := filepath.Join(dir, "ws")
	if _, err := NewScratchWorkspace(root, map[string]string{
		"open.txt": "open\n",
	}); err != nil {
		t.Fatal(err)
	}
	for i := range 68 {
		p := fmt.Sprintf("a%02d.go", i)
		body := fmt.Sprintf("package p\n\nfunc A%02d() int { return %d }\n", i, i)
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
	t.Cleanup(func() { l.Close() })
	w := l.W
	s := newSurface(t, w)
	s.size = port.Point{X: 1100, Y: 500}
	s.settle()
	s.until("review loaded", func() bool {
		return w.CodeView() && !w.Busy() && !w.codeBuilding() && w.rv.shown != nil && len(w.ReviewItems()) >= 136
	})
	for range 3 {
		s.frame()
	}

	// Pick a past-cap read-only copy AND a zero-text "file added" item positioned
	// past foldSlice (64) so they are folded inside stepFold() on a later Frame().
	var copyIt, zeroIt *reviewdoc.Item
	copyIdx, zeroIdx := -1, -1
	snap := w.ReviewComposite()
	for idx := len(w.rv.shown.Items) - 1; idx >= foldSlice; idx-- {
		it := w.rv.shown.Items[idx]
		if !snap.NeedsTabGuard(it.Content) || it.NewPath == "" {
			continue
		}
		if copyIt == nil && snap.HasCopy(it.Content) {
			copyIt, copyIdx = it, idx
		}
		if zeroIt == nil && !snap.HasCopy(it.Content) {
			zeroIt, zeroIdx = it, idx
		}
		if copyIt != nil && zeroIt != nil {
			break
		}
	}
	if copyIt == nil || zeroIt == nil {
		t.Fatalf("premise: need copy and zero-text items at idx >= %d (copy=%v@%d zero=%v@%d total=%d)",
			foldSlice, copyIt != nil, copyIdx, zeroIt != nil, zeroIdx, len(w.rv.shown.Items))
	}

	// Open their tab(s) and type unsaved edits.
	opened := map[string]bool{}
	for _, path := range []string{copyIt.NewPath, zeroIt.NewPath} {
		if opened[path] {
			continue
		}
		opened[path] = true
		w.setFocus(s.h, paneLeft)
		if err := w.Open(s.h, path, nil); err != nil {
			t.Fatal(err)
		}
		s.until(path+" open", func() bool { return w.cur != nil && w.cur.path == path })
		s.driver().Type("// unsaved edit\n")
		for range 3 {
			s.frame()
		}
		if !w.tabs[path].doc.Modified() {
			t.Fatalf("premise: %s tab not modified", path)
		}
	}

	// Trigger CmdFoldCloseAll: slice 1 runs now; later slices run in stepFold() during Frame().
	w.setFocus(s.h, paneRight)
	w.Run(s.h, CmdFoldCloseAll)
	if w.rv.code.foldJob == nil {
		t.Fatalf("premise: expected multi-slice foldJob for %d items", len(w.rv.shown.Items))
	}
	if w.rv.code.fold[copyIt.Content] || w.rv.code.fold[zeroIt.Content] {
		t.Fatalf("premise: targets already folded in slice 1 (copy=%v zero=%v)",
			w.rv.code.fold[copyIt.Content], w.rv.code.fold[zeroIt.Content])
	}

	// Step frames until stepFold finishes; check every painted frame so neither
	// target is ever painted folded over unsaved edits.
	finished := false
	checks := []struct {
		name string
		it   *reviewdoc.Item
		idx  int
	}{
		{"read-only copy " + copyIt.NewPath, copyIt, copyIdx},
		{"zero-text " + zeroIt.NewPath, zeroIt, zeroIdx},
	}
	for frameN := range 20 {
		s.c.texts = s.c.texts[:0]
		w.Frame(s.h, port.FrameInfo{Now: time.Now(), Size: s.size, Scale: 2}, s.c, testShaper{W: 8})
		painted, ok := w.rv.code.list.Painted().(*reviewcomp.Snapshot)
		if !ok || painted == nil {
			t.Fatal("premise: review list has no painted snapshot")
		}
		for _, tc := range checks {
			hdID, ok := painted.Head(tc.it.Content)
			if !ok {
				t.Fatalf("premise: no painted head for %s", tc.name)
			}
			i, ok := painted.Index(hdID)
			if !ok {
				t.Fatalf("premise: no painted index for %s", tc.name)
			}
			hd := painted.Item(i)
			if hd.Head.Folded || w.rv.code.fold[tc.it.Content] {
				t.Errorf("frame %d: stepFold painted %s (idx=%d) folded over unsaved edits (painted Head.Folded=%v cv.fold=%v)",
					frameN, tc.name, tc.idx, hd.Head.Folded, w.rv.code.fold[tc.it.Content])
			}
		}
		if w.rv.code.foldJob == nil {
			finished = true
			break
		}
	}
	if !finished {
		t.Fatal("premise: foldJob did not finish")
	}
}
