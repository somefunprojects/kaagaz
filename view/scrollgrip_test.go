package view

import (
	"fmt"
	"math"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/internal/loadbudget"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/text/selection"
	"github.com/somefunprojects/kaagaz/view/decor"
)

// The scrollbar you can grab (scrollbar.go scrollGrip, listlane.go): each
// promise, attacked through pointer events and frames, no window.

// agentInsert has another writer put text at off.
func agentInsert(t *testing.T, doc *Document, off int, text string) {
	t.Helper()
	snap := doc.Buf.Snapshot()
	cs, _ := change.New(snap.Text().Len(), change.Replace{Start: off, End: off, Text: text})
	if _, err := doc.Buf.Apply(buffer.Tx{Actor: Agent, Base: snap.Rev(), Changes: cs}); err != nil {
		t.Fatal(err)
	}
}

// gripRig is an edgeRig with eyes on the lane as the last frame painted it.
type gripRig struct {
	*edgeRig
	c *recCanvas
}

func newGripRig(t *testing.T, lines int) *gripRig {
	r := &gripRig{edgeRig: newEdgeRig(t, lines)}
	r.frame()
	return r
}

func (r *gripRig) frame() {
	r.now = r.now.Add(16 * time.Millisecond)
	r.c = &recCanvas{}
	r.ed.Frame(r.h, port.FrameInfo{Now: r.now, Size: port.Point{X: testW, Y: testH}, Scale: 2}, r.c, fakeShaper{W: testCW})
}

// thumb is the painted thumb's top and bottom and whether it was the
// active colour; ok false: none painted.
func thumbIn(c *recCanvas, th *Theme, W float32) (top, bot float32, active, ok bool) {
	top, bot = float32(math.Inf(1)), float32(math.Inf(-1))
	for _, f := range c.fills {
		if f.r.Min.X < W-th.Space.Lane || (f.c != th.Tints.Pill && f.c != th.Tints.ThumbActive) {
			continue
		}
		top, bot, ok = min(top, f.r.Min.Y), max(bot, f.r.Max.Y), true
		active = f.c == th.Tints.ThumbActive
	}
	return
}

func (r *gripRig) thumb() (top, bot float32, active bool) {
	r.t.Helper()
	top, bot, active, ok := thumbIn(r.c, &r.ed.Theme, testW)
	if !ok {
		r.t.Fatal("no thumb painted")
	}
	return
}

func (r *gripRig) press(p port.Point, mods port.Mods) {
	r.ev(port.PointerEvent{Kind: port.PointerPress, Pos: p, Clicks: 1, Mods: mods})
	r.frame()
}
func (r *gripRig) drag(p port.Point) {
	r.ev(port.PointerEvent{Kind: port.PointerDrag, Pos: p})
	r.frame()
}
func (r *gripRig) release(p port.Point) {
	r.ev(port.PointerEvent{Kind: port.PointerRelease, Pos: p})
	r.frame()
}

// laneX is a point 14 px in from the right edge: in the zone, left of the
// 12 px lane itself.
const laneX = testW - 14

func TestGripDragTracksThePointerAndTouchesNoText(t *testing.T) {
	r := newGripRig(t, 1000)
	r.ed.SelectRange(r.h, 30, 34)
	r.frame()
	sel := r.ed.Selections()
	top0, bot0, _ := r.thumb()
	if bot0-top0 < 24 {
		t.Fatalf("thumb %v px long, want at least 24", bot0-top0)
	}
	grabY := top0 + 10
	r.press(port.Point{X: laneX, Y: grabY}, 0)
	if r.ed.ScrollY() != 0 {
		t.Fatalf("a press on the thumb scrolled to %v", r.ed.ScrollY())
	}
	for _, dy := range []float32{25, 50, 100, 60, 0} {
		r.drag(port.Point{X: laneX, Y: grabY + dy})
		top, _, active := r.thumb()
		if math.Abs(float64(top-(top0+dy))) > 1 {
			t.Errorf("dragged %v px: thumb top at %v, want %v (it must stay under the pointer)", dy, top, top0+dy)
		}
		if !active {
			t.Errorf("dragged %v px: the thumb is not shown active", dy)
		}
	}
	r.drag(port.Point{X: laneX, Y: grabY + 100})
	y100 := r.ed.ScrollY()
	if y100 <= 0 {
		t.Fatalf("a 100 px drag did not scroll")
	}
	r.drag(port.Point{X: laneX - 400, Y: grabY + 100}) // out of the lane sideways: still the lane's
	if r.ed.ScrollY() != y100 {
		t.Errorf("moving sideways out of the lane scrolled to %v, want %v", r.ed.ScrollY(), y100)
	}
	r.release(port.Point{X: laneX - 400, Y: grabY + 100})
	if got := r.ed.Selections(); fmt.Sprint(got) != fmt.Sprint(sel) {
		t.Errorf("the selection changed: %v, want %v", got, sel)
	}
	if r.ed.gesture.on || r.ed.grip.on {
		t.Errorf("a gesture is still on after the release")
	}
	// after the release a drag moves nothing
	r.drag(port.Point{X: laneX, Y: grabY + 300})
	if r.ed.ScrollY() != y100 {
		t.Errorf("a drag after the release scrolled")
	}
}

func TestGripPressOffTheThumbJumpsThereAndDragsOn(t *testing.T) {
	r := newGripRig(t, 1000)
	top0, bot0, _ := r.thumb()
	n := bot0 - top0
	r.press(port.Point{X: laneX, Y: 300}, 0) // below the thumb
	top, bot, _ := r.thumb()
	if c := (top + bot) / 2; math.Abs(float64(c-300)) > 1 || bot-top != n {
		t.Fatalf("after a press at 300 the thumb is %v-%v, want centred on 300", top, bot)
	}
	r.drag(port.Point{X: laneX, Y: 340}) // held: the drag goes on from there
	if top2, bot2, _ := r.thumb(); math.Abs(float64((top2+bot2)/2-340)) > 1 {
		t.Fatalf("held and dragged to 340: thumb %v-%v", top2, bot2)
	}
	r.release(port.Point{X: laneX, Y: 340})
	r.press(port.Point{X: laneX, Y: 100}, 0) // above it now
	if top, bot, _ := r.thumb(); math.Abs(float64((top+bot)/2-100)) > 1 {
		t.Fatalf("after a press at 100 above the thumb it is %v-%v", top, bot)
	}
	r.release(port.Point{X: laneX, Y: 100})
	r.press(port.Point{X: laneX, Y: 1}, 0) // at the very top: the thumb stops at the lane's top
	if top, _, _ := r.thumb(); top != 0 || r.ed.ScrollY() != 0 {
		t.Fatalf("a press at the lane's top: thumb at %v, scroll %v", top, r.ed.ScrollY())
	}
	r.release(port.Point{X: laneX, Y: 1})
	if r.ed.Selections().Main().Head != 0 {
		t.Errorf("the caret moved to %d", r.ed.Selections().Main().Head)
	}
}

// Nothing a press in the zone does reaches the text: any click count, any
// modifier, any button, a drag from it over the text; and in a file that
// fits (no thumb) the zone still takes the press and does nothing.
func TestGripPressInTheZoneNeverReachesTheText(t *testing.T) {
	for _, lines := range []int{1000, 5} {
		r := newGripRig(t, lines)
		r.ed.SelectRange(r.h, 12, 12)
		r.frame()
		sel := r.ed.Selections()
		y0 := r.ed.ScrollY()
		for _, c := range []struct {
			clicks int
			mods   port.Mods
			btn    port.PointerButton
		}{{1, 0, 0}, {2, 0, 0}, {3, 0, 0}, {1, port.ModShift, 0}, {1, port.ModAlt, 0}, {1, port.ModCmd, 0}, {1, 0, port.ButtonSecondary}} {
			p := port.Point{X: testW - 2, Y: 40}
			r.ev(port.PointerEvent{Kind: port.PointerPress, Pos: p, Clicks: c.clicks, Mods: c.mods, Button: c.btn})
			r.frame()
			r.drag(port.Point{X: 100, Y: 200}) // over the text
			r.release(port.Point{X: 100, Y: 200})
			if got := r.ed.Selections(); fmt.Sprint(got) != fmt.Sprint(sel) {
				t.Errorf("%d lines, %+v: the selection is %v, want %v", lines, c, got, sel)
			}
			if c.btn != 0 && r.ed.ScrollY() != y0 {
				t.Errorf("a secondary press in the lane scrolled")
			}
			r.ed.SelectRange(r.h, 12, 12)
			r.frame()
		}
	}
}

func TestGripEndsOnCancelFocusAndEdits(t *testing.T) {
	ends := map[string]func(r *gripRig){
		"cancel":     func(r *gripRig) { r.ed.CancelPress() },
		"focus lost": func(r *gripRig) { r.ev(port.FocusEvent{Focused: false}) },
		"closed":     func(r *gripRig) { r.ed.Close() },
	}
	for name, end := range ends {
		r := newGripRig(t, 1000)
		top, _, _ := r.thumb()
		r.press(port.Point{X: laneX, Y: top + 5}, 0)
		r.drag(port.Point{X: laneX, Y: top + 105})
		y := r.ed.ScrollY()
		end(r)
		r.frame()
		r.drag(port.Point{X: laneX, Y: top + 300})
		if r.ed.ScrollY() != y {
			t.Errorf("%s: a drag after it still scrolls (%v -> %v)", name, y, r.ed.ScrollY())
		}
		if r.ed.Selections().Main().Head != 0 || !r.ed.Selections().Main().Empty() {
			t.Errorf("%s: the drag selected %v", name, r.ed.Selections())
		}
	}
	// an edit mid-drag (another writer's, then a whole reload): the drag
	// goes on, the thumb under the pointer, nothing selected
	r := newGripRig(t, 1000)
	top, _, _ := r.thumb()
	r.press(port.Point{X: laneX, Y: top + 5}, 0)
	r.drag(port.Point{X: laneX, Y: top + 105})
	agentInsert(t, r.ed.Doc, 0, strings.Repeat("new\n", 500))
	r.frame()
	r.drag(port.Point{X: laneX, Y: top + 155})
	if t2, _, _ := r.thumb(); math.Abs(float64(t2-(top+150))) > 1 {
		t.Errorf("after an agent's edit the thumb is at %v, want %v", t2, top+150)
	}
	r.drag(port.Point{X: laneX, Y: -500}) // out of the window above
	if t2, _, _ := r.thumb(); t2 != 0 || r.ed.ScrollY() != 0 {
		t.Errorf("dragged above the window: thumb %v scroll %v", t2, r.ed.ScrollY())
	}
	r.drag(port.Point{X: -900, Y: 5000}) // out of the window below and left
	_, b2, _ := r.thumb()
	if b2 != r.ed.viewH() {
		t.Errorf("dragged below the window: thumb ends at %v, want the lane's end %v", b2, r.ed.viewH())
	}
	r.release(port.Point{X: -900, Y: 5000}) // released outside the window
	if r.ed.grip.on || !r.ed.Selections().Main().Empty() {
		t.Errorf("released outside: grip %v, selection %v", r.ed.grip.on, r.ed.Selections())
	}
}

func TestGripThumbBrightensNearThePointer(t *testing.T) {
	r := newGripRig(t, 1000)
	if _, _, a := r.thumb(); a {
		t.Fatal("active before the pointer came")
	}
	r.ev(port.PointerEvent{Kind: port.PointerMove, Pos: port.Point{X: testW - 15, Y: 300}})
	r.frame()
	if _, _, a := r.thumb(); !a {
		t.Error("the pointer 15 px from the edge: the thumb is not active")
	}
	r.ev(port.PointerEvent{Kind: port.PointerMove, Pos: port.Point{X: testW - 40, Y: 300}})
	r.frame()
	if _, _, a := r.thumb(); a {
		t.Error("the pointer 40 px from the edge: the thumb is still active")
	}
	r.ev(port.PointerEvent{Kind: port.PointerMove, Pos: port.Point{X: testW - 5, Y: 30}})
	r.ed.PointerGone(r.h)
	r.frame()
	if _, _, a := r.thumb(); a {
		t.Error("the pointer gone: the thumb is still active")
	}
}

// 200,000 lines: the thumb is long enough to grab, and dragging it from top
// to bottom costs no frame more than a frame's time.
func TestGripOnTwoHundredThousandLines(t *testing.T) {
	loadbudget.Watch(t)
	r := newGripRig(t, 200_000)
	top, bot, _ := r.thumb()
	if bot-top < 24 {
		t.Fatalf("thumb %v px on 200k lines, want at least 24", bot-top)
	}
	H := r.ed.viewH()
	// three drags, top to bottom; the best run's worst step is the cost
	// (under a full parallel test run one step can lose the CPU)
	best := time.Hour
	for run := range 3 {
		r.drag(port.Point{X: laneX, Y: top + 12})
		r.release(port.Point{X: laneX, Y: top + 12})
		tp, _, _ := r.thumb()
		r.press(port.Point{X: laneX, Y: tp + 12}, 0)
		var worst time.Duration
		for y := tp + 12; y <= H+20; y += 7 {
			t0 := time.Now()
			r.drag(port.Point{X: laneX, Y: y})
			worst = max(worst, time.Since(t0))
			if got, _, _ := r.thumb(); y-12 <= H-(bot-top) && math.Abs(float64(got-(y-12))) > 1 {
				t.Fatalf("run %d: at %v the thumb top is %v", run, y, got)
			}
		}
		best = min(best, worst)
		if run < 2 {
			r.drag(port.Point{X: laneX, Y: 12}) // back to the top for the next run
			r.release(port.Point{X: laneX, Y: 12})
		}
	}
	if best > loadbudget.Budget(16*time.Millisecond) {
		t.Errorf("worst drag step (event and frame) took %v in the best of three drags", best)
	}
	_, b, _ := r.thumb()
	if b != H {
		t.Errorf("dragged to the bottom: thumb ends at %v, want %v", b, H)
	}
	if want := r.ed.text.LineCount() - 1; r.ed.lineOf(r.ed.anchorOff) < want-30 {
		t.Errorf("at the bottom the first line in view is %d of %d", r.ed.lineOf(r.ed.anchorOff), want)
	}
	t.Logf("worst drag step %v (best of three drags)", best)
}

// Wrapped non-ASCII lines in a narrow view: the drag still tracks.
func TestGripWrappedNarrowNonASCII(t *testing.T) {
	var b strings.Builder
	for i := range 400 {
		fmt.Fprintf(&b, "%d 日本語のテキスト 👨‍👩‍👧 é longer words to wrap around here\n", i)
	}
	x := newHarness(t, b.String())
	x.ed.Wrap = true
	r := &gripRig{edgeRig: &edgeRig{harness: x, h: &clockHost{}, now: time.Unix(1_800_000_000, 0)}}
	const W = 260
	frame := func() {
		r.now = r.now.Add(16 * time.Millisecond)
		r.c = &recCanvas{}
		r.ed.Frame(r.h, port.FrameInfo{Now: r.now, Size: port.Point{X: W, Y: testH}, Scale: 2}, r.c, fakeShaper{W: testCW})
	}
	frame()
	top, _, _, ok := thumbIn(r.c, &r.ed.Theme, W)
	if !ok {
		t.Fatal("no thumb")
	}
	p := port.Point{X: W - 14, Y: top + 4}
	r.ev(port.PointerEvent{Kind: port.PointerPress, Pos: p, Clicks: 1})
	frame()
	for _, dy := range []float32{30, 120, 60} {
		r.ev(port.PointerEvent{Kind: port.PointerDrag, Pos: port.Point{X: p.X, Y: p.Y + dy}})
		frame()
		frame() // rows laid out since: the heights settle
		got, _, _, _ := thumbIn(r.c, &r.ed.Theme, W)
		// rows laid out since change the height; the held point is put
		// back under the pointer (scrollGrip.reaim)
		if math.Abs(float64(got-(top+dy))) > 1 {
			t.Errorf("dragged %v: thumb top %v, want about %v", dy, got, top+dy)
		}
	}
	if !r.ed.Selections().Main().Empty() {
		t.Error("the drag selected")
	}
}

// Ticks: a pane's spans with a tick role, in that role's colour, at their
// place; after an edit above them they move.
func TestGripTicksOfChangesAndFindHits(t *testing.T) {
	r := newGripRig(t, 1000)
	r.ed.Decor = func(snap *buffer.Snapshot, from, to int) []decor.Span {
		t := snap.Text()
		find := t.LineCount() - 501 // the line "line 499"
		return []decor.Span{
			{From: t.LineStart(250), To: t.LineStart(251), Tick: decor.TickChange},
			{From: t.LineStart(find), To: t.LineStart(find) + 4, Tick: decor.TickFind},
		}
	}
	r.frame()
	th := &r.ed.Theme
	tickAt := func(col port.Color) (float32, bool) {
		for _, f := range r.c.fills {
			if f.c == col && f.r.Min.X >= testW-th.Space.Lane {
				return f.r.Min.Y, true
			}
		}
		return 0, false
	}
	H := r.ed.viewH()
	total := float32(r.ed.text.LineCount()) * r.ed.lineH
	want := func(line int) float32 { return float32(math.Floor(float64(float32(line) * r.ed.lineH / total * H))) }
	if y, ok := tickAt(th.Added); !ok || y != want(250) {
		t.Errorf("change tick at %v (%v), want %v", y, ok, want(250))
	}
	if y, ok := tickAt(th.Tints.FindCurrent); !ok || y != want(499) {
		t.Errorf("find tick at %v (%v), want %v", y, ok, want(499))
	}
	if th.Added == th.Tints.FindCurrent || th.Added == th.You || th.Tints.FindCurrent == th.You {
		t.Error("tick colours are not distinct")
	}
	agentInsert(t, r.ed.Doc, 0, strings.Repeat("x\n", 1000))
	r.frame()
	total = float32(r.ed.text.LineCount()) * r.ed.lineH
	if y, ok := tickAt(th.Tints.FindCurrent); !ok || y != want(1499) {
		t.Errorf("after 1000 lines above, find tick at %v, want %v", y, want(1499))
	}
}

// Ten thousand find hits cost a lookup per lane row, not per hit.
func TestGripManyHitsAreCheap(t *testing.T) {
	loadbudget.Watch(t)
	r := newGripRig(t, 200_000)
	// made once, as find keeps its matches (ui/find.go); asked for a range
	// they are cut to it
	tx := r.ed.Doc.Buf.Snapshot().Text()
	hits := make([]decor.Span, 0, 10000)
	for i := 0; i < 10000; i++ {
		s := tx.LineStart(i * 20)
		hits = append(hits, decor.Span{From: s, To: s + 4, Tick: decor.TickFind})
	}
	r.ed.Decor = func(snap *buffer.Snapshot, from, to int) []decor.Span {
		a, _ := slices.BinarySearchFunc(hits, from, func(d decor.Span, off int) int { return d.To - off })
		b, _ := slices.BinarySearchFunc(hits, to, func(d decor.Span, off int) int { return d.From - off })
		return hits[a:b:b]
	}
	r.frame()
	t0 := time.Now()
	for range 5 {
		r.frame()
	}
	if d := time.Since(t0) / 5; d > loadbudget.Budget(16*time.Millisecond) {
		t.Errorf("a frame with 10000 hits took %v", d)
	}
	n := 0
	for _, f := range r.c.fills {
		if f.c == r.ed.Theme.Tints.FindCurrent {
			n++
		}
	}
	if n < int(r.ed.viewH())/2 {
		t.Errorf("%d find ticks painted, want about one per lane row", n)
	}
}

// ---------------------------------------------------------------- the List

func bigList(t *testing.T, n int) (*listHarness, []*Document) {
	var items []Item
	var docs []*Document
	for i := range n {
		d := NewDocument(lines(40, fmt.Sprintf("f%d", i)), buffer.Options{})
		t.Cleanup(d.Close)
		docs = append(docs, d)
		items = append(items, headItem(ItemID(1000+i), HeadFile, HeadCell{Role: CellPath, Text: fmt.Sprintf("f%d.go", i)}))
		it, _ := excerptOf(t, ItemID(i+1), d, offOfLine(d, 10), offOfLine(d, 12))
		it.Text.Decor = func(snap *buffer.Snapshot, from, to int) []decor.Span {
			s := snap.Text().LineStart(10)
			return []decor.Span{{From: s, To: s + 3, Tick: decor.TickFind}}
		}
		items = append(items, it)
	}
	return newListHarness(t, items...), docs
}

func listThumb(t *testing.T, x *listHarness, c *recCanvas) (float32, float32, bool) {
	t.Helper()
	top, bot, a, ok := thumbIn(c, &x.l.Theme, x.W)
	if !ok {
		t.Fatal("no thumb in the list")
	}
	return top, bot, a
}

func TestListGripDragJumpAndNoCaret(t *testing.T) {
	x, _ := bigList(t, 60)
	c := x.frame()
	top0, bot0, _ := listThumb(t, x, c)
	if bot0-top0 < 24 {
		t.Fatalf("list thumb %v px", bot0-top0)
	}
	foc, _ := x.l.Focused()
	p := port.Point{X: x.W - 14, Y: top0 + 10}
	x.l.Event(x.h, port.PointerEvent{Kind: port.PointerPress, Pos: p, Clicks: 1})
	x.frame()
	for _, dy := range []float32{40, 100, 20} {
		x.l.Event(x.h, port.PointerEvent{Kind: port.PointerDrag, Pos: port.Point{X: p.X - 300, Y: p.Y + dy}})
		c = x.frame()
		top, _, a := listThumb(t, x, c)
		if math.Abs(float64(top-(top0+dy))) > 2 {
			t.Errorf("list dragged %v: thumb top %v, want %v", dy, top, top0+dy)
		}
		if !a {
			t.Errorf("list dragged %v: thumb not active", dy)
		}
	}
	x.l.Event(x.h, port.PointerEvent{Kind: port.PointerRelease, Pos: p})
	if f, _ := x.l.Focused(); f != foc {
		t.Errorf("the press moved the caret's item from %d to %d", foc, f)
	}
	if x.l.capture != 0 {
		t.Errorf("an item captured the press")
	}
	// below the thumb: jumps there
	c = x.frame()
	_, b, _ := listThumb(t, x, c)
	y := min(b+60, x.H-20)
	x.l.Event(x.h, port.PointerEvent{Kind: port.PointerPress, Pos: port.Point{X: x.W - 3, Y: y}, Clicks: 1})
	c = x.frame()
	t2, b2, _ := listThumb(t, x, c)
	if math.Abs(float64((t2+b2)/2-y)) > 2 {
		t.Errorf("list press at %v: thumb %v-%v", y, t2, b2)
	}
	x.l.CancelPress()
	x.l.Event(x.h, port.PointerEvent{Kind: port.PointerDrag, Pos: port.Point{X: x.W - 3, Y: 10}})
	c = x.frame()
	if t3, _, _ := listThumb(t, x, c); t3 != t2 {
		t.Errorf("a drag after CancelPress moved the list's thumb")
	}
}

func TestListGripTicksAndHover(t *testing.T) {
	x, _ := bigList(t, 60)
	c := x.frame()
	n := 0
	for _, f := range c.fills {
		if f.c == x.l.Theme.Tints.FindCurrent && f.r.Min.X >= x.W-x.l.Theme.Space.Lane {
			n++
		}
	}
	if n < 30 {
		t.Errorf("%d hit ticks in the list's lane for 60 items with a hit each", n)
	}
	x.l.Event(x.h, port.PointerEvent{Kind: port.PointerMove, Pos: port.Point{X: x.W - 10, Y: 50}})
	c = x.frame()
	if _, _, a := listThumb(t, x, c); !a {
		t.Error("list: the pointer in the zone, the thumb not active")
	}
	x.l.PointerGone(x.h)
	c = x.frame()
	if _, _, a := listThumb(t, x, c); a {
		t.Error("list: the pointer gone, the thumb still active")
	}
}

// A jump asked for and not yet painted does not take the view back after
// he grabbed the bar (tf-reveal's rule: ScrolledVertically), in the file
// view and in a List.
func TestGripWinsOverAPendingJump(t *testing.T) {
	r := newGripRig(t, 1000)
	far := r.ed.Doc.Buf.Snapshot().Text().LineStart(900)
	r.ed.Jump(r.h, far, far) // no frame yet: the jump is pending
	r.ev(port.PointerEvent{Kind: port.PointerPress, Pos: port.Point{X: laneX, Y: 40}, Clicks: 1})
	r.frame()
	top, bot, _ := r.thumb()
	if c := (top + bot) / 2; math.Abs(float64(c-40)) > 1 {
		t.Errorf("after a jump and a lane press the thumb is %v-%v, want centred on 40: the jump took the view", top, bot)
	}
	r.release(port.Point{X: laneX, Y: 40})

	x, _ := bigList(t, 60)
	x.l.RevealOffset(50, offOfLine(x.l.EditorOf(50).Doc, 11)) // far down; no frame yet
	// Positions only (2026-12-13): the shorter heads made the list shorter and
	// its thumb taller (0-31), so the press is at 50, below the thumb, not on it.
	x.l.Event(x.h, port.PointerEvent{Kind: port.PointerPress, Pos: port.Point{X: x.W - 3, Y: 50}, Clicks: 1})
	c := x.frame()
	top, bot, _ = listThumb(t, x, c)
	if math.Abs(float64((top+bot)/2-50)) > 2 {
		t.Errorf("list: after a reveal and a lane press the thumb is %v-%v, want centred on 50", top, bot)
	}
}

// With LaneKey set the lane's marks are asked once per text, key and
// height, not once a frame: a drag asks nothing; an edit or a new key asks
// again (file view, then List).
func TestLaneMarksAskedOncePerChange(t *testing.T) {
	r := newGripRig(t, 1000)
	asked, key := 0, 1
	r.ed.LaneKey = func() any { return key }
	r.ed.LaneSpans = func(snap *buffer.Snapshot) []decor.Span {
		asked++
		s := snap.Text().LineStart(500)
		return []decor.Span{{From: s, To: s + 1, Tick: decor.TickFind}}
	}
	r.frame()
	a0 := asked
	top, _, _ := r.thumb()
	r.press(port.Point{X: laneX, Y: top + 5}, 0)
	for y := float32(0); y < 200; y += 20 {
		r.drag(port.Point{X: laneX, Y: top + 5 + y})
	}
	r.release(port.Point{X: laneX, Y: top + 205})
	if asked != a0 {
		t.Errorf("a drag of 10 frames asked the lane's spans %d times", asked-a0)
	}
	agentInsert(t, r.ed.Doc, 0, "x")
	r.frame()
	if asked != a0+1 {
		t.Errorf("an edit: asked %d times, want once", asked-a0)
	}
	key = 2
	r.frame()
	r.frame()
	if asked != a0+2 {
		t.Errorf("a new key: asked %d times in all, want twice", asked-a0)
	}

	x, docs := bigList(t, 60)
	n, lk := 0, 1
	x.l.LaneKey = func() any { return lk }
	x.l.Marks = func(id ItemID, it *TextItem) func(*buffer.Snapshot, int, int) []decor.Mark {
		n++
		return nil
	}
	c := x.frame()
	n0, made0 := n, x.l.EditorsMade()
	top, _, _ = listThumb(t, x, c)
	x.l.Event(x.h, port.PointerEvent{Kind: port.PointerPress, Pos: port.Point{X: x.W - 14, Y: top + 5}, Clicks: 1})
	for y := float32(0); y < 150; y += 15 {
		x.l.Event(x.h, port.PointerEvent{Kind: port.PointerDrag, Pos: port.Point{X: x.W - 14, Y: top + 5 + y}})
		x.frame()
	}
	x.l.Event(x.h, port.PointerEvent{Kind: port.PointerRelease, Pos: port.Point{X: x.W - 14, Y: top + 155}})
	if lane := (n - n0) - (x.l.EditorsMade() - made0); lane != 0 { // an editor made asks for its own marks once
		t.Errorf("list: a drag asked the items' marks %d times for the lane", lane)
	}
	agentInsert(t, docs[3], 0, "y\n")
	x.frame()
	if n == n0 {
		t.Error("list: an edit in an item's document did not ask the marks again")
	}
}

// The sticky header's band is painted over the lane's place at the top of
// the file pane: a press on its right end is the band's (it jumps), not
// the lane's; below the band the zone is the lane's.
func TestStickyBandAboveTheLane(t *testing.T) {
	src := stickySrc()
	jump := strings.Index(src, headF)
	x := newSticky(t, src)
	x.setSel(0, selection.Range{Anchor: 900, Head: 905})
	x.top(lnF+10, 0)
	if !x.ed.band.ok {
		t.Fatal("premise: no band")
	}
	p := port.Point{X: testW - 3, Y: x.ed.lineH / 2}
	if x.ed.InLane(p) {
		t.Fatalf("the band's right end %v is the lane's", p)
	}
	y0 := x.ed.ScrollY()
	x.ed.Event(x.host, port.PointerEvent{Kind: port.PointerPress, Pos: p, Clicks: 1})
	x.ed.Event(x.host, port.PointerEvent{Kind: port.PointerRelease, Pos: p})
	x.wantSel(fmt.Sprint(jump))
	x.frame()
	x.landed(jump)
	if below := (port.Point{X: testW - 3, Y: x.ed.lineH*3 + 2}); !x.ed.InLane(below) {
		t.Errorf("below the band %v is not the lane's", below)
	}
	_ = y0
}
