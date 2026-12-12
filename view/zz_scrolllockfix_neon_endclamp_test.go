package view

import (
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
)

type neonPinSnap struct {
	items   []Item
	pinHead map[int]int
	pinCard map[int]int
}

func (s *neonPinSnap) Len() int        { return len(s.items) }
func (s *neonPinSnap) Item(i int) Item { return s.items[i] }
func (s *neonPinSnap) PinHead(i int) (int, bool) {
	h, ok := s.pinHead[i]
	return h, ok
}
func (s *neonPinSnap) PinCard(i int) (int, bool) {
	c, ok := s.pinCard[i]
	return c, ok
}

type neonPinSrc struct{ snap SourceSnapshot }

func (s *neonPinSrc) Snapshot() SourceSnapshot { return s.snap }

// BIG: when ai < last and d < vh, List.Frame skips l.boxed(last) before
// computing end. When the unboxed last item has EstLines=1 (one logical line
// that wraps to 24 rows, 432px tall) under a pinned header, ScrollToItemAt or
// a downward wheel fling landing with ai < last and d < pinRes(last) computes
// end from the 1-line estimate (-pinRes) and permanently clamps the view back
// up to y = pinRes instead of landing at the asked offset inside the 432px
// item (regressing editor, even after frames settle).
func TestZZScrollLockFixNeonEndClampUnboxedWrappedLastClampedBack(t *testing.T) {
	for _, via := range []string{"ScrollToItemAt", "wheel-fling"} {
		t.Run(via, func(t *testing.T) {
			docA := newDoc(t, lines(40, "alpha"))
			docB := newDoc(t, strings.Repeat("word ", 120))
			snap := &neonPinSnap{
				items: []Item{
					headItem(1, HeadFile, HeadCell{Role: CellPath, Text: "a.go"}),
					{ID: 2, Card: 1, Kind: TextWindow, EstLines: 40, Text: &TextItem{Doc: docA, Path: "a.go"}},
					headItem(3, HeadFile, HeadCell{Role: CellPath, Text: "b.go"}),
					{ID: 4, Card: 3, Kind: TextWindow, EstLines: 1, Text: &TextItem{Doc: docB, Path: "b.go"}},
				},
				pinHead: map[int]int{0: 0, 1: 0, 2: 2, 3: 2},
				pinCard: map[int]int{},
			}
			l := NewList(&neonPinSrc{snap: snap}, port.FontSpec{Family: "mono", Size: 12})
			l.Wrap = true
			t.Cleanup(l.Close)
			h, c, sh := &nopHost{}, &recCanvas{}, fakeShaper{W: 8}
			now := time.Unix(1000, 0)
			settle := func() {
				for range 6 {
					h.invalidations = 0
					now = now.Add(16 * time.Millisecond)
					l.Frame(h, port.FrameInfo{Now: now, Size: port.Point{X: 300, Y: 200}, Scale: 1}, c, sh)
					if h.invalidations == 0 {
						return
					}
				}
			}
			settle()
			if l.eds[4] != nil {
				t.Fatal("premise: item 4 should not be boxed while off-screen")
			}
			pinH := float32(l.pinRes(3).Px())
			wantTop := pinH - 15
			if via == "ScrollToItemAt" {
				l.ScrollToItemAt(4, ToUnits(15))
			} else {
				totalAbove := l.height(snap.items[0]) + l.height(snap.items[1]) + l.height(snap.items[2])
				fling := float32((totalAbove - ToUnits(float64(wantTop))).Px())
				l.Event(h, port.ScrollEvent{Pos: port.Point{X: 50, Y: 50}, Delta: port.Point{Y: fling}})
			}
			settle()
			r4, ok4 := l.ItemRect(4)
			if !ok4 || r4.Min.Y > wantTop+1 || r4.Min.Y < wantTop-1 {
				t.Fatalf("%s into unboxed wrapped last item (real height %v): settled at y=%v, want y=%v (pinH=%v)",
					via, l.height(snap.items[3]).Px(), r4.Min.Y, wantTop, pinH)
			}
		})
	}
}

// SMALL: when the last unfolded item is a folded card header (HeadItem) under
// a pinned file header, the end clamp subtracts l.lineH (18px) instead of the
// header's band height (30px), permanently clipping the top 12px of the card
// header's band (and in a narrow pane where the header wraps, its entire top
// row with tick/fold controls) behind the pinned file header.
func TestZZScrollLockFixNeonEndClampFoldedCardHeadClippedUnderPin(t *testing.T) {
	docA := newDoc(t, lines(40, "alpha"))
	docB := newDoc(t, lines(10, "beta"))
	cardHead := headItem(3, HeadItem, HeadCell{Role: CellPath, Text: "func foo()"})
	cardHead.Head.Folded = true
	snap := &neonPinSnap{
		items: []Item{
			headItem(1, HeadFile, HeadCell{Role: CellPath, Text: "a.go"}),
			{ID: 2, Card: 1, Kind: TextWindow, EstLines: 40, Text: &TextItem{Doc: docA, Path: "a.go"}},
			cardHead,
			{ID: 4, Card: 3, Folded: true, Kind: TextWindow, EstLines: 10, Text: &TextItem{Doc: docB, Path: "a.go"}},
		},
		pinHead: map[int]int{0: 0, 1: 0, 2: 0, 3: 0},
		pinCard: map[int]int{2: 2, 3: 2},
	}
	l := NewList(&neonPinSrc{snap: snap}, port.FontSpec{Family: "mono", Size: 12})
	t.Cleanup(l.Close)
	h, c, sh := &nopHost{}, &recCanvas{}, fakeShaper{W: 8}
	now := time.Unix(1000, 0)
	settle := func() {
		for range 6 {
			h.invalidations = 0
			now = now.Add(16 * time.Millisecond)
			l.Frame(h, port.FrameInfo{Now: now, Size: port.Point{X: 600, Y: 200}, Scale: 1}, c, sh)
			if h.invalidations == 0 {
				return
			}
		}
	}
	settle()
	for range 200 {
		l.Event(h, port.ScrollEvent{Pos: port.Point{X: 50, Y: 50}, Delta: port.Point{Y: 20}})
		settle()
	}
	_, pr, pinned := l.PinnedHead()
	r3, ok3 := l.ItemRect(3)
	if !pinned || !ok3 {
		t.Fatalf("premise: expected pinned file header (%v) and visible card header (%v)", pinned, ok3)
	}
	gap, _ := l.Style.headSize(HeadItem)
	bandTop := r3.Min.Y + float32(gap)
	if bandTop < pr.Max.Y-0.5 {
		t.Fatalf("folded card header band top=%v is clipped behind pinned file header bot=%v (r=%v, pin=%v)",
			bandTop, pr.Max.Y, r3, pr)
	}
}
