package view

import (
	"slices"
	"strconv"
	"strings"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/text/rope"
	"github.com/somefunprojects/kaagaz/text/selection"
	"github.com/somefunprojects/kaagaz/view/decor"
	"github.com/somefunprojects/kaagaz/view/rowtree"
)

// A windowed editor shows some lines of its buffer instead of all of them:
// one excerpt of a composite document (note 12, Revision R1 and R5). The
// buffer, the history and every position are the file's own, so typing in
// an excerpt is typing in the file. What differs is confined to this file
// and a handful of calls from the editor:
//
//   - which lines show (Window, asked for each snapshot the editor
//     advances to: the bounds are derived, never stored as offsets);
//   - no caret, selection or own edit leaves them (clampOff, inWindow);
//   - row blocks: owned lines drawn above or below a line (the removed
//     lines of a hunk), kept in the row tree so that rows make room;
//   - an embedded editor has no scroll position of its own: the List that
//     hosts it says which of its rows is at the top of what it paints.

// Window is what a windowed editor shows of one snapshot.
type Window struct {
	// First and Last are the lines shown, inclusive.
	First, Last int
	// Blocks are owned rows between the lines.
	Blocks []RowBlock
	// Above is how many lines just above First are the window's own but
	// shown by the item above it (a clip, note 06 plan §1): not painted
	// here, yet the window's for OwnEdit, whose first line it is.
	Above int
	// Below is, as Above, how many lines just under Last are the window's
	// own but shown by another item (an item above that shows the lines
	// after these: a clip from the bottom).
	Below int
	// Hide: the window shows none of its lines, only its blocks (a clip
	// that left no line: "shown above"). No caret is in it and no own edit
	// is made.
	Hide bool
}

// RowBlock is a run of owned lines drawn above a line of the window (or
// below it): not buffer text, no caret. Key names it across snapshots.
type RowBlock struct {
	Key   uint64
	Line  int  // the buffer line it is attached to
	Below bool // under the line's rows instead of above them
	Lines []string
	// BaseLine is the 0-based number of Lines[0] in the text it came from;
	// -1 for none. It is data (where a comment on the row goes), not
	// painted: removed rows carry no number (note 14 §7.2).
	BaseLine int
	// Note: the rows say something about the window ("text deleted",
	// "shown above"), drawn dim, without the band, sign and number of
	// removed lines.
	Note bool
	// Blanks, if not nil, has per row the byte ranges of it whose spaces
	// and tabs are drawn visibly, as decor.Span.Blanks.
	Blanks [][][2]int
	// Highlight, when Highlight[1] > Highlight[0], fills 0-based rows
	// [Highlight[0], Highlight[1]) with Theme.Tints.Find.
	Highlight [2]int
	// Toggle, when true on a non-Note block, draws a clickable downward
	// disclosure triangle in the marker column at the block's top seam
	// (ChangeHitAt reports Key).
	Toggle bool
}

// BlockStyle is how row blocks are painted.
type BlockStyle struct {
	Band, Gutter, Sign, Number port.Color
	// Dim is blended over the block's text colours; 0 keeps them.
	Text port.Color
}

type windowOpts struct {
	// Window, if set, makes the editor a windowed one. It is asked for
	// every snapshot the editor advances to; ok false keeps the bounds of
	// the snapshot before.
	Window func(snap *buffer.Snapshot) (w Window, ok bool)
	// OwnEdit is told after each edit the reader made here which lines the
	// window is to show in snap, the snapshot after it: the first line it
	// showed before (Above lines higher for a clipped window), and its last
	// line moved by the lines the edit added. After an advance that took
	// another writer's entries too, the window as its counts make it, grown
	// to the lines of the reader's own text (ownInWindow).
	OwnEdit func(snap *buffer.Snapshot, first, last int)
	// Blocks is how row blocks look.
	Blocks BlockStyle
	// RowBlocks, if set on a non-windowed editor, supplies the owned row
	// blocks for snap (e.g. expanded removed lines in a file tab).
	RowBlocks func(snap *buffer.Snapshot) []RowBlock
	// Locked, if set, refuses every own edit with this reason.
	Locked string
	// UndoRefused, if set, is told when an undo or redo asked for here is
	// not made (note 06 plan §4): line is the first line (from 0, in the
	// text now) of the change it would make when that change is not wholly
	// inside the window, or -1 when another writer changed the same text
	// since (why says so). Nothing was changed either way. The window is
	// asked again right after, so that it can show a note.
	UndoRefused func(why string, line int)
	// the expand control on the edge rows (expandcontrol.go)
	expandOpts
}

type windowState struct {
	windowOpts
	blk map[uint64]rowtree.BlockID
	// blkRows: each block's rows, measured a slice a frame (blockrows.go);
	// blkMore: some are still to be measured (Frame asks for another)
	blkRows map[uint64]*blockIndex
	blkMore bool
	// blockRows: the rows of row blocks the last frame painted
	blockRows []drawnBlockRow
	// rowBlocks: blocks returned by RowBlocks for a non-windowed editor
	rowBlocks []RowBlock
	// blockReveal: the row block key to bring into view at the next frame
	blockReveal string
	// embedded: hosted by a List. The editor does not scroll itself, shares
	// the List's shape cache and leaves revealing the caret to it.
	embedded bool
	caretPut func() // the List's: a command moved the caret or typed at it
	refused  func() bool
	// unshowing: dropHiddenComposition is taking back the marked text of a
	// composition whose line the window stopped showing; that one edit may
	// lie outside the window (it puts back what was there before).
	unshowing bool
	// the expand control as the last frame painted it (expandcontrol.go)
	xc expandCtl
}

// windowed reports whether the editor shows a part of its buffer only.
func (e *Editor) windowed() bool { return e.Window != nil && e.winOK }

// bounds returns the byte range carets may be in: from the start of the
// first shown line to the end of the last, without its terminator.
func (e *Editor) bounds() (s0, eT int) {
	if !e.windowed() {
		return 0, e.text.Len()
	}
	n := e.text.LineCount()
	f := max(0, min(e.win.First, n-1))
	l := max(f, min(e.win.Last, n-1))
	return e.text.LineStart(f), e.text.LineEnd(l)
}

func (e *Editor) clampOff(off int) int {
	s0, eT := e.bounds()
	return max(s0, min(off, eT))
}

// inWindow reports whether every edit lies inside the shown lines (note 12,
// I12): the one check every own edit of a windowed editor passes.
func (e *Editor) inWindow(edits []change.Replace, moves ...bool) bool {
	if !e.windowed() {
		return true
	}
	if e.win.Hide {
		return false
	}
	s0, eT := e.bounds()
	if len(moves) > 0 && moves[0] { // a move: the window's last break comes back, so it may be taken out
		if l := e.text.OffsetToPoint(eT).Line; l+1 < e.text.LineCount() {
			eT = e.text.LineStart(l + 1)
		}
	}
	for _, ed := range edits {
		if ed.Start < s0 || ed.End > eT {
			return false
		}
	}
	return true
}

// lineDelta is the number of lines cs adds to the editor's current text.
func (e *Editor) lineDelta(cs change.Set) int {
	d := 0
	for _, ed := range cs.Edits() {
		d += strings.Count(ed.Text, "\n") - (e.text.OffsetToPoint(ed.End).Line - e.text.OffsetToPoint(ed.Start).Line)
	}
	return d
}

// syncWindow asks for the window of the snapshot the editor is at now.
// own says the reader's own edit brought it here from the snapshot before,
// adding delta lines.
func (e *Editor) syncWindow(own bool, delta int) {
	if e.Window == nil {
		return
	}
	if own && e.winOK && e.OwnEdit != nil {
		first := e.win.First - e.win.Above
		e.OwnEdit(e.snap, first, max(first, e.win.Last+e.win.Below+delta))
	}
	fresh := !e.winOK
	if w, ok := e.Window(e.snap); ok {
		n := max(1, e.text.LineCount())
		w.First = max(0, min(w.First, n-1))
		w.Last = max(w.First, min(w.Last, n-1))
		e.win, e.winOK = w, true
	}
	e.syncBlocks()
	e.keepShown()
	if fresh && e.winOK {
		// the caret an editor starts with (offset 0) is nobody's: putting
		// it in its first window is not news for the strip (it would
		// cover what opened the excerpt, "shown (asked from ...)")
		e.winMoved = ""
	}
}

// keepShown holds the invariant of a windowed editor (note 06; checked here,
// where every window is installed): every caret and selection end lies on a
// line the window shows. A window that shrank under one (a fold, a shrink,
// another writer's lines pushing context out) clamps that end to the shown
// text in document order: an end before it goes to the start of the first
// shown line, an end after it to the end of the last (bounds). A column is
// never re-used: the same column on another line is another place in the
// text. A caret is moved. A selection with an end that moves would select
// text the person never selected, so it is not narrowed: it collapses to a
// caret at its clamped head. Either way it says so (winMoved). Ends that
// land on one place are one caret (selection.New). A window that shows no
// line (Hide) has no place for a caret: the List moves the caret to an
// item that shows its line (List.keepFocusShown).
func (e *Editor) keepShown() {
	if !e.windowed() || e.win.Hide || e.snap == nil {
		return
	}
	s0, eT := e.bounds()
	clamp := func(off int) (int, bool) {
		off = max(0, min(off, e.text.Len()))
		c := max(s0, min(off, eT))
		return c, c != off
	}
	moved, dropped, to := false, false, 0
	rs := e.sel.Ranges()
	for i, r := range rs {
		_, ma := clamp(r.Anchor)
		h, mh := clamp(r.Head)
		if !ma && !mh {
			continue
		}
		moved, dropped = true, dropped || !r.Empty()
		rs[i] = selection.Caret(h)
		to = e.text.OffsetToPoint(h).Line
	}
	if !moved {
		return
	}
	e.setSel(e.sel.MainIndex(), rs...)
	e.goalsOK = false
	if dropped {
		e.winMoved = "Selection cleared (extends outside excerpt) — cursor at line " + strconv.Itoa(to+1)
		return
	}
	e.winMoved = "Cursor moved to line " + strconv.Itoa(to+1) + " (previous line outside excerpt)"
}

// dropHiddenComposition holds the composition side of the invariant: an
// open IME composition whose marked text, or what any suspended cursor
// holds, is no longer wholly on shown lines
// (a fold, a shrink, another writer's lines, an item shown above) is
// cancelled, exactly as the input method's own cancel is
// (cancelComposition): the marked text goes and every cursor gets back what
// was there before the composition (R7). Cancel, not commit: a commit would leave text
// the person cannot see on a hidden line, and it is what a macOS text view
// does when its marked text is taken from it (discardMarkedText); the
// platform, told the truth afterwards, discards its composition too. That
// one edit may lie outside the window (unshowing). The caret then follows
// keepShown. It reports whether it cancelled one; the caller says so.
func (e *Editor) dropHiddenComposition() bool {
	if e.unshowing || e.markS == e.markE || !e.windowed() {
		return false
	}
	if !e.win.Hide {
		// every composing cursor: the marked text, and what each suspended
		// cursor holds (the commit would put text there)
		s0, eT := e.bounds()
		shown := e.markS >= s0 && e.markE <= eT
		for _, sl := range e.slots {
			shown = shown && sl.s >= s0 && sl.e <= eT
		}
		if shown {
			return false
		}
	}
	e.cancelComposition("")
	return true
}

// ownInWindow keeps the reader's own text in the window after an advance
// of several entries, another writer's among them (L3): the window as its
// counts make it in this snapshot, grown to the lines of what the reader
// put in (ranges of the snapshot), if any lie outside. Nothing else grows
// it: another writer's text inside still pushes context out (I2').
func (e *Editor) ownInWindow(own [][2]int) {
	if !e.winOK || e.OwnEdit == nil || e.win.Hide {
		return
	}
	first, last := e.win.First-e.win.Above, e.win.Last+e.win.Below
	f, l := first, last
	n := e.text.Len()
	for _, r := range own {
		a, b := min(r[0], n), min(r[1], n)
		if b > a && strings.HasSuffix(e.text.Slice(a, b).String(), "\n") {
			b-- // text that ends a line is on that line
		}
		f = min(f, e.text.OffsetToPoint(a).Line)
		l = max(l, e.text.OffsetToPoint(b).Line)
	}
	if f == first && l == last {
		return
	}
	e.OwnEdit(e.snap, f, l)
	e.syncWindow(false, 0)
}

// activeBlocks returns the row blocks currently attached to this editor:
// the window's blocks when windowed, or RowBlocks's result otherwise.
func (e *Editor) activeBlocks() []RowBlock {
	if e.windowed() {
		return e.win.Blocks
	}
	return e.rowBlocks
}

// blockMaxW returns the widest line among visible non-note row blocks in the
// viewport [0, H) when unwrapped, for bounding horizontal scroll.
func (e *Editor) blockMaxW(aTop Units, dyS, H float32) float64 {
	blocks := e.activeBlocks()
	if len(blocks) == 0 || e.shaper == nil {
		return 0
	}
	var maxW float64
	for _, b := range blocks {
		if b.Note {
			continue
		}
		id, ok := e.blk[b.Key]
		if !ok {
			continue
		}
		tb, ok := e.tree.Block(id)
		if !ok || tb.Hidden {
			continue
		}
		top := float32((treeUnits(tb.Top) - aTop).Px()) - dyS
		if top >= H || top+float32(tb.Height) <= 0 {
			continue
		}
		x := e.blockIdx(b)
		first := 0
		if top < 0 && e.lineH > 0 {
			first = x.lineAt(int(-top / e.lineH))
		}
		y := top + float32(x.top(first))*e.lineH
		for i := first; i < len(b.Lines); i++ {
			if y >= H {
				break
			}
			ll, _ := e.blockWrap(b.Lines[i])
			if ll != nil {
				maxW = max(maxW, float64(ll.Width))
			}
			y += e.lineH
		}
	}
	return maxW
}

// RevealBlock asks the next frame to ensure row block key is visible
// (unfolding a fold hiding its line if needed, and scrolling if off-screen).
func (e *Editor) RevealBlock(key uint64) {
	if key == 0 {
		e.blockReveal = ""
		return
	}
	e.blockReveal = strconv.FormatUint(key, 16)
}

// showBlock brings blockReveal into view if it is hidden or off-screen.
func (e *Editor) showBlock() bool {
	key, err := strconv.ParseUint(e.blockReveal, 16, 64)
	if err != nil {
		e.blockReveal = ""
		return false
	}
	id, has := e.blk[key]
	if !has {
		return false // not synced into the tree yet (e.g. base text still loading)
	}
	e.blockReveal = ""
	tb, has := e.tree.Block(id)
	if !has {
		return false
	}
	if tb.Hidden && e.treeEdit(e.tree.Unhide(tb.Line)) {
		e.gen++
		tb, has = e.tree.Block(id)
		if !has || tb.Hidden {
			return false
		}
	}
	if e.embedded {
		return false
	}
	top := treeUnits(tb.Top)
	bot := top + treeUnits(tb.Height)
	y, H, res := e.usableView(false, false)
	rowU := max(1, e.rowU())
	if top >= y && min(bot, top+rowU) <= y+H {
		return false
	}
	ny := y
	if top < y {
		ny = top
	} else if bot > y+H {
		if bot-top <= H {
			ny = bot - H
		} else {
			ny = top
		}
	}
	if ny == y {
		return false
	}
	e.setScrollU(max(0, ny-res))
	return true
}

// sameBlockLines reports whether two block line slices have identical contents,
// avoiding per-line comparison when both share the same slice backing array.
func sameBlockLines(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	if len(a) == 0 || &a[0] == &b[0] {
		return true
	}
	return slices.Equal(a, b)
}

// syncBlocks brings the row tree's blocks in step with the window's (or
// RowBlocks's on a non-windowed editor).
func (e *Editor) syncBlocks() {
	if e.tree.Err() != nil {
		return
	}
	var blocks []RowBlock
	switch {
	case e.winOK:
		blocks = e.win.Blocks
	case e.RowBlocks != nil && e.snap != nil:
		e.rowBlocks = e.RowBlocks(e.snap)
		blocks = e.rowBlocks
	default:
		if len(e.blk) == 0 && len(e.blkRows) == 0 {
			return
		}
		e.rowBlocks = nil
		e.maxBlockW = 0
	}
	if e.blk == nil {
		e.blk = map[uint64]rowtree.BlockID{}
	}
	n := e.tree.Count()
	want := make(map[uint64]bool, len(blocks))
	changed, setChanged := false, false
	budget := blockMeasure
	e.blkMore = false
	for _, b := range blocks {
		if n == 0 {
			break
		}
		want[b.Key] = true
		line := max(0, min(b.Line, n-1))
		side := rowtree.Above
		if b.Below {
			side = rowtree.Below
		}
		order := -1
		if b.Note {
			order = 0
		}
		prev := e.blkRows[b.Key]
		x := e.blockIdx(b)
		if !b.Note && prev != nil && !sameBlockLines(prev.lines, b.Lines) {
			setChanged = true
		}
		budget -= e.measure(x, max(0, budget))
		if x.done < len(x.lines) {
			e.blkMore = true
		}
		h := float64(x.total()) * float64(e.lineH)
		id, ok := e.blk[b.Key]
		if ok {
			cur, has := e.tree.Block(id)
			switch {
			case !has:
				ok = false
			case cur.Line != line || cur.Side != side:
				if t, moved := e.tree.MoveBlock(id, line, side); moved && e.treeEdit(t) {
					changed = true
				}
			}
			if has && cur.Height != h {
				if t, did := e.tree.ResizeBlock(id, h); did && e.treeEdit(t) {
					changed = true
				}
			}
		}
		if !ok {
			t, nid := e.tree.AddBlock(line, side, order, h)
			if e.treeEdit(t) {
				e.blk[b.Key] = nid
				changed = true
				if !b.Note {
					setChanged = true
				}
			}
		}
	}
	for k, id := range e.blk {
		if !want[k] {
			if t, ok := e.tree.RemoveBlock(id); ok && e.treeEdit(t) {
				changed = true
			}
			delete(e.blk, k)
			setChanged = true
		}
	}
	for k := range e.blkRows {
		if !want[k] {
			delete(e.blkRows, k)
		}
	}
	if setChanged {
		e.maxBlockW = 0
	}
	if changed {
		e.gen++
	}
}

// winSpan is the document y range the window takes, blocks included.
func (e *Editor) winSpan() (top, bot Units) {
	hs := e.heights()
	n := hs.Count()
	if n == 0 {
		return 0, 0
	}
	f, l := 0, n-1
	if e.windowed() {
		f, l = min(e.win.First, n-1), min(e.win.Last, n-1)
	}
	top = hs.Top(f)
	bot = hs.RowTop(l, max(0, hs.Rows(l)-1)) + hs.RowHeight(l)
	if e.windowed() && e.win.Hide {
		// no line: its blocks only (above or below the line)
		ht, hb, any := Units(0), Units(0), false
		for _, b := range e.win.Blocks {
			if id, ok := e.blk[b.Key]; ok {
				if tb, ok := e.tree.Block(id); ok && !tb.Hidden {
					bt := treeUnits(tb.Top)
					if !any {
						ht, hb = bt, bt
					}
					ht, hb, any = min(ht, bt), max(hb, bt+treeUnits(tb.Height)), true
				}
			}
		}
		if any {
			return ht, hb
		}
	}
	if e.windowed() {
		for _, b := range e.win.Blocks {
			id, ok := e.blk[b.Key]
			if !ok {
				continue
			}
			if tb, ok := e.tree.Block(id); ok && !tb.Hidden {
				bt := treeUnits(tb.Top)
				top = min(top, bt)
				bot = max(bot, bt+treeUnits(tb.Height))
			}
		}
	}
	for k := range e.boxID { // boxes under the lines shown are part of what is shown
		if bt, bb, line, ok := e.boxSpan(k); ok && line >= f && line <= l {
			top, bot = min(top, bt), max(bot, bb)
		}
	}
	return top, max(top, bot)
}

// paintBlocks draws the row blocks that meet the viewport: text is the
// text layer (inside the text clip), else the gutter layer, with the marks
// of marks that are on a block's rows (decor.Mark.Block).
func (e *Editor) paintBlocks(c port.Canvas, s port.Shaper, text bool, aTop Units, dyS, gw, W, bandH, H float32, marks []decor.Mark) {
	if text {
		e.blockRows = e.blockRows[:0]
	}
	blocks := e.activeBlocks()
	if len(blocks) == 0 {
		return
	}
	st := e.Blocks
	baseOff := e.baseOff()
	for _, b := range blocks {
		id, ok := e.blk[b.Key]
		if !ok {
			continue
		}
		tb, ok := e.tree.Block(id)
		if !ok || tb.Hidden {
			continue
		}
		top := float32((treeUnits(tb.Top) - aTop).Px()) - dyS
		if top >= H || top+float32(tb.Height) <= 0 {
			continue
		}
		// from the first line in view to the last (blockrows.go): not a walk
		// over the block's lines
		x := e.blockIdx(b)
		first := 0
		if top < 0 && e.lineH > 0 {
			first = x.lineAt(int(-top / e.lineH))
		}
		y := top + float32(x.top(first))*e.lineH
		for i := first; i < len(b.Lines); i++ {
			line := b.Lines[i]
			if y >= H {
				break
			}
			ll, w := e.blockWrap(line)
			rows := 1
			if w != nil {
				rows = w.rows()
			}
			y0 := y
			y += float32(rows) * e.lineH
			if y0 >= H || y <= 0 {
				continue
			}
			if !text {
				if !b.Note { // a Note has nothing in the gutter
					e.paintBlockGutter(c, s, b, i, y0, y, baseOff, gw, st, marks)
				}
				continue
			}
			for r := 0; r < rows; r++ {
				ry := y0 + float32(r)*e.lineH
				if ry >= H || ry+e.lineH <= 0 {
					continue
				}
				part := rowRef{ll: ll, to: len(line)}
				if w != nil {
					part = e.rowPart(ll, w, line, r)
				}
				var vis [][2]int // its blanks drawn visibly (RowBlock.Blanks), in ll's columns
				if i < len(b.Blanks) {
					for _, v := range b.Blanks[i] {
						if v[0] >= 0 && v[0] < v[1] && v[1] <= len(line) {
							vis = append(vis, [2]int{v[0] - part.base, v[1] - part.base})
						}
					}
				}
				ox := e.viewX(part.px)
				d := drawnBlockRow{key: b.Key, row: i, text: line, top: ry, bot: ry + e.lineH, note: b.Note}
				e.blockRows = append(e.blockRows, d)
				if !b.Note {
					c.Fill(port.R(gw, ry, W, ry+e.lineH), st.Band)
					if i >= b.Highlight[0] && i < b.Highlight[1] {
						c.Fill(port.R(gw, ry, W, ry+e.lineH), e.Theme.Tints.Find)
					}
				}
				if e.tabsDrawn() {
					lead := leadOf(line, e.TabSign) - part.base
					e.paintTabs(c, s, part.ll, ox, ry, ry+baseOff, e.lineH, part.from, part.to, lead, vis)
				}
				if len(vis) > 0 {
					a, z := part.base+part.from, part.base+part.to
					e.paintBlanks(c, s, part.ll, ox, ry+baseOff, line[a:z], part.from, vis)
				}
				for _, run := range part.ll.Runs {
					a, z := max(run.Base+run.From, part.from), min(run.Base+run.To, part.to)
					if a >= z {
						continue
					}
					col := st.Number // a Note's rows: dim text
					if !b.Note {
						col = e.Theme.Style(run.Style)
						if st.Text != 0 {
							col = st.Text
						}
					}
					c.Glyphs(run.Shaped, a-run.Base, z-run.Base, port.Point{X: ox + run.X, Y: ry + baseOff}, col)
				}
			}
		}
		if !text && !b.Note && b.Toggle {
			sz := triangleSize(&e.Theme)
			cy := top
			if b.Line == 0 && !b.Below {
				cy = top + sz*0.5
			}
			if cy+sz >= bandH && cy-sz < H {
				col := st.Sign
				if col == 0 {
					col = e.Theme.Removed
				}
				Triangle(c, &e.Theme, port.Point{X: e.changeTriX(gw), Y: e.snapPx(cy)}, true, col, &e.triBuf)
				e.recordTriHit(b.Key, gw, cy, bandH, H)
			}
		}
	}
}

// paintBlockGutter draws the gutter of line i of block b, whose rows go
// from y to bot: the band and the bar on all of them, the sign and the
// marks on its first. No number: a removed row has none in the new text
// (note 14 §7.2), so its sign sits where the number would; the bar is
// where an added line's is (decorBar), in the removed colour. The prose
// gutter has no number column and no room beside a bar: there the sign
// stays in the marker column and no bar is drawn.
func (e *Editor) paintBlockGutter(c port.Canvas, s port.Shaper, b RowBlock, i int, y, bot, baseOff, gw float32, st BlockStyle, marks []decor.Mark) {
	c.Fill(port.R(0, y, gw, bot), st.Gutter)
	col := st.Sign
	if col == 0 {
		col = e.Theme.Removed // as the triangle does (paintBlocks)
	}
	sign := e.cache.Get(s, "−", e.Font)
	sx := e.numRight() + (e.markerRight(gw)-e.numRight()-sign.Width)/2 // no number column (the prose gutter): the sign alone, in the marker column
	if !e.proseGutterOn() {
		bx := e.changeBarX(gw)
		c.Fill(port.R(bx, y, bx+e.Theme.Space.Bar, bot), col)
		sx = e.numRight() - sign.Width // right-aligned as a number
	}
	c.Glyphs(sign, 0, len("−"), port.Point{X: e.snapPx(sx), Y: y + baseOff}, col)
	key, row := b.Key, i
	e.paintMarksOn(c, marks, func(m *decor.Mark) bool { return m.Block == key && m.Row == row }, y, e.lineH, 0, e.commentW(), st.Gutter)
}

// blockWrap is the layout of a line of a row block and, when the editor
// wraps, its rows at the wrap width (as a line of the text would break:
// wrapShort); nil rows when it does not, or before a shaper is known.
func (e *Editor) blockWrap(line string) (*LineLayout, *wrapInfo) {
	if e.shaper == nil {
		return nil, nil
	}
	ll := e.cache.Layout(e.shaper, line, e.Font, float32(e.TabWidth)*e.charW)
	if e.wrapW <= 0 {
		return ll, nil
	}
	return ll, e.wrapShort(ll, line)
}

// drawnBlockRow is a row of a row block as the last frame painted it, in
// view coordinates.
type drawnBlockRow struct {
	key      uint64
	row      int
	text     string
	top, bot float32
	note     bool // a row of a Note block: not a removed line
}

// BlockRowAt returns the row of a row block painted at p in the last frame
// (text or gutter): the block's Key and the row's index in its Lines.
func (e *Editor) BlockRowAt(p port.Point) (key uint64, row int, ok bool) {
	if p.X < 0 || p.Y < 0 || p.Y >= e.viewH() || e.onBand(p) {
		return 0, 0, false
	}
	for _, d := range e.blockRows {
		if !d.note && p.Y >= d.top && p.Y < d.bot {
			return d.key, d.row, true
		}
	}
	return 0, 0, false
}

// NoteRowAt returns the Key of the Note block whose row was painted at p
// in the last frame (text or gutter).
func (e *Editor) NoteRowAt(p port.Point) (key uint64, ok bool) {
	if p.X < 0 || p.Y < 0 || p.Y >= e.viewH() || e.onBand(p) {
		return 0, false
	}
	for _, d := range e.blockRows {
		if d.note && p.Y >= d.top && p.Y < d.bot {
			return d.key, true
		}
	}
	return 0, false
}

// NoteRowPoint returns a point on the first row of a Note block painted in
// the last frame whose text match accepts.
func (e *Editor) NoteRowPoint(match func(key uint64, text string) bool) (port.Point, bool) {
	for _, d := range e.blockRows {
		if d.note && d.top >= 0 && match(d.key, d.text) {
			return port.Point{X: e.viewX(0) + e.charW, Y: (d.top + d.bot) / 2}, true
		}
	}
	return port.Point{}, false
}

// BlockRowPoint returns a point in the gutter of the first row of a row
// block painted in the last frame that match accepts.
func (e *Editor) BlockRowPoint(match func(key uint64, row int, text string) bool) (port.Point, bool) {
	for _, d := range e.blockRows {
		if !d.note && d.top >= 0 && match(d.key, d.row, d.text) {
			return port.Point{X: max(1, e.gutterW()-e.charW), Y: (d.top + d.bot) / 2}, true
		}
	}
	return port.Point{}, false
}

// ---------------------------------------------------------------- embedded (hosted by a List)

// embedHeight is the height of what the editor shows, in Units.
func (e *Editor) embedHeight() Units {
	e.sync()
	top, bot := e.winSpan()
	return bot - top
}

// innerY is how far the editor is scrolled into what it shows.
func (e *Editor) innerY() Units {
	top, bot := e.winSpan()
	return max(0, min(e.scrollYU()-top, max(0, bot-top-1)))
}

// setInner scrolls the editor to y Units into what it shows.
func (e *Editor) setInner(y Units) {
	e.sync()
	top, bot := e.winSpan()
	e.setScrollU(top + max(0, min(y, max(0, bot-top-1))))
}

// caretSpan is the y range of the main caret's row, in Units from the top
// of what the editor shows.
func (e *Editor) caretSpan() (top, bot Units) {
	return e.offsetSpan(e.sel.Main().Head)
}

// offsetSpan is the row of byte off of the text, in Units from the top of
// what the editor shows (caretSpan, List.RevealOffset).
func (e *Editor) offsetSpan(off int) (top, bot Units) {
	e.sync()
	off = e.text.ClipOffset(max(0, min(off, e.text.Len())), rope.Left)
	line, row, _ := e.caretPos(off)
	hs := e.heights()
	if e.windowed() {
		if line < e.win.First {
			line, row = e.win.First, 0
		} else if line > e.win.Last {
			line, row = e.win.Last, max(0, hs.Rows(e.win.Last)-1)
		}
	}
	wt, _ := e.winSpan()
	t := hs.RowTop(line, row) - wt
	return t, t + hs.RowHeight(line)
}

// rangeSpan is the rows of [from, to] of the text (Editor.jumpSpan), in
// Units from the top of what the editor shows: a List's jump.
func (e *Editor) rangeSpan(from, to, head int, H Units) (top, bot Units) {
	e.sync()
	n := e.text.Len()
	from = e.text.ClipOffset(max(0, min(from, n)), rope.Left)
	to = e.text.ClipOffset(max(from, min(to, n)), rope.Left)
	t, b := e.jumpSpan(from, to, head, H)
	wt, _ := e.winSpan()
	return t - wt, b - wt
}

// atEdge reports whether the main caret, with nothing selected, is on the
// first (up) or the last row of what the editor shows, and its content x.
func (e *Editor) atEdge(up bool) (bool, float64) {
	e.sync()
	m := e.sel.Main()
	if !m.Empty() || len(e.rs) != 1 {
		return false, 0
	}
	line, row, x := e.caretPos(m.Head)
	n := e.text.LineCount()
	f, l := 0, n-1
	if e.windowed() {
		f, l = e.win.First, e.win.Last
	}
	if up {
		return line == f && row == 0, x
	}
	return line == l && row == max(0, e.heights().Rows(l)-1), x
}

// enterAt puts the caret on the last (bottom) or first row of what the
// editor shows, at content x: the caret arriving from the item beside it.
func (e *Editor) enterAt(h port.Host, bottom bool, x float64) {
	e.sync()
	n := e.text.LineCount()
	f, l := 0, n-1
	if e.windowed() {
		f, l = e.win.First, e.win.Last
	}
	line, row := f, 0
	if bottom {
		line = l
		row = max(0, e.heights().Rows(l)-1)
	}
	off, _ := e.offAtRowX(line, row, x)
	e.setSel(0, selection.Caret(off))
	e.goalsOK = false
	e.touched(h, 0)
}

// atEnd reports whether the main caret, alone and with nothing selected,
// is at the start (start) or the end of what the editor shows.
func (e *Editor) atEnd(start bool) bool {
	e.sync()
	m := e.sel.Main()
	if !m.Empty() || len(e.rs) != 1 {
		return false
	}
	s0, eT := e.bounds()
	if start {
		return m.Head == s0
	}
	return m.Head == eT
}

// enterEnd puts the caret at the end (end) or the start of what the editor
// shows: the caret arriving by Left or Right from the item beside it.
func (e *Editor) enterEnd(h port.Host, end bool) {
	e.sync()
	s0, eT := e.bounds()
	off := s0
	if end {
		off = eT
	}
	e.setSel(0, selection.Caret(off))
	e.goalsOK = false
	e.touched(h, 0)
}

// dropSelection collapses the selection to the main caret: the focus left
// this item.
func (e *Editor) dropSelection() {
	e.sync()
	e.endComposition()
	if m := e.sel.Main(); !m.Empty() || len(e.rs) > 1 {
		e.setSel(0, selection.Caret(m.Head))
	}
}

// GutterAt reports the buffer line whose gutter cell holds p (a point of
// the view), if p is in the gutter.
func (e *Editor) GutterAt(p port.Point) (line int, ok bool) {
	if e.shaper == nil || e.inFrame || e.NoGutter || p.X < 0 || p.X >= e.gutterW() || p.Y < 0 || p.Y >= e.viewH() || e.onBand(p) {
		return 0, false
	}
	e.sync()
	off, _ := e.hit(port.Point{X: e.textLeft(), Y: p.Y})
	return e.pt(off).Line, true
}

// LineNumAt reports the 0-based buffer line whose line-number column holds p
// (a point of the view), if p is over a real text line's line number (not the
// comment cell, not a box, note, or removed-line block, and not covered by a
// band or pin).
func (e *Editor) LineNumAt(p port.Point) (line int, ok bool) {
	if e.shaper == nil || e.inFrame || e.NoGutter || e.proseGutterOn() || p.X < e.numLeft() || p.X >= e.numRight() || p.Y < 0 || p.Y >= e.viewH() || e.onBand(p) {
		return 0, false
	}
	if _, ok := e.NoteRowAt(p); ok {
		return 0, false
	}
	if _, _, ok := e.BlockRowAt(p); ok {
		return 0, false
	}
	e.sync()
	return e.lineAt(p, false)
}

// LineNumX returns the horizontal bounds [minX, maxX) of the line-number
// column in view coordinates (empty when hidden).
func (e *Editor) LineNumX() (minX, maxX float32) {
	if e.NoGutter || e.proseGutterOn() {
		return 0, 0
	}
	return e.numLeft(), e.numRight()
}

// blockRowSpan returns the vertical span (relative to the window's top) of
// 0-based row inside the row block with key, if present in the window.
func (e *Editor) blockRowSpan(key uint64, row int) (top, bot Units, ok bool) {
	if !e.windowed() {
		return 0, 0, false
	}
	id, exists := e.blk[key]
	if !exists {
		return 0, 0, false
	}
	tb, exists := e.tree.Block(id)
	if !exists || tb.Hidden {
		return 0, 0, false
	}
	for _, b := range e.win.Blocks {
		if b.Key != key {
			continue
		}
		if row < 0 || row >= len(b.Lines) {
			return 0, 0, false
		}
		x := e.blockIdx(b)
		wt, _ := e.winSpan()
		lineU := ToUnits(float64(e.lineH))
		t := treeUnits(tb.Top) + Units(x.top(row))*lineU - wt
		return t, t + lineU, true
	}
	return 0, 0, false
}

// noLines reports whether the editor's window shows none of its lines
// (Window.Hide): no caret goes into it.
func (e *Editor) noLines() bool {
	e.sync()
	return e.windowed() && e.win.Hide
}
