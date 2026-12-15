package view

import (
	"math"
	"slices"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/rivo/uniseg"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/text/rope"
	"github.com/somefunprojects/kaagaz/view/rowtree"
)

// Vertical layout and soft wrap.
//
// The row tree (view/rowtree) holds, for every line, how many visual rows it
// takes; the editor reads it through Heights (treeHeights) and through
// nothing else. Without soft wrap every line has one row and the tree is a
// single node.
//
// With soft wrap a line's row count is known only once the line has been
// laid out at the current width. The tree therefore holds, for each line,
// either that count or an estimate: one row for a line never laid out, or
// the count it had at another width or before its text changed. Estimates
// are corrected whenever a line's geometry is asked for (Editor.ln), which
// a frame does for every row it is about to paint before it paints any
// (Editor.settle). Because the scroll position is content, "the row that
// holds byte anchorOff is dy below the viewport top", and never a y, a
// correction above the viewport moves nothing on screen, and one below it
// only pushes later rows down.
//
// Where the rows of a line break is not stored per line. For a line of up to
// longLineBytes it is a function of the line's layout and the width, kept
// beside the layout in the shape cache (LineLayout.wrap); for a longer line
// the rows are broken piece by piece, each piece from where the piece before
// it ended, so that a row runs across pieces ("The rows of a long line",
// below); where the pieces are is a function of the line's text (cuts.go).

// wrapState is the editor's soft-wrap setting and vertical layout.
type wrapState struct {
	// Wrap turns soft wrap on: lines wider than the text area continue on
	// further rows instead of scrolling sideways. It is read at each frame.
	Wrap bool
	// WrapIndent places the continuation rows of a wrapped line: they
	// start under the line's first non-blank character, WrapIndent
	// character widths further in (a hanging indent). Negative: they start
	// at column 0.
	WrapIndent int

	tree    rowtree.Tree
	wrapW   float32 // the width rows break at; 0 while wrap is off or nothing is laid out
	wrapInd int     // the WrapIndent the rows were made with
	// gen counts changes of the tree's row counts. A frame lays out until
	// it stops moving, then paints.
	gen uint64
	// rebuilds counts the times the tree was found out of step with the
	// text and built again (never, if spliceTree is right).
	rebuilds int
	// treeErr is why the tree refused the layout the editor asked of it
	// this frame (ruling R11), or nil. It is asked once a frame (checkTree)
	// and shown in the status strip for as long as it holds.
	treeErr error
	// unsettled counts frames in which a row count changed while painting
	// (never, if settle is right).
	unsettled int
}

// ---------------------------------------------------------------- the tree as Heights

// treeHeights reads a row tree in Units. The tree's exported API is float64
// pixels, but every value it reports is a whole number of 1/64 px, exactly
// representable up to 2^53 units (1.4e14 px, a document of 6e12 rows), so
// the conversions here lose nothing and nothing is ever accumulated in
// floating point.
type treeHeights struct{ t rowtree.Tree }

func treeUnits(px float64) Units { return Units(math.Round(px * UnitsPerPx)) }

func (h treeHeights) Count() int            { return h.t.Count() }
func (h treeHeights) Top(line int) Units    { return treeUnits(h.t.LineTop(line)) }
func (h treeHeights) Height(line int) Units { return treeUnits(h.t.LineHeight(line)) }
func (h treeHeights) LineAt(y Units) int    { return h.t.Exact().LineAt(rowtree.Units(y)) }
func (h treeHeights) Total() Units          { return treeUnits(h.t.TotalHeight()) }
func (h treeHeights) RowTop(line, row int) Units {
	return treeUnits(h.t.RowTop(line, row))
}
func (h treeHeights) Rows(line int) int {
	if line < 0 || line >= h.t.Count() {
		return 0
	}
	return h.t.Line(line).Rows
}
func (h treeHeights) RowHeight(line int) Units {
	if line < 0 || line >= h.t.Count() {
		return treeUnits(h.t.DefaultRowHeight())
	}
	return treeUnits(h.t.Line(line).RowHeight)
}

// RowAt names a row that exists (R21, rowtree DECISIONS 27): inside a block
// over lines without rows Tree.At names the block's line, which has none,
// and every caller indexes the row it is given. Units are the tree's (both
// are 1/64 px).
func (h treeHeights) RowAt(y Units) (line, row int) {
	return h.t.Exact().RowAt(rowtree.Units(y))
}

func (e *Editor) heights() Heights {
	e.keepARow()
	return treeHeights{e.tree}
}

// keepARow holds the view's half of R21: RowAt names only rows that exist,
// so a layout of lines has at least one. The view itself never gives a line
// fewer than one row (setRows); a block that hides every line (a preview
// of the whole file standing in for its text) would leave none, and then
// the first line keeps one row, under the block. Every caller that turns a
// y into a row (hit, setScrollU, the frame) reads the layout through
// heights, so none is handed a row that does not exist. A tree without
// lines is the refused state (treeEdit) and stays as it is.
func (e *Editor) keepARow() {
	if e.tree.Rows() == 0 && e.tree.Count() > 0 && e.tree.Err() == nil {
		if e.treeEdit(e.tree.SetWrap(0, 1)) {
			e.gen++
		}
	}
}

// rowU is the height of a text row.
func (e *Editor) rowU() Units { return ToUnits(float64(e.lineH)) }

// The row tree refuses an edit it cannot answer (too tall a window, too
// many lines) and returns the tree it was given with Err set. The editor
// never keeps such a tree as if the edit had happened:
//
//   - a refused row count (setRows) changes nothing: the tree is the layout
//     from before, the line keeps the count it had, and gen does not move,
//     so a frame comes to rest;
//   - after any other refusal the tree is not the layout of this text at
//     this row height. It is made again from the text; if that is refused
//     too, e.tree is that refusal: a tree without lines whose row height is
//     the editor's. Then no row exists, nothing of the text is painted,
//     and every later edit of the tree is refused without a look.
//
// Either way treeErr holds the reason, and the status strip shows it.
// checkTree, at the start of each frame, forgets a refusal that no longer
// holds: a tree without lines is tried again (the text or the font may
// have changed), and a refused row count is raised again by the frame that
// lays the line out.

// treeEdit takes the result of an edit of the tree and reports whether it
// was applied.
func (e *Editor) treeEdit(u rowtree.Tree) bool {
	if err := u.Err(); err != nil {
		e.treeErr = err
		return false
	}
	e.tree = u
	return true
}

// checkTree asks the tree for its error, once a frame.
func (e *Editor) checkTree() {
	e.treeErr = nil
	if e.tree.Err() != nil {
		e.resetTree(e.text)
	}
}

// setRows records that line takes n rows.
func (e *Editor) setRows(line, n int) {
	n = max(1, min(n, math.MaxInt32))
	if line < e.tree.Count() && e.tree.Line(line).Rows != n {
		if e.treeEdit(e.tree.SetWrap(line, n)) {
			e.gen++
		}
	}
}

// setRowHeight lazily records a custom per-line row height in the row tree
// when h differs from the tree's current height for line. Setting h == e.lineH
// passes 0 (the tree's default) so adjacent body-height lines coalesce in RLE.
func (e *Editor) setRowHeight(line int, h float32) {
	if line < 0 || line >= e.tree.Count() || h <= 0 {
		return
	}
	want := float64(h)
	if h == e.lineH {
		want = 0
	}
	if e.tree.Line(line).RowHeight != float64(h) {
		if e.treeEdit(e.tree.SetRowHeight(line, want)) {
			e.gen++
		}
	}
}

// spliceTree follows a change of the text (cs, in the coordinates of the
// editor's current text) in the tree: lines removed and added. A line whose
// text changed keeps its row count as an estimate; it is laid out again when
// it is next looked at.
func (e *Editor) spliceTree(cs change.Set, after rope.Rope) {
	eds := cs.Edits()
	pts := editPoints(e.text, eds)
	e.openTouchedAll(cs, pts)            // rule 3 (fold.go): before the lines move
	for i := len(eds) - 1; i >= 0; i-- { // from the end: earlier line numbers stay valid
		ed := eds[i]
		p0 := pts[i][0]
		del := pts[i][1].Line - p0.Line
		ins := strings.Count(ed.Text, "\n")
		if del == 0 && ins == 0 {
			continue
		}
		// The line the edit starts in keeps its place in the tree, unless
		// the edit starts at its first column: then what is inserted goes
		// above it, and it is the line after the removed ones that stays.
		at := p0.Line + 1
		if p0.Col == 0 {
			at = p0.Line
		}
		if !e.treeEdit(e.tree.Splice(at, del, ins)) {
			e.resetTree(after) // refused: not a miscount, so not a rebuild
			return
		}
		e.gen++
	}
	if e.tree.Err() == nil && e.tree.Count() != after.LineCount() {
		e.resetTree(after)
		e.rebuilds++
	}
}

// resetTree makes the tree afresh for text. If that is refused the editor
// has a tree without lines, and treeErr says why.
func (e *Editor) resetTree(text rope.Rope) {
	e.tree = rowtree.New(text.LineCount(), float64(e.lineH))
	if err := e.tree.Err(); err != nil {
		e.treeErr = err
	}
	clear(e.blk) // the blocks went with the tree: syncBlocks adds them again
	clear(e.boxID)
	e.gen++
}

// syncWrap brings the wrap width in step with the setting and the size of
// the text area. A new width costs nothing here: the tree keeps the row
// counts of the old width as estimates and each line is broken again when
// it is next looked at. Turning wrap off returns every line to one row at
// once (O(nodes of the tree)), because without wrap nothing is ever laid
// out to correct an estimate.
func (e *Editor) syncWrap(viewW float32) {
	w := float32(0)
	if e.Wrap {
		// one character cell stays free at the right for the caret and the
		// selected line break
		// selected line break (a space hanging past the row); with the
		// file pane's scrollbar zone over the right edge that cell and the
		// rows end short of it, so no text cell is ever under it. (A List's
		// items do not yet: DECISIONS, "Wrap".)
		right := e.charW
		if e.hasLane() {
			right += laneZone(&e.Theme)
		}
		ml, mr := e.proseMargins(viewW)
		left := e.gutterW() + ml
		if e.NoGutter {
			left = e.charW
		}
		w = max(viewW-left-mr-right, 4*e.charW)
	}
	if w == e.wrapW && e.WrapIndent == e.wrapInd {
		return
	}
	if w == 0 {
		if !e.treeEdit(e.tree.ResetWraps()) {
			e.resetTree(e.text)
		}
	} else {
		e.scrollX = 0
		if e.wrapW == 0 && e.foldTab() { // wrap turned on: folds and soft wrap do not mix (fold.go)
			e.unfoldAll()
		}
	}
	e.wrapW, e.wrapInd = w, e.WrapIndent
	e.gen++
	e.syncBlocks() // a block's lines wrap too: its height follows the width
}

// ---------------------------------------------------------------- breaking a layout into rows

// wrapInfo is the rows of one layout at one width.
type wrapInfo struct {
	width       float32
	first, cont float32 // content x at which the first row and the others start
	ind         int     // the WrapIndent it was made for; pieceInd for a piece of a long line
	starts      []int32 // the column each row starts at; starts[0] is 0
	x0          []float32
	n           int  // bytes of text
	rtl         bool // several rows of text with right-to-left script: each row is laid out on its own
	// A piece of a long line whose first row goes on from the last row of
	// the piece before it (carried): that row began before column 0, at
	// first it is first wide already, and it may end at column 0 if a row
	// may end between the two pieces (seamOpp). fresh is the answer "it
	// does end there": the piece starts a row of its own, and is broken as
	// such instead.
	//
	// tail: the last place in the last row where a row may end, if there is
	// one (tailCol, else -1), the layout's x there and the width of the text
	// after it. If the piece after this one starts with the rest of a word
	// that does not fit, that word goes to a new row from there, as it
	// would in a short line (pulled: done). hasTail says the piece before
	// this one has such a place, and pull is the answer "the row is to end
	// there".
	carried, seamOpp, fresh bool
	hasTail, pull, pulled   bool
	end                     float32 // the content x at which the last row's text ends
	tailCol                 int32
	tailX, tailW            float32
}

const pieceInd = math.MinInt

func (w *wrapInfo) rows() int { return len(w.starts) }

// rowOf is the row a caret at col is shown in: at a soft break that is the
// row starting there, or with up the one ending there.
func (w *wrapInfo) rowOf(col int, up bool) int {
	r := sort.Search(len(w.starts), func(i int) bool { return int(w.starts[i]) > col }) - 1
	r = max(r, 0)
	if up && r > 0 && int(w.starts[r]) == col {
		r--
	}
	return r
}

func (w *wrapInfo) span(r int) (a, b int) {
	a, b = int(w.starts[r]), w.n
	if r+1 < len(w.starts) {
		b = int(w.starts[r+1])
	}
	return a, b
}

func (w *wrapInfo) indent(r int) float32 {
	if r == 0 {
		return w.first
	}
	return w.cont
}

func isBlank(r rune) bool { return r == ' ' || r == '\t' }

// wideBreak reports characters between which a row may break without a
// space: CJK ideographs and syllables, kana, full-width forms, emoji.
func wideBreak(r rune) bool {
	switch {
	case r < 0x1100:
		return false
	case r <= 0x115f, r >= 0x2e80 && r <= 0xa4cf, r >= 0xac00 && r <= 0xd7a3, r >= 0xf900 && r <= 0xfaff,
		r >= 0xfe30 && r <= 0xfe4f, r >= 0xff00 && r <= 0xff60, r >= 0xffe0 && r <= 0xffe6,
		r >= 0x1f300 && r <= 0x1faff, r >= 0x20000 && r <= 0x3fffd:
		return true
	}
	return false
}

// Characters that do not start a row, and characters that do not end one
// (the common part of the kinsoku rules, and their ASCII counterparts).
const (
	noRowStart = ",.;:!?)]}、。，．：；？！）］｝〉》」』】〕〗〙〛’”ーゝゞ々"
	noRowEnd   = "([{（［｛〈《「『【〔〖〘〚‘“"
)

// breakBefore reports whether a row may end between two adjacent clusters
// that start with prev and cur: after blanks, and on either side of a wide
// character (a tab after one too).
func breakBefore(prev, cur rune) bool {
	if isBlank(cur) {
		// a blank hangs at a break; a tab does not (W4): it goes down as
		// any other character would, so after a wide one it may go alone
		return cur == '\t' && wideBreak(prev) && !strings.ContainsRune(noRowEnd, prev)
	}
	if isBlank(prev) {
		return true
	}
	if !wideBreak(prev) && !wideBreak(cur) {
		return false
	}
	return !strings.ContainsRune(noRowStart, cur) && !strings.ContainsRune(noRowEnd, prev)
}

// breakRows breaks a layout of text into rows no wider than width: at the
// last place a row may end (breakBefore), or, where a single word is wider
// than the row, before the first cluster that does not fit, at a caret
// stop. Blanks never start a row: those at a break stay on the row they
// end, past its edge if need be. Every row holds at least one cluster.
func breakRows(ll *LineLayout, text string, width, first, cont float32) *wrapInfo {
	if first+ll.Width <= width {
		return &wrapInfo{width: width, first: first, cont: cont, n: len(text), starts: []int32{0}, x0: []float32{0},
			end: first + ll.Width, tailCol: -1}
	}
	return breakPiece(ll, text, width, first, cont, false, false, false)
}

// breakPiece is breakRows for a piece of a long line. With carried, the
// piece's first row is the row the piece before it ended in, of which
// first is taken already: if the piece's first cluster does not fit there,
// or its first word does not and a row may end between the pieces
// (seamOpp), the answer has fresh set and no rows. If its first word does
// not fit, no row may end between the pieces, and the row has a place to
// end in the piece before (hasTail), the answer has pull set.
func breakPiece(ll *LineLayout, text string, width, first, cont float32, carried, seamOpp, hasTail bool) *wrapInfo {
	w := &wrapInfo{width: width, first: first, cont: cont, n: len(text), starts: []int32{0}, x0: []float32{0},
		carried: carried, seamOpp: seamOpp, hasTail: hasTail, end: first + ll.Width, tailCol: -1}
	w.resume(ll, text, 0)
	w.rtl = len(w.starts) > 1 && hasRTL(text)
	return w
}

// resume breaks the text from the start of row r on (again): rows up to r
// keep their starts, the later ones are made anew.
func (w *wrapInfo) resume(ll *LineLayout, text string, r int) {
	width, cont := w.width, w.cont
	w.starts, w.x0 = w.starts[:r+1], w.x0[:r+1]
	cl := ll.Clusters
	var (
		rowStart  = int(w.starts[r]) // column the row starts at
		rowCum    float32
		indent    = w.indent(r)
		cum       float32 // advances before cluster i
		opp, oppI = -1, 0
		oppCum    float32
		i0        = 0
		// floor: a row may end after this column. That is the row's start,
		// but for a row carried in from the piece before, which started
		// before column 0.
		floor = rowStart
	)
	// the cluster last asked about: a cluster of many characters is
	// segmented once
	ca, cb := 0, -1
	snap := func(col int) int { // SnapStop(text, col)
		if col < ca || col >= cb {
			ca, cb = clusterAround(text, col)
		}
		return ca
	}
	for i0 < len(cl) && int(cl[i0].Byte) < rowStart {
		cum += cl[i0].Adv
		i0++
	}
	rowCum = cum
	// Caret stops are asked for in rising order within a row, so they are
	// found by going on from the last one (a row starts at one), not by
	// IsStop, which looks for a safe place to start from each time and in
	// text without ASCII finds none short of the text's start.
	gb, gst := rowStart, -1
	isStop := func(col int) bool {
		for gb < col {
			var c string
			c, _, _, gst = uniseg.FirstGraphemeClusterInString(text[gb:], gst)
			gb += len(c)
		}
		return gb == col
	}
	if w.carried && r == 0 {
		floor = -1
		if w.seamOpp {
			opp = 0
		}
	}
	for i := i0; i < len(cl); i++ {
		c := cl[i]
		col := int(c.Byte)
		if col >= len(text) {
			break
		}
		if col > floor {
			r, _ := utf8.DecodeRuneInString(text[col:])
			// a place where a row may end, if it is a caret stop (between two
			// ASCII characters it always is)
			if i > 0 && col > rowStart {
				prev, _ := utf8.DecodeRuneInString(text[cl[i-1].Byte:])
				if breakBefore(prev, r) && ((prev < 0x80 && r < 0x80) || isStop(col)) {
					opp, oppI, oppCum = col, i, cum
				}
			}
			// a blank past the edge stays on the row it ends (it draws
			// nothing there), but a tab draws a mark (R48(2)): past the
			// edge it would be painted outside the row, so it goes down
			// like any other character (ui TestSeldomSeenRowsScaleToo)
			if (r == '\t' || !isBlank(r)) && indent+(cum-rowCum)+c.Adv > width {
				b, bi, bcum := col, i, cum
				whole := false
				if opp > floor {
					b, bi, bcum = opp, oppI, oppCum
				} else if floor < 0 && w.hasTail {
					w.pull = true // the row ends in the piece before
					return
				} else if s := snap(col); s <= floor {
					whole = true // one cluster wider than the row: it stays whole
				} else {
					for bi > 0 && int(cl[bi-1].Byte) >= s {
						bi--
						bcum -= cl[bi].Adv
					}
					b = int(cl[bi].Byte)
				}
				if !whole && b == 0 && floor < 0 {
					w.fresh = true // the carried row ends between the pieces
					return
				}
				if !whole {
					w.starts = append(w.starts, int32(b))
					w.x0 = append(w.x0, cl[bi].X)
					rowStart, rowCum, indent, opp = b, bcum, cont, -1
					floor = b
					gb, gst = b, -1
					if bi < i {
						// What moved down is laid out again on its own row:
						// it may not fit there either.
						i, cum = bi-1, bcum
						continue
					}
				}
			}
		}
		cum += c.Adv
	}
	w.end = indent + (cum - rowCum)
	if w.tailCol = -1; opp > floor {
		w.tailCol, w.tailW = int32(opp), cum-oppCum
		if oppI < len(cl) {
			w.tailX = cl[oppI].X
		}
	}
}

// wrapShort returns the rows of a whole line's layout at the current width.
func (e *Editor) wrapShort(ll *LineLayout, text string) *wrapInfo {
	return e.wrapShortFor(ll, text, e.wrapW, e.Font)
}

// wrapShortFor returns the rows of a whole line's layout at width and font f
// (used for per-line heading outdent widths and proportional RTL prose rows).
func (e *Editor) wrapShortFor(ll *LineLayout, text string, width float32, f port.FontSpec) *wrapInfo {
	if w := ll.wrap; w != nil && w.width == width && w.ind == e.wrapInd {
		return w
	}
	cont := float32(0)
	if e.wrapInd >= 0 && ll.Width > width {
		ws := leadingWS(text)
		if ll.hang > 0 {
			ws = ll.hang
		}
		for _, c := range ll.Clusters {
			if int(c.Byte) >= ws {
				break
			}
			cont += c.Adv
		}
		cont = e.snapPx(min(cont+float32(e.wrapInd)*e.charW, width/2))
	}
	w := breakRows(ll, text, width, 0, cont)
	w.ind = e.wrapInd
	if w.rtl {
		e.fitRowsFont(ll, w, text, f)
	}
	ll.wrap = w
	return w
}

// rowLayout lays out one row of a line with right-to-left script as its own
// text. It is the same function of the text as the whole line's layout: such
// a line has no tab stops, a tab is one blank in it, on the line and on each
// of its rows alike (a row's text alone may hold no right-to-left script;
// it is still a row of such a line).
func (e *Editor) rowLayout(text string) *LineLayout {
	return e.rowLayoutFont(text, e.Font)
}

func (e *Editor) rowLayoutFont(text string, f port.FontSpec) *LineLayout {
	return e.cache.LayoutPlain(e.shaper, text, f, tabsAreBlanks)
}

// fitRows makes the rows of a line that is drawn row by row (w.rtl) fit as
// they are drawn. breakRows measured them in the whole line's layout; a row
// shaped on its own can come out wider (other joining forms at its ends,
// another base direction). Each row is therefore measured in its own
// layout, and while its text without the blanks at its end is wider than
// the row, it ends at an earlier place and the rows after it are broken
// again. A row of one cluster stays, as everywhere.
func (e *Editor) fitRows(ll *LineLayout, w *wrapInfo, text string) {
	e.fitRowsFont(ll, w, text, e.Font)
}

func (e *Editor) fitRowsFont(ll *LineLayout, w *wrapInfo, text string, f port.FontSpec) {
	for r := 0; r < len(w.starts); r++ {
		for {
			a, b := w.span(r)
			end := a + len(strings.TrimRight(text[a:b], " \t"))
			var used float32
			for _, c := range e.rowLayoutFont(text[a:b], f).Clusters {
				if int(c.Byte) < end-a {
					used += c.Adv
				}
			}
			if w.indent(r)+used <= w.width {
				break
			}
			// the last place before the row's last cluster where a row may
			// end; failing that, the last caret stop there
			p := -1
			for q := prevStopIn(text, end); q > a; q = prevStopIn(text, q) {
				cur := runeAt(text, q)
				if isBlank(cur) {
					continue
				}
				if breakBefore(runeBefore(text, q), cur) {
					p = q
					break
				}
				if p < 0 {
					p = q
				}
			}
			if p <= a {
				break
			}
			w.starts = append(w.starts[:r+1], int32(p))
			w.x0 = append(w.x0[:r+1], 0)
			w.resume(ll, text, r+1)
		}
	}
}

// prevStopIn is the last caret stop of text before column col.
func prevStopIn(text string, col int) int {
	if col <= 0 {
		return -1
	}
	return SnapStop(text, col-1)
}

// capHang keeps a hanging indent from taking more than half the row.
func (e *Editor) capHang(x float32) float32 { return e.snapPx(min(x, e.wrapW/2)) }

// pieceIn is what the rows of a piece of a long line are broken from: the
// content x at which its first row has room, and, if that row is the last
// row of the piece before it going on (carried), the last character of that
// piece. The zero value is the first piece of a line.
//
// hasTail: that row has a place to end in the piece before (see wrapInfo).
type pieceIn struct {
	first   float32
	carried bool
	prev    rune
	hasTail bool
}

// wrapPiece returns the rows of the layout of one piece of a long line,
// and whether its first row is the row carried in. With pull, there are no
// rows: the carried row is to end in the piece before first.
func (e *Editor) wrapPiece(ll *LineLayout, text string, in pieceIn, cont float32, f port.FontSpec) (w *wrapInfo, contd, pull bool) {
	if in.carried && !hasRTL(text) {
		// (a piece with right-to-left script is drawn row by row, each row
		// laid out as its own text: it neither goes on in a row nor is
		// gone on from)
		r, _ := utf8.DecodeRuneInString(text)
		w = breakPiece(ll, text, e.wrapW, in.first, cont, true, breakBefore(in.prev, r), in.hasTail)
		if w.pull {
			return nil, false, true
		}
		if !w.fresh {
			w.ind = pieceInd
			return w, true, false
		}
	}
	first := cont
	if in == (pieceIn{}) {
		first = 0
	}
	w = breakPiece(ll, text, e.wrapW, first, cont, false, false, false)
	w.ind = pieceInd
	if w.rtl {
		e.fitRowsFont(ll, w, text, f)
	}
	return w, false, false
}

// ---------------------------------------------------------------- rows of a line

// rowRef is one visual row of a wrapped line: columns [from, to) of layout
// ll, whose column 0 is the line's column base and whose origin is at
// content x px.
//
// A row of a long line that runs on into the next pieces has one further
// part for each of them (more), in order, each a rowRef of its own layout.
type rowRef struct {
	ll             *LineLayout
	px             float64
	base, from, to int
	soft           bool // the row ends at a soft break, not at the line's end
	more           []rowRef
}

func (r rowRef) c0() int { return r.base + r.from }
func (r rowRef) c1() int {
	if n := len(r.more); n > 0 {
		return r.more[n-1].base + r.more[n-1].to
	}
	return r.base + r.to
}

// partAt is the part of the row that holds column col of the line.
func (r rowRef) partAt(col int) rowRef {
	for i := len(r.more) - 1; i >= 0; i-- {
		if col >= r.more[i].c0() {
			return r.more[i]
		}
	}
	return r
}

// caretX is the content x of a caret before column col of the line.
func (r rowRef) caretX(col int) float64 {
	r = r.partAt(col)
	return r.px + float64(r.ll.CaretX(col-r.base))
}

// hit is the column of the row nearest to content x.
func (r rowRef) hit(x float64) int {
	for i := len(r.more) - 1; i >= 0; i-- {
		if m := r.more[i]; x >= m.px+float64(m.ll.CaretX(m.from)) {
			r = m
			break
		}
	}
	return r.base + max(r.from, min(r.to, r.ll.Hit(float32(x-r.px))))
}

// rowPart places row r of a layout broken by w.
func (e *Editor) rowPart(ll *LineLayout, w *wrapInfo, text string, r int) rowRef {
	return e.rowPartFont(ll, w, text, r, e.Font)
}

func (e *Editor) rowPartFont(ll *LineLayout, w *wrapInfo, text string, r int, f port.FontSpec) rowRef {
	a, b := w.span(r)
	if w.rtl {
		// Bidi reordering is per row: the row is laid out as its own text,
		// in one colour (a piece of a line cannot be lexed alone).
		return rowRef{ll: e.rowLayoutFont(text[a:b], f), px: float64(w.indent(r)), base: a, to: b - a}
	}
	// The shift is a whole number of device pixels, so a continuation row
	// rasterises exactly like the same glyphs on an unwrapped line.
	return rowRef{ll: ll, px: float64(e.snapPx(w.indent(r) - w.x0[r])), from: a, to: b}
}

func (l lineRef) wrapped() bool { return l.e.wrapW > 0 }

// rows is the number of visual rows of the line.
func (l lineRef) rows() int {
	switch {
	case !l.wrapped():
		return 1
	case l.long != nil:
		return l.long.rows()
	}
	return l.w.rows()
}

// The rows of a long line.
//
// A row is not bound to a piece: it starts in one piece and may run on into
// the next ones, so that the line breaks where the same text would break as
// a short line, with no short row where a piece ends. Each piece is still
// broken on its own (breakPiece), from the one thing it needs of the pieces
// before it: where the last row of the piece before ended (pieceIn). The
// rows that START in a piece are the rows it counts; the first row of its
// own breaking is not among them if it is the row carried in (lsub.contd).
// A piece that fits whole into the carried row counts none.
//
// So the pieces of a line are a chain, valid from the line's start: a piece
// is wrapped rightly if it was wrapped from what the piece before it, itself
// rightly wrapped, ended with. ensure checks that link for the piece asked
// for and for the pieces up to wrapBack bytes before it, wraps those that
// were never wrapped, and wraps again those whose link no longer holds (the
// text before them was edited); further back it takes what is there. A
// piece far into a line none of whose text within wrapBack before it was
// ever wrapped (the view jumped there) cannot wait for megabytes to be laid
// out: the chain starts anew wrapBack before it, with a piece that starts a
// row whatever ends before it (lsub.seam). That piece stays the start of a
// row until the line has been read from its top as far as it: rows in view
// never move because a piece above them was wrapped later, as when the
// view scrolls up from a jump. A piece knows whether its chain reaches the
// line's start (lsub.top: the first piece, and a piece wrapped from one
// that does). When the piece before a seam is such a piece, the seam goes
// and the piece is wrapped on from it (chain): reading a line from its top
// leaves no seam behind, whatever was jumped to before. A width change
// drops every seam (rewrap).

// wrapBack is how many bytes of unwrapped pieces before a piece are wrapped
// just to give it the row it goes on from.
const wrapBack = 16 << 10

// outOf is what the piece after v is wrapped from.
func (l lineRef) outOf(v *lsub) pieceIn {
	if !v.open {
		return pieceIn{first: l.long.hang}
	}
	return pieceIn{first: v.end, carried: true, prev: v.last, hasTail: v.hasTail}
}

// ensure lays out piece p of a long line, wrapped in its place in the
// chain, and makes the count of the rows that start in it exact.
func (l lineRef) ensure(p pid) *wrapInfo {
	L := l.long
	v := l.sub(p)
	if !v.rOK || v.okAt != L.epoch {
		l.chain(p)
	}
	if w := v.wr; w != nil && w.width == L.wrapW && w.cont == L.hang {
		return w
	}
	// its rows were dropped with its layout: they are the same again
	l.rebreak(p, v)
	return v.wr
}

// pieceRows is the number of rows that start in piece p.
func (l lineRef) pieceRows(p pid) int {
	l.ensure(p)
	return int(l.sub(p).rows)
}

// chain makes piece p and the pieces before it, as far as they are looked
// at, a valid chain (see above).
func (l lineRef) chain(p pid) {
	L := l.long
	var buf [32]pid
	list := buf[:0]
	back := 0
	for q := p; ; {
		v := l.sub(q)
		list = append(list, q)
		pr, ok := l.prevPiece(q)
		if ok && v.rOK && v.seam {
			if pv := l.sub(pr); pv.rOK && pv.top {
				// The line has now been read from its top as far as this
				// seam: it goes, and the piece goes on from the one
				// before like any other (see top).
				v.seam = false
			}
		}
		if !ok || (v.rOK && v.seam) {
			break
		}
		if q != p {
			if v.rOK && v.okAt == L.epoch {
				break // checked since anything changed
			}
			if back += v.b - v.a; back > wrapBack {
				if !v.rOK {
					v.seam = true
				}
				break
			}
		}
		q = pr
	}
	for i := len(list) - 1; i >= 0; i-- {
		q := list[i]
		v := l.sub(q)
		var want pieceIn
		top := false
		switch {
		case q == (pid{}):
			top = true
		case v.seam:
			want = pieceIn{first: L.hang}
		case i == len(list)-1:
			continue // as far back as is looked: taken as it is
		default:
			pv := l.sub(list[i+1])
			want, top = l.outOf(pv), pv.top
		}
		if !v.rOK || v.in != want {
			l.wrapSub(q, v, want)
		}
		v.top = top
	}
	for _, q := range list {
		l.sub(q).okAt = L.epoch
	}
}

// wrapSub wraps piece p from in and counts the rows that start in it.
func (l lineRef) wrapSub(p pid, v *lsub, in pieceIn) {
	L := l.long
	if q, ok := l.prevPiece(p); ok {
		// Whether the piece before ends its last row early for this one
		// (pull) is this piece's to say, and it says it anew.
		if vq := l.sub(q); vq.rOK && vq.pulled {
			vq.pulled = false
			l.rebreak(q, vq)
			if in.carried {
				in = l.outOf(vq)
			}
		}
	}
	v.in, v.pulled = in, false
	if !l.rebreak(p, v) {
		q, _ := l.prevPiece(p)
		vq := l.sub(q)
		vq.pulled = true
		l.rebreak(q, vq)
		v.in = l.outOf(vq) // no place to end the row is left there
		l.rebreak(p, v)
	}
	L.epoch++
}

// rebreak breaks piece p from v.in (and v.pulled) and counts the rows that
// start in it. It reports false, having done nothing, if the answer is
// that the piece before has to end its last row early.
func (l lineRef) rebreak(p pid, v *lsub) bool {
	L, e := l.long, l.e
	text := l.pText(p)
	ll := l.layoutOf(p)
	f := e.Font
	if e.proseOn() {
		f = e.lineMetrics(l.i).font
	}
	w, contd, pull := e.wrapPiece(ll, text, v.in, L.hang, f)
	if pull {
		return false
	}
	if v.pulled && w.tailCol == 0 {
		// the row ends where this piece starts: it starts a row of its own
		w, contd, _ = e.wrapPiece(ll, text, pieceIn{first: L.hang}, L.hang, f)
		w.tailCol, w.pulled = -1, true
	} else if v.pulled && w.tailCol > 0 {
		w.starts, w.x0 = append(w.starts, w.tailCol), append(w.x0, w.tailX)
		w.end = w.cont + w.tailW
		w.tailCol, w.pulled = -1, true
	}
	n := w.rows()
	if contd {
		n--
	}
	sp := &L.sp[p.s]
	was := L.estRows(sp, p.m)
	if v.rOK {
		was = int(v.rows)
	}
	v.rows, v.rOK = int32(n), true
	if d := n - was; d != 0 {
		sp.radj += d
		for k := p.s + 1; k <= len(L.sp); k++ {
			L.row[k] += d
		}
		e.setRows(l.i, L.rows())
	}
	v.contd, v.wr, v.end, v.hasTail, v.open = contd, w, w.end, w.tailCol >= 0, !hasRTL(text)
	v.last, _ = utf8.DecodeLastRuneInString(text)
	return true
}

// guessPiece is the piece row r of a long line starts in, as the counts
// and estimates stand.
func (l lineRef) guessPiece(r int) pid {
	L := l.long
	si := min(sort.Search(len(L.sp), func(i int) bool { return L.row[i+1] > r }), len(L.sp)-1)
	sp := &L.sp[si]
	np := sp.pieces()
	rr := r - L.row[si]
	e0 := L.estRows(sp, 0)
	corr := 0
	for _, v := range sp.subs {
		if !v.rOK {
			continue
		}
		start := v.m*e0 + corr
		if rr < start {
			break
		}
		if rr < start+int(v.rows) || v.m == np-1 {
			return pid{si, v.m}
		}
		corr += int(v.rows) - e0
	}
	return pid{si, max(0, min(np-1, (rr-corr)/max(e0, 1)))}
}

// pieceOfRow returns the piece of a long line that row r starts in,
// wrapped. Wrapping a piece moves the rows after it, so it looks again
// until the piece it has holds the row.
func (l lineRef) pieceOfRow(r int) pid {
	L := l.long
	p := l.guessPiece(r)
	for i := 0; i < 1<<20; i++ {
		ep := L.epoch
		n := l.pieceRows(p)
		if L.epoch != ep && i < 64 {
			p = l.guessPiece(r) // rows moved: by the counts again
			continue
		}
		a := l.pRow(p)
		var q pid
		ok := false
		switch {
		case r < a:
			q, ok = l.prevPiece(p)
		case r >= a+n:
			if q, ok = l.nextPiece(p); !ok && n == 0 && a > 0 {
				// past the last row, and the last piece starts none: the
				// last row started before it
				r = a - 1
				q, ok = l.prevPiece(p)
			}
		}
		if !ok {
			break
		}
		p = q
	}
	return p
}

// rowOf is the row of the line a caret at col is shown in.
func (l lineRef) rowOf(col int, up bool) int {
	switch {
	case !l.wrapped():
		return 0
	case l.long == nil:
		return l.w.rowOf(col, up)
	}
	p := l.pieceAt(col)
	w := l.ensure(p)
	v := l.sub(p)
	c := col - l.pOff(p)
	// Rows 1.. of the piece's own breaking start in it. Row 0 does too,
	// unless it is the row carried in, which is the row before the piece's
	// first; and that is also where a caret at the very start of a piece
	// that starts a row is shown with up.
	j := w.rowOf(c, up)
	if v.contd || (up && c == 0 && p != (pid{})) {
		j--
	}
	return max(0, l.pRow(p)+j)
}

// row returns row r of a wrapped line.
func (l lineRef) row(r int) rowRef {
	e := l.e
	f := e.Font
	if e.proseOn() {
		f = e.lineMetrics(l.i).font
	}
	if l.long == nil {
		r = max(0, min(r, l.w.rows()-1))
		rr := e.rowPartFont(l.lay(), l.w, e.line(l.i), r, f)
		rr.soft = r < l.w.rows()-1
		return rr
	}
	p := l.pieceOfRow(r)
	w := l.ensure(p)
	v := l.sub(p)
	j := max(0, min(r-l.pRow(p), int(v.rows)-1))
	if v.contd {
		j++
	}
	j = min(j, w.rows()-1)
	rr := e.rowPartFont(l.layoutOf(p), w, l.pText(p), j, f)
	rr.base += l.pOff(p)
	// the row runs on into the pieces after, as long as their first row is
	// this one carried in
	for q := p; j == w.rows()-1; j = 0 {
		n, ok := l.nextPiece(q)
		if !ok {
			break
		}
		wn := l.ensure(n)
		if l.sub(q).wr != w {
			// wrapping n ended q's last row early (rebreak): from the top
			return l.row(r)
		}
		if !l.sub(n).contd {
			break
		}
		part := e.rowPartFont(l.layoutOf(n), wn, l.pText(n), 0, f)
		part.base += l.pOff(n)
		rr.more = append(rr.more, part)
		q, w = n, wn
	}
	rr.soft = rr.c1() < l.n
	return rr
}

// caretRX is the row a caret at col is shown in and its content x there.
func (l lineRef) caretRX(col int, up bool) (row int, x float64) {
	if !l.wrapped() {
		return 0, l.flatX(col)
	}
	row = l.rowOf(col, up)
	// blanks that hang past the edge take the caret no further than the edge
	return row, min(l.row(row).caretX(col), float64(l.e.wrapW))
}

// rowParts calls f for each laid-out part of row r that meets content x in
// [x0, x1]: columns [from, to) of layout ll, whose column 0 is the line's
// column base and whose origin is at content x px. A wrapped row is one
// part; the single row of an unwrapped line is the whole of a short line or
// the pieces in view of a long one.
func (l lineRef) rowParts(r int, x0, x1 float64, f func(ll *LineLayout, px float64, base, from, to int)) {
	if !l.wrapped() {
		l.parts(x0, x1, func(ll *LineLayout, px float64, base int) { f(ll, px, base, 0, ll.Len) })
		return
	}
	rr := l.row(r)
	f(rr.ll, rr.px, rr.base, rr.from, rr.to)
	for _, m := range rr.more {
		f(m.ll, m.px, m.base, m.from, m.to)
	}
}

// endX is the content x at which the line's text ends, on its last row.
func (l lineRef) endX() float64 {
	if !l.wrapped() {
		return l.width()
	}
	_, x := l.caretRX(l.n, false)
	return x
}

// ---------------------------------------------------------------- affinity

// isUp reports whether the selection head at off is shown at the end of the
// row above (see positions.up).
func (e *Editor) isUp(off int) bool {
	return e.upRev == e.rev && slices.Contains(e.up, off)
}

// setUp replaces the list of heads shown at a row's end.
func (e *Editor) setUp(offs ...int) {
	e.up, e.upRev = append(e.up[:0], offs...), e.rev
}

// ---------------------------------------------------------------- positions on rows

// caretPos is where the caret of a selection head at off is shown: line,
// row of the line, content x.
func (e *Editor) caretPos(off int) (line, row int, x float64) {
	p := e.pt(off)
	row, x = e.ln(p.Line).caretRX(p.Col, e.isUp(off))
	return p.Line, row, x
}

// offAtRowX is the caret stop of a row nearest to content x. up says the
// stop is the end of a soft-wrapped row.
func (e *Editor) offAtRowX(line, row int, x float64) (off int, up bool) {
	l := e.ln(line)
	if !l.wrapped() {
		return e.offAtX(line, x), false
	}
	rr := l.row(row)
	col := e.colAtRowX(line, rr, x)
	return l.ls + col, rr.soft && col == rr.c1() && col > rr.c0()
}

// colAtRowX is the caret stop of row rr of line nearest to content x (a
// column of the line).
func (e *Editor) colAtRowX(line int, rr rowRef, x float64) int {
	col := rr.hit(x)
	t := e.lt()
	if a := t.snap(line, col, false); a != col { // the shaper split a grapheme cluster: take the nearer edge
		b := t.nextStop(line, a)
		if a < rr.c0() || (b <= rr.c1() && x-rr.caretX(a) > rr.caretX(b)-x) {
			a = b
		}
		col = a
	}
	return col
}

// rowBounds returns the offsets at which the row showing the caret at off
// starts and ends.
func (e *Editor) rowBounds(off int) (start, end int, soft bool) {
	p := e.pt(off)
	l := e.ln(p.Line)
	if !l.wrapped() {
		return l.ls, l.ls + l.n, false
	}
	rr := l.row(l.rowOf(p.Col, e.isUp(off)))
	return l.ls + rr.c0(), l.ls + rr.c1(), rr.soft
}

// rowStep moves n rows down (up for n < 0) from a row. edge is -1 or 1 if
// that leaves the text at its start or end.
func (e *Editor) rowStep(line, row, n int) (toLine, toRow, edge int) {
	const exact = 512
	if n > exact || n < -exact {
		// Far: by the tree's row numbers, which count lines not laid out
		// yet at their estimates.
		at := e.tree.RowOf(line, row) + n
		switch {
		case at < 0:
			return 0, 0, -1
		case at >= e.tree.Rows():
			return line, row, 1
		}
		line, row = e.tree.RowAt(at)
		return line, min(row, e.ln(line).rows()-1), 0
	}
	for n > 0 {
		if rows := e.ln(line).rows(); row+1 < rows {
			d := min(n, rows-1-row)
			row, n = row+d, n-d
		} else if next := e.shownStep(line, 1); next > line {
			line, row, n = next, 0, n-1 // over a fold in one step
		} else {
			return line, row, 1
		}
	}
	for n < 0 {
		if row > 0 {
			d := min(-n, row)
			row, n = row-d, n+d
		} else if line > 0 {
			line = e.shownStep(line, -1)
			row, n = e.ln(line).rows()-1, n+1
		} else {
			return line, row, -1
		}
	}
	return line, row, 0
}

// rowMove is the caret stop nearest content x, n rows below (above for
// n < 0) the row in which the caret at off is shown; past the first row it
// is the start of the text and past the last its end.
func (e *Editor) rowMove(off, n int, x float64) (to int, up bool) {
	p := e.pt(off)
	l := e.ln(p.Line)
	if l.long != nil && n < 0 {
		// Rows above the caret in a long line are counted exactly only once
		// their pieces are laid out: do that as far up as the move reaches.
		q, ok := l.pieceAt(p.Col), true
		for need := -n; ok && need > 0; q, ok = l.prevPiece(q) {
			need -= l.pieceRows(q)
		}
	}
	line, row, edge := e.rowStep(p.Line, l.rowOf(p.Col, e.isUp(off)), n)
	switch {
	case edge < 0:
		return 0, false
	case edge > 0:
		return e.text.Len(), false
	}
	return e.offAtRowX(line, row, x)
}

// prosePageMove moves a caret by count pages in direction dir (-1 up, +1 down)
// measured in visual row height (Units) so tall heading rows never cause
// PageDown/PageUp to jump more than a page. Moves at least one visual row
// unless already at the start/end of the document.
func (e *Editor) prosePageMove(off, dir, count int, x float64) (to int, up bool) {
	pageLines := max(1, int(e.viewH()/e.lineH)-2)
	budget := Units(count*pageLines) * e.rowU()
	p := e.pt(off)
	line, row := p.Line, 0
	if e.wrapW > 0 {
		l := e.ln(line)
		if l.long != nil && dir < 0 {
			q, ok := l.pieceAt(p.Col), true
			rh := max(1, e.heights().RowHeight(line))
			for need := budget; ok && need > 0; q, ok = l.prevPiece(q) {
				need -= Units(l.pieceRows(q)) * rh
			}
		}
		row = l.rowOf(p.Col, e.isUp(off))
	}
	if e.wrapW > 0 && budget > 4096*e.rowU() {
		hs := e.heights()
		y := hs.RowTop(line, row) + Units(dir)*budget
		switch {
		case y < 0:
			return 0, false
		case y >= hs.Total():
			return e.text.Len(), false
		}
		line, row = hs.RowAt(y)
		return e.offAtRowX(line, min(row, e.ln(line).rows()-1), x)
	}
	rowH := func(ln int) Units {
		if e.wrapW > 0 {
			e.ln(ln)
			return max(1, e.heights().RowHeight(ln))
		}
		return max(1, ToUnits(float64(e.lineMetrics(ln).rowH)))
	}
	last := e.text.LineCount() - 1
	var acc Units
	moved := 0
	if dir > 0 {
		for {
			step := rowH(line)
			if moved > 0 && acc+step > budget {
				break
			}
			if e.wrapW > 0 {
				l := e.ln(line)
				if l.long != nil {
					l.row(row)
				}
				if row+1 < l.rows() {
					row++
					acc += step
					moved++
					continue
				}
			}
			if line < last {
				line, row = line+1, 0
				acc += step
				moved++
				continue
			}
			return e.text.Len(), false
		}
	} else {
		for {
			prevLine, prevRow := line, row
			if e.wrapW > 0 && row > 0 {
				prevRow = row - 1
			} else if line > 0 {
				prevLine = line - 1
				if e.wrapW > 0 {
					l := e.ln(prevLine)
					if l.long != nil {
						rh := max(1, e.heights().RowHeight(prevLine))
						need := max(rh, budget-acc)
						for q, ok := l.lastPiece(), true; ok && need > 0; q, ok = l.prevPiece(q) {
							need -= Units(l.pieceRows(q)) * rh
						}
					}
					prevRow = l.rows() - 1
				} else {
					prevRow = 0
				}
			} else {
				return 0, false
			}
			step := rowH(prevLine)
			if moved > 0 && acc+step > budget {
				break
			}
			line, row = prevLine, prevRow
			acc += step
			moved++
		}
	}
	if e.wrapW > 0 {
		return e.offAtRowX(line, row, x)
	}
	return e.offAtX(line, x), false
}

// ---------------------------------------------------------------- scrolling

// anchorRow is the first visible row: the row holding the scroll anchor's
// byte. start is the offset the row starts at.
func (e *Editor) anchorRow() (line, row, start int) {
	p := e.pt(e.anchorOff)
	l := e.ln(p.Line)
	if !l.wrapped() {
		return p.Line, 0, l.ls
	}
	row = l.rowOf(min(p.Col, l.n), false)
	return p.Line, row, l.ls + l.row(row).c0()
}

func (e *Editor) dyU() Units { return ToUnits(float64(e.anchor.dy)) }

// scrollYU is the document y at the viewport top, by the tree as it is now:
// rows above that were never laid out count at their estimates. It is for
// arithmetic about where to scroll; nothing is painted from it.
func (e *Editor) scrollYU() Units {
	l, r, _ := e.anchorRow()
	return e.heights().RowTop(l, r) + e.dyU()
}

// measureDown lays out rows from (line, row) downwards until they cover
// span.
func (e *Editor) measureDown(line, row int, span Units) {
	if e.wrapW == 0 && !e.proseOn() {
		return
	}
	for n := e.text.LineCount(); line < n && span > 0; line, row = line+1, 0 {
		l := e.ln(line)
		rh := max(1, e.heights().RowHeight(line))
		if l.long == nil {
			span -= Units(l.rows()-row) * rh
			continue
		}
		for ; row < l.rows() && span > 0; row++ { // rows() moves as pieces are laid out
			l.row(row)
			span -= rh
		}
	}
}

// measureUp lays out the rows above the row holding offset off until they
// cover span.
func (e *Editor) measureUp(off int, span Units) {
	if e.wrapW == 0 && !e.proseOn() {
		return
	}
	p := e.pt(off)
	for line := p.Line; line >= 0 && span > 0; line-- {
		l := e.ln(line)
		rh := max(1, e.heights().RowHeight(line))
		if l.long == nil {
			if line == p.Line {
				span -= Units(l.rowOf(p.Col, false)) * rh
			} else {
				span -= Units(l.rows()) * rh
			}
			continue
		}
		q, ok := l.lastPiece(), true
		if line == p.Line {
			// of the caret's own piece only the rows above it count (one
			// less than none, if its row began in a piece before)
			q = l.pieceAt(p.Col)
			span -= Units(l.rowOf(p.Col, false)-l.pRow(q)) * rh
			q, ok = l.prevPiece(q)
		}
		for ; ok && span > 0; q, ok = l.prevPiece(q) {
			span -= Units(l.pieceRows(q)) * rh
		}
	}
}

// scrollBy moves the view by d. Within two screens the rows passed are laid
// out first, so the view moves by exactly d of real rows; further away it
// goes by the tree's estimates.
func (e *Editor) scrollBy(d Units) {
	if d == 0 {
		return
	}
	if view := ToUnits(float64(e.viewH())); (e.wrapW > 0 || e.proseOn()) && d <= 2*view && -d <= 2*view {
		if d > 0 {
			l, r, _ := e.anchorRow()
			e.measureDown(l, r, d+e.dyU()+e.rowU())
		} else {
			e.measureUp(e.anchorOff, -d+e.rowU())
		}
	}
	e.setScrollU(e.scrollYU() + d)
}

// jumpTo scrolls by the jump rule (JumpScroll) to the rows of [from, to]
// of the text, on the rows as laid out: the screen above them and below
// them is laid out first, so the middle is the middle of what is painted.
// A range that ends at a line's start (whole lines) ends on the line
// before.
func (e *Editor) jumpTo(from, to int) {
	for _, moving := range []bool{false, true} { // on screen as it is; else fit and place in the view a scroll may find
		y, H, res := e.usableView(false, moving) // fit, centre and place in the one view (sticky.go)
		top, bot := e.jumpSpan(from, to, e.sel.Main().Head, H)
		y = e.scrollYU() + res // again, in the same view: laying out the screen above (jumpSpan) moves the rows' tops
		ny := JumpScroll(e.heights(), y, H, top, bot)
		if ny == y {
			return
		}
		if _, _, r := e.usableView(false, true); moving || r == res {
			e.setScrollU(ny - res)
			return
		}
	}
}

// revealCaret is settle's reveal of the main caret at head (on line cl,
// row cr): its row (and a pending undo's change or RevealBelow's lines)
// with the margin, fitted and placed in usableView(moving). With dry it
// only reports whether that would scroll; otherwise it scrolls and reports
// whether it did.
func (e *Editor) revealCaret(cl, cr, head int, moving, dry bool) bool {
	y, H, res := e.usableView(e.revealClick, moving) // fit and place in the one view (sticky.go)
	hs, m := e.heights(), ToUnits(float64(e.revealMargin))
	top, rh := hs.RowTop(cl, cr), hs.RowHeight(cl)
	span := rh
	if e.revealBelow > 0 {
		// the lines under the caret's line too (RevealBelow), as
		// far as the view holds them with the caret's row
		e.measureDown(cl, cr, H)
		cl, cr, _ = e.caretPos(head)
		hs = e.heights()
		top = hs.RowTop(cl, cr)
		last := min(cl+e.revealBelow, e.text.LineCount()-1)
		span = max(rh, min(hs.Top(last)+hs.Height(last)-top, H))
	}
	if RevealSpan(hs, y, H, top, top+span, m) == y {
		return false
	}
	if dry {
		return true
	}
	// Whether the caret is in view is certain: the rows in view
	// are laid out. Where to scroll to is a y of rows that
	// may not be: lay out a screen above the caret and the margin
	// below it, then ask again.
	e.measureUp(head, H)
	e.measureDown(cl, cr, m+span)
	cl, cr, _ = e.caretPos(head)
	hs = e.heights()
	y, top = e.scrollYU()+res, hs.RowTop(cl, cr)
	if ny := RevealSpan(hs, y, H, top, top+span, m); ny != y {
		e.setScrollU(ny - res)
		return true
	}
	return false
}

// jumpSpan is the span of the rows of [from, to] in document Units, the
// rows a screen around it laid out first, cut to a view's height that
// holds the caret at head when taller (JumpClip) (jumpTo; List's jump in
// Editor-relative Units subtracts the window's top).
func (e *Editor) jumpSpan(from, to, head int, H Units) (top, bot Units) {
	last := to
	if to > from {
		if p := e.pt(to); p.Col == 0 && p.Line > 0 {
			last = max(from, e.text.LineEnd(p.Line-1))
		}
	}
	e.measureUp(from, H)
	ll, lr, _ := e.caretPos(last)
	e.measureDown(ll, lr, H+e.rowU())
	fl, fr, _ := e.caretPos(from)
	ll, lr, _ = e.caretPos(last)
	hs := e.heights()
	top, bot = hs.RowTop(fl, fr), hs.RowTop(ll, lr)+hs.RowHeight(ll)
	if bot-top > H && head >= from && head <= to {
		hl, hr, _ := e.caretPos(head)
		hs = e.heights()
		ht := hs.RowTop(hl, hr)
		top, bot = JumpClip(H, top, bot, ht, ht+hs.RowHeight(hl))
	}
	return top, bot
}

// ---------------------------------------------------------------- a frame's layout

// rowBox turns rows of one line into view coordinates.
type rowBox struct {
	lt, rh, aTop Units
	dyS          float32
}

// top is the top of row r in view coordinates: an exact distance from the
// anchor row, in Units, so screen-sized whatever the document's height.
func (b rowBox) top(r int) float32 { return float32((b.lt + Units(r)*b.rh - b.aTop).Px()) - b.dyS }

// settle brings scroll position and layout to rest before a frame paints:
// the anchor is on a row start and within bounds, every row that will be
// painted is laid out and counted in the tree, and, if a caret change asked
// for it, the main caret's row is in view. Each of these can undo another
// (laying out a line changes the rows below it; scrolling brings other
// lines in), so it repeats until nothing moves. It stops, because every
// line is laid out at most once per width and text.
func (e *Editor) settle() {
	H := ToUnits(float64(e.viewH()))
	e.keepUnfolded() // rule 1 (fold.go): no caret rests on a hidden line
	for range 16 {
		g, off, dy := e.gen, e.anchorOff, e.anchor.dy
		e.normalizeScroll()
		l, r, _ := e.anchorRow()
		e.measureDown(l, r, e.dyU()+H+1)
		head := e.sel.Main().Head
		cl, cr, _ := e.caretPos(head)
		if e.needReveal && e.revealJump { // Jump: the one rule of a jump
			m := e.sel.Main()
			e.jumpTo(m.From(), m.To())
		} else if e.needReveal && e.revealCaret(cl, cr, head, false, true) {
			// not on screen as it is: fit and place in the view a scroll may find
			_, _, r0 := e.usableView(e.revealClick, false)
			_, _, r1 := e.usableView(e.revealClick, true)
			e.revealCaret(cl, cr, head, r1 != r0, false)
		}
		if e.revealOn && !e.embedded { // RevealOffset: that byte's row by the jump rule, the caret where it is
			off := e.clipReveal()
			e.jumpTo(off, off)
		}
		if e.wrapW > 0 && len(e.long) > 0 {
			// carets on lines in view: a caret in a long line lays out its
			// piece, wherever in the line that is
			first, last := VisibleRange(e.heights(), e.scrollYU(), H, 0)
			lo, hi := e.text.LineStart(first), e.text.LineEnd(last)
			for j := sort.Search(len(e.rs), func(i int) bool { return e.rs[i].To() >= lo }); j < len(e.rs) && e.rs[j].From() <= hi; j++ {
				if h := e.rs[j].Head; h >= lo && h <= hi {
					e.caretPos(h)
				}
			}
		}
		if e.gen == g && e.anchorOff == off && e.anchor.dy == dy {
			return
		}
	}
}

// editPoints is the points of each edit's start and end in t (the edits
// sorted and disjoint, in t's coordinates). Many edits (a replace all) are
// placed in one pass over the text; a few are looked up.
func editPoints(t rope.Rope, eds []change.Replace) [][2]rope.Point {
	out := make([][2]rope.Point, len(eds))
	if len(eds) < 64 {
		for i, ed := range eds {
			out[i] = [2]rope.Point{t.OffsetToPoint(ed.Start), t.OffsetToPoint(ed.End)}
		}
		return out
	}
	line, ls, at := 0, 0, 0 // ls: the offset of the line's start
	k, end := 0, false      // the next offset: eds[k].Start, or its End
	next := func() int {
		if end {
			return eds[k].End
		}
		return eds[k].Start
	}
	scan := func(seg string, base int) {
		if j := strings.LastIndexByte(seg, '\n'); j >= 0 {
			line += strings.Count(seg, "\n")
			ls = base + j + 1
		}
	}
	for c := range t.Chunks(0, t.Len()) {
		i := 0
		for k < len(eds) && next() <= at+len(c) {
			off := next()
			scan(c[i:off-at], at+i)
			i = off - at
			out[k][btoi(end)] = rope.Point{Line: line, Col: off - ls}
			if end = !end; !end {
				k++
			}
		}
		scan(c[i:], at+i)
		at += len(c)
	}
	for ; k < len(eds); k++ { // an empty text
		out[k] = [2]rope.Point{{Line: line, Col: 0}, {Line: line, Col: 0}}
	}
	return out
}

func btoi(b bool) int {
	if b {
		return 1
	}
	return 0
}
