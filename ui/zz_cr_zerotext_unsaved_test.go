package ui

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/view"
)

func crItemHead(t *testing.T, w *Workspace, c reviewdoc.ContentID) view.Item {
	t.Helper()
	snap := w.ReviewComposite()
	hd, ok := snap.Head(c)
	if !ok {
		t.Fatalf("no head for content %v", c)
	}
	i, ok := snap.Index(hd)
	if !ok {
		t.Fatalf("no index for head %v", hd)
	}
	return snap.Item(i)
}

func crHeadMark(it view.Item) view.MarkState {
	if it.Head == nil {
		return view.MarkOpen
	}
	for _, c := range it.Head.Cells {
		if c.Role == view.CellMark {
			return c.Mark
		}
	}
	return view.MarkOpen
}

// TestZZCRZeroTextItemUnsavedGuardAndUnfold checks Promise 1 and Promise 2 for
// zero-text items (no live mutable excerpt and no copy text, e.g. empty added
// files, mode-only changes, or generated zero-text items):
//  1. Unfolded zero-text item: computeChangedFolded gates non-folded items on
//     snap.HasCopy(id), which is false for zero-text items — so markItem and
//     bulk tick tick it over unsaved edits, and a previously ticked zero-text
//     item stays drawn as MarkDone over unsaved edits.
//  2. Folded zero-text item (even after file fold/open puts it in changedFolded):
//     dropDriftedFolds gates unfolding on snap.HasCopy(c), which is false for
//     zero-text items — so a ticked (auto-folded) zero-text item stays folded
//     (Head.Folded=true) over unsaved edits instead of coming back open.
func TestZZCRZeroTextItemUnsavedGuardAndUnfold(t *testing.T) {
	t.Run("UnfoldedZeroTextItemTickableOverUnsavedEdits", func(t *testing.T) {
		dir := t.TempDir()
		root := filepath.Join(dir, "ws")
		if _, err := NewScratchWorkspace(root, map[string]string{
			"open.txt": "open\n",
		}); err != nil {
			t.Fatal(err)
		}
		// Add an empty new file -> produces a zero-text review item (0 excerpts/parts).
		if err := os.WriteFile(filepath.Join(root, "empty.go"), []byte(""), 0o644); err != nil {
			t.Fatal(err)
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
		s.size = port.Point{X: 1100, Y: 400}
		s.settle()
		s.until("review loaded", func() bool {
			return w.CodeView() && !w.Busy() && !w.codeBuilding() && w.rv.shown != nil && len(w.rv.shown.Items) >= 1
		})
		for range 3 {
			s.frame()
		}

		var zeroIt *reviewdoc.Item
		snap := w.ReviewComposite()
		for _, it := range w.rv.shown.Items {
			if it.NewPath == "empty.go" && len(snap.Texts(it.Content)) == 0 {
				zeroIt = it
				break
			}
		}
		if zeroIt == nil {
			t.Fatal("premise: expected a zero-text item for empty.go")
		}

		// Without ever folding empty.go, open it in a tab and type unsaved edits.
		w.setFocus(s.h, paneLeft)
		if err := w.Open(s.h, "empty.go", nil); err != nil {
			t.Fatal(err)
		}
		s.until("empty.go open", func() bool { return w.cur != nil && w.cur.path == "empty.go" })
		s.driver().Type("package p // unsaved\n")
		for range 3 {
			s.frame()
		}
		if !w.tabs["empty.go"].doc.Modified() {
			t.Fatal("premise: empty.go tab is not modified")
		}

		// Promise 1: single tick over unsaved edits on a zero-text item must be refused.
		w.markItem(zeroIt)
		s.frame()
		if cur, _ := w.rv.shown.Item(zeroIt.Content); cur.State == reviewdoc.Reviewed {
			t.Fatalf("markItem ticked unfolded zero-text item empty.go over unsaved edits (changedFolded=%v, HasCopy=%v, msg=%q)",
				w.changedFolded()[zeroIt.Content], w.ReviewComposite().HasCopy(zeroIt.Content), w.Message())
		}
	})

	t.Run("TickedZeroTextItemStaysFoldedOnUnsavedEdit", func(t *testing.T) {
		l, s := fcSurface(t, 6)
		defer l.Close()
		w := l.W
		fcTabsCaughtUp(t, l, s, 6)

		var zeroIt *reviewdoc.Item
		snap := w.ReviewComposite()
		for _, it := range w.rv.shown.Items {
			if it.Header.Title == "gen/g.go" && len(snap.Texts(it.Content)) == 0 {
				zeroIt = it
				break
			}
		}
		if zeroIt == nil {
			t.Fatal("premise: no zero-text item in gen/g.go")
		}

		// Tick while clean -> auto-folds (Head.Folded=true).
		w.markItem(zeroIt)
		for range 3 {
			s.frame()
		}
		if cur, _ := w.rv.shown.Item(zeroIt.Content); cur.State != reviewdoc.Reviewed {
			t.Fatalf("premise: could not tick zero-text item (msg=%q)", w.Message())
		}
		if hd := crItemHead(t, w, zeroIt.Content); !hd.Head.Folded || !w.rv.code.fold[zeroIt.Content] {
			t.Fatalf("premise: ticked zero-text item did not auto-fold (Head.Folded=%v cv.fold=%v)", hd.Head.Folded, w.rv.code.fold[zeroIt.Content])
		}

		// Fold and reopen gen/g.go so zeroIt is even in changedFolded() once edited.
		ffFold(t, w, s, "gen/g.go", true)
		ffFold(t, w, s, "gen/g.go", false)

		w.setFocus(s.h, paneLeft)
		if err := w.Open(s.h, "gen/g.go", nil); err != nil {
			t.Fatal(err)
		}
		s.until("gen/g.go open", func() bool { return w.cur != nil && w.cur.path == "gen/g.go" })
		s.driver().Type("// unsaved\n")
		for range 3 {
			s.frame()
		}
		if !w.changedFolded()[zeroIt.Content] {
			t.Fatal("premise: zero-text item not in changedFolded()")
		}

		hd := crItemHead(t, w, zeroIt.Content)
		if mark := crHeadMark(hd); mark == view.MarkDone || hd.Head.Reviewed {
			t.Fatalf("premise: expected zero-text item box to flip off MarkDone")
		}
		if hd.Head.Folded || w.rv.code.fold[zeroIt.Content] {
			t.Fatalf("ticked zero-text item stayed folded after unsaved edit (Head.Folded=%v cv.fold=%v HasCopy=%v): dropDriftedFolds skipped it",
				hd.Head.Folded, w.rv.code.fold[zeroIt.Content], w.ReviewComposite().HasCopy(zeroIt.Content))
		}
	})
}
