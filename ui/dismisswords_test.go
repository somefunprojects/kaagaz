package ui

import (
	"path/filepath"
	"testing"

	"github.com/somefunprojects/kaagaz/ui/reviewcomp"
)

// OK on the "changed" notice (ActDismiss) settles on what a whole build of
// the same document with the options of now paints (t3/dismiss-words-agree:
// the words recorded for Dismiss's build are those it is built with). Run
// for the empty review (0 items) and a review with items, with each kind of
// notice the OK row carries (gone, changed, new) and each state beside it
// that changes the line above the items (a reload error, a base gone).

const (
	wdA1 = "package a\n\nfunc a0() int {\n\treturn 1\n}\n"
	wdA2 = "package a\n\nfunc a0() int {\n\treturn 2\n}\n"
	wdA3 = "package a\n\nfunc a0() int {\n\treturn 3\n}\n"
	wdB1 = "package b\n\nfunc b0() int {\n\treturn 1\n}\n"
	wdB2 = "package b\n\nfunc b0() int {\n\treturn 2\n}\n"
	wdC2 = "package c\n\nfunc c0() int {\n\treturn 2\n}\n"
)

// wdRig opens a review of now over the committed base, settled.
func wdRig(t *testing.T, base, now map[string]string) (*Workspace, *surface, string) {
	t.Helper()
	dir := t.TempDir()
	root := filepath.Join(dir, "ws")
	files := map[string]string{"open.txt": "open\n"}
	for k, v := range base {
		files[k] = v
	}
	if _, err := NewScratchWorkspace(root, files); err != nil {
		t.Fatal(err)
	}
	for k, v := range now {
		fcWrite(t, root, k, v)
	}
	l, err := OpenLoop(LoopOptions{Root: root, Base: "HEAD", StateDir: filepath.Join(dir, "state"), Open: "open.txt",
		Font: testFont(), ManualAgent: true, Strict: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	w := l.W
	s := newSurface(t, w)
	s.until("the review loaded", func() bool {
		return !w.Busy() && !w.rv.loading && !w.codeBuilding() && w.rv.shown != nil && len(w.rv.shown.Items) > 0 &&
			w.ReviewComposite().Doc == w.rv.shown
	})
	ppoSettle(t, w, s)
	return w, s, root
}

// wdReload writes files and waits for the reload with the OK notice:
// items after it, at least (none: exactly none).
func wdReload(t *testing.T, w *Workspace, s *surface, root string, write map[string]string, items int) {
	t.Helper()
	was := w.rv.shown
	for k, v := range write {
		fcWrite(t, root, k, v)
	}
	w.reviewDirty.Store(true)
	s.until("reloaded with the notice", func() bool {
		return !w.Busy() && !w.rv.loading && !w.codeBuilding() && !w.rv.again && !w.rv.againNext &&
			!w.rv.looking && !w.rv.lookAgain && !w.reviewDirty.Load() &&
			w.rv.shown != nil && w.rv.shown != was && w.ReviewComposite().Doc == w.rv.shown
	})
	ppoSettle(t, w, s)
	if got := len(w.rv.shown.Items); got != items && (items == 0 || got < items) {
		t.Fatalf("premise: %d items after the reload, want %d (0: exactly)", got, items)
	}
}

// wdBeside sets the state beside the notice as poll sets it from a failed
// load (review.go: res.err, res.baseGone), and shows it.
func wdBeside(t *testing.T, w *Workspace, s *surface, beside string) {
	t.Helper()
	switch beside {
	case "":
		return
	case "error":
		w.rv.err = "the disk said no"
	case "base gone":
		w.rv.baseGone = "0123456789abcdef0123456789abcdef01234567"
		w.rv.err = w.baseGoneLine()
	}
	w.refreshReview()
	ppoSettle(t, w, s)
}

// wdOK presses OK on the notice and checks the settled composite is a
// whole build of it. It returns the builds the OK made: the composites
// committed from the press until it settles, each build spanning frames.
func wdOK(t *testing.T, w *Workspace, s *surface) int {
	t.Helper()
	id := findDismissBannerID(t, w)
	old := codeStep
	codeStep = 1
	seen := map[*reviewcomp.Snapshot]bool{w.ReviewComposite(): true}
	w.codeAction(s.h, id, reviewcomp.ActDismiss)
	builds := 0
	for range 20000 {
		if cur := w.ReviewComposite(); !seen[cur] {
			seen[cur] = true
			builds++
		}
		if !w.codeBuilding() && !w.Busy() {
			break
		}
		s.frame()
	}
	codeStep = old
	ppoSettle(t, w, s)
	for i := 0; i < w.ReviewComposite().Len(); i++ {
		if h := w.ReviewComposite().Item(i).Head; h != nil {
			for _, c := range h.Cells {
				if c.Action == reviewcomp.ActDismiss {
					t.Errorf("the notice still painted after OK")
				}
			}
		}
	}
	ppoSettledIsWhole(t, w, s)
	return builds
}

var wdBesides = []string{"", "error", "base gone"}

// The empty review: its one item gone, then OK, with each state beside.
func TestDismissWordsZeroItems(t *testing.T) {
	for _, beside := range wdBesides {
		t.Run("gone+"+beside, func(t *testing.T) {
			w, s, root := wdRig(t, map[string]string{"a/a.go": wdA1}, map[string]string{"a/a.go": wdA2})
			wdReload(t, w, s, root, map[string]string{"a/a.go": wdA1}, 0)
			wdBeside(t, w, s, beside)
			wdOK(t, w, s)
		})
	}
}

// A review with items: each kind of notice (gone, changed, new), with each
// state beside, then OK.
func TestDismissWordsWithItems(t *testing.T) {
	kinds := []struct {
		name  string
		write map[string]string
		items int
	}{
		{"gone", map[string]string{"b/b.go": wdB1}, 1},
		{"changed", map[string]string{"a/a.go": wdA3}, 2},
		{"new", map[string]string{"c/c.go": wdC2}, 3},
	}
	for _, k := range kinds {
		for _, beside := range wdBesides {
			t.Run(k.name+"+"+beside, func(t *testing.T) {
				w, s, root := wdRig(t, map[string]string{"a/a.go": wdA1, "b/b.go": wdB1}, map[string]string{"a/a.go": wdA2, "b/b.go": wdB2})
				wdReload(t, w, s, root, k.write, k.items)
				wdBeside(t, w, s, beside)
				wdOK(t, w, s)
			})
		}
	}
}

// The builds an OK makes: one with items (the line above them is the same
// before and after the notice goes), two on the empty review (Dismiss's,
// then one with "No changes yet.").
func TestDismissWordsBuildCount(t *testing.T) {
	t.Run("with items", func(t *testing.T) {
		w, s, root := wdRig(t, map[string]string{"a/a.go": wdA1, "b/b.go": wdB1}, map[string]string{"a/a.go": wdA2, "b/b.go": wdB2})
		wdReload(t, w, s, root, map[string]string{"a/a.go": wdA3}, 2)
		if n := wdOK(t, w, s); n != 1 {
			t.Errorf("OK on a review with items made %d builds, want 1", n)
		}
	})
	t.Run("empty", func(t *testing.T) {
		w, s, root := wdRig(t, map[string]string{"a/a.go": wdA1}, map[string]string{"a/a.go": wdA2})
		wdReload(t, w, s, root, map[string]string{"a/a.go": wdA1}, 0)
		n := wdOK(t, w, s)
		t.Logf("OK on the empty review made %d builds", n)
		if n > 2 {
			t.Errorf("OK on the empty review made %d builds, want at most 2", n)
		}
	})
}
