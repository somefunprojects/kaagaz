package view

import (
	"math/rand/v2"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
)

// walkRig is one wrapped list over a long-lined document of n lines, its
// window and frame size settable.
type walkRig struct {
	t     *testing.T
	l     *List
	doc   *Document
	win   Window
	size  port.Point
	scale float32
	lines int
}

func newWalkRig(t *testing.T, n int, win Window, windowed bool) *walkRig {
	r := &walkRig{t: t, win: win, size: port.Point{X: 400, Y: 200}, scale: 1, lines: n}
	long := strings.Repeat("word ", 40)
	r.doc = NewDocument(strings.Repeat(long+"\n", n), buffer.Options{})
	t.Cleanup(r.doc.Close)
	ti := &TextItem{Doc: r.doc}
	if windowed {
		ti.Window = func(*buffer.Snapshot) (Window, bool) { return r.win, true }
	}
	items := []Item{
		{ID: 1, Kind: TextWindow, EstLines: n, Text: ti},
		{ID: 2, Kind: TextWindow, EstLines: 1, Text: &TextItem{Doc: NewDocument("tail\n", buffer.Options{})}},
	}
	r.l = NewList(&lazyPerfSource{items: items}, port.FontSpec{Size: 13})
	r.l.Wrap = true
	return r
}

func (r *walkRig) frame() {
	now := time.Date(2026, 11, 27, 12, 0, 0, 0, time.UTC)
	r.l.Frame(&nopHost{}, port.FrameInfo{Now: now, Size: r.size, Scale: r.scale}, &recCanvas{}, fakeShaper{W: 8})
}

func (r *walkRig) settle(what string) {
	r.t.Helper()
	r.frame()
	for n := 0; r.l.LaneSettling(); n++ {
		if n > 400 {
			r.t.Fatalf("%s: still settling after %d frames", what, n)
		}
		r.frame()
	}
}

// check: the settled height is the height with every line laid out.
func (r *walkRig) check(what string) {
	r.t.Helper()
	got := r.l.heights.prefix(1)
	ed := r.l.EditorOf(1)
	for i := range ed.text.LineCount() {
		ed.ln(i)
	}
	r.frame()
	if want := r.l.heights.prefix(1); got != want {
		r.t.Fatalf("%s: settled height %v, laid out %v", what, got.Px(), want.Px())
	}
}

// edit inserts a long line before line i.
func (r *walkRig) edit(i int) {
	s := r.doc.Buf.Snapshot()
	tx := s.Text()
	off := tx.LineStart(min(i, tx.LineCount()-1))
	cs, err := change.New(tx.Len(), change.Replace{Start: off, End: off, Text: strings.Repeat("more ", 50) + "\n"})
	if err != nil {
		r.t.Fatal(err)
	}
	if _, err := r.doc.Buf.Apply(buffer.Tx{Actor: Agent, Base: s.Rev(), Changes: cs}); err != nil {
		r.t.Fatal(err)
	}
}

// An edit every frame for 1000 frames while the walk runs: the walk still
// comes to every line, and the heights to the laid-out ones.
func TestWrapWalkEditEveryFrame(t *testing.T) {
	r := newWalkRig(t, 600, Window{}, false)
	rng := rand.New(rand.NewPCG(1, 2))
	r.frame()
	for range 1000 {
		r.edit(rng.IntN(r.doc.Buf.Snapshot().Text().LineCount()))
		r.frame()
	}
	r.settle("after 1000 edits")
	r.check("after 1000 edits")
}

// The window zoomed in, out and in again (and moved meanwhile), with edits
// between: no line the walk skipped is dropped.
func TestWrapWalkWindowInOutIn(t *testing.T) {
	r := newWalkRig(t, 300, Window{First: 150, Last: 170}, true)
	r.frame()
	for k, w := range []Window{{First: 0, Last: 299}, {First: 150, Last: 170}, {First: 0, Last: 299}, {First: 280, Last: 299}, {First: 0, Last: 299}} {
		r.win = w
		r.l.Rewindow()
		r.frame()
		if k%2 == 1 {
			r.edit(10 * k)
		}
	}
	r.settle("in out in")
	r.check("in out in")
}

// Font zoom in, out, in (the row height and width change) mid-walk.
func TestWrapWalkScaleInOutIn(t *testing.T) {
	r := newWalkRig(t, 400, Window{}, false)
	r.frame()
	for _, s := range []float32{2, 1, 2} {
		r.scale = s
		r.frame()
		r.frame()
	}
	r.settle("scale in out in")
	r.check("scale in out in")
}

// A resize to one column and back, mid-walk.
func TestWrapWalkOneColumn(t *testing.T) {
	r := newWalkRig(t, 200, Window{}, false)
	r.frame()
	r.size.X = 8
	r.frame()
	r.frame()
	r.size.X = 400
	r.frame()
	r.settle("back from one column")
	r.check("back from one column")
	r.size.X = 8
	r.settle("one column")
	r.check("one column")
}

func TestRangesAddSub(t *testing.T) {
	var rs [][2]int
	for _, i := range []int{5, 3, 4, 9, 7, 8, 6, 0} {
		rs = rangesAdd(rs, i)
	}
	if len(rs) != 2 || rs[0] != [2]int{0, 0} || rs[1] != [2]int{3, 9} {
		t.Fatalf("add: %v", rs)
	}
	rs = rangesMinus(rs, [][2]int{{5, 6}})
	if len(rs) != 3 || rs[1] != [2]int{3, 4} || rs[2] != [2]int{7, 9} {
		t.Fatalf("sub: %v", rs)
	}
	w := wrapWalk{got: rs}
	if n := w.left(0, 10); n != 11-1-2-3 {
		t.Fatalf("left: %d", n)
	}
}

func TestRangesMinusOverlapping(t *testing.T) {
	rs := [][2]int{{0, 9}, {12, 20}, {30, 40}}
	got := rangesMinus(rs, [][2]int{{2, 3}, {3, 3}, {9, 13}, {15, 15}, {25, 31}, {40, 50}})
	want := [][2]int{{0, 1}, {4, 8}, {14, 14}, {16, 20}, {32, 39}}
	if len(got) != len(want) {
		t.Fatalf("%v, want %v", got, want)
	}
	for i := range got {
		if got[i] != want[i] {
			t.Fatalf("%v, want %v", got, want)
		}
	}
}

// More fragments than listWrapRanges inside the window itself, from edits
// in one transaction: the cap forgets some, the walk still finishes.
func TestWrapWalkCapInsideWindow(t *testing.T) {
	r := newWalkRig(t, 8000, Window{}, false)
	r.settle("first")
	var at []int
	for k := 1; k <= 3*listWrapRanges; k++ {
		at = append(at, 40*k)
	}
	fis7InPlace(t, r.doc, at, "W")
	r.settle("after the edits")
	r.check("after the edits")
}

// The range the walk is filling (the one at the screen) survives an edit
// that splits it in a frame whose budget is spent, with the cap full.
func TestWrapWalkCapKeepsTheRangeAtTheScreen(t *testing.T) {
	r := newWalkRig(t, 10000, Window{First: 3000, Last: 9599}, true)
	r.settle("first window")
	var at []int
	for k := 1; k <= 64; k++ {
		at = append(at, 3000+100*k)
	}
	fis7InPlace(t, r.doc, at, "W")
	r.win = Window{First: 0, Last: 9999}
	r.l.Rewindow()
	r.frame()
	le := r.l.eds[1]
	wk := &le.wrap
	var fill [2]int
	for _, g := range wk.got {
		if g[0] <= wk.anchor && wk.anchor <= g[1] {
			fill = g
		}
	}
	if fill[1]-fill[0] < 20 || len(wk.got) < listWrapRanges {
		t.Fatalf("setup: anchor %d, ranges %v", wk.anchor, wk.got)
	}
	mid := (fill[0] + fill[1]) / 2
	fis7InPlace(t, r.doc, []int{mid}, "Z")
	r.l.measureWraps(0)
	for i := fill[0]; i <= fill[1]; i++ {
		if i != mid && !fis8In(wk.got, i) {
			t.Fatalf("filling %v at the screen, split at %d with no budget: line %d forgotten (%v)", fill, mid, i, wk.got)
		}
	}
	r.settle("after")
	r.check("after")
}

// The budget spent by another editor nearer the screen: the walk of the
// one below it does not run this frame, and an edit splitting the range
// it was filling (the cap full) forgets none of that range.
func TestWrapWalkCapKeepsTheRangeWhenAnotherEditorSpendsTheBudget(t *testing.T) {
	long := strings.Repeat("word ", 40)
	near := NewDocument(strings.Repeat(long+"\n", 4000), buffer.Options{})
	far := NewDocument(strings.Repeat(long+"\n", 10000), buffer.Options{})
	t.Cleanup(near.Close)
	t.Cleanup(far.Close)
	items := []Item{
		{ID: 1, Kind: TextWindow, EstLines: 4000, Text: &TextItem{Doc: near}},
		{ID: 2, Kind: TextWindow, EstLines: 10000, Text: &TextItem{Doc: far}},
	}
	l := NewList(&lazyPerfSource{items: items}, port.FontSpec{Size: 13})
	l.Wrap = true
	now := time.Date(2026, 11, 27, 12, 0, 0, 0, time.UTC)
	size := port.Point{X: 400, Y: 200}
	frame := func() {
		l.Frame(&nopHost{}, port.FrameInfo{Now: now, Size: size, Scale: 1}, &recCanvas{}, fakeShaper{W: 8})
	}
	// the far item first at the screen: its walk lays out lines there
	l.ScrollToItem(2)
	frame()
	frame()
	le := l.eds[2]
	if le == nil {
		t.Fatal("setup: no editor for the far item")
	}
	wk := &le.wrap
	var at []int // fill the cap with ranges away from the screen
	for k := 1; k <= 2*listWrapRanges; k++ {
		at = append(at, 5000+30*k)
	}
	// the ranges there: lay those lines out by hand into got
	for i := 5000; i < 5000+30*(2*listWrapRanges+1); i++ {
		le.ed.ln(i)
		wk.got = rangesAdd(wk.got, i)
	}
	wk.keep(le.ed)
	fis7InPlace(t, far, at, "W")
	frame()
	var fill [2]int
	for _, g := range wk.got {
		if g[0] <= wk.anchor && wk.anchor <= g[1] {
			fill = g
		}
	}
	if fill[1]-fill[0] < 20 || len(wk.got) < listWrapRanges {
		t.Fatalf("setup: anchor %d, %d ranges, filling %v", wk.anchor, len(wk.got), fill)
	}
	// now the near item at the screen, with work left: it spends the budget
	l.ScrollToItem(1)
	frame()
	if l.eds[1] == nil || l.eds[1].wrap.left(walkWindow(l.eds[1].ed)) == 0 {
		t.Fatal("setup: the near item has no work left to spend the budget")
	}
	mid := (fill[0] + fill[1]) / 2
	fis7InPlace(t, far, []int{mid}, "Z")
	nl := l.eds[1].wrap.left(walkWindow(l.eds[1].ed))
	frame()
	if l.eds[2] != le {
		t.Fatal("setup: the far item's editor was not kept")
	}
	if spent := nl - l.eds[1].wrap.left(walkWindow(l.eds[1].ed)); spent != listWrapLines {
		t.Fatalf("setup: the near editor laid out %d lines, want the whole budget %d", spent, listWrapLines)
	}
	for i := fill[0]; i <= fill[1]; i++ {
		if i != mid && !fis8In(wk.got, i) {
			t.Fatalf("filling %v, split at %d while another editor spent the budget: line %d forgotten (%v)", fill, mid, i, wk.got[:min(8, len(wk.got))])
		}
	}
}
