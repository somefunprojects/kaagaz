package rowtree

import (
	"cmp"
	"fmt"
	"math"
	"slices"

	"github.com/somefunprojects/kaagaz/sumtree"
)

// Every structural edit works the same way. It copies the few items around
// the lines it touches into a window, rewrites that slice with ordinary
// slice code, and commits it: the window is put into canonical form and
// spliced back over the items it was copied from.
//
// Canonical form is what makes the tree a function of its content, however
// that content was reached: no empty runs, no two adjacent runs that could
// be one, every group of blocks between two runs sorted (Below blocks of
// the line before, then Above blocks of the line after, each by Order then
// ID), and every block's hidden flag equal to its line's.

// window is a copy of items [from, to) of a tree. It always holds whole
// lines with all their blocks: it starts with the Above blocks of its
// first line (or the run holding it) and ends with the Below blocks of its
// last.
type window struct {
	from, to int
	line     int    // buffer line at which the window's first run starts
	lo       uint64 // label of the last block before the window, 0 if none
	start    cursor // at item from
	end      cursor // at item to
	items    []item
}

// open returns the window an edit of lines first..last needs: those lines
// and one more on each side, so that the edit can move blocks onto the
// neighbours and merge runs with them. first may be last+1, for an edit
// between two lines.
func (t Tree) open(first, last int) window {
	n := t.Count()
	first, last = max(first-1, 0), min(last+1, n-1)
	if n == 0 {
		last = 0 // only blocks: take them all
	}
	// The first item that reaches line first is the run holding it or,
	// when a run ends just above it, that run: skip it and its Below
	// blocks.
	c, before := sumtree.SeekBy(t.items, byEdge, func(e edge) bool { return e.lines >= first })
	if it, ok := c.Item(); ok && !it.isBlock() && before.lines+it.lines == first {
		before.lines = first
		c.Next()
		for it, ok = c.Item(); ok && it.isBlock() && it.side == Below; it, ok = c.Item() {
			before.label = it.label
			c.Next()
		}
	}
	w := window{from: c.Index(), line: before.lines, lo: before.label, start: c, items: make([]item, 0, 8)}
	// Take items until line last and its Below blocks are in.
	for end := before.lines; ; c.Next() {
		it, ok := c.Item()
		if !ok || end > last && !(it.isBlock() && it.side == Below) {
			break
		}
		w.items = append(w.items, it)
		end += it.lines
	}
	w.to, w.end = c.Index(), c
	return w
}

// cut makes a run start at line, splitting one if it has to, and returns
// that run's index in w.items, or len(w.items) if line is just past the
// window. line must not be above the window.
func (w *window) cut(line int) int {
	at := w.line
	for i := range w.items {
		it := &w.items[i]
		if it.isBlock() {
			continue
		}
		if at == line {
			return i
		}
		if line < at+it.lines {
			tail := *it
			tail.lines = at + it.lines - line
			it.lines = line - at
			w.items = slices.Insert(w.items, i+1, tail)
			return i + 1
		}
		at += it.lines
	}
	return len(w.items)
}

// lineStart returns the index of the first item of the line whose run is
// at index run: the first of the Above blocks in front of it.
func (w *window) lineStart(run int) int {
	for run > 0 && w.items[run-1].isBlock() && w.items[run-1].side == Above {
		run--
	}
	return run
}

// canon puts the window into canonical form.
func (w *window) canon() {
	out := w.items[:0]
	runs := 0
	for _, it := range w.items {
		if !it.isBlock() {
			if it.lines == 0 {
				continue
			}
			if k := len(out) - 1; k >= 0 && out[k].sameRun(&it) {
				out[k].lines += it.lines
				continue
			}
			runs++
		}
		out = append(out, it)
	}
	w.items = out

	// With no lines anywhere the window is every block there is, and they
	// stack Above ones first. Otherwise a group's Below blocks belong to
	// the run before it and come first.
	first := Below
	if runs == 0 {
		first = Above
	}
	for i := 0; i < len(out); i++ {
		if !out[i].isBlock() {
			continue
		}
		j := i + 1
		for j < len(out) && out[j].isBlock() {
			j++
		}
		group := out[i:j]
		if len(group) > 1 {
			slices.SortFunc(group, func(a, b item) int {
				if a.side != b.side {
					if a.side == first {
						return -1
					}
					return 1
				}
				return cmp.Or(cmp.Compare(a.order, b.order), cmp.Compare(a.id, b.id))
			})
		}
		for k := range group {
			b := &group[k]
			switch {
			case b.side == Below && i > 0:
				b.hidden = out[i-1].depth > 0
			case b.side == Above && j < len(out):
				b.hidden = out[j].depth > 0
			default:
				b.hidden = false
			}
		}
		i = j
	}
}

// headless reports whether, in a canonical window, hidden lines follow a
// visible line that has no rows: a fold whose header has nowhere to show
// the placeholder. A window holds a line more than the edit touches on
// each side, so every pair of neighbours the edit can have changed is in
// it.
func (w *window) headless() bool {
	var prev *item
	for i := range w.items {
		it := &w.items[i]
		if it.isBlock() {
			continue
		}
		if prev != nil && prev.depth == 0 && prev.rows == 0 && it.depth > 0 {
			return true
		}
		prev = it
	}
	return false
}

// commit returns t with the window's items in place of the ones it was
// opened over. With rule set it refuses, changing nothing, a window that
// is headless.
func (t Tree) commit(w *window, rule bool) (Tree, error) {
	w.canon()
	if rule && w.headless() {
		return t, ErrHeaderRows
	}
	ok := t.relabel(w)

	// Most of a window usually comes back unchanged: it was opened wide
	// enough for the worst case. Replacing only what differs keeps the
	// edit inside one tree leaf far more often.
	from, to, ins := w.from, w.to, w.items
	for c := w.start; from < to && len(ins) > 0; c.Next() {
		if it, _ := c.Item(); it != ins[0] {
			break
		}
		from, ins = from+1, ins[1:]
	}
	for c := w.end; from < to && len(ins) > 0; {
		c.Prev()
		if it, _ := c.Item(); it != ins[len(ins)-1] {
			break
		}
		to, ins = to-1, ins[:len(ins)-1]
	}
	t.items = t.items.Splice(from, to, ins...)
	if !ok {
		t = t.relabelAll()
	}
	return t, nil
}

// Splice follows a buffer change: del lines are removed at line at, and
// ins new lines of one default row each are put there; new lines that come
// between two lines without rows have no rows either. See the package
// comment for what happens to wraps, folds and blocks on removed lines.
// It panics unless 0 <= at and at+del <= Count. If the tree would have more
// than MaxLines lines the splice is refused with ErrTooManyLines (see Err).
func (t Tree) Splice(at, del, ins int) Tree {
	if t.lost() {
		return t
	}
	n := t.Count()
	if at < 0 || del < 0 || ins < 0 || at > n-del {
		panic(fmt.Sprintf("rowtree: Splice(%d, %d, %d) on %d lines", at, del, ins, n))
	}
	if ins > MaxLines-(n-del) {
		return t.refuse("Splice", ErrTooManyLines)
	}
	if del == 0 && ins == 0 {
		return t
	}
	w := t.open(at, at+del-1)
	fresh := item{lines: ins, rows: 1}

	// Take out the removed lines with everything attached to them.
	r0 := w.cut(at)
	r1 := w.cut(at + del)
	g0, g1 := w.lineStart(r0), w.lineStart(r1)
	if n == 0 {
		g0, g1 = 0, len(w.items) // only blocks, which the new lines take
	}
	var orphans []item
	visibleRemoved := false
	for _, it := range w.items[g0:g1] {
		if it.isBlock() {
			orphans = append(orphans, it)
		} else if it.depth == 0 {
			visibleRemoved = true
		}
	}

	// New lines are hidden only if both neighbours are. If a fold lost
	// its header, the rest of it is shown below, so the lines are not
	// hidden either.
	//
	// New lines have no rows only if neither neighbour has any: they are
	// then inside a paragraph laid out as one flow, or behind a widget that
	// stands in for the lines around them, and a row of their own would
	// show text in the middle of it.
	var above, below uint16
	rowless := 0
	for i := g0 - 1; i >= 0; i-- {
		if !w.items[i].isBlock() {
			above = w.items[i].depth
			if w.items[i].rows == 0 {
				rowless++
			}
			break
		}
	}
	if r1 < len(w.items) {
		below = w.items[r1].depth
		if w.items[r1].rows == 0 {
			rowless++
		}
	}
	headerLost := visibleRemoved && below > 0
	if !headerLost {
		fresh.depth = min(above, below)
	}
	if rowless == 2 {
		fresh.rows = 0
	}
	w.items = slices.Replace(w.items, g0, g1, fresh)

	// Re-home the blocks at the gap, never across a line that stays: Above
	// blocks onto the line after the gap, Below blocks onto the line
	// before it (the last new line, if there are new lines). At an end of
	// the window only one of the two exists, and it takes both kinds.
	// Where in a group of blocks they are inserted does not matter: canon
	// sorts each group.
	if left := n - del + ins; left > 0 {
		for i := range orphans {
			switch {
			case at == left:
				orphans[i].side = Below
			case at+ins == 0:
				orphans[i].side = Above
			}
		}
		i := w.cut(at)
		for _, b := range orphans {
			if b.side == Above {
				w.items = slices.Insert(w.items, i, b)
			}
		}
		i = w.cut(at + ins)
		for _, b := range orphans {
			if b.side == Below {
				w.items = slices.Insert(w.items, i, b)
			}
		}
	} else {
		w.items = append(w.items, orphans...)
	}

	// With the header lost the hidden lines are, for a moment, under
	// whatever line is above the gap; the rule about headers is checked
	// once they are shown.
	u, err := t.commit(&w, !headerLost)
	if err == nil && headerLost {
		_, last, _ := u.HiddenRange(at + ins)
		u, err = u.setRuns(at+ins, last, show)
	}
	return t.settle(u, "Splice", err)
}

// SetWrap records that line occupies rows wrap rows. Zero is allowed: the
// line then starts no row and has no height, though it is not hidden and
// its blocks still show. That is a source line in the middle of a
// paragraph laid out as one flow, or a line behind a widget that stands in
// for it. A line that hidden lines are folded under cannot have zero rows:
// that is refused with ErrHeaderRows (see Err). It panics if line is out of
// range or rows is negative or above MaxInt32.
func (t Tree) SetWrap(line, rows int) Tree {
	if t.lost() {
		return t
	}
	t.checkLine(line)
	return t.SetWraps(line, line, rows)
}

// SetWraps is SetWrap for every line in first..last, in O(log n) plus the
// nodes in the range. To replace a range of lines by a widget, header line
// included, give the lines zero rows and put the widget in a block Above
// the first of them; unlike a fold, such a range has no header to lose and
// stays as it is until its lines are set again. It panics unless
// 0 <= first <= last < Count.
func (t Tree) SetWraps(first, last, rows int) Tree {
	if t.lost() {
		return t
	}
	if rows < 0 || rows > math.MaxInt32 {
		panic(fmt.Sprintf("rowtree: %d wrap rows", rows))
	}
	t.checkRange(first, last)
	u, err := t.setRuns(first, last, func(run *item) error {
		run.rows = int32(rows)
		return nil
	})
	return t.settle(u, "SetWraps", err)
}

// SetRowHeight gives line's rows a height of their own, for lines set in a
// different font size, or for a line of one row whose height was measured.
// A height of 0 returns the line to the default. It panics if line is out
// of range or the height is negative, infinite or NaN.
func (t Tree) SetRowHeight(line int, height float64) Tree {
	if t.lost() {
		return t
	}
	h := toUnits(height)
	t.checkLine(line)
	u, err := t.setRuns(line, line, func(run *item) error {
		run.h = h
		return nil
	})
	return t.settle(u, "SetRowHeight", err)
}

// ResetWraps returns every line to one row, lines without rows included,
// as after a change of window width, when no wrap count is known any
// more. It costs O(nodes).
func (t Tree) ResetWraps() Tree {
	if t.lost() {
		return t
	}
	w := window{to: t.items.Len(), items: t.all()}
	for i := range w.items {
		if !w.items[i].isBlock() {
			w.items[i].rows = 1
		}
	}
	w.canon()
	u := t
	u.items = sumtree.FromSlice(w.items)
	return t.settle(u, "ResetWraps", nil)
}

// ResetRowHeights returns every line to the tree's default row height,
// as after a change of font size (zoom), when custom per-line heights are
// stale. Blocks keep their heights. It costs O(nodes).
func (t Tree) ResetRowHeights() Tree {
	if t.lost() {
		return t
	}
	w := window{to: t.items.Len(), items: t.all()}
	for i := range w.items {
		if !w.items[i].isBlock() {
			w.items[i].h = 0
		}
	}
	w.canon()
	u := t
	u.items = sumtree.FromSlice(w.items)
	return t.settle(u, "ResetRowHeights", nil)
}

// SetDefaultRowHeight changes the height of every row that has no height
// of its own, in O(1): zoom. It panics if the height is negative,
// infinite or NaN.
func (t Tree) SetDefaultRowHeight(height float64) Tree {
	if t.lost() {
		return t
	}
	h := toUnits(height)
	// What settle does, without a second tree. Only a taller row can pass
	// the limit.
	if h > t.rowH {
		if s := t.items.Summary(); s.height(h) > maxTotal {
			return t.refuse("SetDefaultRowHeight", nil)
		}
	}
	t.rowH = h
	return t
}

// Fold hides lines first+1..last under the header line first, one level
// deeper than they were. Folding a single line (first == last) does
// nothing. A fold is refused (see Err) with ErrHeaderRows if first is a
// visible line without rows, which could not show the fold, and with
// ErrFoldDepth if a line is under MaxFoldDepth folds already. It panics
// unless 0 <= first <= last < Count.
func (t Tree) Fold(first, last int) Tree {
	if t.lost() {
		return t
	}
	t.checkRange(first, last)
	u, err := t.setRuns(first+1, last, deepen)
	return t.settle(u, "Fold", err)
}

// Unfold undoes one Fold of the same range: lines first+1..last are
// hidden one level less, and show again once no fold covers them. Lines
// that are not hidden stay as they are. If that would show a line without
// rows and leave the lines after it hidden, it is refused with
// ErrHeaderRows (see Err); Unhide shows them all. It panics unless
// 0 <= first <= last < Count.
func (t Tree) Unfold(first, last int) Tree {
	if t.lost() {
		return t
	}
	t.checkRange(first, last)
	u, err := t.setRuns(first+1, last, func(run *item) error {
		run.depth = max(run.depth, 1) - 1
		return nil
	})
	return t.settle(u, "Unfold", err)
}

// Unhide shows line, however deeply folded, together with the whole
// unbroken stretch of hidden lines around it (see HiddenRange). Use it
// when the caret must go to a hidden line. It panics if line is out of
// range.
func (t Tree) Unhide(line int) Tree {
	if t.lost() {
		return t
	}
	t.checkLine(line)
	first, last, ok := t.HiddenRange(line)
	if !ok {
		return t
	}
	u, err := t.setRuns(first, last, show)
	return t.settle(u, "Unhide", err)
}

func show(run *item) error {
	run.depth = 0
	return nil
}

func deepen(run *item) error {
	if run.depth == MaxFoldDepth {
		return ErrFoldDepth
	}
	run.depth++
	return nil
}

// setRuns applies set to the runs that make up lines first..last, which
// are cut out of their neighbours first. If that leaves hidden lines under
// a line without rows it changes nothing and says so, as it does if set
// refuses a run.
func (t Tree) setRuns(first, last int, set func(run *item) error) (Tree, error) {
	if first > last {
		return t, nil
	}
	w := t.open(first, last)
	r0 := w.cut(first)
	r1 := w.cut(last + 1)
	for i := r0; i < r1; i++ {
		if it := &w.items[i]; !it.isBlock() {
			if err := set(it); err != nil {
				return t, err
			}
		}
	}
	return t.commit(&w, true)
}

func (t Tree) checkRange(first, last int) {
	if first < 0 || first > last || last >= t.Count() {
		panic(fmt.Sprintf("rowtree: line range [%d, %d] on %d lines", first, last, t.Count()))
	}
}

// all returns a copy of every item.
func (t Tree) all() []item {
	out := make([]item, 0, t.items.Len())
	c := t.items.Seek(func(summary) bool { return true })
	for it, ok := c.Item(); ok; it, ok = c.Item() {
		out = append(out, it)
		c.Next()
	}
	return out
}
