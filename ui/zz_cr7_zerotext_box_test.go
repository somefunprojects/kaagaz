package ui

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/view"
)

func cr7HasChangedBadge(it view.Item) bool {
	if it.Head == nil {
		return false
	}
	for _, c := range it.Head.Cells {
		if c.Role == view.CellSuspicion && c.Text == "changed since loaded" {
			return true
		}
	}
	return false
}

// TestZZCR7ZeroTextUntickedBoxShowsChangedBeforeTick checks whether an unticked,
// unfolded zero-text item's head box shows MarkChanged (and "changed since
// loaded") when its open tab has unsaved edits, before any tick.
//
// In commit 12d0a4bfa, computeChangedFolded skips unticked, unfolded zero-text
// items so typing in an added file does not hash per keystroke, deferring the
// check to tick time (zeroTextTabChanged). As a result, before any tick, the
// zero-text item's box stays MarkOpen with no "changed since loaded" cell —
// unlike the live code item in the very same file (added.go), which shows
// MarkChanged and "changed since loaded". (It does not show MarkDone; a ticked
// zero-text item still flips from MarkDone to MarkChanged.)
func TestZZCR7ZeroTextUntickedBoxShowsChangedBeforeTick(t *testing.T) {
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
	s.size = port.Point{X: 1100, Y: 600}
	s.settle()
	s.until("review loaded", func() bool {
		return w.CodeView() && !w.Busy() && !w.codeBuilding() && w.rv.shown != nil && len(w.ReviewItems()) >= 3
	})
	for range 3 {
		s.frame()
	}

	var addedZero, addedLive, emptyZero *reviewdoc.Item
	snap := w.ReviewComposite()
	for _, it := range w.rv.shown.Items {
		switch {
		case it.NewPath == "added.go" && len(snap.Texts(it.Content)) == 0:
			addedZero = it
		case it.NewPath == "added.go" && len(snap.Texts(it.Content)) > 0:
			addedLive = it
		case it.NewPath == "empty.go" && len(snap.Texts(it.Content)) == 0:
			emptyZero = it
		}
	}
	if addedZero == nil || addedLive == nil || emptyZero == nil {
		t.Fatalf("premise: missing items (addedZero=%v addedLive=%v emptyZero=%v)", addedZero != nil, addedLive != nil, emptyZero != nil)
	}

	// Open added.go and empty.go and make unsaved edits before any tick.
	for _, path := range []string{"added.go", "empty.go"} {
		w.setFocus(s.h, paneLeft)
		if err := w.Open(s.h, path, nil); err != nil {
			t.Fatal(err)
		}
		s.until(path+" open", func() bool { return w.cur != nil && w.cur.path == path })
		s.driver().Type("// unsaved\n")
		for range 3 {
			s.frame()
		}
		if !w.tabs[path].doc.Modified() {
			t.Fatalf("premise: %s tab not modified", path)
		}
	}

	// Premise: the live item in added.go shows MarkChanged + "changed since loaded" before any tick.
	liveHead := crItemHead(t, w, addedLive.Content)
	if crHeadMark(liveHead) != view.MarkChanged || !cr7HasChangedBadge(liveHead) {
		t.Fatalf("premise: unticked live item in added.go has mark=%v badge=%v, want MarkChanged+badge",
			crHeadMark(liveHead), cr7HasChangedBadge(liveHead))
	}

	// Check the unticked, unfolded zero-text items before any tick.
	for _, tc := range []struct {
		name string
		it   *reviewdoc.Item
	}{
		{"added.go file-added", addedZero},
		{"empty.go", emptyZero},
	} {
		hd := crItemHead(t, w, tc.it.Content)
		mark := crHeadMark(hd)
		badge := cr7HasChangedBadge(hd)
		if mark != view.MarkChanged || !badge {
			t.Errorf("%s unticked zero-text item over unsaved edits before any tick: mark=%v (MarkOpen=%v MarkDone=%v MarkChanged=%v) changedBadge=%v, want MarkChanged with badge",
				tc.name, mark, view.MarkOpen, view.MarkDone, view.MarkChanged, badge)
		}
	}
}
