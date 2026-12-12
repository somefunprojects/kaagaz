package ui

// Fresh review of R103 Stage 0 part 3 (7d29c99e), promise 3 and R84: a
// press is refused only when its own lines changed. An agent streams
// edits into one item of file A (its first function) while the person
// marks, and presses cmd-K on, another item of the same file (its last
// function, lines the agent never touches). A patch makes the file's
// segment again; the press's own rows are unchanged, so it acts at the
// first try (R84: "with an agent editing other lines every frame for two
// seconds, one cmd-K opens the box"; R60a: no press sequence may loop).

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/ui/reviewcomp"
	"github.com/somefunprojects/kaagaz/view"
)

func TestZZRevInplaceStreamSameFileOtherItem(t *testing.T) {
	g, sc := inplaceRig(t, 60)
	rel := g.w.ReviewComposite().ItemOf(g.w.codeHeads()[29]).NewPath
	pkg := filepath.Dir(rel)
	stage := t.TempDir() // outside the tree: the load never sees the staged file
	write := func(v int) {
		// F00000 changed (version v), F00001 as in the base, F00002 changed.
		// Written whole, by rename: os.WriteFile truncates first, and a load
		// still running (awaitLoad takes any load's result) could read the
		// empty file whole, untorn, and drop the press's item, which is not
		// what this test streams (an agent editing A's other lines).
		text := fmt.Sprintf("package %s\n\n", pkg) + gfunc("F00000", 8, v, rel) + gfunc("F00001", 8, 0, rel) + gfunc("F00002", 8, 1, rel)
		tmp := filepath.Join(stage, "next.go")
		if err := os.WriteFile(tmp, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(tmp, filepath.Join(sc.root, rel)); err != nil {
			t.Fatal(err)
		}
		g.w.reviewDirty.Store(true)
		g.frame()
		g.awaitLoad()
	}
	write(2)
	g.rest()
	var first, last reviewdoc.ContentID
	n := 0
	for _, it := range g.w.rv.shown.Items {
		if it.NewPath == rel {
			if n == 0 {
				first = it.Content
			}
			last = it.Content
			n++
		}
	}
	if n < 2 {
		t.Fatalf("premise: %s has two items, has %d", rel, n)
	}
	numOf := func(c reviewdoc.ContentID) int {
		hd, _ := g.w.ReviewComposite().Head(c)
		for i, h := range g.w.codeHeads() {
			if h == hd {
				return i + 1
			}
		}
		t.Fatal("no head")
		return 0
	}
	if err := g.w.CodeReveal(numOf(last)); err != nil {
		t.Fatal(err)
	}
	g.rest()
	l := g.w.ReviewList()
	marked := func() bool {
		it, _ := g.w.rv.shown.Item(last)
		return it != nil && (it.State == reviewdoc.Reviewed)
	}
	_ = first
	refusedMarks, refusedK := 0, 0
	for round := 0; round < 12; round++ {
		write(3 + round) // the agent changes F00000 again: A's other item
		at, ok := g.w.CodeMarkPoint(numOf(last))
		if !ok {
			t.Fatalf("round %d: the item's mark is not painted", round)
		}
		g.w.Event(g.h, port.PointerEvent{Kind: port.PointerMove, Pos: at}) // its poll takes the reload in: a patch of A
		if g.w.codeBuilding() {
			t.Fatalf("round %d: premise: the reload is patched (%q)", round, g.w.rv.code.src.Refusal())
		}
		if round%2 == 1 {
			ids := g.w.ReviewComposite().Texts(last)
			if len(ids) == 0 {
				t.Fatal("the item shows no text")
			}
			l.FocusItem(paneHost{g.h}, ids[0])
			g.w.setFocus(g.h, paneRight)
			g.frame()
			write(100 + round) // and the agent again, between that frame and the key
			g.w.Event(g.h, port.PointerEvent{Kind: port.PointerMove, Pos: at})
			g.w.Run(g.h, CmdComment)
			// Manager (2026-11-27, front's ruling on Stage 0 part 3): a mark folds the item (R69a),
			// so cmd-K on it refuses with the folded sentence; this half is superseded by
			// TestZZRev2StreamSameFileCmdKFoldedAndNot (reviewer-written replacement).
			if g.w.comp == nil && !strings.Contains(g.w.Message(), "Folded") {
				refusedK++
				t.Errorf("round %d: cmd-K on A's last item refused while the agent writes A's first: %q", round, g.w.Message())
			} else if g.w.comp != nil {
				g.w.Event(g.h, port.KeyEvent{Key: port.KeyEscape})
			}
			g.frame()
			if err := g.w.CodeReveal(numOf(last)); err != nil {
				t.Fatal(err)
			}
			g.frame()
			continue
		}
		was := marked()
		p, _ := g.w.CodeMarkPoint(numOf(last))
		g.w.Event(g.h, port.PointerEvent{Kind: port.PointerPress, Pos: p, Button: port.ButtonPrimary, Clicks: 1})
		g.w.Event(g.h, port.PointerEvent{Kind: port.PointerRelease, Pos: p, Button: port.ButtonPrimary})
		if marked() == was {
			refusedMarks++
			t.Errorf("round %d: the press on A's last item's mark did nothing while the agent writes A's first: %q", round, g.w.Message())
		}
		g.frame()
		_ = l.Painted().(*reviewcomp.Snapshot)
		_ = view.MarkOpen
	}
	t.Logf("refused: %d of 6 marks, %d of 6 cmd-K", refusedMarks, refusedK)
}
