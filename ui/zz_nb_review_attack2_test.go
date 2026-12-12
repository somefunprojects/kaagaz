package ui

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/ui/reviewcomp"
	"github.com/somefunprojects/kaagaz/view"
)

// nb-review round 1 attacks: a mark counts as read only when every byte of
// every row, marked blanks included, was drawn inside the pane's width.

// nbBase opens a loop on a scratch repository holding name as base, then
// writes neu over it and loads the review at width x.
func nbBase(t *testing.T, name, base, neu string, x float32) (*Loop, *surface) {
	t.Helper()
	dir := t.TempDir()
	root := filepath.Join(dir, "ws")
	files := ScratchFiles("")
	files[name] = base
	if _, err := NewScratchWorkspace(root, files); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(root, name)
	l, err := OpenLoop(LoopOptions{Root: root, StateDir: filepath.Join(dir, "state"), Open: Sample, Font: testFont(), ManualAgent: true, Strict: true})
	if err != nil {
		t.Fatal(err)
	}
	s := newSurface(t, l.W)
	s.size = port.Point{X: x, Y: 8000}
	s.settle()
	if err := os.WriteFile(p, []byte(neu), 0o644); err != nil {
		t.Fatal(err)
	}
	s.driver().Press("ctrl-alt-L")
	s.settle()
	return l, s
}

func nbReadAll(s *surface, w *Workspace) {
	for range 3 {
		s.frame()
	}
}

// The folded count after an agent's edit to the folded item's file and
// after a reload: open (R69a) or the right count.
func TestZZNBReviewFoldedCountAgentAndReload(t *testing.T) {
	n := nbTwoItems(t, "alpha_one\nalpha_two\n", "beta_one\nbeta_two\n")
	defer n.l.Close()
	w, s := n.w, n.s
	w.setFolds(true, n.a.Content, n.b.Content)
	s.frame()
	if err := os.WriteFile(filepath.Join(w.cfg.Root, "nb_first.txt"), []byte("alpha_one\nnew1\nnew2\nnew3\nalpha_two\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	s.settle()
	s.frame()
	check := func(what string) {
		t.Helper()
		snap := w.ReviewComposite()
		for _, it := range snap.Doc.Items {
			c := it.Content
			if !w.rv.code.fold[c] {
				continue
			}
			hd, ok := snap.Head(c)
			if !ok {
				continue
			}
			var rows []view.Item
			after := false
			for i := 0; i < snap.Len(); i++ {
				x := snap.Item(i)
				after = after || x.ID == hd
				if after && x.ID != hd {
					if o := snap.ItemOf(x.ID); o != nil && o.Content == c {
						rows = append(rows, x)
					}
				}
			}
			if got, want := foldedHeaderLinesCell(w, c), fmt.Sprintf("%d lines", reviewcomp.FoldedLines(rows)); got != want {
				t.Fatalf("%s: head says %q, rows hold %q", what, got, want)
			}
		}
	}
	check("agent edit")
	s.driver().Press("ctrl-alt-L")
	s.settle()
	s.frame()
	check("reload")
}

// R60a with the hang rule: on a review row whose dotted trailing spaces
// hang past the edge, a selection of them (or of the whole line) is never
// unseen yet "fits" (which would answer "press again" forever).
func TestZZNBReviewHangingSelectionNeverLoops(t *testing.T) {
	var sb strings.Builder
	sb.WriteString("loop_head\n")
	for k := 40; k <= 170; k += 2 {
		sb.WriteString(strings.Repeat("x", k) + "      \n")
	}
	l, s := nbBase(t, "loop.txt", "base\n", sb.String(), 900)
	defer l.Close()
	w := l.W
	if err := w.CodeGoTo(s.h, "loop_head"); err != nil {
		t.Fatal(err)
	}
	nbReadAll(s, w)
	_, ed := w.ReviewList().Focused()
	text := ed.Doc.Buf.Snapshot().Text().String()
	off, hits := 0, 0
	for _, line := range strings.SplitAfter(text, "\n") {
		body := strings.TrimRight(line, "\n")
		solid := strings.TrimRight(body, " ")
		if solid != body {
			for _, r := range [][2]int{{off + len(solid), off + len(body)}, {off, off + len(line)}} {
				ed.SelectRange(paneHost{s.h}, r[0], r[1])
				nbReadAll(s, w)
				if !ed.SeenAsIs(r[0], r[1], true) {
					hits++
					if ed.SelectionFits(r[0], r[1]) {
						t.Fatalf("bytes %d..%d: never seen, yet said to fit", r[0], r[1])
					}
				}
			}
		}
		off += len(line)
	}
	if hits == 0 {
		t.Fatal("premise: no hanging selection")
	}
}
