package ui

// R103 Stage 0 part 3: one file's review state changes, the code pane
// shows it in the next frame, with work in that file's items alone. Counts
// (internal/work), never time: these run in -short.

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/internal/work"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/ui/reviewcomp"
	"github.com/somefunprojects/kaagaz/view"
)

// inplaceRig is a review of n changed files shown, at rest.
func inplaceRig(t *testing.T, n int) (*gui, gscene) {
	t.Helper()
	sc := gaxisFilesIn(40, n).scene(t, n)
	g := gopen(t, sc, reviewdoc.NewMemStore())
	g.frame()
	g.land()
	g.rest()
	// the files read for live excerpts land together: more than a frame's
	// slice to make again, so built in slices (R102)
	for i := 0; i < 2000 && g.w.codeBuilding(); i++ {
		g.frame()
	}
	g.rest()
	if g.w.reviewCode() == nil || g.w.codeBuilding() {
		t.Fatal("premise: the review is shown, built")
	}
	return g, sc
}

// markOf is the mark control's state of item k (from 1) in snapshot s.
func markOf(t *testing.T, w *Workspace, s *reviewcomp.Snapshot, k int) view.MarkState {
	t.Helper()
	heads := s.ItemHeads()
	i, ok := s.Index(heads[k-1])
	if !ok {
		t.Fatalf("item %d's head is not in the snapshot", k)
	}
	for _, c := range s.Item(i).Head.Cells {
		if c.Role == view.CellMark {
			return c.Mark
		}
	}
	t.Fatalf("item %d's head has no mark control", k)
	return 0
}

// pressMark presses the mark control of item k where the last frame
// painted it.
func (g *gui) pressMark(k int) {
	g.tb.Helper()
	p, ok := g.w.CodeMarkPoint(k)
	if !ok {
		g.tb.Fatalf("item %d's mark control was not painted", k)
	}
	g.w.Event(g.h, port.PointerEvent{Kind: port.PointerPress, Pos: p, Button: port.ButtonPrimary, Clicks: 1})
	g.w.Event(g.h, port.PointerEvent{Kind: port.PointerRelease, Pos: p, Button: port.ButtonPrimary})
}

// Promise 1: a mark shows in the next frame, without a build of the
// review, and the most work any one call of the mark's event and the frame
// after does is flat from 150 to 1200 changed files (8×; both past the
// list's per-frame scan of 512 items for ticks, and past MaxFiles).
func TestZZInplaceMarkNextFrameFlat(t *testing.T) {
	sizes := []int{150, 1200}
	got := make([]work.Counts, len(sizes))
	for si, n := range sizes {
		g, _ := inplaceRig(t, n)
		k := n / 2 // an item in the middle: files before and after it
		if err := g.w.CodeReveal(k); err != nil {
			t.Fatal(err)
		}
		g.rest()
		for i := 0; i < 40; i++ { // the scrollbar's ticks asked over every item (512 a frame): at rest
			g.frame()
		}
		l := g.w.ReviewList()
		before := markOf(t, g.w, g.w.ReviewComposite(), k)
		if before != view.MarkOpen {
			t.Fatalf("premise: item %d is open, got mark %d", k, before)
		}
		work.Start()
		g.pressMark(k)
		building := g.w.codeBuilding()
		g.frame()
		got[si] = work.Stop()
		if building {
			t.Errorf("%d files: the mark began a build of the review", n)
		}
		p, _ := l.Painted().(*reviewcomp.Snapshot)
		if m := markOf(t, g.w, p, k); m == view.MarkOpen {
			t.Errorf("%d files: the frame after the mark painted item %d unmarked (%q)", n, k, g.w.Message())
		}
		if g.w.codeBuilding() {
			t.Errorf("%d files: a build of the review is under way after the mark's frame", n)
		}
	}
	for k, name := range work.Names {
		lo, hi := got[0][k], got[len(got)-1][k]
		t.Logf("%-12s %6d at %d files, %6d at %d", name, lo, sizes[0], hi, sizes[len(sizes)-1])
		if hi > lo+lo/4+64 {
			t.Errorf("%s of one call of a mark grow with the files: %d at %d, %d at %d", name, lo, sizes[0], hi, sizes[len(sizes)-1])
		}
	}
}

// Promise 1, R69a: marking an item folds it in the same call, and nothing
// is built again for the fold (the second whole build is gone): a fold
// press, an unmark at the head, a bulk mark of the file likewise.
func TestZZInplaceFoldNoBuild(t *testing.T) {
	g, _ := inplaceRig(t, 60)
	k := 30
	if err := g.w.CodeReveal(k); err != nil {
		t.Fatal(err)
	}
	g.rest()
	cv := &g.w.rv.code
	hd := g.w.codeHeads()[k-1]
	it := g.w.ReviewComposite().ItemOf(hd)
	// rows painted whole, so the mark is a reviewed one and folds (R69a)
	g.frame()
	g.frame()
	g.w.codeAction(g.h, hd, reviewcomp.ActMark)
	if g.w.codeBuilding() {
		t.Fatal("the mark began a build")
	}
	if it2, _ := g.w.rv.shown.Item(it.Content); !(it2.State == reviewdoc.Reviewed) {
		t.Fatalf("premise: the item is marked (%q)", g.w.Message())
	}
	if it2, _ := g.w.rv.shown.Item(it.Content); it2.State == reviewdoc.Reviewed && !cv.fold[it.Content] {
		t.Fatalf("a reviewed mark did not fold the item (R69a)")
	}
	g.frame()
	if g.w.codeBuilding() {
		t.Fatal("a build began after the mark's fold")
	}
	// the fold cell, both ways
	for i := 0; i < 2; i++ {
		g.w.codeAction(g.h, hd, reviewcomp.ActFold)
		if g.w.codeBuilding() {
			t.Fatalf("fold press %d began a build", i)
		}
		g.frame()
	}
	// a bulk mark of the item's file
	g.w.codeAction(g.h, hd, reviewcomp.ActMarkFile)
	if g.w.codeBuilding() {
		t.Fatal("a bulk mark of a file began a build")
	}
	g.frame()
}

// Promise 1: an agent's edit of one file (written to disk, the review
// loaded again) is shown by making that file's rows again: no build of the
// review, the new line in the pane.
func TestZZInplaceAgentEditNoBuild(t *testing.T) {
	g, sc := inplaceRig(t, 60) // no file past MaxFiles: a new item may re-rank its file (with files past it, built whole: B)
	rel := "p05/f00005.go"
	path := filepath.Join(sc.root, rel)
	old, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for v := 0; v < 3; v++ {
		text := string(old) + fmt.Sprintf("\nfunc Agent%d() int { return %d }\n", v, v)
		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
		g.w.reviewDirty.Store(true)
		g.frame() // starts the reload
		g.awaitLoad()
		builds := 0
		g.frame() // takes it in
		if g.w.codeBuilding() {
			builds++
		}
		g.rest()
		if builds > 0 {
			t.Errorf("edit %d: the reload began a build of the review", v)
		}
		found := false
		for _, it := range g.w.ReviewComposite().Doc.Items {
			for _, d := range it.Decls {
				if d == fmt.Sprintf("func Agent%d", v) {
					found = true
				}
			}
		}
		if !found {
			t.Fatalf("edit %d: the new function is not in the review shown", v)
		}
		if h, ok := g.w.ReviewComposite().Head(lastItemOf(g.w, rel).Content); !ok || h == 0 {
			t.Fatalf("edit %d: the file's last item has no head in the composite", v)
		}
	}
}

func lastItemOf(w *Workspace, rel string) *reviewdoc.Item {
	var out *reviewdoc.Item
	for _, it := range w.ReviewComposite().Doc.Items {
		if it.NewPath == rel {
			out = it
		}
	}
	return out
}

// Promise 3: an agent writing file A, reload after reload, never makes a
// press on file B refuse: each reload is taken in between two frames (an
// event's poll), and the next press, aimed at the frame before it, marks
// B's item, and cmd-K on B's line opens the box, at the first try.
func TestZZInplaceAgentStreamPressesAct(t *testing.T) {
	g, sc := inplaceRig(t, 60)
	heads := g.w.codeHeads()
	kA, kB := 5, 40
	snap := g.w.ReviewComposite()
	itA, itB := snap.ItemOf(heads[kA-1]), snap.ItemOf(heads[kB-1])
	if itA.NewPath == itB.NewPath {
		t.Fatal("premise: two files")
	}
	if err := g.w.CodeReveal(kB); err != nil {
		t.Fatal(err)
	}
	g.rest()
	path := filepath.Join(sc.root, itA.NewPath)
	old, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	l := g.w.ReviewList()
	textB := func() view.ItemID {
		ids := g.w.ReviewComposite().Texts(itB.Content)
		if len(ids) == 0 {
			t.Fatal("B's item shows no text")
		}
		return ids[0]
	}
	numB := func() int { // B's item's number now (A's new items come before it)
		hd, _ := g.w.ReviewComposite().Head(itB.Content)
		for i, h := range g.w.codeHeads() {
			if h == hd {
				return i + 1
			}
		}
		t.Fatal("B's item has no head")
		return 0
	}
	marked := func() bool {
		it, _ := g.w.rv.shown.Item(itB.Content)
		return it != nil && (it.State == reviewdoc.Reviewed)
	}
	for round := 0; round < 12; round++ {
		text := string(old) + fmt.Sprintf("\nfunc Stream%d() int { return %d }\n", round, round)
		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
		g.w.reviewDirty.Store(true)
		g.frame() // the reload starts
		g.awaitLoad()
		at, _ := g.w.CodeMarkPoint(numB())
		g.w.Event(g.h, port.PointerEvent{Kind: port.PointerMove, Pos: at}) // its poll takes the reload in: a patch of A
		if g.w.codeBuilding() {
			t.Errorf("round %d: the reload began a build", round) // the press below meets it
		} else if p, _ := l.Painted().(*reviewcomp.Snapshot); p == g.w.ReviewComposite() {
			t.Fatalf("round %d: premise: the reload changed the composite since the frame", round)
		}
		if round%3 == 2 {
			// cmd-K on B's first line, the caret put there by the person
			id := textB()
			l.FocusItem(paneHost{g.h}, id)
			g.w.setFocus(g.h, paneRight)
			g.frame()
			g.w.reviewDirty.Store(true) // and another reload between that frame and the key
			if err := os.WriteFile(path, []byte(text+"// again\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			g.frame()
			g.awaitLoad()
			g.w.Event(g.h, port.PointerEvent{Kind: port.PointerMove, Pos: at})
			g.w.Run(g.h, CmdComment)
			if g.w.comp == nil {
				t.Fatalf("round %d: cmd-K on B refused while the agent writes A: %q", round, g.w.Message())
			}
			g.w.Event(g.h, port.KeyEvent{Key: port.KeyEscape})
			g.frame()
			if err := g.w.CodeReveal(numB()); err != nil {
				t.Fatal(err)
			}
			g.frame()
			continue
		}
		was := marked()
		g.pressMark(numB())
		if marked() == was {
			t.Fatalf("round %d: the press on B's mark did nothing while the agent writes A: %q", round, g.w.Message())
		}
		g.frame()
	}
}

// Promise 3: the rows of a file above the screen change height (an agent's
// edit grows its item by 50 lines; an item above folds to its head; one
// below grows) and nothing on the screen moves: the head being read stays
// at its y, the caret in its line, whatever pane width (a narrow, wrapped
// pane too). The caret in the file patched stays on its text as well.
func TestZZInplaceScrollCaretHold(t *testing.T) {
	for _, width := range []float32{1200, 420} {
		t.Run(fmt.Sprint(width), func(t *testing.T) {
			g, sc := inplaceRig(t, 60)
			g.size.X = width
			g.rest()
			heads := g.w.codeHeads()
			snap := g.w.ReviewComposite()
			itB := snap.ItemOf(heads[39])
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
			if err := g.w.CodeReveal(40); err != nil {
				t.Fatal(err)
			}
			g.rest()
			// the person scrolls a little: B's head mid-screen, items above it off screen
			r := g.w.reviewRect()
			g.w.Event(g.h, port.ScrollEvent{Pos: port.Point{X: (r.Min.X + r.Max.X) / 2, Y: (r.Min.Y + r.Max.Y) / 2}, Delta: port.Point{Y: -120}, Precise: true})
			g.rest()
			y0, ok := g.w.CodeMarkPoint(numOf(itB.Content))
			if !ok {
				t.Fatal("premise: B's head on screen")
			}
			// the caret in B's text, on its first line
			l := g.w.ReviewList()
			idB := g.w.ReviewComposite().Texts(itB.Content)[0]
			l.FocusItem(paneHost{g.h}, idB)
			ed := l.EditorOf(idB)
			if ed == nil {
				t.Fatal("premise: B's text has an editor")
			}
			g.frame()
			caret := func() (view.ItemID, int) {
				id, _ := l.Focused()
				if e := l.EditorOf(id); e != nil {
					a, _ := e.Selection()
					return id, a
				}
				return id, -1
			}
			id0, c0 := caret()
			if id0 != idB {
				t.Fatalf("premise: the caret is in B's text (%d, want %d)", id0, idB)
			}
			check := func(what string) {
				t.Helper()
				if g.w.codeBuilding() {
					t.Errorf("%s: a build of the review", what)
				}
				g.rest()
				y, ok := g.w.CodeMarkPoint(numOf(itB.Content))
				if !ok || y.Y != y0.Y {
					t.Errorf("%s: B's head moved on the screen: y %v → %v (on screen %v)", what, y0.Y, y.Y, ok)
				}
				if id, c := caret(); id != id0 || c != c0 {
					t.Errorf("%s: the caret moved: item %d at %d → item %d at %d", what, id0, c0, id, c)
				}
			}
			edit := func(k, lines int) {
				it := g.w.ReviewComposite().ItemOf(g.w.codeHeads()[k-1])
				rel := it.NewPath
				pkg := filepath.Dir(rel)
				text := gfile(pkg, rel, 2, 8, 0) + gfunc("F00002", lines, 1, rel)
				if err := os.WriteFile(filepath.Join(sc.root, rel), []byte(text), 0o644); err != nil {
					t.Fatal(err)
				}
				g.w.reviewDirty.Store(true)
				g.frame()
				g.awaitLoad()
				g.frame()
			}
			edit(10, 58) // above: 50 lines more
			check("a file above grew by 50 lines")
			edit(10, 8) // back
			check("a file above shrank by 50 lines")
			hd := g.w.codeHeads()[11]
			g.w.setFolds(true, g.w.ReviewComposite().ItemOf(hd).Content)
			g.frame()
			check("an item above folded")
			edit(50, 58) // below
			check("a file below grew")
			// the caret's own item: an agent changes it where it is (its lines
			// other, as many: the file keeps its rank): the file's rows are
			// made again and the caret stays on its line's text
			lineAt := func() string {
				id, a := caret()
				e := l.EditorOf(id)
				if e == nil {
					return ""
				}
				text := e.Doc.Buf.Snapshot().Text()
				ln := text.OffsetToPoint(a).Line
				return text.Slice(text.LineStart(ln), text.LineEnd(ln)).String()
			}
			want := lineAt()
			relB := itB.NewPath
			write := func(text string) {
				if err := os.WriteFile(filepath.Join(sc.root, relB), []byte(text), 0o644); err != nil {
					t.Fatal(err)
				}
				g.w.checkDisk() // the file's buffer takes the agent's change in, then the review loads again
				for i := 0; i < 400 && g.w.Busy(); i++ {
					g.frame()
					if g.w.codeBuilding() {
						t.Fatalf("B's file edited: a build of the review (patch refused: %q)", g.w.rv.code.src.Refusal())
					}
					time.Sleep(time.Millisecond)
				}
				g.rest()
			}
			pkgB := filepath.Dir(relB)
			// (a new item in B's file re-ranks the file: a full build leaves
			// a ghost where the reader is, and so is not patched)
			write(gfile(pkgB, relB, 2, 8, 0) + gfunc("F00002", 8, 2, relB))
			if id, _ := caret(); id != id0 || lineAt() != want {
				t.Errorf("B's item changed where it is: the caret left its line: item %d → %d, line %q → %q", id0, id, want, lineAt())
			}
		})
	}
}

// Promise 4, in the pane: a mark while a full build of the same document
// is under way (a theme change builds it again) shows in the next frame,
// and no frame after it, the build's end included, paints the item
// unmarked again.
func TestZZInplaceMarkDuringBuild(t *testing.T) {
	g, _ := inplaceRig(t, 150)
	defer func(n int) { codeStep = n }(codeStep)
	codeStep = 64 * 40 // a build of many frames
	k := 3
	if err := g.w.CodeReveal(k); err != nil {
		t.Fatal(err)
	}
	g.rest()
	cv := &g.w.rv.code
	cv.words = "" // as a theme change does (hooks.go): the same document built again
	g.w.refreshCode()
	if !g.w.codeBuilding() {
		t.Fatal("premise: a build is under way")
	}
	g.frame()
	if !g.w.codeBuilding() {
		t.Fatal("premise: the build takes more than a frame")
	}
	hd := g.w.codeHeads()[k-1]
	it := g.w.ReviewComposite().ItemOf(hd)
	g.w.codeAction(g.h, hd, reviewcomp.ActMark)
	if cur, _ := g.w.rv.shown.Item(it.Content); !(cur.State == reviewdoc.Reviewed) {
		t.Fatalf("the mark during the build was refused: %q", g.w.Message())
	}
	l := g.w.ReviewList()
	frames := 0
	for {
		g.frame()
		frames++
		p, _ := l.Painted().(*reviewcomp.Snapshot)
		hd2, ok := p.Head(it.Content)
		if !ok {
			t.Fatalf("frame %d: the item is not in the painted composite", frames)
		}
		i, _ := p.Index(hd2)
		for _, c := range p.Item(i).Head.Cells {
			if c.Role == view.CellMark && c.Mark == view.MarkOpen {
				t.Fatalf("frame %d after the mark (building %v): the item painted unmarked", frames, g.w.codeBuilding())
			}
		}
		if !g.w.codeBuilding() {
			break
		}
		if frames > 500 {
			t.Fatal("the build did not end")
		}
	}
	if frames < 2 {
		t.Fatalf("premise: the build went on after the mark (%d frames)", frames)
	}
}

// R69a, R102 follow-up: fold-all goes on, slice by slice, while marks are
// patched in between its frames (a mark keeps every item where it was: the
// job does not start over), and ends with every item folded, no build.
func TestZZInplaceFoldAllDuringMarks(t *testing.T) {
	g, _ := inplaceRig(t, 400)
	g.w.foldAll(foldClose)
	if g.w.rv.code.foldJob == nil {
		t.Fatal("premise: fold-all takes more than one call")
	}
	for i := 0; g.w.rv.code.foldJob != nil; i++ {
		if i > 50 {
			t.Fatalf("fold-all did not end in 50 frames with a mark between each (next %d)", g.w.rv.code.foldJob.next)
		}
		hd := g.w.codeHeads()[(i*37)%len(g.w.codeHeads())]
		g.w.codeAction(g.h, hd, reviewcomp.ActMark)
		if g.w.codeBuilding() {
			t.Fatal("a mark during fold-all began a build")
		}
		g.frame()
	}
	if s := g.w.ReviewComposite(); s.Folded() != s.Heads() {
		t.Fatalf("after fold-all, %d of %d items folded", s.Folded(), s.Heads())
	}
}
