package view

import (
	"math"
	"time"

	"github.com/somefunprojects/kaagaz/internal/work"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/view/decor"
)

// The List's scrollbar: the file pane's lane (scrollbar.go) at the list's
// right edge, over its items, with the same grip. The list's height is the
// sum of its items' heights as they are (laid out where an item has an
// editor, estimated where not), so the thumb moves a little as items far
// away are laid out; the drag still puts the held point under the pointer
// at every event, from the heights as they are then.
//
// Ticks: the spans each text item's hooks give a tick role (a review's
// changed lines, a search's hits, find's matches) and its comments' marks,
// at their line's share of the item's height, kept per item and asked
// again only as laneTicks says (no tick outlives what it marks; the items
// that mark something are asked again at once, the others a few a frame);
// a frame places them by the items' heights as they are then, which a drag
// changes as it lays items out.

// listLane is a List's scrollbar state.
type listLane struct {
	grip scrollGrip
	to   float64 // a top the grip asked for, px; applied at the next frame
	set  bool
	// the row to was over in the lane as painted, and how far into it
	// (laneAim): where the next frame puts the top, whatever moved since
	toID ItemID
	toDy Units
	toOK bool
	// items are each item's ticks as last asked (laneTicks), by ID, each
	// at its share of the item's height (TickAt.Y), with what they were
	// asked by; next is where the budgeted asking goes on.
	items  map[ItemID]*itemLane
	marked map[ItemID]*itemLane // those of items with ticks: the few a frame goes over
	// inBlock counts the marked items by the block they were marked in
	// (itemLane.in): a block taken out with none is not gone over
	inBlock map[any]int
	next    int
	fresh   int // items found fresh in a row by the scan (laneTicks)
	// what the last frame's asking went by (laneTicks): the key and the
	// snapshot, whether a whole scan found every item fresh since
	keySeen  any
	snapSeen SourceSnapshot
	allFresh bool
	// editNext is where the round-robin look for edited documents goes on
	// (itemsEdited)
	editNext int
	// edits are the changes from an item's revision to its document's
	// snapshot, made once a frame for each pair asked (keepTicks), cleared
	// each frame
	edits  map[editsKey]laneEdits
	noKeep bool // tests: every item asked again, as before keepTicks
	// the placed ticks (px down the list), two lists: list[cur] is
	// painted, the other is built by a pass (placeTicks); each item's
	// ticks are a run of one or both (itemLane.put). A tick taken down
	// (its item folded, gone or asked again) is left in its list with no
	// Role until a pass makes the list again. order: the marked items as
	// they were marked, the ones gone since until a pass goes over them.
	list  [2]tickList
	cur   int
	order []ItemID
	pass  struct {
		on, begun bool // begun: this frame (a pass steps from the next)
		at, w     int  // order[:w] kept, order[w:at] dropped, order[at:] to go
	}
	gens  uint64
	ticks []TickAt // this frame's shown (list[cur]'s, less those taken down or held back)
	shown struct {
		ok   bool // ticks are list[cur] as it is, held back from hide
		hide float64
	}
	budget time.Duration // tests: not 0 asks one item a frame
	// settling: the last frame that painted the lane left ticks to place
	// or heights to measure in the frames after (paintLane); false once
	// ForgetPainted says the next frame has not painted it (LaneSettling)
	settling bool
}

// tickList is one list of placed ticks, and since when it may be off:
// moved, the heights moved since its ticks were placed, at and below low
// px, by drift px at most (heightIndex.markMoved); dead counts the ticks
// taken down.
type tickList struct {
	at    []TickAt
	gen   uint64
	dead  int
	moved bool
	low   float64
	drift float64
}

// tickRun is one item's ticks in one tickList: at[off:off+n], of the list
// made at gen.
type tickRun struct {
	off, n int
	gen    uint64
}

// itemLane is one item's ticks and what they were asked by: its document's
// revision, the list's LaneKey and the source's snapshot; and its window as
// last worked out (the dear part of asking, for a revision and snapshot).
type itemLane struct {
	rev   buffer.Rev
	key   any
	src   any // the snapshot, or the block of a Blocked one (List.blockID)
	ticks []TickAt
	decor int // ticks[:decor] are the window's spans' (Decor), the rest its marks'
	win   struct {
		rev         buffer.Rev
		src         any
		ok          bool
		first, last int
		from, to    int // the window's bytes at rev: first's start, last's end
	}
	put  [2]tickRun // where its ticks are placed in each list
	in   any        // while marked: the block it counts in (listLane.inBlock)
	kept uint64     // the pass (its list's gen) that last kept its order entry
}

// listTickLines is how many lines of items with no ticks (their EstLines)
// a frame asks for ticks, one item at least: a list of 500 search hits of
// a few lines asks them in a frame or two, a 60 000-line item alone in
// its frame, and the ticks fill in over the frames after (each asks for
// the next while some are left). Work, not time: a frame's work is the
// same for one input under any load (R102).
const listTickLines = 4096

// listTickScan is how many items a frame looks at for stale ticks (R102:
// the same at 125 files as at 5000, never every item of a review).
const listTickScan = 512

// listTickPlace is how many marked items a frame places again after the
// heights moved under their ticks (a fold, a patch, items measured): a
// pass over them all, begun in the frame that saw the move and stepped
// from the next, never in that frame (R102: a mark's frame does the
// patch's items, not every item with a tick). Ticks below where the
// heights moved stay as placed meanwhile; they are held back (not
// painted) while they may be a lane px or more off. Bound: settled,
// every tick at its item's place, within listTickSettle(L) frames of the
// last frame a height moved, L the order's length (at most
// 2*marked+listTickSlack, compacted by each pass). 48: a frame's step stays
// under the few rows of slack the flat-work tests allow (TestControlHandlersFrameWorkFlat
// met a step of 65 under a parallel run at 128).
const listTickPlace = 48

// listTickSlack is how far the order and the dead ticks may grow past the
// marked items before a pass is begun to compact them.
const listTickSlack = 64

// listTickSettle is the frames, after the last frame a height moved, by
// which a list of order length L is settled: the pass then going on ends
// (it began before the move, so a second is begun), and the second runs
// in full.
func listTickSettle(L int) int { return 2 * (1 + (L+listTickPlace-1)/listTickPlace) }

// LaneSettling reports whether the list's last frame painted its lane
// with work left for the frames after: ticks still to place (a pass after
// heights moved, the asking of items) or heights still to measure, so the
// next frames may paint the ticks elsewhere. Settled within
// listTickSettle frames of the last move. A list a frame did not paint
// (ForgetPainted since) is not settling.
func (l *List) LaneSettling() bool { return l.lane.settling }

// InLane reports whether a press at p (view coordinates) is the list's
// scrollbar's: within laneZone of its right edge. It never reaches an item.
// With no thumb painted (the list fits) a header row keeps its whole width
// (a press on a folded head opens it, R69); text is never reached from the
// zone, thumb or not.
func (l *List) InLane(p port.Point) bool {
	if l.shaper == nil || p.X < l.size.X-laneZone(&l.Theme) || p.Y < 0 || p.Y >= l.size.Y {
		return false
	}
	v := l.visAt(p)
	if v != nil && v.text {
		if le := l.eds[v.id]; le != nil {
			if _, _, box := le.ed.BoxAt(port.Point{X: p.X, Y: p.Y - v.vt}); box {
				return false // a box is painted over the lane's place: the box's
			}
		}
	}
	if hit, _, _ := l.headHitAt(p); hit != nil && hit.box {
		return false // a head's box reaches over the lane's place in a narrow pane: the box's
	}
	if l.lane.grip.shown {
		return true
	}
	if l.onPin(p) != nil {
		return false // a pinned header: a header row keeps its width
	}
	return v == nil || v.text
}

// extent is the list's height and the top of the view in it, px, from
// the height index (heights.go): no pass over the items.
func (l *List) extent(ai int) (total, top float64) {
	x := l.syncHeights()
	if ai >= 0 && ai < l.snap.Len() {
		top = (x.prefix(ai) + l.inner(l.snap.Item(ai))).Px()
	}
	return x.total().Px(), top
}

// itemAtY is the item at y px down the list and how far into it y is.
func (l *List) itemAtY(y float64) (int, Units) {
	return l.syncHeights().find(ToUnits(y))
}

// lanePointer is List.pointer while the pointer is the lane's. It reports
// whether ev was.
func (l *List) lanePointer(h port.Host, ev port.PointerEvent) bool {
	g := &l.lane.grip
	switch ev.Kind {
	case port.PointerPress:
		if !l.InLane(ev.Pos) {
			return false
		}
		l.capture = 0 // no item hears the drag or the release
		if ev.Button == port.ButtonPrimary && g.press(ev.Pos.Y) {
			l.ScrolledVertically() // his scroll: a pending jump does not take the view back
			l.laneAim(g.topAt(ev.Pos.Y))
		}
		h.Invalidate()
		return true
	case port.PointerDrag:
		if !g.on {
			return false
		}
		l.ScrolledVertically()
		l.laneAim(g.topAt(ev.Pos.Y))
		h.Invalidate()
		return true
	case port.PointerRelease:
		if !g.on {
			return false
		}
		g.on = false
		g.near = l.InLane(ev.Pos)
		h.Invalidate()
		return true
	case port.PointerMove:
		if g.setNear(l.InLane(ev.Pos)) {
			h.Invalidate()
		}
	}
	return false
}

// laneAim asks the next frame for top px down the list, as the lane
// painted last stands for it: the row there in the heights as last synced
// (the frame painted last: a press is aimed at what was painted) and how
// far into it. A snapshot taken in since (a fold, a patch) may have moved
// that row; the frame puts it at the top all the same.
func (l *List) laneAim(top float64) {
	l.lane.to, l.lane.set = top, true
	l.lane.toID, l.lane.toDy, l.lane.toOK = l.paintedAt(top)
}

// laneScroll applies the top the grip asked for; it reports whether the
// view moved.
func (l *List) laneScroll() bool {
	if g := &l.lane.grip; g.reaim {
		l.laneAim(g.topAt(g.y))
	}
	if !l.lane.set {
		return false
	}
	l.lane.set = false
	if l.lane.toOK {
		if i, ok := l.at(l.lane.toID); ok { // the row the press was over, where it is now
			l.scrollTo(i, min(l.lane.toDy, max(0, l.height(l.snap.Item(i))-1)))
			l.pending = 0
			return true
		}
	}
	i, dy := l.itemAtY(l.lane.to) // that row is gone: the place
	l.scrollTo(i, dy)
	l.pending = 0 // the grip's place wins over a wheel since the last frame
	return true
}

// paintLane paints the lane over the items at the right edge.
func (l *List) paintLane(c port.Canvas, h port.Host, now time.Time, ai int, W, H float32) {
	l.lane.settling = false
	defer func() {
		if l.lane.grip.reaim || l.heights.measuring() { // the rest of the heights in the frames after
			h.Invalidate()
		}
		l.lane.settling = l.lane.settling || l.heights.measuring()
	}()
	total, top := l.extent(ai)
	// no thumb while the whole list fits, even scrolled past its start (a
	// fold above the view): there is nothing to scroll to that the view
	// cannot hold, and the header rows keep their whole width (InLane)
	if float64(H) >= total-0.5 {
		l.lane.grip.painted(ScrollLayout{}, H, float64(H), total)
		return
	}
	ticks, more := l.laneTicks(l.heights.prefix, max(total, top+float64(H))/float64(H))
	if more {
		h.Invalidate() // the rest of the ticks in the frames after
		l.lane.settling = true
	}
	paintLane(c, &l.Theme, &l.lane.grip, W, H, top, total, ticks)
}

// laneTicks are the places to tick, px down the list, given each item's
// top (tops, and the end after the last) and perPx, the list's px one
// lane px stands for. more: ticks are still to be asked or placed (the
// host is to ask for another frame).
//
// The rule: a frame shows an item's ticks only if they were asked at its
// document's revision and the LaneKey of that frame, so no tick outlives
// what it marks (a comment, a draft, a change typed back, a hit). An item
// whose ticks are stale and that has any is asked again in that frame,
// whatever the budget (they are few: the items that mark something), so
// nothing blinks while a draft is typed; items with none are asked a few a
// frame (listTickLines). A new snapshot of the source alone keeps the
// ticks shown (the same items mark the same things; their places may move)
// and asks again within the budget.
//
// Placing: an item asked is placed at once, at the heights as they are;
// one folded, taken out or asked again has its ticks taken down at once.
// When heights move (heightIndex.takeMoved: a fold, a patch, items
// measured) the others are placed again by a pass, listTickPlace items a
// frame from the frame after it began (listTickPlace). Until it ends they
// show where they were placed, except that those below where the heights
// moved are held back while they may be a lane px or more off: a tick
// painted is at its item's place to within a lane px, so a press on the
// lane lands where the ticks under it say. A frame that went over every
// marked item anyway (the key, a document changed, a snapshot not made of
// blocks) places them all at once.
func (l *List) laneTicks(top func(i int) Units, perPx float64) (ticks []TickAt, more bool) {
	ln := &l.lane
	if ln.items == nil {
		ln.items = map[ItemID]*itemLane{}
	}
	if ln.marked == nil {
		ln.marked = map[ItemID]*itemLane{}
	}
	if ln.inBlock == nil {
		ln.inBlock = map[any]int{}
	}
	if ln.list[ln.cur].gen == 0 {
		ln.gens++
		ln.list[ln.cur].gen = ln.gens
	}
	var key any
	if l.LaneKey != nil {
		key = l.LaneKey()
	}
	n := l.snap.Len()
	shape := l.snap.Item
	if sh, ok := l.snap.(Shaped); ok {
		shape = sh.Shape // its text and document: not the work Item does for the screen
	}
	textItem := func(it Item) bool {
		return !it.Folded && it.Kind == TextWindow && it.Text != nil && it.Text.Doc != nil
	}
	all := false          // every marked item gone over this frame: all placed again at once (below)
	defer clear(ln.edits) // (no snapshot held past the frame)
	ask := func(i int, it Item, e *itemLane, snap *buffer.Snapshot) {
		src := l.blockID(i)
		keep := l.keepTicks(it, e, snap, key, src)
		e.rev, e.key, e.src = snap.Rev(), key, src
		if keep { // the window's and Decor's ticks kept, the marks asked again
			e.ticks = l.markTicks(it, snap, e.win.first, e.win.last, e.win.from, e.win.to, 0, 1, e.ticks[:e.decor])
		} else {
			e.ticks = l.itemTicksOf(it, e, snap, e.ticks[:0])
		}
		ln.takeDown(e)
		ln.setMarked(it.ID, e, len(e.ticks) > 0)
		if len(e.ticks) > 0 {
			if i+1 <= n {
				if t0, t1 := top(i).Px(), top(i+1).Px(); t1 > t0 {
					ln.put(ln.cur, e, t0, t1)
					if ln.pass.on {
						ln.put(1-ln.cur, e, t0, t1)
					}
				}
			}
		}
	}
	drop := func(id ItemID, e *itemLane) {
		ln.takeDown(e)
		ln.setMarked(id, e, false)
	}
	// the heights moved under the ticks placed: a pass places them again
	if moved, low, drift := l.heights.takeMoved(); moved {
		for s := range ln.list {
			if tl := &ln.list[s]; s == ln.cur || ln.pass.on {
				if !tl.moved || low.Px() < tl.low {
					tl.low = low.Px()
				}
				tl.moved = true
				tl.drift += drift.Px()
			}
		}
		ln.shown.ok = false
		if !ln.pass.on {
			ln.begin() // (one going on goes again when it ends: its list moved)
		}
	}
	// the marked items whose ticks are stale: asked now, whatever the
	// budget (they are few: the items that mark something). Gone over only
	// when something may have made them stale: the key, a snapshot that
	// is not made of blocks, or a document of theirs changed. A snapshot
	// made of blocks has new blocks only where it changed: their items are
	// asked (a patch's few), those of blocks taken out are taken down, the
	// others are as they were.
	reaskMarked := func() {
		all = true
		work.Add(work.Items, len(ln.marked))
		for id, e := range ln.marked {
			i, ok := l.at(id)
			if !ok {
				drop(id, e)
				continue
			}
			it := l.snap.Item(i)
			if !textItem(it) {
				continue
			}
			snap := it.Text.Doc.Buf.Snapshot()
			if e.rev != snap.Rev() || e.key != key || e.src != l.blockID(i) {
				ask(i, it, e, snap)
			}
		}
	}
	newSnap := l.snap != ln.snapSeen
	switch {
	case key != ln.keySeen || newSnap && (!l.heights.blocked || ln.snapSeen != l.heights.prevSnap):
		// (a rebuild of the heights this did not see: its new blocks are not known)
		ln.keySeen = key
		ln.rescan()
		reaskMarked()
	case newSnap:
		if prev := l.heights.prevSnap; prev != nil {
			pshape := prev.Item
			if sh, ok := prev.(Shaped); ok {
				pshape = sh.Shape
			}
			for _, g := range l.heights.gone {
				if ln.inBlock[g.id] == 0 {
					continue // no marked item in it: nothing to take down
				}
				work.Add(work.Items, g.n)
				for i := g.start; i < g.start+g.n && i < prev.Len(); i++ {
					id := pshape(i).ID
					if e := ln.marked[id]; e != nil {
						if _, ok := l.at(id); ok {
							ln.takeDown(e) // in a new block: asked below, or placed by the pass
						} else {
							drop(id, e)
						}
					}
				}
			}
		}
		b := l.snap.(Blocked)
		for _, k := range l.heights.fresh {
			if k >= b.Blocks() {
				continue
			}
			_, _, start, m := b.Block(k)
			work.Add(work.Items, m)
			for i := start; i < start+m; i++ {
				it := l.snap.Item(i)
				if !textItem(it) {
					if e := ln.marked[it.ID]; e != nil {
						drop(it.ID, e) // folded, or no text now
					}
					continue
				}
				e := ln.items[it.ID]
				if e == nil {
					e = &itemLane{}
					ln.items[it.ID] = e
				}
				ask(i, it, e, it.Text.Doc.Buf.Snapshot())
			}
		}
	}
	// a document of theirs changed, whatever the snapshot did (a new block
	// elsewhere every frame must not hide it): an item of it may have
	// ticks now, or others, so the scan goes over them all again (the
	// marked ones at once). The items on screen are looked at every frame,
	// the rest listEditLook a frame.
	if l.itemsEdited(shape) && !all {
		ln.rescan()
		reaskMarked()
	}
	if newSnap && !ln.allFresh {
		ln.fresh = 0 // a run counted in another snapshot's items says nothing of this one's
	}
	ln.snapSeen = l.snap
	// the rest, a few a frame, from where the last frame left off, until a
	// whole pass found every item fresh
	lines := listTickLines
	if ln.budget != 0 {
		lines = 1 // one item a frame
	}
	asked, spent := 0, 0
	// at most listTickScan items looked at a frame (R102: not every item
	// of a review of 5000 files each frame); fresh counts those found
	// fresh in a row: a whole pass of them asks for no further frame
	for k := 0; !ln.allFresh && k < n; k++ {
		i := (ln.next + k) % n
		if k >= listTickScan {
			ln.next, more = i, ln.fresh < n
			break
		}
		it := shape(i)
		work.Add(work.Items, 1)
		if !textItem(it) {
			ln.fresh++
		} else {
			snap := it.Text.Doc.Buf.Snapshot()
			e := ln.items[it.ID]
			if e != nil && e.rev == snap.Rev() && e.key == key && e.src == l.blockID(i) {
				ln.fresh++
			} else {
				ln.fresh = 0
				if asked > 0 && spent >= lines {
					ln.next, more = i, true
					break
				}
				if e == nil {
					e = &itemLane{}
					ln.items[it.ID] = e
				}
				ask(i, it, e, snap)
				asked++ // at least one a frame, however long one takes
				spent += max(1, it.EstLines)
			}
		}
		if ln.fresh >= n {
			ln.allFresh = true
		}
	}
	if len(ln.items) > 2*n+16 { // items gone from the source: some a frame
		k := 0
		for id, e := range ln.items { // from a place of the map's choosing, each frame
			if k++; k > listTickScan {
				more = true
				break
			}
			if _, ok := l.at(id); !ok {
				delete(ln.items, id)
				drop(id, e)
			}
		}
		work.Add(work.Items, min(k, listTickScan))
	}
	// the order and the taken-down ticks grow until a pass compacts them
	if f := &ln.list[ln.cur]; !ln.pass.on && (len(ln.order) > 2*len(ln.marked)+listTickSlack || f.dead > len(f.at)/2+listTickSlack) {
		ln.begin()
	}
	switch {
	case all: // every marked item was gone over: placed now, as they are
		ln.begin()
		l.placeTicks(top, shape, key, -1)
	case ln.pass.on && !ln.pass.begun:
		l.placeTicks(top, shape, key, listTickPlace)
	}
	ln.pass.begun = false
	more = more || ln.pass.on
	// shown: list[cur]'s ticks, less the taken down and the held back
	f := &ln.list[ln.cur]
	hide := math.Inf(1)
	if f.moved && f.drift >= perPx {
		hide = f.low
	}
	if !ln.shown.ok || hide != ln.shown.hide {
		ln.ticks = ln.ticks[:0]
		for _, t := range f.at {
			if t.Role != "" && t.Y < hide {
				ln.ticks = append(ln.ticks, t)
			}
		}
		ln.shown.ok, ln.shown.hide = true, hide
	}
	return ln.ticks, more
}

// listEditLook is how many items a frame looks at, round-robin, for an
// edit of their document since their ticks were asked (itemsEdited). An
// edit of an item's document is seen in the frame it is on screen, else
// within ceil(L/listEditLook) frames, L the list's length (R102: a frame's
// look is the same at 40 items as at 4800: 64 stays under the few dozen
// items of a small review, TestZZNeonMarkInMultiItemFileReasksAllScrollbarTicks).
const listEditLook = 64

// itemsEdited reports whether an item's document has a revision other than
// the one its ticks were asked at: the items painted this frame and
// listEditLook more from where the last frame left off. Nothing is kept per document: what an item was asked at is its
// own (itemLane.rev).
func (l *List) itemsEdited(shape func(int) Item) bool {
	ln := &l.lane
	n := l.snap.Len()
	if n == 0 {
		return false
	}
	stale := func(i int) bool {
		it := shape(i)
		if it.Folded || it.Kind != TextWindow || it.Text == nil || it.Text.Doc == nil || it.Text.Locked != "" {
			return false
		}
		e := ln.items[it.ID]
		return e != nil && e.rev != it.Text.Doc.Buf.Snapshot().Rev() // (never asked: the scan asks it)
	}
	edited := false
	work.Add(work.Items, len(l.vis))
	for _, v := range l.vis {
		if v.text && v.idx >= 0 && v.idx < n && stale(v.idx) {
			edited = true
		}
	}
	k := min(listEditLook, n)
	work.Add(work.Items, k)
	for j := 0; j < k && !edited; j++ {
		edited = stale((ln.editNext + j) % n)
	}
	ln.editNext = (ln.editNext + k) % n
	return edited
}

// rescan has the scan go over every item again: allFresh holds again only
// after a whole pass, counted from here, finds every item fresh. The run
// counted so far is dropped with it: a run that began before (in an
// older snapshot, whose items it may not have met) would end the new scan
// before it reached them (mb-undo-walk's lost find ticks, 2026-11-27).
func (ln *listLane) rescan() {
	ln.allFresh, ln.fresh = false, 0
}

// begin begins a pass (placeTicks) into the list not painted; a pass going
// on begins again (the order it went over so far is kept, compacted).
func (ln *listLane) begin() {
	b := 1 - ln.cur
	if ln.pass.on {
		ln.order = append(ln.order[:ln.pass.w], ln.order[ln.pass.at:]...)
	}
	ln.gens++
	ln.list[b] = tickList{at: ln.list[b].at[:0], gen: ln.gens}
	ln.pass.on, ln.pass.begun, ln.pass.at, ln.pass.w = true, true, 0, 0
}

// placeTicks steps the pass: limit entries of the order (all for -1), each
// marked item's ticks placed in the list not painted at the heights as
// they are; at the order's end that list is painted, and a pass begins
// again if the heights moved while it went.
func (l *List) placeTicks(top func(int) Units, shape func(int) Item, key any, limit int) {
	ln := &l.lane
	b := 1 - ln.cur
	bl := &ln.list[b]
	n := l.snap.Len()
	k := 0
	for ; ln.pass.at < len(ln.order) && (limit < 0 || k < limit); k++ {
		id := ln.order[ln.pass.at]
		ln.pass.at++
		e := ln.marked[id]
		if e == nil || e.kept == bl.gen {
			continue // not marked now, or met before in this pass: the entry goes
		}
		i, ok := l.at(id)
		if !ok {
			ln.takeDown(e)
			ln.setMarked(id, e, false)
			continue
		}
		e.kept = bl.gen
		ln.order[ln.pass.w] = id
		ln.pass.w++
		if e.put[b].gen == bl.gen || i+1 > n {
			continue // placed in this list already (asked during the pass)
		}
		it := shape(i)
		if it.Folded || it.Kind != TextWindow || it.Text == nil || it.Text.Doc == nil ||
			e.rev != it.Text.Doc.Buf.Snapshot().Rev() || e.key != key {
			continue // not asked for what is marked now: nothing of it shown
		}
		if t0, t1 := top(i).Px(), top(i+1).Px(); t1 > t0 {
			ln.put(b, e, t0, t1)
		}
	}
	work.Add(work.Items, k)
	if ln.pass.at < len(ln.order) {
		return
	}
	ln.order = ln.order[:ln.pass.w]
	ln.pass.on = false
	ln.cur = b
	ln.shown.ok = false
	if bl.moved {
		ln.begin() // the heights moved while it went: placed again
	}
}

// setMarked marks item id (its lane e) as having ticks, or not: the
// order (a new one goes at its end) and the count of its block kept.
func (ln *listLane) setMarked(id ItemID, e *itemLane, on bool) {
	if was := ln.marked[id]; was != nil {
		if k := ln.inBlock[was.in] - 1; k > 0 {
			ln.inBlock[was.in] = k
		} else {
			delete(ln.inBlock, was.in)
		}
		was.in = nil
	} else if on {
		ln.order = append(ln.order, id)
	}
	if !on {
		delete(ln.marked, id)
		return
	}
	ln.marked[id], e.in = e, e.src
	ln.inBlock[e.src]++
}

// takeDown takes item e's placed ticks down from both lists.
func (ln *listLane) takeDown(e *itemLane) {
	for s := range ln.list {
		r, tl := &e.put[s], &ln.list[s]
		if r.gen == 0 || r.gen != tl.gen {
			continue
		}
		for j := r.off; j < r.off+r.n; j++ {
			tl.at[j].Role = ""
		}
		tl.dead += r.n
		if s == ln.cur {
			ln.shown.ok = false
		}
		r.gen = 0
	}
}

// put places item e's ticks in list s, the item's top at t0 px and its
// bottom at t1.
func (ln *listLane) put(s int, e *itemLane, t0, t1 float64) {
	tl := &ln.list[s]
	off := len(tl.at)
	for _, t := range e.ticks {
		t.Y = t0 + (t1-t0)*t.Y
		tl.at = append(tl.at, t)
	}
	e.put[s] = tickRun{off, len(e.ticks), tl.gen}
	if s == ln.cur {
		ln.shown.ok = false
	}
}

// editsKey is a document's snapshot and a revision before it (listLane.edits).
type editsKey struct {
	snap *buffer.Snapshot
	from buffer.Rev
}

// laneEdits are the edits between an editsKey's two revisions; not ok: not
// known (the log gave an error).
type laneEdits struct {
	r  []change.Replace
	ok bool
}

// rewound is the src of an item lane's window that Rewindow made unknown:
// no block's, so neither kept nor reused.
var rewound = new(int)

// keepTicks reports whether item it, whose ticks e were asked at another
// revision of its document, keeps them as they are, by key and src
// unchanged and every edit since well clear of its window (TextItem.Moves:
// the window moves with the text, and its ticks, shares of its height,
// with it). It then moves e's window to the document's snapshot. The cost
// is the edits, once a frame for the revision, and two line lookups: not
// the item's hooks (Window, Decor and Marks map markers, O(entries) each).
// An edit within a byte of the window's lines (a line end next to it
// merged or split), any other key or block, a window not asked or hidden:
// asked again as before.
func (l *List) keepTicks(it Item, e *itemLane, snap *buffer.Snapshot, key, src any) bool {
	ln := &l.lane
	if ln.noKeep || !it.Text.Moves || it.Text.Window == nil || e.key != key || e.src != src ||
		e.win.rev != e.rev || e.win.src != src || !e.win.ok {
		return false
	}
	if snap.Rev() <= e.rev {
		return false
	}
	k := editsKey{snap, e.rev}
	eds, ok := ln.edits[k]
	if !ok {
		cs, err := snap.ChangesSince(e.rev)
		eds = laneEdits{cs.Edits(), err == nil}
		if ln.edits == nil {
			ln.edits = map[editsKey]laneEdits{}
		}
		ln.edits[k] = eds // not ok on an error: asked again
	}
	if !eds.ok {
		return false
	}
	from, to, d := e.win.from, e.win.to, 0
	for _, r := range eds.r {
		switch {
		case r.End < from-1: // above, its line end kept
			d += len(r.Text) - (r.End - r.Start)
		case r.Start > to+1: // below, past the last line's end
		default:
			return false
		}
	}
	text := snap.Text()
	from, to = from+d, to+d
	if from < 0 || to > text.Len() {
		return false
	}
	first, last := text.OffsetToPoint(from).Line, text.OffsetToPoint(to).Line
	if last-first != e.win.last-e.win.first || text.LineStart(first) != from || text.LineEnd(last) != to {
		return false // (never, for an edit clear of the lines)
	}
	e.win.rev, e.win.first, e.win.last, e.win.from, e.win.to = snap.Rev(), first, last, from, to
	return true
}

// itemTicks adds the ticks of a text item whose top is y0 px down the list
// and which is h px high: its lines' share of h.
func (l *List) itemTicks(it Item, y0, h float64, at []TickAt) []TickAt {
	return l.itemTicksAt(it, nil, it.Text.Doc.Buf.Snapshot(), y0, h, at)
}

// itemTicksOf is itemTicks at the item's share of its height (y0 0, h 1),
// its window kept in e for the revision and snapshot it was worked out at.
func (l *List) itemTicksOf(it Item, e *itemLane, snap *buffer.Snapshot, at []TickAt) []TickAt {
	return l.itemTicksAt(it, e, snap, 0, 1, at)
}

func (l *List) itemTicksAt(it Item, e *itemLane, snap *buffer.Snapshot, y0, h float64, at []TickAt) []TickAt {
	if e != nil {
		e.decor = 0
	}
	text := snap.Text()
	first, last := 0, text.LineCount()-1
	if it.Text.Window != nil {
		if e != nil && e.win.rev == snap.Rev() && e.win.src == e.src {
			if !e.win.ok {
				return at
			}
			first, last = e.win.first, e.win.last
		} else {
			w, ok := it.Text.Window(snap)
			ok = ok && !w.Hide
			if e != nil {
				e.win.rev, e.win.src, e.win.ok, e.win.first, e.win.last = snap.Rev(), e.src, ok, w.First, w.Last
			}
			if !ok {
				return at
			}
			first, last = w.First, w.Last
		}
	}
	if last < first {
		if e != nil {
			e.win.ok = false // nothing to keep
		}
		return at
	}
	from, to := text.LineStart(first), text.LineEnd(last)
	if e != nil {
		e.win.from, e.win.to = from, to
	}
	yOf := func(off int) float64 {
		line := text.OffsetToPoint(min(max(off, from), to)).Line
		return y0 + h*float64(line-first)/float64(last-first+1)
	}
	var spans []decor.Span
	if it.Text.Decor != nil {
		spans = append(spans, it.Text.Decor(snap, from, to)...)
	}
	if l.Decor != nil {
		if d := l.Decor(it.Text); d != nil {
			spans = append(spans, d(snap, from, to)...)
		}
	}
	lastY := map[string]float64{}
	for _, d := range spans {
		col, ok := l.Theme.tickColor(d.Tick)
		if !ok || d.From > to || d.To < from {
			continue
		}
		y := yOf(d.From)
		if py, seen := lastY[d.Tick]; seen && py == y {
			continue // the same line: LayoutScroll would merge it anyway
		}
		lastY[d.Tick] = y
		at = append(at, TickAt{Y: y, Role: d.Tick, Color: col})
	}
	if e != nil {
		e.decor = len(at)
	}
	return l.markTicks(it, snap, first, last, from, to, y0, h, at)
}

// markTicks adds the ticks of the List's Marks for item it, whose window is
// lines first..last, bytes from..to of snap. They are asked whenever the
// item is, kept ticks or not: a comment's mark may come, go, move or change
// colour by more than its place in the text (an orphan's fixed line, the
// excerpt it is shown in, a sent comment's quote changed), with no LaneKey
// change.
func (l *List) markTicks(it Item, snap *buffer.Snapshot, first, last, from, to int, y0, h float64, at []TickAt) []TickAt {
	text := snap.Text()
	yOf := func(off int) float64 {
		line := text.OffsetToPoint(min(max(off, from), to)).Line
		return y0 + h*float64(line-first)/float64(last-first+1)
	}
	if l.Marks != nil {
		if mk := l.Marks(it.ID, it.Text); mk != nil {
			for _, m := range mk(snap, from, to) {
				y := y0 // a mark on a removed row: the item's top
				if m.Block == 0 {
					y = yOf(m.From)
				}
				at = append(at, TickAt{Y: y, Role: TickComment, Color: m.Color, Flat: m.Shape == decor.MarkSquare})
			}
		}
	}
	return at
}
