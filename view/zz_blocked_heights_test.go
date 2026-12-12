package view

import (
	"fmt"
	"math/rand"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/internal/work"
	"github.com/somefunprojects/kaagaz/port"
)

// A snapshot made of blocks (view.Blocked: a review's file runs, R103
// Stage 0 part 3) keeps, in the next one, the heights of every block shown
// again: what the list's index says (every item's top, the total, the item
// at a place) equals the index a list taken in that snapshot afresh makes,
// after random sequences of blocks replaced, put in, taken out and folded.

type blk struct {
	key   uint64
	items []Item
}

type blockedSnap struct {
	blocks []*blk
	starts []int
	n      int
}

func newBlockedSnap(bs []*blk) *blockedSnap {
	s := &blockedSnap{blocks: bs}
	for _, b := range bs {
		s.starts = append(s.starts, s.n)
		s.n += len(b.items)
	}
	return s
}

func (s *blockedSnap) Len() int { return s.n }
func (s *blockedSnap) at(i int) (int, int) {
	for k := len(s.starts) - 1; k >= 0; k-- {
		if s.starts[k] <= i && len(s.blocks[k].items) > 0 {
			return k, i - s.starts[k]
		}
	}
	return 0, i
}
func (s *blockedSnap) Item(i int) Item { k, j := s.at(i); return s.blocks[k].items[j] }
func (s *blockedSnap) Blocks() int     { return len(s.blocks) }
func (s *blockedSnap) Block(k int) (uint64, any, int, int) {
	return s.blocks[k].key, s.blocks[k], s.starts[k], len(s.blocks[k].items)
}
func (s *blockedSnap) BlockAt(i int) int { k, _ := s.at(i); return k }

type blockedSrc struct{ snap SourceSnapshot }

func (s *blockedSrc) Snapshot() SourceSnapshot { return s.snap }

// blockedList is a list over src at rest after a frame.
func blockedList(t *testing.T, snap SourceSnapshot) (*List, *blockedSrc, func()) {
	src := &blockedSrc{snap: snap}
	l := NewList(src, port.FontSpec{Family: "mono", Size: 12})
	t.Cleanup(l.Close)
	h := &nopHost{}
	frame := func() {
		for i := 0; i < 4; i++ {
			h.invalidations = 0
			l.Frame(h, port.FrameInfo{Now: time.Unix(1000, 0), Size: port.Point{X: 300, Y: 200}, Scale: 1}, &recCanvas{}, fakeShaper{W: 8})
			if h.invalidations == 0 {
				break
			}
		}
	}
	frame()
	return l, src, frame
}

func TestZZBlockedHeightsCarry(t *testing.T) {
	r := rand.New(rand.NewSource(3))
	id := ItemID(1)
	mk := func(n int) *blk {
		b := &blk{}
		for j := 0; j < n; j++ {
			kind := []HeadKind{HeadFile, HeadItem, HeadNotice}[r.Intn(3)]
			cells := []HeadCell{{Role: CellPath, Text: fmt.Sprintf("row %d %s", id, string(make([]byte, r.Intn(90))))}}
			b.items = append(b.items, Item{ID: id, Kind: Header, Head: &HeadRow{Kind: kind, Cells: cells, Wrap: true}, Folded: r.Intn(6) == 0})
			id++
		}
		return b
	}
	var bs []*blk
	for k := 0; k < 60; k++ {
		b := mk(r.Intn(6))
		b.key = uint64(k+1) << 32
		bs = append(bs, b)
	}
	l, src, frame := blockedList(t, newBlockedSnap(bs))
	for step := 0; step < 200; step++ {
		k := r.Intn(len(bs))
		switch r.Intn(4) {
		case 0, 1: // a block made again in its place
			n := mk(r.Intn(8))
			n.key = bs[k].key
			bs = append(append(append([]*blk(nil), bs[:k]...), n), bs[k+1:]...)
		case 2: // a block put in before k
			lo := uint64(0)
			if k > 0 {
				lo = bs[k-1].key
			}
			n := mk(r.Intn(5))
			n.key = lo + (bs[k].key-lo)/2
			if n.key == lo {
				continue
			}
			bs = append(append(append([]*blk(nil), bs[:k]...), n), bs[k:]...)
		default: // a block taken out
			if len(bs) > 2 {
				bs = append(append([]*blk(nil), bs[:k]...), bs[k+1:]...)
			}
		}
		snap := newBlockedSnap(bs)
		src.snap = snap
		work.Start()
		frame()
		got := work.Stop()
		fl, _, _ := blockedList(t, snap)
		a, b := l.syncHeights(), fl.syncHeights()
		for i := 0; i <= snap.Len(); i++ {
			if a.prefix(i) != b.prefix(i) {
				t.Fatalf("step %d: item %d's top %v, a list made afresh says %v", step, i, a.prefix(i), b.prefix(i))
			}
		}
		if a.total() != b.total() {
			t.Fatalf("step %d: total %v, afresh %v", step, a.total(), b.total())
		}
		for u := Units(0); u < a.total(); u += a.total()/50 + 1 {
			ia, ra := a.find(u)
			ib, rb := b.find(u)
			if ia != ib || ra != rb {
				t.Fatalf("step %d: at %v: item %d+%v, afresh %d+%v", step, u, ia, ra, ib, rb)
			}
		}
		_ = got
	}
}
