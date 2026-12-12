package view

import (
	"fmt"
	"math/rand"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/view/composite"
)

// listSrc is a composite source made by hand.
type listSrc struct{ snap *listSnap }

type listSnap struct{ items []Item }

func (s *listSrc) Snapshot() SourceSnapshot { return s.snap }
func (s *listSnap) Len() int                { return len(s.items) }
func (s *listSnap) Item(i int) Item         { return s.items[i] }

func headItem(id ItemID, kind HeadKind, cells ...HeadCell) Item {
	return Item{ID: id, Kind: Header, Head: &HeadRow{Kind: kind, Cells: cells}}
}

// excerptOf makes a text item showing the lines around [a, b) of doc.
func excerptOf(t testing.TB, id ItemID, doc *Document, a, b int, removed ...string) (Item, *composite.Excerpt) {
	t.Helper()
	x, err := composite.NewExcerpt(doc.Buf, doc.Buf.Snapshot(), [][2]int{{a, b}}, 1, 1)
	if err != nil {
		t.Fatal(err)
	}
	win := func(snap *buffer.Snapshot) (Window, bool) {
		f, l, ok := x.Lines(snap)
		if !ok {
			return Window{}, false
		}
		w := Window{First: f, Last: l}
		if len(removed) > 0 {
			fs, _ := x.Focuses(snap)
			w.Blocks = []RowBlock{{Key: 1, Line: snap.Text().OffsetToPoint(fs[0].Start).Line, Lines: removed, BaseLine: 40}}
		}
		return w, true
	}
	return Item{ID: id, Kind: TextWindow, EstLines: 3, Text: &TextItem{Doc: doc, Window: win, OwnEdit: x.OwnEdit}}, x
}

type listHarness struct {
	t   testing.TB
	l   *List
	src *listSrc
	h   *nopHost
	now time.Time
	W   float32
	H   float32
}

func newListHarness(t testing.TB, items ...Item) *listHarness {
	src := &listSrc{snap: &listSnap{items: items}}
	l := NewList(src, port.FontSpec{Family: "mono", Size: 12})
	x := &listHarness{t: t, l: l, src: src, h: &nopHost{}, now: time.Unix(1000, 0), W: 600, H: 400}
	t.Cleanup(l.Close)
	l.Event(x.h, port.FocusEvent{Focused: true})
	x.frame()
	return x
}

func (x *listHarness) frame() *recCanvas {
	c := &recCanvas{}
	for i := 0; i < 4; i++ {
		x.h.invalidations = 0
		c = &recCanvas{}
		x.l.Frame(x.h, port.FrameInfo{Now: x.now, Size: port.Point{X: x.W, Y: x.H}, Scale: 1}, c, fakeShaper{W: 8})
		if c.depth != 0 {
			x.t.Fatalf("frame left %d clips or transforms open", c.depth)
		}
		if x.h.invalidations == 0 {
			break
		}
	}
	return c
}

func (x *listHarness) key(k port.Key, m port.Mods) {
	x.l.Event(x.h, port.Stroke{Key: k, Mods: m})
	x.frame()
}

func (x *listHarness) typ(s string) {
	ti := x.l.TextInput()
	a, b := ti.Selection()
	ti.ReplaceText(a, b, s)
	x.frame()
}

func lines(n int, word string) string {
	var b strings.Builder
	for i := 1; i <= n; i++ {
		fmt.Fprintf(&b, "%s %d\n", word, i)
	}
	return b.String()
}

// offOfLine is the byte offset of the start of the 1-based line n.
func offOfLine(doc *Document, n int) int { return doc.Buf.Snapshot().Text().LineStart(n - 1) }

func twoFileList(t testing.TB) (*listHarness, *Document, *Document) {
	a := NewDocument(lines(40, "alpha"), buffer.Options{})
	b := NewDocument(lines(40, "beta"), buffer.Options{})
	ia, _ := excerptOf(t, 11, a, offOfLine(a, 10), offOfLine(a, 12), "old ten", "old eleven")
	ib, _ := excerptOf(t, 21, b, offOfLine(b, 5), offOfLine(b, 6))
	x := newListHarness(t,
		headItem(1, HeadLane, HeadCell{Role: CellTitle, Text: "Logic"}),
		headItem(10, HeadFile, HeadCell{Role: CellPath, Text: "a.go"}),
		headItem(12, HeadItem, HeadCell{Role: CellMark, Mark: MarkOpen, Action: "mark"}, HeadCell{Role: CellPlace, Text: "func A"}, HeadCell{Role: CellReason, Text: "new code"}),
		ia,
		headItem(20, HeadFile, HeadCell{Role: CellPath, Text: "b.go"}),
		ib,
	)
	return x, a, b
}

func TestListShowsHeadersExcerptsAndRemovedRows(t *testing.T) {
	x, _, _ := twoFileList(t)
	got := strings.Join(x.l.Dump(), "\n")
	want := strings.Join([]string{
		"lane: Logic",
		"file: a.go",
		"item: (open) func A [new code]",
		"    9\talpha 9",
		"  − \told ten",
		"  − \told eleven",
		"    10\talpha 10",
		"    11\talpha 11",
		"    12\talpha 12",
		"file: b.go",
		"    4\tbeta 4",
		"    5\tbeta 5",
		"    6\tbeta 6",
	}, "\n")
	if got != want {
		t.Fatalf("the list shows\n%s\nwant\n%s", got, want)
	}
}

// Typing in an excerpt is typing in the file (I14), stays in the window
// (R1), and cannot leave it (I12).
func TestListEditsTheRealBufferInsideTheWindowOnly(t *testing.T) {
	x, a, _ := twoFileList(t)
	x.l.FocusItem(x.h, 11)
	ed := x.l.EditorOf(11)
	ed.SelectRange(x.h, offOfLine(a, 10), offOfLine(a, 10))
	x.frame()
	x.typ("NEW ")
	if got := a.Buf.Snapshot().Text().Line(9).String(); got != "NEW alpha 10" {
		t.Fatalf("line 10 of the file is %q", got)
	}
	x.key(port.KeyEnter, 0) // an own newline: the window grows by the line
	d := strings.Join(x.l.Dump(), "\n")
	if !strings.Contains(d, "    13\talpha 12") || strings.Contains(d, "alpha 13") {
		t.Fatalf("after an own newline the window should end with the old last line:\n%s", d)
	}
	// backspace at the window's first byte, delete at its last: no-ops
	before := a.Buf.Snapshot().Text().String()
	s0, eT := ed.bounds()
	ed.SelectRange(x.h, s0, s0)
	x.key(port.KeyBackspace, 0)
	ed.SelectRange(x.h, eT, eT)
	x.key(port.KeyDelete, 0)
	if got := a.Buf.Snapshot().Text().String(); got != before {
		t.Fatal("an edit at the window's edge changed text outside it")
	}
	// a caret can never be put outside
	ed.SelectRange(x.h, 0, 0)
	if h := ed.Selections().Main().Head; h != s0 {
		t.Fatalf("caret at %d, outside the window that starts at %d", h, s0)
	}
}

// B1: one coarse replacement by another writer over the excerpt and far
// beyond it must not make the window the whole replacement.
func TestListWindowStaysBoundedUnderACoarseWrite(t *testing.T) {
	x, a, _ := twoFileList(t)
	snap := a.Buf.Snapshot()
	cs, err := change.New(snap.Text().Len(), change.Replace{Start: offOfLine(a, 3), End: offOfLine(a, 38), Text: lines(5000, "rewritten")})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.Buf.Apply(buffer.Tx{Actor: Agent, Base: snap.Rev(), Changes: cs}); err != nil {
		t.Fatal(err)
	}
	x.frame()
	ed := x.l.EditorOf(11)
	ed.sync()
	if n := ed.win.Last - ed.win.First + 1; n > 3 {
		t.Fatalf("the window shows %d lines after a coarse write; its focus is gone and its context is 1+1", n)
	}
}

// I2': after random edits by three actors the window is never larger than
// its focus lines plus its context, and what the editor shows is exactly
// the line rule's range of the buffer.
func TestListWindowLineRuleUnderRandomEdits(t *testing.T) {
	rng := rand.New(rand.NewSource(7))
	doc := NewDocument(lines(60, "row"), buffer.Options{})
	it, ex := excerptOf(t, 5, doc, offOfLine(doc, 20), offOfLine(doc, 23))
	x := newListHarness(t, it)
	ed := x.l.EditorOf(5)
	for i := 0; i < 400; i++ {
		snap := doc.Buf.Snapshot()
		n := snap.Text().Len()
		a := rng.Intn(n + 1)
		b := min(n, a+rng.Intn(30))
		text := []string{"", "x", "y\n", "long\nlines\nhere\n"}[rng.Intn(4)]
		a, b = snapRune(snap, a), snapRune(snap, b)
		cs, err := change.New(n, change.Replace{Start: a, End: b, Text: text})
		if err != nil {
			continue
		}
		doc.Buf.Apply(buffer.Tx{Actor: buffer.ActorID(2 + rng.Intn(2)), Base: snap.Rev(), Changes: cs})
		if i%7 == 0 {
			x.l.FocusItem(x.h, 5)
			x.typ("k")
		}
		ed.sync()
		now := doc.Buf.Snapshot()
		f, l, ok := ex.Lines(now)
		if !ok {
			t.Fatal("the excerpt lost its markers")
		}
		if ed.win.First != f || ed.win.Last != l {
			t.Fatalf("step %d: the editor shows lines %d-%d, the line rule says %d-%d", i, ed.win.First, ed.win.Last, f, l)
		}
		fs, _ := ex.Focuses(now)
		before, after := ex.Context()
		focusLines := now.Text().OffsetToPoint(fs[0].End).Line - now.Text().OffsetToPoint(fs[0].Start).Line + 1
		if got := l - f + 1; got > focusLines+before+after {
			t.Fatalf("step %d: %d lines shown, focus %d + context %d+%d", i, got, focusLines, before, after)
		}
		s0, eT := ed.bounds()
		if h := ed.sel.Main().Head; h < s0 || h > eT {
			t.Fatalf("step %d: caret at %d outside [%d, %d]", i, h, s0, eT)
		}
	}
}

func snapRune(s *buffer.Snapshot, off int) int {
	t := s.Text().String()
	for off > 0 && off < len(t) && t[off]&0xC0 == 0x80 {
		off--
	}
	return off
}

func TestListCaretCrossesItemsAndOneItemHasTheCaret(t *testing.T) {
	x, a, b := twoFileList(t)
	x.l.FocusItem(x.h, 11)
	ed := x.l.EditorOf(11)
	ed.SelectRange(x.h, offOfLine(a, 12)+3, offOfLine(a, 12)+3)
	x.frame()
	x.key(port.KeyDown, 0)
	id, fe := x.l.Focused()
	if id != 21 {
		t.Fatalf("Down on the last row of an item should move to the next text item; focus is %d", id)
	}
	if h := fe.Selections().Main().Head; h != offOfLine(b, 4)+3 {
		t.Fatalf("the caret arrived at %d, want line 4 column 3 (%d)", h, offOfLine(b, 4)+3)
	}
	if ed.Focused() || !fe.Focused() {
		t.Fatal("exactly the item with the caret is focused")
	}
	x.key(port.KeyUp, 0)
	if id, _ := x.l.Focused(); id != 11 {
		t.Fatalf("Up on the first row should go back; focus is %d", id)
	}
}

// I10: an edit above the first visible row, in another item's file or in
// this one, does not move it.
func TestListScrollAnchorHoldsUnderEditsAbove(t *testing.T) {
	doc := NewDocument(lines(200, "row"), buffer.Options{})
	top, _ := excerptOf(t, 1, doc, offOfLine(doc, 10), offOfLine(doc, 30))
	low, _ := excerptOf(t, 2, doc, offOfLine(doc, 100), offOfLine(doc, 160))
	x := newListHarness(t, top, headItem(3, HeadFile, HeadCell{Role: CellPath, Text: "again"}), low)
	x.l.Event(x.h, port.ScrollEvent{Delta: port.Point{Y: 700}})
	x.frame()
	firstRow := func() string { return x.l.Dump()[0] }
	rowText := func(s string) string { return s[strings.IndexByte(s, '\t')+1:] }
	want := rowText(firstRow())
	if !strings.HasPrefix(want, "row 1") {
		t.Fatalf("after scrolling the first row is %q", firstRow())
	}
	y0 := x.l.vis[0].top
	snap := doc.Buf.Snapshot()
	cs, _ := change.New(snap.Text().Len(), change.Replace{Start: offOfLine(doc, 12), End: offOfLine(doc, 12), Text: lines(9, "added")})
	if _, err := doc.Buf.Apply(buffer.Tx{Actor: Agent, Base: snap.Rev(), Changes: cs}); err != nil {
		t.Fatal(err)
	}
	x.frame()
	if got := rowText(firstRow()); got != want || x.l.vis[0].top != y0 {
		t.Fatalf("an edit above moved the first visible row: %q at %v, was %q at %v", got, x.l.vis[0].top, want, y0)
	}
}

func TestListHeaderControlIsAPointerTarget(t *testing.T) {
	x, _, _ := twoFileList(t)
	var got []string
	x.l.OnAction = func(_ port.Host, id ItemID, action string) { got = append(got, fmt.Sprint(id, " ", action)) }
	p, ok := x.l.ActionPoint(12, "mark")
	if !ok {
		t.Fatal("the mark control has no pointer target")
	}
	x.l.Event(x.h, port.PointerEvent{Kind: port.PointerPress, Pos: p, Clicks: 1})
	x.l.Event(x.h, port.PointerEvent{Kind: port.PointerRelease, Pos: p})
	if len(got) != 1 || got[0] != "12 mark" {
		t.Fatalf("pressing the mark control reported %v", got)
	}
}

func TestListClickPutsTheCaretInThatItem(t *testing.T) {
	x, _, b := twoFileList(t)
	oy, ok := x.l.TextOrigin(21)
	if !ok {
		t.Fatal("item 21 is not in view")
	}
	ed := x.l.EditorOf(21)
	lh := ed.LineHeight()
	p := port.Point{X: ed.textLeft() + 8*2, Y: oy + lh*1.5} // second row, third cell
	x.l.Event(x.h, port.PointerEvent{Kind: port.PointerPress, Pos: p, Clicks: 1})
	x.l.Event(x.h, port.PointerEvent{Kind: port.PointerRelease, Pos: p})
	x.frame()
	if id, _ := x.l.Focused(); id != 21 {
		t.Fatalf("focus is %d", id)
	}
	if h := ed.Selections().Main().Head; h != offOfLine(b, 5)+2 {
		t.Fatalf("caret at %d, want %d", h, offOfLine(b, 5)+2)
	}
	x.typ("Z")
	if got := b.Buf.Snapshot().Text().Line(4).String(); got != "beZta 5" {
		t.Fatalf("typed into %q", got)
	}
}

// A drag held past the bottom (or top) of the List scrolls it on the
// frame's clock and the dragged range follows, inside the item the drag
// began in: the List's own autoscroll, since an embedded editor never
// scrolls itself.
func TestListDragAutoscroll(t *testing.T) {
	doc := NewDocument(lines(300, "row"), buffer.Options{})
	it, _ := excerptOf(t, 1, doc, offOfLine(doc, 2), offOfLine(doc, 280))
	x := newListHarness(t, headItem(9, HeadFile, HeadCell{Role: CellPath, Text: "long.go"}), it)
	oy, ok := x.l.TextOrigin(1)
	if !ok {
		t.Fatal("the excerpt is not in view")
	}
	ed := x.l.EditorOf(1)
	p := port.Point{X: ed.textLeft() + 1, Y: oy + ed.LineHeight()*2.5}
	x.l.Event(x.h, port.PointerEvent{Kind: port.PointerPress, Pos: p, Clicks: 1})
	x.l.Event(x.h, port.PointerEvent{Kind: port.PointerDrag, Pos: port.Point{X: p.X, Y: x.H + 40}})
	x.frame()
	head0 := ed.Selections().Main().Head
	top0 := x.l.Dump()[0]
	for i := 0; i < 30; i++ {
		x.now = x.now.Add(50 * time.Millisecond)
		x.frame()
	}
	if got := x.l.Dump()[0]; got == top0 {
		t.Fatalf("a drag held below the list did not scroll it: first row still %q", got)
	}
	head1 := ed.Selections().Main().Head
	if head1 <= head0 {
		t.Fatalf("the dragged range did not follow the scroll: head %d, was %d", head1, head0)
	}
	if a := ed.Selections().Main().Anchor; a != offOfLine(doc, 3) {
		t.Fatalf("the anchor of the drag moved to %d", a)
	}
	// back inside: it stops
	x.l.Event(x.h, port.PointerEvent{Kind: port.PointerDrag, Pos: port.Point{X: p.X, Y: x.H / 2}})
	x.frame()
	top1 := x.l.Dump()[0]
	x.now = x.now.Add(time.Second)
	x.frame()
	if got := x.l.Dump()[0]; got != top1 {
		t.Fatalf("the list kept scrolling with the pointer inside: %q, was %q", got, top1)
	}
	// held above the top: back up
	x.l.Event(x.h, port.PointerEvent{Kind: port.PointerDrag, Pos: port.Point{X: p.X, Y: -30}})
	x.frame()
	for i := 0; i < 10; i++ {
		x.now = x.now.Add(50 * time.Millisecond)
		x.frame()
	}
	if got := x.l.Dump()[0]; got == top1 {
		t.Fatal("a drag held above the list did not scroll it back")
	}
	x.l.Event(x.h, port.PointerEvent{Kind: port.PointerRelease, Pos: port.Point{X: p.X, Y: -30}})
	x.frame()
	top2 := x.l.Dump()[0]
	x.now = x.now.Add(time.Second)
	x.frame()
	if got := x.l.Dump()[0]; got != top2 {
		t.Fatal("the list scrolled after the release")
	}
}
