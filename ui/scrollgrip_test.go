package ui

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/internal/loadbudget"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/view"
	"github.com/somefunprojects/kaagaz/view/decor"
)

// The scrollbar you can grab, through the workspace (frame.go pressLane):
// a press in the file pane's lane zone is the scrollbar's before anything
// else a press does — find stays open, the caret stays, no aim is asked.
func TestFilePaneLaneScrollsAndTouchesNothingElse(t *testing.T) {
	var b strings.Builder
	for i := range 400 {
		fmt.Fprintf(&b, "line %d beta\n", i)
	}
	w, s := newFind(t, map[string]string{"a.go": b.String()})
	w.cur.ed.SelectRange(s.h, 3, 3)
	s.chord('f', 0)
	s.typ("beta")
	s.frame()
	if w.inp == nil || w.FindCount() == "" {
		t.Fatal("premise: find is not open")
	}
	focus, caret := w.Focus(), w.cur.ed.Selections().Main()
	f := w.fileRect()
	p := port.Point{X: f.Max.X - 14, Y: f.Min.Y + f.Dy()*3/4} // below the thumb
	s.w.Event(s.h, port.PointerEvent{Kind: port.PointerPress, Pos: p, Clicks: 1})
	s.frame()
	y := w.cur.ed.ScrollY()
	if y <= 0 {
		t.Fatalf("a press in the lane below the thumb did not scroll")
	}
	s.w.Event(s.h, port.PointerEvent{Kind: port.PointerDrag, Pos: port.Point{X: p.X - 300, Y: p.Y - 60}})
	s.frame()
	if w.cur.ed.ScrollY() >= y {
		t.Errorf("dragging the thumb up did not scroll up: %v, was %v", w.cur.ed.ScrollY(), y)
	}
	s.w.Event(s.h, port.PointerEvent{Kind: port.PointerRelease, Pos: port.Point{X: p.X - 300, Y: p.Y - 60}})
	s.frame()
	if w.inp == nil {
		t.Error("the press in the lane closed find")
	}
	if w.Focus() != focus {
		t.Errorf("focus went from %q to %q", focus, w.Focus())
	}
	if got := w.cur.ed.Selections().Main(); got != caret {
		t.Errorf("the caret moved: %v, was %v", got, caret)
	}
	if w.capture != paneNone {
		t.Errorf("a pane still holds the pointer after the release")
	}
	// the divider's grip, where the file pane's lane meets it, stays the divider's
	if d := w.lay.divider; d.Dy() > 0 {
		was := w.split
		s.w.Event(s.h, port.PointerEvent{Kind: port.PointerPress, Pos: port.Point{X: d.Min.X - 1, Y: f.Min.Y + 40}, Clicks: 1})
		s.w.Event(s.h, port.PointerEvent{Kind: port.PointerDrag, Pos: port.Point{X: d.Min.X - 81, Y: f.Min.Y + 40}})
		s.w.Event(s.h, port.PointerEvent{Kind: port.PointerRelease, Pos: port.Point{X: d.Min.X - 81, Y: f.Min.Y + 40}})
		if w.split == was {
			t.Error("a press on the divider's grip did not drag the divider")
		}
	}
}

// The review pane's lane: the same grip, and the excerpt's caret stays.
func TestReviewPaneLaneScrolls(t *testing.T) {
	l, _ := newLoop(t)
	defer l.Close()
	s := newSurface(t, l.W)
	d := s.driver()
	s.settle()
	d.GoTo("func Dist")
	d.Type(strings.Repeat("// one\n", 120)) // an excerpt taller than the pane
	d.Chord('S', 0)
	s.until("an item", func() bool { return l.W.Summary().Total >= 1 && !l.W.Busy() })
	s.size = port.Point{X: 1100, Y: 400}
	s.frame()
	rv := l.W.reviewRect()
	if !visible(rv) {
		t.Fatalf("no review pane: %v", rv)
	}
	list := l.W.ReviewList()
	first := func() string { return fmt.Sprint(list.Visible()) }
	before := first()
	focus, _ := list.Focused()
	p := port.Point{X: rv.Max.X - 10, Y: rv.Max.Y - 20} // the lane's foot: below the thumb
	s.w.Event(s.h, port.PointerEvent{Kind: port.PointerPress, Pos: p, Clicks: 1})
	s.frame()
	s.w.Event(s.h, port.PointerEvent{Kind: port.PointerRelease, Pos: p})
	s.frame()
	if first() == before {
		t.Errorf("a press at the foot of the review pane's lane did not scroll: %s", first())
	}
	if f, _ := list.Focused(); f != focus {
		t.Errorf("the press moved the caret's item %d -> %d", focus, f)
	}
	// the changed lines tick in both lanes: the review's excerpts' spans,
	// and the file pane's from the review's focuses
	ticks := func(ed *view.Editor) int {
		snap := ed.Doc.Buf.Snapshot()
		n := 0
		for _, sp := range ed.Decor(snap, 0, snap.Text().Len()) {
			if sp.Tick == decor.TickChange {
				n++
			}
		}
		return n
	}
	snap := l.W.ReviewComposite()
	text := snap.Texts(snap.Doc.Items[0].Content)[0]
	list.ScrollToItem(text)
	s.frame()
	if ed := list.EditorOf(text); ed == nil || ticks(ed) == 0 {
		t.Error("the review's excerpt gives no change tick")
	}
	if ticks(l.W.cur.ed) == 0 {
		t.Error("the file pane gives no change tick for the lines the review shows changed")
	}
}

// The shape (pointershape.go) in the scrollbar's zone is an arrow, over
// the thumb and off it, and while a held thumb is dragged over the text;
// back over the text after the release, an I-beam.
func TestLaneShape(t *testing.T) {
	w, s := shapeWorkspace(t, map[string]string{"a.go": lines(400, "line %d\n")}, "a.go")
	f := w.fileRect()
	s.hover(port.Point{X: s.textX(), Y: s.rowY(3)})
	s.frame()
	s.wantShape("over text", beam)
	for _, dx := range []float32{2, 8, 14} {
		s.hover(port.Point{X: f.Max.X - dx, Y: s.rowY(3)})
		s.frame()
		s.wantShape(fmt.Sprintf("%v px from the right edge", dx), arrow)
	}
	p := port.Point{X: f.Max.X - 14, Y: s.rowY(1)}
	s.w.Event(s.h, port.PointerEvent{Kind: port.PointerPress, Pos: p, Clicks: 1})
	s.frame()
	s.w.Event(s.h, port.PointerEvent{Kind: port.PointerDrag, Pos: port.Point{X: s.textX(), Y: s.rowY(8)}})
	s.frame()
	s.wantShape("a held thumb dragged over the text", arrow)
	s.w.Event(s.h, port.PointerEvent{Kind: port.PointerRelease, Pos: port.Point{X: s.textX(), Y: s.rowY(8)}})
	s.frame()
	s.wantShape("released over the text", beam)
}

// Find open on 200,000 lines with 10,000+ matches: dragging the thumb and
// typing cost no frame over ~16 ms (the lane's ticks are worked out once
// per text, find, comments and review, not per frame: view LaneKey).
func TestLaneCostFindDragAndTypeOn200kLines(t *testing.T) {
	loadbudget.Watch(t)
	var b strings.Builder
	for i := range 200_000 {
		fmt.Fprintf(&b, "line %d beta\n", i)
	}
	w, s := newFind(t, map[string]string{"a.go": b.String()})
	s.chord('f', 0)
	s.typ("beta")
	s.settle()
	if w.FindCount() == "" {
		t.Fatal("premise: find is not open")
	}
	med, p90 := revscrDrag(s)
	t.Logf("find %s: drag median %v p90 %v", w.FindCount(), med, p90)
	// typing in the file while find stays open (the keys are the box's: the
	// text is put in at the caret as an input method puts it, a new revision
	// each time, which find and the lane follow)
	var took []time.Duration
	for range 200 {
		t0 := time.Now()
		at := w.cur.ed.Selections().Main().Head
		w.cur.ed.ReplaceText(at, at, "x")
		s.frame()
		took = append(took, time.Since(t0))
	}
	if !strings.Contains(w.Text(), "xxxxxxxxxxxxxxxxxxxx") || w.inp == nil || w.inp.find == nil {
		t.Fatalf("premise: typed into the file with find open (find open %v)", w.inp != nil)
	}
	slices.Sort(took)
	t.Logf("typing with find on: median %v p90 %v", took[len(took)/2], took[len(took)*9/10])
	// typing by its median: under a loaded machine one keystroke in ten can
	// lose the CPU (find's own search runs on each, with or without the lane)
	if budget := loadbudget.Budget(16 * time.Millisecond); p90 > budget || took[len(took)/2] > budget {
		t.Errorf("drag p90 %v, typing median %v: over %v (16 ms on a quiet machine)", p90, took[len(took)/2], budget)
	}
}

// What is painted over a pane takes a press before the pane's scrollbar
// zone: the find box at the top of the file pane, quick open's list, the
// comment box. (The breadcrumb dropdown: zz_revscr_steal_test.)
func TestLaneIsBeneathOverlays(t *testing.T) {
	var b strings.Builder
	for i := range 400 {
		fmt.Fprintf(&b, "line %d beta\n", i)
	}
	w, s := newFind(t, map[string]string{"a.go": b.String()})
	s.chord('f', 0)
	s.frame()
	if box := w.lay.inputBox; box.Dy() > 0 {
		p := port.Point{X: box.Max.X - 3, Y: (box.Min.Y + box.Max.Y) / 2}
		if _, _, lane := w.scrollZoneAt(p); lane {
			t.Errorf("the find box's right end %v is taken by the lane", p)
		}
	}
	s.press(port.KeyEscape, 0)
	// a comment box in the file pane: its right end is the box's
	w.cur.ed.SelectRange(s.h, 0, 4)
	s.chord('k', 0)
	s.settle()
	if w.comp == nil {
		t.Fatal("premise: no comment box")
	}
	{
		r := w.lay.compBox
		p := port.Point{X: r.Max.X - 3, Y: (r.Min.Y + r.Max.Y) / 2}
		if pane, _ := w.paneAt(p); pane != paneComposer {
			t.Errorf("the comment box's right end %v is pane %v", p, pane)
		}
		if _, _, lane := w.scrollZoneAt(p); lane {
			t.Errorf("the comment box's right end %v is taken by the lane", p)
		}
	}
}

// Two sides: the left side's lane ends where the divider's grip begins
// (the divider wins there), and the right side's lane runs to the window's
// edge; each side's lane scrolls its own view only.
func TestLanesOfBothSidesAndTheDivider(t *testing.T) {
	l, _ := newLoop(t)
	defer l.Close()
	s := newSurface(t, l.W)
	d := s.driver()
	s.settle()
	d.GoTo("func Dist")
	d.Type(strings.Repeat("// one\n", 120)) // a file and an excerpt taller than their sides
	d.Chord('S', 0)
	s.until("an item", func() bool { return l.W.Summary().Total >= 1 && !l.W.Busy() })
	s.size = port.Point{X: 1100, Y: 400}
	s.frame()
	w := l.W
	left, right, div := w.fileRect(), w.reviewRect(), w.lay.divider
	if !visible(left) || !visible(right) || div.Dy() <= 0 {
		t.Fatalf("premise: two sides and a divider: %v %v %v", left, right, div)
	}
	list := w.listOf(paneRight)
	if list == nil || w.editorOf(paneLeft) == nil {
		t.Fatal("premise: a file left and a list right")
	}
	ed := w.editorOf(paneLeft)
	rightRows := func() string { return fmt.Sprint(list.Visible()) }
	press := func(p port.Point) {
		s.w.Event(s.h, port.PointerEvent{Kind: port.PointerPress, Pos: p, Clicks: 1})
		s.frame()
		s.w.Event(s.h, port.PointerEvent{Kind: port.PointerRelease, Pos: p})
		s.frame()
	}

	// the left lane, just left of the divider's grip
	y0, rows0 := ed.ScrollY(), rightRows()
	p := port.Point{X: div.Min.X - w.th.Space.Unit - 2, Y: left.Max.Y - 20}
	if _, _, lane := w.scrollZoneAt(p); !lane {
		t.Fatalf("premise: %v (left of the divider's grip) is not the left side's lane", p)
	}
	press(p)
	if ed.ScrollY() == y0 {
		t.Error("a press on the left side's lane next to the divider did not scroll the file")
	}
	if rightRows() != rows0 {
		t.Error("the left side's lane scrolled the right side")
	}
	// on the divider's grip, inside the left side's 16 px: the divider's
	split := w.split
	y1 := ed.ScrollY()
	g := port.Point{X: div.Min.X - 1, Y: left.Min.Y + 40}
	s.w.Event(s.h, port.PointerEvent{Kind: port.PointerPress, Pos: g, Clicks: 1})
	s.w.Event(s.h, port.PointerEvent{Kind: port.PointerDrag, Pos: port.Point{X: g.X - 60, Y: g.Y}})
	s.w.Event(s.h, port.PointerEvent{Kind: port.PointerRelease, Pos: port.Point{X: g.X - 60, Y: g.Y}})
	s.frame()
	if w.split == split {
		t.Error("a press on the divider's grip did not drag the divider")
	}
	if ed.ScrollY() != y1 {
		t.Error("a press on the divider's grip scrolled the file")
	}

	// the right lane at the window's edge
	right = w.reviewRect()
	y2, rows2 := ed.ScrollY(), rightRows()
	q := port.Point{X: right.Max.X - 2, Y: right.Max.Y - 20}
	if q.X < s.size.X-4 {
		t.Fatalf("premise: the right side %v does not reach the window's edge %v", right, s.size.X)
	}
	press(q)
	if rightRows() == rows2 {
		t.Error("a press on the right side's lane at the window's edge did not scroll the list")
	}
	if ed.ScrollY() != y2 {
		t.Error("the right side's lane scrolled the file")
	}
	s.hover(port.Point{X: right.Max.X - 2, Y: right.Min.Y + 60})
	s.frame()
	s.wantShape("over the right side's lane", arrow)
	left, div = w.fileRect(), w.lay.divider // the divider was dragged: the left side is narrower
	s.hover(port.Point{X: div.Min.X - w.th.Space.Unit - 2, Y: left.Min.Y + 60})
	s.frame()
	s.wantShape("over the left side's lane", arrow)
}
