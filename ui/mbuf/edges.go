package mbuf

import (
	"slices"
	"strings"

	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/view"
)

// Edge counts (FASTLANE 2: expanding happens where the reader is reading).
// A live excerpt knows how many lines remain above its first line and
// below its last: up to the file's edge, or up to the nearest line
// another excerpt of the same file shows (lines no item shows yet). Its
// edge rows carry the view's expand control while a count is above 0
// (view.TextItem.More, MB.more), whose hint says the count and whose
// press shows a step of those lines, or what remains if fewer (ExpandEdge:
// never another item's). The keys (Show more lines above / below excerpt)
// are the control's press, for the excerpt with the caret: one step, one
// count. The head's ↑ ↓ grow by GrowStep up to the file's edge, into a
// neighbour too, and the clip merges them (step 6). They were
// rows of their own ("↓ 12 more lines") until the control (piece 9, front's
// ruling 2026-12-02: one way to show more lines in the review and in
// results).
//
// The counts are of the buffer's head when built, and counted again before
// a frame when a buffer moved (Recount): an agent's lines below an excerpt
// show in its count.

type edgeOf struct {
	i   int // the excerpt's text item in the build's items
	key string
	lv  *live
}

// edges is how many lines item lv could show more above and below in snap:
// up to the file's edges (lastLine: not the empty line after a final line
// break, which holds nothing to show), or to the nearest line another item
// on the same document shows (any of them, in any order: an item clipped
// to "shown above" shows none, and one a folded head hides is not there,
// front's ruling 2026-12-02). ok is false for an item with no line of its
// own ("shown above"), or not in snap. One item's: a press (ExpandEdge);
// a build or Recount counts a document's items together (countGroup).
func (lv *live) edges(snap *buffer.Snapshot) (above, below int, ok bool) {
	w, ok := lv.window(snap)
	if !ok || w.Hide {
		return 0, 0, false
	}
	lo, hi := 0, lastLine(snap)
	for _, o := range lv.same {
		if o == lv || o.hider != "" {
			continue
		}
		ow, ok := o.window(snap)
		if !ok || ow.Hide {
			continue
		}
		if ow.First < w.First {
			lo = max(lo, min(ow.Last, w.First-1)+1)
		}
		if ow.Last > w.Last {
			hi = min(hi, max(ow.First, w.Last+1)-1)
		}
	}
	return max(0, w.First-lo), max(0, hi-w.Last), true
}

// lastLine is the last line of snap with something to show: the empty
// line after a final line break is not one (the key and the control stop
// before it alike).
func lastLine(snap *buffer.Snapshot) int {
	t := snap.Text()
	n := t.LineCount()
	if n > 1 && t.LineStart(n-1) == t.Len() {
		n--
	}
	return max(0, n-1)
}

// countGroup keeps the edge counts of a document's live excerpts (group,
// one build's lv.same) in snap, all at once: what edges says of each, from
// one sort of the items shown, so a recount of n excerpts of one file is
// n log n, not n² (R102: Recount runs before a frame).
func countGroup(group []*live, snap *buffer.Snapshot) {
	type shown struct{ f, l int }
	var byF, byL []shown
	ws := make([]view.Window, len(group))
	oks := make([]bool, len(group))
	for i, lv := range group {
		w, ok := lv.window(snap)
		ws[i], oks[i] = w, ok && !w.Hide
		if oks[i] && lv.hider == "" {
			byF = append(byF, shown{w.First, w.Last})
		}
	}
	byL = append(byL, byF...)
	slices.SortFunc(byF, func(a, b shown) int { return a.f - b.f })
	slices.SortFunc(byL, func(a, b shown) int { return a.l - b.l })
	// maxL[i]: the furthest last line of byF[:i]; minF[i]: the nearest
	// first line of byL[i:]
	maxL, minF := make([]int, len(byF)+1), make([]int, len(byL)+1)
	maxL[0] = -1
	for i, x := range byF {
		maxL[i+1] = max(maxL[i], x.l)
	}
	top := lastLine(snap)
	minF[len(byL)] = top + 1
	for i := len(byL) - 1; i >= 0; i-- {
		minF[i] = min(minF[i+1], byL[i].f)
	}
	for i, lv := range group {
		lv.edgeRev = snap.Rev()
		if !oks[i] {
			lv.edgeN = [2]int{-1, -1}
			continue
		}
		w := ws[i]
		// items starting above w (w itself starts at w.First: not one)
		j, _ := slices.BinarySearchFunc(byF, w.First, func(x shown, f int) int { return x.f - f })
		lo := min(maxL[j], w.First-1) + 1
		// items ending below w
		k, _ := slices.BinarySearchFunc(byL, w.Last+1, func(x shown, l int) int { return x.l - l })
		hi := min(top, max(minF[k], w.Last+1)-1)
		lv.edgeN = [2]int{max(0, w.First-max(0, lo)), max(0, hi-w.Last)}
	}
}

// winMemo remembers, for one pass over the edge rows, each item's window
// per snapshot: edges asks every other item's window on the document, and
// each window reads the lines of its whole run (the clip), so without it a
// pass costs n³ line counts (500 excerpts of one file: ~26 s; find-3).
type winMemo struct {
	win map[*live]memoWin
}

type memoWin struct {
	snap *buffer.Snapshot
	w    view.Window
	ok   bool
}

// remember runs fn with lives' windows remembered; nothing is kept after.
func remember(lives map[string]*live, fn func()) {
	c := &winMemo{win: map[*live]memoWin{}}
	for _, lv := range lives {
		lv.memo = c
	}
	defer func() {
		for _, lv := range lives {
			lv.memo = nil
		}
	}()
	fn()
}

// countEdges keeps the edge counts of the live excerpts at, for the
// expand control (MB.more): each document's together (countGroup).
func (m *MB) countEdges(at []edgeOf) {
	if len(at) == 0 || !m.Edges {
		return
	}
	done := map[*live]bool{} // a group, by its first
	remember(m.lives, func() {
		for _, e := range at {
			if g := e.lv.same; len(g) > 0 && !done[g[0]] {
				done[g[0]] = true
				countGroup(g, g[0].Doc.Buf.Snapshot())
			}
		}
	})
}

// ExpandEdge is a press on item id's expand control (view.List.OnExpand)
// and the keys' step: GrowStep more lines that way, or as many as remain
// if fewer (the count its hint says, more): it shows only lines no item
// shows yet, never another item's (the head's ↑ ↓ grow into a neighbour;
// the clip merges). It reports whether id is a live excerpt.
func (m *MB) ExpandEdge(id view.ItemID, above bool) bool {
	lv := m.liveOf(id)
	if lv == nil {
		return false
	}
	snap := lv.Doc.Buf.Snapshot()
	if a, b, ok := lv.edges(snap); ok {
		if above && a > 0 {
			lv.X.Grow(snap, min(GrowStep, a), 0)
		}
		if !above && b > 0 {
			lv.X.Grow(snap, 0, min(GrowStep, b))
		}
	}
	m.Rebuild()
	return true
}

// more is view.TextItem.More of lv: the lines its expand control counts
// (no item shows them yet), as the last build or Recount counted them: a
// frame reads no other item's window (R102). Without Edges nothing counts
// them and there is no control.
func (m *MB) more(lv *live, snap *buffer.Snapshot) (above, below int) {
	if !m.Edges {
		return 0, 0
	}
	return max(0, lv.edgeN[0]), max(0, lv.edgeN[1])
}

// Grows says, for the action of a head cell, whether it grows an excerpt
// (↑ ↓), which excerpt's text item, and
// whether downwards: the host holds that item's last line (first, growing
// up) where it is, so the new lines come in on the far side of it and
// nothing the reader is reading moves.
func (m *MB) Grows(action string) (id view.ItemID, below, ok bool) {
	for _, a := range [...]string{ActAbove, ActBelow} {
		key, cut := strings.CutPrefix(action, a)
		if !cut {
			continue
		}
		id, ok = m.ID(key)
		return id, a == ActBelow, ok
	}
	return 0, false, false
}

// Recount counts again what a build counted, where a buffer moved since
// (another writer's lines, an edit anywhere in the file, an undo in its
// tab): the edge counts, kept in place (the frame's expand controls read
// them), and the lines each folded head says it hides (R70b), which builds
// when one changed. UI goroutine, before a frame paints the multibuffer.
// It reports whether it built.
func (m *MB) Recount() bool {
	if m.closed {
		return false
	}
	moved := false
	remember(m.lives, func() {
		var groups [][]*live
		done := map[*live]bool{} // a group, by its first
		for _, lv := range m.lives {
			snap := lv.Doc.Buf.Snapshot()
			if snap.Rev() == lv.edgeRev {
				continue
			}
			if lv.foldN >= 0 && lv.shownLines(snap) != lv.foldN {
				moved = true
				return
			}
			if g := lv.same; m.Edges && len(g) > 0 {
				if !done[g[0]] {
					done[g[0]] = true
					groups = append(groups, g)
				}
				continue // counted with its group, which sets edgeRev
			}
			lv.edgeRev = snap.Rev()
		}
		for _, g := range groups {
			countGroup(g, g[0].Doc.Buf.Snapshot())
		}
	})
	if moved {
		m.Rebuild()
	}
	return moved
}

// shownLines is how many lines of snap the item shows (none: "shown
// above", or not in snap).
func (lv *live) shownLines(snap *buffer.Snapshot) int {
	if w, ok := lv.window(snap); ok && !w.Hide {
		return w.Last - w.First + 1
	}
	return 0
}
