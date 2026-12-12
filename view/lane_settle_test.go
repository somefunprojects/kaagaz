package view

// R103 Stage 0 part 3, last round, promise 1: after a patch that moves
// rows (a fold, a block taken out) the list's scrollbar ticks are placed
// again over the frames after, listTickPlace items a frame, never all in
// the patch's frame; settled within listTickSettle frames with no further
// input. In every frame of that window no tick is painted for a row that
// is not there (folded, taken out), every tick painted is within a lane px
// of its row's place as the rows are now, and a press on the lane lands
// where the rows are now.

import (
	"fmt"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/internal/work"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/view/decor"
)

// settleRig is a list of nb blocks of 4 text items, every item ticked
// once (a mark on its first line, its colour its ID).
type settleRig struct {
	t       *testing.T
	l       *List
	src     *blockedSrc
	blocks  []*blk
	h       *nopHost
	size    port.Point
	presses int
}

func newSettleRig(t *testing.T, nb int) *settleRig {
	r := &settleRig{t: t, h: &nopHost{}, size: port.Point{X: 600, Y: 400}}
	line := strings.Repeat("word ", 12) + "\n"
	for k := 0; k < nb; k++ {
		b := &blk{key: uint64(k+1) << 32}
		for j := 0; j < 4; j++ {
			doc := NewDocument(strings.Repeat(line, 6), buffer.Options{})
			t.Cleanup(doc.Close)
			b.items = append(b.items, Item{ID: ItemID(1 + 4*k + j), Kind: TextWindow, EstLines: 6, Text: &TextItem{Doc: doc}})
		}
		r.blocks = append(r.blocks, b)
	}
	r.src = &blockedSrc{snap: r.snapOf(r.blocks)}
	r.l = NewList(r.src, port.FontSpec{Family: "mono", Size: 12})
	t.Cleanup(r.l.Close)
	r.l.Marks = func(id ItemID, _ *TextItem) func(*buffer.Snapshot, int, int) []decor.Mark {
		return func(_ *buffer.Snapshot, from, _ int) []decor.Mark {
			return []decor.Mark{{From: from, To: from, Color: port.Color(id)}}
		}
	}
	return r
}

func (r *settleRig) frame() {
	r.h.invalidations = 0
	r.l.Frame(r.h, port.FrameInfo{Now: time.Unix(1000, 0), Size: r.size, Scale: 1}, &recCanvas{}, fakeShaper{W: 8})
}

// rest frames until nothing asks for another (bounded).
func (r *settleRig) rest() {
	for i := 0; i < 400; i++ {
		r.frame()
		if r.h.invalidations == 0 {
			return
		}
	}
	r.t.Fatal("the list never came to rest")
}

// indexedSnap is a blockedSnap with its own index of IDs (as a review's
// composite has: the list makes none, R102), made outside any frame.
type indexedSnap struct {
	*blockedSnap
	ix map[ItemID]int
}

func (s *indexedSnap) Index(id ItemID) (int, bool) { i, ok := s.ix[id]; return i, ok }

func (r *settleRig) snapOf(bs []*blk) SourceSnapshot {
	s := &indexedSnap{blockedSnap: newBlockedSnap(bs), ix: map[ItemID]int{}}
	for i := 0; i < s.Len(); i++ {
		s.ix[s.Item(i).ID] = i
	}
	return s
}

// replace puts block k's items in a new block (a patch of that block)
// with fold applied to them.
func (r *settleRig) replace(k int, fold func(j int) bool) {
	old := r.blocks[k]
	b := &blk{key: old.key}
	for j, it := range old.items {
		it.Folded = fold(j)
		b.items = append(b.items, it)
	}
	r.blocks[k] = b
	r.src.snap = r.snapOf(append([]*blk(nil), r.blocks...))
}

// remove takes block k out (its file gone from the review).
func (r *settleRig) remove(k int) []ItemID {
	var ids []ItemID
	for _, it := range r.blocks[k].items {
		ids = append(ids, it.ID)
	}
	r.blocks = append(r.blocks[:k:k], r.blocks[k+1:]...)
	r.src.snap = r.snapOf(append([]*blk(nil), r.blocks...))
	return ids
}

// geometry is the rows as they are now, worked out afresh (not from the
// list's index): each item's top, the total, and the lane's span.
func (r *settleRig) geometry() (tops map[ItemID]float64, total float64) {
	snap := r.l.snap
	tops = map[ItemID]float64{}
	var y Units
	for i := 0; i < snap.Len(); i++ {
		it := snap.Item(i)
		tops[it.ID] = y.Px()
		y += r.l.height(it)
	}
	return tops, y.Px()
}

// viewTop is the view's top, px down the list, by tops.
func (r *settleRig) viewTop(tops map[ItemID]float64) float64 {
	i, ok := r.l.at(r.l.anchorID)
	if !ok {
		return 0
	}
	it := r.l.snap.Item(i)
	return tops[it.ID] + r.l.inner(it).Px()
}

// check: every tick painted is of a row there now, not folded, and within
// a lane px of where that row is now.
func (r *settleRig) check(when string) {
	r.t.Helper()
	tops, total := r.geometry()
	H := float64(r.size.Y)
	top := r.viewTop(tops)
	span := max(total, top+H)
	folded := map[ItemID]bool{}
	for i := 0; i < r.l.snap.Len(); i++ {
		if it := r.l.snap.Item(i); it.Folded {
			folded[it.ID] = true
		}
	}
	for _, tk := range r.l.lane.ticks {
		id := ItemID(tk.Color)
		y, ok := tops[id]
		switch {
		case !ok:
			r.t.Fatalf("%s: a tick painted for item %d, which is not in the list", when, id)
		case folded[id]:
			r.t.Fatalf("%s: a tick painted for item %d, which is folded", when, id)
		}
		painted, now := math.Floor(tk.Y/span*H), math.Floor(y/span*H)
		if math.Abs(painted-now) > 1 {
			r.t.Fatalf("%s: item %d's tick painted at lane px %v, its row is at %v now (more than a lane px off)", when, id, painted, now)
		}
	}
}

// pressAt presses the lane at y and lets a frame scroll, then drags to
// another place and lets a frame scroll. Each lands on the row the lane
// painted last had under the thumb's held point (what the person saw),
// at the top, wherever that row is now: worked out afresh from the rows
// as painted (r.l.snap and the editors until the frame takes in what
// changed since), not from the list's index.
func (r *settleRig) pressAt(y float32, when string) {
	r.t.Helper()
	grab := float32(-1)
	land := func(kind port.PointerKind, y float32, what string) {
		r.t.Helper()
		tops, total := r.geometry() // as painted
		H := float64(r.l.size.Y)
		top := r.viewTop(tops)
		lay := LayoutScroll(float32(H), minThumb(&r.l.Theme), r.l.Theme.Space.Lane/4, top, H, total, nil)
		if !lay.Thumb {
			r.t.Fatalf("%s: premise: a thumb", when)
		}
		if grab < 0 { // the press: held where pressed on the thumb, else at its middle
			grab = lay.Len / 2
			if y >= lay.From && y < lay.From+lay.Len {
				grab = y - lay.From
			}
		}
		want := min(1, max(0, float64(y-grab)/float64(float32(H)-lay.Len))) * max(0, total-H)
		var row ItemID
		var dy float64
		for i := 0; i < r.l.snap.Len(); i++ { // the row the lane painted had at want
			it := r.l.snap.Item(i)
			if t := tops[it.ID]; t <= want && r.l.height(it) > 0 {
				row, dy = it.ID, want-t
			}
		}
		x := r.l.size.X - 2 // the lane as painted
		r.l.Event(r.h, port.PointerEvent{Kind: kind, Pos: port.Point{X: x, Y: y}, Button: port.ButtonPrimary, Clicks: 1})
		r.frame()
		tops, _ = r.geometry() // now
		at, ok := tops[row]
		if !ok {
			return // that row is gone: the place (not checked)
		}
		i, _ := r.l.at(row)
		dy = min(dy, r.l.height(r.l.snap.Item(i)).Px()-1)
		if got := r.viewTop(tops); math.Abs(got-(at+dy)) > 1 {
			r.t.Fatalf("%s, %s at lane y %v: the view's top is at %v px; the row painted under the pointer (item %d, %v px in) is at %v now", when, what, y, got, row, dy, at+dy)
		}
	}
	land(port.PointerPress, y, "press")
	land(port.PointerDrag, y+float32(r.l.size.Y)/5, "drag")
	r.l.Event(r.h, port.PointerEvent{Kind: port.PointerRelease, Pos: port.Point{X: r.l.size.X - 2, Y: y}, Button: port.ButtonPrimary})
	r.presses++
}

func TestStage03bLaneTicksSettleAfterFold(t *testing.T) {
	const nb = 40 // 160 marked items: more than listTickPlace, a pass of several frames; a fold moves the rows below by lane px
	type step struct {
		name string
		at   int // the frame of the window it is done in (0: with the fold)
		do   func(r *settleRig)
	}
	cases := []struct {
		name  string
		steps []step
	}{
		{"fold", nil},
		{"second fold in the window", []step{{"fold another", 1, func(r *settleRig) { r.replace(1, func(int) bool { return true }) }}}},
		{"block taken out in the window", []step{{"take out", 2, func(r *settleRig) { r.remove(2) }}}},
		{"narrow pane in the window", []step{{"narrow", 1, func(r *settleRig) { r.size.X = 140 }}}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			// every frame of the window: a press in that frame
			for pressIn := 0; pressIn < 12; pressIn++ {
				r := newSettleRig(t, nb)
				r.rest()
				r.check("at rest")
				if len(r.l.lane.ticks) != 4*nb {
					t.Fatalf("premise: %d ticks at rest, want %d", len(r.l.lane.ticks), 4*nb)
				}
				// the patch: block nb/2's first two items fold (rows below move up)
				work.Start()
				r.replace(nb/2, func(j int) bool { return j < 2 })
				for _, s := range c.steps {
					if s.at == 0 {
						s.do(r)
					}
				}
				done := work.Call()
				r.frame()
				done()
				got := work.Stop()[work.Items]
				r.check("the patch's frame")
				if got > 4*listTickPlace {
					t.Fatalf("the patch's frame did %d items of work (placing every tick in it?)", got)
				}
				// settled within listTickSettle frames of the last frame a
				// height moved (the steps and the press move some)
				settled, lastMove, ver := -1, 0, r.l.heights.ver
				for f := 1; f <= 200; f++ {
					for _, s := range c.steps {
						if s.at == f {
							s.do(r)
						}
					}
					if f == pressIn {
						r.pressAt(float32(r.size.Y)*float32(pressIn+1)/14, fmt.Sprintf("press in frame %d", f))
					} else {
						r.frame()
					}
					if r.l.heights.ver != ver {
						lastMove, ver = f, r.l.heights.ver
					}
					r.check(fmt.Sprintf("frame %d of the window", f))
					ln := &r.l.lane
					if !ln.pass.on && !ln.list[ln.cur].moved && !r.l.heights.measuring() {
						settled = f
						break
					}
					if bound := lastMove + listTickSettle(len(ln.order)); f > bound {
						t.Fatalf("not settled %d frames after the last move (frame %d; bound listTickSettle = %d)", f-lastMove, lastMove, bound-lastMove)
					}
				}
				if settled < 0 {
					t.Fatal("never settled")
				}
				if pressIn >= 1 && pressIn <= settled && r.presses != 1 {
					t.Fatalf("premise: a press and a drag in frame %d of the window", pressIn)
				}
				if pressIn == 0 && settled < 2 {
					t.Fatalf("premise: a window of frames (settled at %d)", settled)
				}
				// settled: every item there and not folded has its tick, exactly
				tops, _ := r.geometry()
				want := 0
				for i := 0; i < r.l.snap.Len(); i++ {
					if it := r.l.snap.Item(i); !it.Folded {
						want++
					}
				}
				if len(r.l.lane.ticks) != want {
					t.Fatalf("settled with %d ticks shown, want %d", len(r.l.lane.ticks), want)
				}
				for _, tk := range r.l.lane.ticks {
					if y := tops[ItemID(tk.Color)]; math.Abs(tk.Y-y) > 0.01 {
						t.Fatalf("settled: item %d's tick at %v px, its row at %v", tk.Color, tk.Y, y)
					}
				}
			}
		})
	}
}

// The patch's frame does the patch's items, not every item with a tick:
// flat from 150 to 1200 blocks (8x).
func TestStage03bLaneTicksPatchFrameFlat(t *testing.T) {
	var got []int64
	for _, nb := range []int{150, 1200} {
		r := newSettleRig(t, nb)
		r.rest()
		r.replace(nb/2, func(j int) bool { return j < 2 })
		work.Start()
		done := work.Call()
		r.frame()
		done()
		got = append(got, work.Stop()[work.Items])
	}
	t.Logf("the patch's frame: %d items of work at 600 ticked items, %d at 4800", got[0], got[1])
	if got[1] > got[0]+got[0]/2+64 {
		t.Fatalf("the patch's frame grew with the ticked items: %d at 600, %d at 4800", got[0], got[1])
	}
}

// A move of less than a lane px (a big list) holds nothing back: the ticks
// of an item folded, or of a block taken out, are taken down in the
// patch's own frame, not left to the pass.
func TestStage03bLaneTicksTakenDownAtOnce(t *testing.T) {
	for _, how := range []string{"fold", "take out"} {
		t.Run(how, func(t *testing.T) {
			r := newSettleRig(t, 600)
			r.rest()
			var gone []ItemID
			switch how {
			case "fold":
				r.replace(300, func(j int) bool { return j == 1 })
				gone = []ItemID{r.blocks[300].items[1].ID}
			case "take out":
				gone = r.remove(300)
			}
			r.frame()
			ln := &r.l.lane
			if !ln.pass.on {
				t.Fatal("premise: a pass under way (the ticks are placed again over the frames after)")
			}
			if f := &ln.list[ln.cur]; !f.moved || f.drift*float64(r.size.Y)/r.l.heights.total().Px() >= 1 {
				t.Fatal("premise: the rows moved by less than a lane px: nothing held back")
			}
			for f := 0; ln.pass.on && f < 40; f++ {
				r.check(fmt.Sprintf("frame %d of the window", f))
				for _, tk := range ln.ticks {
					for _, id := range gone {
						if ItemID(tk.Color) == id {
							t.Fatalf("frame %d of the window: item %d's tick is painted", f, id)
						}
					}
				}
				r.frame()
			}
		})
	}
}
