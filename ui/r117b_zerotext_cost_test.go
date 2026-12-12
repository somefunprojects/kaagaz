package ui

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/review/reviewdoc"
)

// TestR117BAddedFileZeroTextNoHashPerKeystrokeAndRefusesTick checks that an
// added file's unticked, unfolded zero-text "file added" item does not hash
// the open tab on keystrokes (0 of 5), yet still refuses single and bulk ticks
// over unsaved edits at tick time (R115).
func TestR117BAddedFileZeroTextNoHashPerKeystrokeAndRefusesTick(t *testing.T) {
	dir := t.TempDir()
	root := filepath.Join(dir, "ws")
	if _, err := NewScratchWorkspace(root, map[string]string{
		"open.txt": "open\n",
	}); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "added.go"), []byte("package p\n\nfunc Added() int { return 1 }\n"), 0o644); err != nil {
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
	s.size = port.Point{X: 1100, Y: 500}
	s.settle()
	s.until("review loaded", func() bool {
		return w.CodeView() && !w.Busy() && !w.codeBuilding() && w.rv.shown != nil && len(w.ReviewItems()) >= 1
	})
	for range 3 {
		s.frame()
	}

	var zeroIt *reviewdoc.Item
	snap := w.ReviewComposite()
	for _, it := range w.rv.shown.Items {
		if it.NewPath == "added.go" && len(snap.Texts(it.Content)) == 0 {
			zeroIt = it
			break
		}
	}
	if zeroIt == nil {
		t.Fatal("premise: expected a zero-text item for added.go")
	}

	w.setFocus(s.h, paneLeft)
	if err := w.Open(s.h, "added.go", nil); err != nil {
		t.Fatal(err)
	}
	s.until("added.go open", func() bool { return w.cur != nil && w.cur.path == "added.go" })
	tab := w.tabs["added.go"]
	tab.sum = tabSum{} // reset any prior memo before measuring keystrokes

	hashes := 0
	for range 5 {
		s.driver().Type("x")
		s.frame()
		if tab.sum.ok {
			hashes++
			tab.sum = tabSum{}
		}
	}
	if hashes != 0 {
		t.Fatalf("typing 5 keystrokes in added.go hashed the tab %d times (want 0)", hashes)
	}

	// Single tick on the unticked, unfolded zero-text item must still be refused.
	w.markItem(zeroIt)
	s.frame()
	if cur, _ := w.rv.shown.Item(zeroIt.Content); cur.State == reviewdoc.Reviewed {
		t.Fatalf("markItem ticked unticked unfolded zero-text item over unsaved edits (msg=%q)", w.Message())
	}

	// Bulk tick plan must also skip it as unsaved.
	var c tickCount
	marking, _ := w.tickPlan([]*reviewdoc.Item{zeroIt}, true, &c)
	if len(marking) != 0 || c.unsaved != 1 {
		t.Fatalf("tickPlan on unticked unfolded zero-text item with unsaved edits: marking=%d unsaved=%d, want 0 and 1", len(marking), c.unsaved)
	}
}
