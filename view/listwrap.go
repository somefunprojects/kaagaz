package view

import (
	"sort"

	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/rope"
)

// The wrapped rows of the items' lines, off the screen.
//
// With soft wrap a line's row count is known only once it has been laid
// out (wrap.go); until then the row tree holds an estimate, one row or the
// count from another width or text. A frame lays out the lines it paints,
// so an item's height, and with it the list's extent, the thumb and every
// tick below, was a function of which of its lines some earlier frame
// happened to paint: of the order things landed in, so of the load
// (loop-demo 11-draft, 2026-11-27). measureWraps lays out the rest of the
// kept editors' windows, listWrapLines lines a frame (R102: a frame's
// work does not grow with the review), so the heights come to the laid
// out counts whatever was painted; syncHeights then sees each change
// (every kept editor is measured each frame) and the lane places its
// ticks again. A walk starts over at its window's first line when the
// text, the width, the row height or the window changes. Lines longer
// than longLineBytes are not laid out off the screen (their layout grows
// with the line): they keep their estimate until painted.

// listWrapLines is the lines a frame lays out off the screen, all of a
// list's editors together.
const listWrapLines = 64

// listWrapRanges is how many measured ranges a walk keeps apart; past it
// the shortest are forgotten (laid out again: only work, never a line
// skipped).
const listWrapRanges = 64

// wrapWalk is one editor's walk over its window's lines: the set of lines
// laid out at its key and rev (got), carried through edits (an edited line
// leaves it). The window is not part of it: what the walk lays out is the
// window's lines not in got, whatever the window did since (grew, shrank,
// moved and came back), so no change of the window drops a line that was
// never laid out. A new width, row height or indent empties it.
type wrapWalk struct {
	key    wrapKey
	rev    buffer.Rev
	got    [][2]int // lines (inclusive) laid out at rev, sorted, apart
	gotOff [][2]int // got at rev as offsets: a range's first line start, last line end
	ok     bool     // the walk has a place (a first frame made it)
	anchor int      // the line it walks outwards from, this frame (the one nearest the screen)
}

type wrapKey struct {
	w, lineH float32
	ind      int
}

// follow carries the walk from its revision to the editor's: each range
// through the edits since, less the lines the edits touched. It reports
// false when the edits cannot be had (the walk starts over).
func (wk *wrapWalk) follow(e *Editor) bool {
	cs, err := e.snap.ChangesSince(wk.rev)
	if err != nil {
		return false
	}
	t := e.text
	at := func(off int, bias rope.Bias) (int, bool) {
		r, err := e.snap.Resolve(buffer.Stamped{Rev: wk.rev, Off: off, Bias: bias})
		if err != nil {
			return 0, false
		}
		return t.OffsetToPoint(r).Line, true
	}
	var got [][2]int
	for _, r := range wk.gotOff {
		a, ok1 := at(r[0], rope.Right)
		b, ok2 := at(r[1], rope.Left)
		if !ok1 || !ok2 {
			return false
		}
		if a <= b {
			got = append(got, [2]int{a, b})
		}
	}
	var cut [][2]int // the lines the edits touched, in order
	delta := 0
	for _, ed := range cs.Edits() {
		ns := ed.Start + delta
		delta += len(ed.Text) - (ed.End - ed.Start)
		cut = append(cut, [2]int{t.OffsetToPoint(ns).Line, t.OffsetToPoint(ns + len(ed.Text)).Line})
	}
	wk.got = rangesMinus(got, cut)
	return true
}

// keep records the walk's ranges as offsets of the editor's text now.
func (wk *wrapWalk) keep(e *Editor) {
	t := e.text
	n := t.LineCount()
	first, last := walkWindow(e)
	wk.rev, wk.ok = e.rev, true
	if len(wk.got) > listWrapRanges {
		wk.got = rangesCap(wk.got, wk.anchor, first, last)
	}
	wk.gotOff = wk.gotOff[:0]
	for _, r := range wk.got {
		wk.gotOff = append(wk.gotOff, [2]int{t.LineStart(min(r[0], n-1)), t.LineEnd(min(r[1], n-1))})
	}
}

// left is how many lines of first..last are not in got.
func (wk *wrapWalk) left(first, last int) int {
	n := max(0, last-first+1)
	for _, r := range wk.got {
		n -= max(0, min(r[1], last)-max(r[0], first)+1)
	}
	return n
}

// rangesAdd adds line i to rs (sorted, apart, inclusive).
func rangesAdd(rs [][2]int, i int) [][2]int {
	k := 0
	for k < len(rs) && rs[k][1] < i-1 {
		k++
	}
	switch {
	case k == len(rs) || rs[k][0] > i+1:
		rs = append(rs, [2]int{})
		copy(rs[k+1:], rs[k:])
		rs[k] = [2]int{i, i}
	case rs[k][0] <= i && i <= rs[k][1]:
	case rs[k][0] == i+1:
		rs[k][0] = i
	default: // rs[k][1] == i-1
		rs[k][1] = i
		if k+1 < len(rs) && rs[k+1][0] == i+1 {
			rs[k][1] = rs[k+1][1]
			rs = append(rs[:k+1], rs[k+2:]...)
		}
	}
	return rs
}

// rangesMinus takes the lines of cut (inclusive ranges, in order, maybe
// overlapping) out of rs in one sweep: O(len(rs)+len(cut)).
func rangesMinus(rs, cut [][2]int) [][2]int {
	if len(cut) == 0 {
		return rs
	}
	out := make([][2]int, 0, len(rs)+len(cut))
	k := 0
	for _, r := range rs {
		for k < len(cut) && cut[k][1] < r[0] {
			k++
		}
		a := r[0]
		for j := k; j < len(cut) && cut[j][0] <= r[1]; j++ {
			if cut[j][0] > a {
				out = append(out, [2]int{a, cut[j][0] - 1})
			}
			a = max(a, cut[j][1]+1)
		}
		if a <= r[1] {
			out = append(out, [2]int{a, r[1]})
		}
	}
	return out
}

// rangesCap forgets ranges of rs down to listWrapRanges (their lines are
// laid out again: work, never a line skipped): those outside first..last
// first, then the farthest from anchor, the line the walk goes outwards
// from. The walk lays out the lines nearest anchor first, so the lines it
// has done next to anchor are one range, the nearest, and are never
// forgotten while any other is left: the walk always gets on. O(n log n).
func rangesCap(rs [][2]int, anchor, first, last int) [][2]int {
	dist := func(r [2]int, a int) int {
		switch {
		case r[1] < a:
			return a - r[1]
		case r[0] > a:
			return r[0] - a
		}
		return 0
	}
	idx := make([]int, len(rs))
	for i := range idx {
		idx[i] = i
	}
	sort.Slice(idx, func(a, b int) bool { // the ones to forget first
		ra, rb := rs[idx[a]], rs[idx[b]]
		oa, ob := ra[1] < first || ra[0] > last, rb[1] < first || rb[0] > last
		if oa != ob {
			return oa
		}
		return dist(ra, anchor) > dist(rb, anchor)
	})
	drop := make([]bool, len(rs))
	for _, i := range idx[:len(rs)-listWrapRanges] {
		drop[i] = true
	}
	out := rs[:0]
	for i, r := range rs {
		if !drop[i] {
			out = append(out, r)
		}
	}
	return out
}

// measureWraps lays out up to budget lines of the kept editors' windows
// that no walk has laid out at their text and width yet. It reports
// whether lines are left for the frames after, and whether it laid out
// any (row counts may have moved: the heights and ticks follow next frame).
func (l *List) measureWraps(budget int) (more, laid bool) {
	if !l.Wrap {
		return false, false
	}
	// the editors nearest the screen first, each from the line nearest it
	// outwards (a painted editor: its top line; one below the screen: its
	// first line; above it: its last). A painted editor is at the screen
	// only if it is in l.vis as a text item.
	type near struct {
		le         *listEd
		id         ItemID
		dist, side int // side: 0 painted, 1 below the screen, -1 above
	}
	lo, hi := -1, -1 // the items painted
	painted := map[ItemID]bool{}
	for _, v := range l.vis {
		if lo < 0 || v.idx < lo {
			lo = v.idx
		}
		hi = max(hi, v.idx)
		if v.text {
			painted[v.id] = true
		}
	}
	ns := make([]near, 0, len(l.eds))
	for id, le := range l.eds {
		n := near{le: le, id: id}
		if i, ok := l.at(id); ok && !painted[id] && lo >= 0 {
			switch {
			case i > hi:
				n.dist, n.side = i-hi, 1
			case i < lo:
				n.dist, n.side = lo-i, -1
			default:
				n.side = 1
			}
		}
		ns = append(ns, n)
	}
	sort.Slice(ns, func(a, b int) bool {
		if ns[a].dist != ns[b].dist {
			return ns[a].dist < ns[b].dist
		}
		return ns[a].id < ns[b].id
	})
	for _, n := range ns {
		le := n.le
		e := le.ed
		if e.lineH == 0 {
			continue // not shaped yet: its first frame lays it out
		}
		e.sync()
		e.syncWrap(l.size.X)
		if e.wrapW <= 0 {
			continue
		}
		first, last := walkWindow(e)
		k := wrapKey{w: e.wrapW, lineH: e.lineH, ind: e.wrapInd}
		wk := &le.wrap
		if !wk.ok || wk.key != k || (wk.rev != e.rev && !wk.follow(e)) {
			*wk = wrapWalk{key: k}
		}
		switch n.side {
		case 0:
			wk.anchor, _, _ = e.anchorRow() // the line at its top on the screen
		case 1:
			wk.anchor = first
		default:
			wk.anchor = last
		}
		wk.anchor = max(first, min(wk.anchor, last))
		// the window's lines not in got, outwards from the anchor
		dn, up := wk.anchor, wk.anchor-1
		for budget > 0 {
			dn, up = wk.skipDown(dn), wk.skipUp(up)
			i := -1
			switch {
			case dn <= last && (up < first || dn-wk.anchor <= wk.anchor-up):
				i, dn = dn, dn+1
			case up >= first:
				i, up = up, up-1
			}
			if i < 0 {
				break
			}
			ls := e.text.LineStart(i)
			if m := e.text.LineEnd(i) - ls; m <= longLineBytes {
				e.lnAt(i, ls, m)
			}
			budget-- // a long line passed over counts too: the walk is bounded in lines
			laid = true
			wk.got = rangesAdd(wk.got, i)
		}
		if wk.left(first, last) > 0 {
			more = true
		}
		wk.keep(e)
	}
	return more, laid
}

// skipDown is the first line from i down not in got; skipUp the first
// from i up.
func (wk *wrapWalk) skipDown(i int) int {
	k := sort.Search(len(wk.got), func(k int) bool { return wk.got[k][1] >= i })
	if k < len(wk.got) && wk.got[k][0] <= i {
		return wk.got[k][1] + 1
	}
	return i
}

func (wk *wrapWalk) skipUp(i int) int {
	k := sort.Search(len(wk.got), func(k int) bool { return wk.got[k][1] >= i })
	if k < len(wk.got) && wk.got[k][0] <= i {
		return wk.got[k][0] - 1
	}
	return i
}

// walkWindow is the lines of e a walk covers: its window, or all of it.
func walkWindow(e *Editor) (first, last int) {
	n := e.text.LineCount()
	first, last = 0, n-1
	if e.windowed() {
		first, last = min(e.win.First, n-1), min(e.win.Last, n-1)
	}
	return first, last
}

// SettleLeft is how much a settling list has still to do before its
// heights stop moving: the lines its walks have yet to lay out and the
// items whose heights are yet to be measured. It only falls while frames
// come and nothing changes, so a frame that leaves it where it was made no
// progress (testrig's settle bounds its frames by that, not by a count).
func (l *List) SettleLeft() int {
	n := 0
	for _, k := range l.heights.todo {
		bl := l.heights.blocks[k]
		n += len(bl.h) - bl.next
	}
	for _, le := range l.eds {
		if wk := &le.wrap; wk.ok {
			n += wk.left(walkWindow(le.ed))
		}
	}
	return n
}
