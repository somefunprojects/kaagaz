package ui

import (
	"path/filepath"
	"sync"
	"testing"

	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/view"
)

// Attack 6A (-race): changedFoldedLooks is a plain package-level int incremented
// in production code (computeChangedFolded) without synchronization. Two
// independent Workspaces running concurrently on their own goroutines (as in
// multi-editor embed hosts or parallel tests) data-race on changedFoldedLooks.
func TestZZHtnh1ChangedFoldedLooksConcurrentWorkspacesRace(t *testing.T) {
	makeWS := func(t *testing.T) (*Loop, *surface) {
		t.Helper()
		l, s := hstRig(t)
		if err := l.W.Open(s.h, "gen/g.go", nil); err != nil {
			t.Fatal(err)
		}
		s.until("gen/g.go open", func() bool { return l.W.tabs["gen/g.go"] != nil })
		return l, s
	}
	l1, s1 := makeWS(t)
	l2, s2 := makeWS(t)

	var wg sync.WaitGroup
	start := make(chan struct{})
	drive := func(w *Workspace, s *surface) {
		defer wg.Done()
		<-start
		tb := w.tabs["gen/g.go"]
		for range 15 {
			bs := tb.doc.Buf.Snapshot()
			cs, err := change.New(bs.Text().Len(), change.Replace{Start: 0, End: 0, Text: "x"})
			if err != nil {
				return
			}
			_, _ = tb.doc.Buf.Apply(buffer.Tx{Actor: view.Human, Base: bs.Rev(), Changes: cs})
			_ = w.changedFolded()
		}
	}
	wg.Add(2)
	go drive(l1.W, s1)
	go drive(l2.W, s2)
	close(start)
	wg.Wait()
}

// Attack 6B: verify per-key lookups and whole-buffer hashes:
//  1. With Generated hidden and gen/g.go open & clean, typing in a/a.go must NOT
//     re-hash gen/g.go on each keystroke (0 hashes after initial cache) and
//     lookups stay <= 2 per item of open tabs per computation.
//  2. Typing in a hidden file gen/g.go stops hashing once the Unsaved build paints it.
//  3. With nothing hidden and an unticked unfolded zero-text file open, typing in
//     a/a.go does 0 whole-buffer hashes.
func TestZZHtnh1CostPerKeyHiddenAndZeroText(t *testing.T) {
	t.Run("typing_in_shown_file_with_hidden_clean_tab_open", func(t *testing.T) {
		l, s := hstRig(t)
		w := l.W
		for _, p := range []string{"gen/g.go", "a/a.go"} {
			if err := w.Open(s.h, p, nil); err != nil {
				t.Fatal(err)
			}
		}
		s.until("tabs open", func() bool { return w.tabs["gen/g.go"] != nil && w.tabs["a/a.go"] != nil })
		w.setFocus(s.h, paneLeft)
		s.until("a/a.go active", func() bool { return w.cur != nil && w.cur.path == "a/a.go" })
		if err := s.driver().GoTo("func a0"); err != nil {
			t.Fatal(err)
		}
		for range 3 {
			s.frame()
		}
		// Warm initial hash of clean hidden gen/g.go.
		_ = w.changedFolded()

		tabItems := 0
		for name := range w.tabs {
			tabItems += len(w.rv.byName[w.ReviewComposite().Doc.Ledger][name])
		}
		computes := 0
		was := changedFoldedDecided
		changedFoldedDecided = func() { computes++ }
		defer func() { changedFoldedDecided = was }()

		hashed := map[*tab]buffer.Rev{}
		for tb := range w.tabSet() {
			hashed[tb] = tb.sum.rev
		}
		const keys = 20
		looks0, hashes := changedFoldedLooks, 0
		for range keys {
			s.driver().Type("x")
			for range 2 {
				s.frame()
			}
			for tb := range w.tabSet() {
				if tb.sum.ok && tb.doc != nil && tb.sum.rev == tb.doc.Buf.Snapshot().Rev() && hashed[tb] != tb.sum.rev {
					hashed[tb] = tb.sum.rev
					hashes++
				}
			}
		}
		looks := changedFoldedLooks - looks0
		tabItems = max(tabItems, hstTabItems(w)) // a tab of the rig's may come in after the first count
		t.Logf("COST hidden+clean tab (%d keys, %d items): computes=%d looks=%d hashes=%d", keys, tabItems, computes, looks, hashes)
		if looks > 2*tabItems*computes {
			t.Errorf("lookups %d > 2*%d*%d", looks, tabItems, computes)
		}
		if hashes != 0 {
			t.Errorf("got %d whole-buffer hashes while typing in a/a.go with clean hidden gen/g.go open, want 0", hashes)
		}
	})

	t.Run("typing_in_hidden_file_stops_hashing_after_unsaved_paints", func(t *testing.T) {
		l, s := hstRig(t)
		w := l.W
		if err := w.Open(s.h, "gen/g.go", nil); err != nil {
			t.Fatal(err)
		}
		s.until("gen/g.go open", func() bool { return w.tabs["gen/g.go"] != nil })
		w.setFocus(s.h, paneLeft)
		s.until("gen/g.go active", func() bool { return w.cur != nil && w.cur.path == "gen/g.go" })
		if err := s.driver().GoTo("func g0"); err != nil {
			t.Fatal(err)
		}
		// One key triggers Unsaved build; wait until painted so gen/g.go has a Head.
		s.driver().Type("x")
		s.until("unsaved painted", func() bool {
			if w.codeBuilding() {
				return false
			}
			_, ok := w.ReviewComposite().Head(hstItems(w, "gen/g.go")[0].Content)
			return ok
		})
		for range 2 {
			s.frame()
		}

		hashed := map[*tab]buffer.Rev{}
		for tb := range w.tabSet() {
			hashed[tb] = tb.sum.rev
		}
		const keys = 20
		hashes := 0
		for range keys {
			s.driver().Type("y")
			for range 2 {
				s.frame()
			}
			for tb := range w.tabSet() {
				if tb.sum.ok && tb.doc != nil && tb.sum.rev == tb.doc.Buf.Snapshot().Rev() && hashed[tb] != tb.sum.rev {
					hashed[tb] = tb.sum.rev
					hashes++
				}
			}
		}
		if hashes != 0 {
			t.Errorf("got %d whole-buffer hashes after Unsaved painted gen/g.go, want 0", hashes)
		}
	})

	t.Run("nothing_hidden_with_unticked_zero_text_tab_open", func(t *testing.T) {
		dir := t.TempDir()
		root := filepath.Join(dir, "ws")
		if _, err := NewScratchWorkspace(root, map[string]string{
			"open.txt": "open\n",
			"a/a.go":   "package a\n\nfunc a0() int {\n\treturn 1\n}\n",
		}); err != nil {
			t.Fatal(err)
		}
		fcWrite(t, root, "a/a.go", "package a\n\nfunc a0() int {\n\treturn 2\n}\n")
		fcWrite(t, root, "empty.txt", "")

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
		w.hideSection(reviewdoc.SectionGenerated, false)
		w.hideSection(reviewdoc.SectionBinary, false)
		s.until("all shown", func() bool { return !w.codeBuilding() && w.rv.hide == 0 && w.ReviewComposite().Doc == w.rv.shown })
		if err := w.Open(s.h, "empty.txt", nil); err != nil {
			t.Fatal(err)
		}
		s.until("empty.txt open", func() bool { return w.tabs["empty.txt"] != nil })
		// Type in empty.txt (unticked unfolded zero-text): must do 0 hashes.
		w.setFocus(s.h, paneLeft)
		s.until("empty.txt active", func() bool { return w.cur != nil && w.cur.path == "empty.txt" })
		for range 2 {
			s.frame()
		}

		hashed := map[*tab]buffer.Rev{}
		for tb := range w.tabSet() {
			hashed[tb] = tb.sum.rev
		}
		hashes := 0
		for range 10 {
			s.driver().Type("a")
			for range 2 {
				s.frame()
			}
			for tb := range w.tabSet() {
				if tb.sum.ok && tb.doc != nil && tb.sum.rev == tb.doc.Buf.Snapshot().Rev() && hashed[tb] != tb.sum.rev {
					hashed[tb] = tb.sum.rev
					hashes++
				}
			}
		}
		if hashes != 0 {
			t.Errorf("got %d whole-buffer hashes while typing in unticked unfolded zero-text empty.txt, want 0", hashes)
		}
	})
}
