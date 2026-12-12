package view

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/text/selection"
	"github.com/somefunprojects/kaagaz/view/decor"
)

// Code folding in a file tab (R116, fold.go). stickySrc: func F on lines
// 6-47, type T on 49-90, method M on 92-133.

const endF, endT, endM = 47, 90, 133

// lineOf is the line of the main caret.
func (x *harness) lineOf() int { return x.ed.caretLine() }

// numbers is the line numbers the frame painted in the gutter, in order.
func numbers(x *harness, c *recCanvas) []int {
	var out []int
	for _, g := range c.glyphs {
		if g.origin.X >= x.ed.numRight() {
			continue
		}
		var n int
		if _, err := fmt.Sscanf(g.text[g.from:g.to], "%d", &n); err == nil && fmt.Sprint(n) == g.text[g.from:g.to] {
			out = append(out, n)
		}
	}
	return out
}

func paintedText(c *recCanvas, text string) bool {
	for _, g := range c.glyphs {
		if g.text[g.from:g.to] == text {
			return true
		}
	}
	return false
}

// wantNoHiddenEnds checks rule 1: no selection end on a hidden line.
func (x *harness) wantNoHiddenEnds() {
	x.t.Helper()
	for _, r := range x.ed.Selections().Ranges() {
		for _, off := range []int{r.Anchor, r.Head} {
			if l := x.ed.pt(off).Line; x.ed.hiddenTo(l) >= 0 {
				x.t.Fatalf("selection end %d on hidden line %d", off, l)
			}
		}
	}
}

func (x *harness) agentEdit(start, end int, text string) {
	x.t.Helper()
	snap := x.doc.Buf.Snapshot()
	cs, err := change.New(snap.Text().Len(), change.Replace{Start: start, End: end, Text: text})
	if err != nil {
		x.t.Fatal(err)
	}
	if _, err := x.doc.Buf.Apply(buffer.Tx{Actor: Agent, Base: snap.Rev(), Changes: cs}); err != nil {
		x.t.Fatal(err)
	}
	x.frame()
}

func TestFoldToggleAndNumbers(t *testing.T) {
	x := newSticky(t, stickySrc())
	x.goTo(x.ed.text.LineStart(lnF + 3))
	x.frame()
	if !x.ed.Fold() {
		t.Fatal("Fold did nothing")
	}
	c := x.frame()
	if got := x.ed.Folded(lnF); got != endF-lnF {
		t.Fatalf("Folded(F) = %d, want %d", got, endF-lnF)
	}
	if l := x.lineOf(); l != lnF {
		t.Fatalf("caret on line %d after fold from inside, want the head %d", l, lnF)
	}
	if x.ed.sel.Main().Head != x.ed.text.LineEnd(lnF) {
		t.Fatalf("caret at %d, want the head's end %d", x.ed.sel.Main().Head, x.ed.text.LineEnd(lnF))
	}
	ns := numbers(x, c)
	for k := 1; k < len(ns); k++ {
		if ns[k-1] == lnF+1 && ns[k] != endF+2 {
			t.Fatalf("after head %d the gutter says %d, want %d (numbers %v)", lnF+1, ns[k], endF+2, ns)
		}
		if ns[k] > lnF+1 && ns[k] <= endF+1 {
			t.Fatalf("hidden line %d numbered: %v", ns[k], ns)
		}
	}
	if !paintedText(c, foldTail(endF-lnF)) {
		t.Fatalf("no %q after the head", foldTail(endF-lnF))
	}
	if !x.ed.Unfold() || x.ed.Folded(lnF) != 0 {
		t.Fatal("Unfold did not open F")
	}
}

func TestFoldGutterClick(t *testing.T) {
	x := newSticky(t, stickySrc())
	x.frame()
	at := port.Point{X: x.ed.foldColX() + x.ed.foldColW()/2, Y: x.ed.lineTop(lnF) + 5}
	x.ed.Event(x.host, port.PointerEvent{Kind: port.PointerPress, Pos: at, Clicks: 1})
	x.release()
	x.frame()
	if x.ed.Folded(lnF) == 0 {
		t.Fatal("click on the caret did not fold F")
	}
	at.Y = x.ed.lineTop(lnF) + 5
	x.ed.Event(x.host, port.PointerEvent{Kind: port.PointerPress, Pos: at, Clicks: 1})
	x.release()
	x.frame()
	if x.ed.Folded(lnF) != 0 {
		t.Fatal("second click did not open F")
	}
	// a line that is no head: the press is the gutter's as before
	at.Y = x.ed.lineTop(lnF+2) + 5
	x.ed.Event(x.host, port.PointerEvent{Kind: port.PointerPress, Pos: at, Clicks: 1})
	x.release()
	if x.lineOf() != lnF+2 {
		t.Fatalf("press beside a body line put the caret on %d", x.lineOf())
	}
}

func TestFoldAllUpDown(t *testing.T) {
	for _, wrap := range []bool{false} {
		t.Run(fmt.Sprint("wrap=", wrap), func(t *testing.T) {
			x := newSticky(t, stickySrc())
			x.ed.Wrap = wrap
			x.frame()
			if !x.ed.FoldAll() {
				t.Fatal("FoldAll did nothing")
			}
			x.frame()
			for _, h := range []int{lnF, lnT, lnM} {
				if x.ed.Folded(h) == 0 {
					t.Fatalf("head %d not folded", h)
				}
			}
			x.goTo(x.ed.text.LineStart(lnF))
			x.frame()
			want := []int{endF + 1, lnT, endT + 1, lnM}
			for _, w := range want {
				x.key(port.KeyDown, 0)
				x.frame()
				if x.lineOf() != w {
					t.Fatalf("down landed on %d, want %d", x.lineOf(), w)
				}
				x.wantNoHiddenEnds()
			}
			// down from the last head: over its fold to the text's last line
			x.key(port.KeyDown, 0)
			x.frame()
			x.wantNoHiddenEnds()
			if x.lineOf() != endM+1 {
				t.Fatalf("down from M landed on %d, want %d", x.lineOf(), endM+1)
			}
			for _, w := range []int{lnM, endT + 1, lnT, endF + 1, lnF} {
				x.key(port.KeyUp, 0)
				x.frame()
				if x.lineOf() != w {
					t.Fatalf("up landed on %d, want %d", x.lineOf(), w)
				}
			}
			// shift-down from F's head over the fold: a selection spanning it
			x.key(port.KeyDown, port.ModShift)
			x.frame()
			x.wantNoHiddenEnds()
			if x.ed.Folded(lnF) == 0 {
				t.Fatal("selecting over a fold opened it")
			}
			if !x.ed.UnfoldAll() {
				t.Fatal("UnfoldAll did nothing")
			}
			for _, h := range []int{lnF, lnT, lnM} {
				if x.ed.Folded(h) != 0 {
					t.Fatalf("head %d still folded", h)
				}
			}
		})
	}
}

// Rule 1: anything that puts a caret inside opens the fold.
func TestFoldOpensWhereCaretLands(t *testing.T) {
	inside := func(x *harness) int { return x.ed.text.LineStart(lnF+5) + 2 }
	cases := map[string]func(x *harness){
		"set selection (find, go to line, a jump)": func(x *harness) { x.goTo(inside(x)) },
		"selection end only": func(x *harness) {
			x.setSel(0, selection.Range{Anchor: x.ed.text.LineStart(1), Head: inside(x)})
		},
		"second cursor": func(x *harness) {
			x.setSel(0, selection.Caret(0), selection.Caret(inside(x)))
		},
		"right from the head's end": func(x *harness) {
			x.goTo(x.ed.text.LineEnd(lnF))
			x.key(port.KeyRight, 0)
		},
		"left from the line after": func(x *harness) {
			x.goTo(x.ed.text.LineStart(endF + 1))
			x.key(port.KeyLeft, 0)
		},
	}
	for name, put := range cases {
		t.Run(name, func(t *testing.T) {
			x := newSticky(t, stickySrc())
			x.ed.FoldAll()
			x.frame()
			put(x)
			x.frame()
			x.wantNoHiddenEnds()
			if x.ed.Folded(lnF) != 0 {
				t.Fatal("F still folded")
			}
		})
	}
}

func TestFoldUndoLandsInside(t *testing.T) {
	x := newSticky(t, stickySrc())
	x.goTo(x.ed.text.LineStart(lnF + 4))
	x.typ("zz")
	x.pause(time.Minute)
	x.goTo(0)
	x.frame()
	x.ed.FoldAll()
	x.frame()
	x.do("edit.undo")
	x.frame()
	x.wantNoHiddenEnds()
	if x.ed.Folded(lnF) != 0 {
		t.Fatal("undo inside F left it folded")
	}
	x.ed.FoldAll()
	x.frame()
	x.goTo(0)
	x.do("edit.redo")
	x.frame()
	x.wantNoHiddenEnds()
}

// Rule 3: an agent's change inside opens the fold; above it the fold
// moves with its lines; across the head it opens.
func TestFoldAgentEdits(t *testing.T) {
	t.Run("inside", func(t *testing.T) {
		x := newSticky(t, stickySrc())
		x.ed.FoldAll()
		x.frame()
		o := x.ed.text.LineStart(lnF + 5)
		x.agentEdit(o, o, "x")
		if x.ed.Folded(lnF) != 0 {
			t.Fatal("agent edit inside F left it folded")
		}
		if x.ed.Folded(lnT) == 0 {
			t.Fatal("agent edit inside F opened T")
		}
	})
	t.Run("above", func(t *testing.T) {
		x := newSticky(t, stickySrc())
		x.ed.FoldAll()
		x.frame()
		x.agentEdit(0, 0, "// one\n// two\n")
		if x.ed.Folded(lnF+2) != endF-lnF {
			t.Fatalf("F moved down 2: Folded(%d) = %d", lnF+2, x.ed.Folded(lnF+2))
		}
		c := x.frame()
		if !paintedText(c, foldTail(endF-lnF)) {
			t.Fatal("tail gone after an edit above")
		}
	})
	t.Run("straddling the head", func(t *testing.T) {
		x := newSticky(t, stickySrc())
		x.ed.FoldAll()
		x.frame()
		x.agentEdit(x.ed.text.LineStart(lnF-1), x.ed.text.LineStart(lnF+2), "func F(a int) int {\n")
		if x.ed.Folded(lnF-1) != 0 || x.ed.Folded(lnF) != 0 {
			t.Fatal("an edit across F's head left a fold")
		}
		x.wantNoHiddenEnds()
	})
	t.Run("whole text", func(t *testing.T) {
		x := newSticky(t, stickySrc())
		x.ed.FoldAll()
		x.frame()
		agentRewrites(t, x, strings.ReplaceAll(stickySrc(), "\t", "  ")) // every body line changes
		x.wantNoHiddenEnds()
		for i := range x.ed.text.LineCount() {
			if x.ed.hiddenTo(i) >= 0 {
				t.Fatalf("line %d hidden after a rewrite", i)
			}
		}
	})
}

// Rule 2: a selection over a fold deletes the hidden lines; undo brings
// them back, shown.
func TestFoldDeleteSpanningThenUndo(t *testing.T) {
	x := newSticky(t, stickySrc())
	src := x.text()
	x.ed.FoldAll()
	x.frame()
	x.setSel(0, selection.Range{Anchor: x.ed.text.LineStart(lnF), Head: x.ed.text.LineStart(endF + 1)})
	x.frame()
	if x.ed.Folded(lnF) == 0 {
		t.Fatal("a selection over F opened it")
	}
	x.key(port.KeyBackspace, 0)
	x.frame()
	if strings.Contains(x.text(), "fmt.Println(a, 3)") {
		t.Fatal("hidden lines not deleted")
	}
	x.wantNoHiddenEnds()
	x.do("edit.undo")
	x.frame()
	x.wantText(src)
	x.wantNoHiddenEnds()
}

// The person typing on the head's own line keeps the fold; enter there
// opens it; a head that no longer parses still shows and opens.
func TestFoldHeadEdits(t *testing.T) {
	x := newSticky(t, stickySrc())
	x.ed.FoldAll()
	x.frame()
	x.goTo(x.ed.text.LineStart(lnF) + len("func F"))
	x.typ("oo")
	c := x.frame()
	if x.ed.Folded(lnF) != endF-lnF {
		t.Fatal("typing on the head opened F")
	}
	if !paintedText(c, foldTail(endF-lnF)) {
		t.Fatal("no tail after typing on the head")
	}
	// break the head: F no longer parses, the fold stays and can open
	x.goTo(x.ed.text.LineStart(lnF))
	x.typ("((")
	c = x.frame()
	if x.ed.Folded(lnF) == 0 {
		t.Fatal("a head that does not parse lost its fold")
	}
	if !paintedText(c, foldTail(endF-lnF)) {
		t.Fatal("no tail on a head that does not parse")
	}
	at := port.Point{X: x.ed.foldColX() + x.ed.foldColW()/2, Y: x.ed.lineTop(lnF) + 5}
	x.ed.Event(x.host, port.PointerEvent{Kind: port.PointerPress, Pos: at, Clicks: 1})
	x.release()
	x.frame()
	if x.ed.Folded(lnF) != 0 {
		t.Fatal("the caret on an unparsed folded head did not open it")
	}
	x.do("edit.undo")
	x.frame()
	x.ed.FoldAll()
	x.frame()
	x.goTo(x.ed.text.LineEnd(lnF))
	x.key(port.KeyEnter, 0)
	x.frame()
	x.wantNoHiddenEnds()
	if x.ed.Folded(lnF) != 0 || x.ed.Folded(lnF+1) != 0 {
		t.Fatal("enter at a head's end left a fold")
	}
}

// Rule 5: a fold over the view's top moves the anchor to the head.
func TestFoldAnchorToHead(t *testing.T) {
	x := newSticky(t, stickySrc())
	x.top(lnF+10, 0)
	x.goTo(x.ed.text.LineStart(lnF + 12))
	x.frame()
	x.ed.Fold()
	x.frame()
	if l, _ := x.ed.heights().RowAt(x.ed.scrollYU()); l != lnF {
		t.Fatalf("top row on line %d after folding, want the head %d", l, lnF)
	}
}

// No folds where R116 gives none.
func TestFoldOnlyGoFileTab(t *testing.T) {
	x := newHarness(t, stickySrc())
	x.doc.Path = "p.go"
	x.frame()
	if x.ed.foldOK() || x.ed.FoldAll() {
		t.Fatal("folds in an editor that is no file tab")
	}
	y := newSticky(t, stickySrc())
	y.doc.Path = "p.txt"
	y.frame()
	if y.ed.foldOK() || y.ed.FoldAll() || y.ed.foldColW() != 0 {
		t.Fatal("folds in a file that is not Go")
	}
}

// Frame cost: a fold's hidden lines are never walked. 200,000 lines, Fold
// All: a frame costs about what one without folds does.
func TestFoldBigFileFrameCost(t *testing.T) {
	if testing.Short() {
		t.Skip("big file")
	}
	var b strings.Builder
	b.WriteString("package p\n\n")
	for f := 0; b.Len() < 1 || strings.Count(b.String(), "\n") < 200_000; f++ {
		fmt.Fprintf(&b, "func F%d() {\n", f)
		for i := range 400 {
			fmt.Fprintf(&b, "\tx := %d\n", i)
		}
		b.WriteString("}\n\n")
	}
	x := newSticky(t, b.String())
	x.ed.Decor = func(_ *buffer.Snapshot, from, to int) []decor.Span { return nil }
	const n = 20
	per := func() time.Duration {
		t0 := time.Now()
		for range n {
			x.ed.gen++ // as if a row moved: the frame settles again
			x.frame()
		}
		return time.Since(t0) / n
	}
	x.frame()
	open := per()
	t0 := time.Now()
	x.ed.FoldAll()
	foldAll := time.Since(t0)
	x.frame()
	folded := per()
	lines := x.ed.text.LineCount()
	t.Logf("%d lines: frame open %v, folded %v; FoldAll %v", lines, open, folded, foldAll)
	if folded > 4*open+2*time.Millisecond {
		t.Fatalf("frame with every fold closed %v, open %v", folded, open)
	}
}

// SeenAsIs: a range over a fold was not seen as it is.
func TestFoldNotSeen(t *testing.T) {
	x := newSticky(t, stickySrc())
	x.ed.Fold()
	x.goTo(x.ed.text.LineStart(lnF))
	x.ed.Fold()
	x.frame()
	from, to := x.ed.text.LineStart(lnF), x.ed.text.LineEnd(endF+1)
	if x.ed.SeenAsIs(from, to, false) {
		t.Fatal("a range over a fold counts as seen")
	}
	if !x.ed.SeenAsIs(from, x.ed.text.LineEnd(lnF), false) {
		t.Fatal("the folded head alone does not count as seen")
	}
}

// Rule 1 for a place shown without the caret (a find hit, RevealOffset),
// and for a jump (go to line, definition, back, a comment).
func TestFoldRevealAndJumpOpen(t *testing.T) {
	x := newSticky(t, stickySrc())
	x.ed.FoldAll()
	x.frame()
	x.ed.RevealOffset(x.host, x.ed.text.LineStart(lnT+4))
	x.frame()
	if x.ed.Folded(lnT) != 0 {
		t.Fatal("a revealed place inside T left it folded")
	}
	o := x.ed.text.LineStart(lnM + 7)
	x.ed.Jump(x.host, o, o+3)
	x.frame()
	x.wantNoHiddenEnds()
	if x.ed.Folded(lnM) != 0 {
		t.Fatal("a jump inside M left it folded")
	}
	if l, _ := x.ed.heights().RowAt(x.ed.scrollYU()); l > lnM+7 {
		t.Fatalf("jump target line %d not in view (top %d)", lnM+7, l)
	}
}

// The comment button on a folded head comments on the head line, and
// leaves the fold as it is.
func TestFoldCommentButtonOnHead(t *testing.T) {
	x := newSticky(t, stickySrc())
	var got []string
	x.ed.OnComment = func(_ port.Host, _ TextView, from, to int) { got = append(got, fmt.Sprint(from, "-", to)) }
	x.ed.FoldAll()
	x.frame()
	p := port.Point{X: x.ed.commentW() * 0.75, Y: x.ed.lineTop(lnF) + 5}
	x.ed.Event(x.host, port.PointerEvent{Kind: port.PointerMove, Pos: p})
	x.frame()
	x.ed.Event(x.host, port.PointerEvent{Kind: port.PointerPress, Pos: p, Clicks: 1})
	x.ed.Event(x.host, port.PointerEvent{Kind: port.PointerRelease, Pos: p})
	x.frame()
	ls, le := x.ed.text.LineStart(lnF), x.ed.text.LineEnd(lnF)
	if len(got) != 1 || got[0] != fmt.Sprint(ls, "-", le) && got[0] != fmt.Sprint(ls, "-", le+1) {
		t.Fatalf("comment on %v, want the head line [%d, %d]", got, ls, le)
	}
	if x.ed.Folded(lnF) == 0 {
		t.Fatal("the comment button opened the fold")
	}
}

// Folds and soft wrap do not mix: with wrap on nothing folds and no caret
// shows; turning wrap on opens every fold.
func TestFoldWrapOpensAll(t *testing.T) {
	x := newSticky(t, stickySrc())
	gw := x.ed.gutterW()
	x.ed.FoldAll()
	x.frame()
	if x.ed.Folded(lnF) == 0 {
		t.Fatal("premise: F not folded")
	}
	x.ed.Wrap = true
	c := x.frame()
	for _, h := range []int{lnF, lnT, lnM} {
		if x.ed.Folded(h) != 0 {
			t.Fatalf("head %d still folded with wrap on", h)
		}
	}
	if x.ed.FoldAll() || x.ed.Fold() {
		t.Fatal("folded with wrap on")
	}
	if x.ed.gutterW() != gw {
		t.Fatalf("gutter %v with wrap on, %v off", x.ed.gutterW(), gw)
	}
	_ = c
	at := port.Point{X: x.ed.foldColX() + x.ed.foldColW()/2, Y: x.ed.lineTop(lnF) + 5}
	if x.ed.foldCaretAt(at) {
		t.Fatal("a caret with wrap on")
	}
}
