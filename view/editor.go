package view

import (
	"fmt"
	"math"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/text/marker"
	"github.com/somefunprojects/kaagaz/text/rope"
	"github.com/somefunprojects/kaagaz/text/selection"
)

const blinkPeriod = 530 * time.Millisecond
const blinkIdleStop = 15 * time.Second // then the caret stays solid: zero idle wakeups

// ScrollLayer is the marker layer of scroll anchors, registered by name with
// the engine.
var ScrollLayer = func() marker.Layer {
	l, err := marker.NewLayer("view.scroll")
	if err != nil {
		panic(err)
	}
	return l
}()

// scrollAnchor is the scroll position, held as content, not pixels: "the
// row holding marker id is dy px above the viewport top" (dy may reach into
// the blocks under the row's line: restsAt). The marker is an
// empty range at the start of the first visible row (a line start, unless
// soft wrap put the row inside a line) with right bias, living in the
// buffer, so every edit by anyone moves it with the text and the reader's
// rows stay where they are. Where the marker is, in the editor's snapshot,
// is positions.anchorOff.
type scrollAnchor struct {
	id marker.ID
	ok bool // the marker exists; otherwise positions.anchorOff is mapped by advance
	// dy: 0 <= dy < the row's height (or further, see restsAt), always a whole number of Units
	// (1/64 px), which a float32 holds exactly at this size.
	dy float32
}

// Editor is the toolkit-free text view of one document. It implements
// port.Client and port.TextInputClient (IME unit: runes, as Gio uses).
//
// It renders through a DisplaySource and so never sees a file: Doc supplies
// the buffer to edit, the history and the save commands. Every place in the
// text it remembers is in positions, at one revision (state.go).
type Editor struct {
	Doc *Document
	Src DisplaySource
	// Input turns keys and typed text into commands. NewEditor installs the
	// default keymap; any InputLayer can replace it.
	Input InputLayer
	// KeyName, if set, is the key the person presses for command (a text
	// command or the host's: "pane.review"), "" for none: what the notes
	// name. Nil: the Input layer's own (KeyNamer), and nothing for the
	// host's. No note names a key literally.
	KeyName func(command string) string
	// Font is the face of the text and UIFont that of the status strip:
	// the theme's Code face and its interface face at StepMicro, unless
	// NewEditor was given another code face. SetTheme sets both.
	Font     port.FontSpec
	UIFont   port.FontSpec
	TabWidth int
	// Markdown styles the text in place when the document's path is a
	// markdown file's (R83, markdown.go); a rename away from .md ends it.
	Markdown bool
	// Prose enables variable per-line heights and prose typography metrics
	// on markdown documents (defaults false; never set on view.List excerpts).
	Prose bool
	// ProseGutter hides line numbers while keeping the "+" comment button,
	// agent change marks, and scrollbar marks (unlike NoGutter).
	ProseGutter bool
	proseWas    bool
	proseMet    [proseSlots]lineMetric
	caretPin    caretPin
	// Sticky pins the first line of the top-level Go declaration the top
	// row is in over that row, when the line is above the view (sticky.go):
	// the file pane's main editor sets it.
	Sticky bool
	stickyState
	mdRev  buffer.Rev      // the revision mdMemo is of
	mdMemo map[int]*mdLine // the styles of the lines laid out at mdRev
	grid   gridState       // read-only grids under markdown tables (mdtable.go)
	// Theme is what the editor paints with, resolved. Read it; change it
	// with SetTheme (a new code face needs a new layout).
	Theme Theme
	// Continuous requests a new frame every frame (throughput measurement).
	Continuous bool
	// What a pane adds from outside (decor.go).
	paneOpts
	// tab marks (tabs.go)
	tabOpts
	// gutter marks and token colours (marks.go)
	markOpts
	// boxes under lines (box.go)
	boxOpts

	// soft wrap and the vertical layout (wrap.go)
	wrapState
	// the lines shown, when not all of the buffer (window.go)
	windowState
	// the view's undo and post-undo highlight (viewundo.go)
	undoState
	paintedState
	// every remembered place in the text, at one revision (state.go)
	positions
	goalKeep     bool      // set by a command that leaves the sticky x valid
	session      int       // open edit sessions (LayerHost.BeginEdit)
	sessionEdits int       // human entries made in the outermost session
	replacing    replacing // set while Replace commits (replace.go)
	lastActor    buffer.ActorID
	lines        map[int]string // line text of the current revision (patchLines keeps it so)
	indent       indentCache    // one level of indentation, of the current text (unit)

	anchor    scrollAnchor
	keep      keepCaret           // a new face or size: where the caret's row goes back to (setTheme)
	scrollX   float64             // content x at the left edge of the text area
	maxLineW  float64             // widest line laid out so far: bounds horizontal scroll
	maxBlockW float64             // widest open block line laid out so far: bounds horizontal scroll
	long      map[int]*longLayout // piece-wise layouts of very long lines, by line
	estT      estTab              // what unseen text of a long line is taken to be wide
	proseEstT estTab              // width estimates for >4 KB proportional prose lines
	glueT     glueTab
	scanned   int        // bytes of long lines read so far, for tests of what a keystroke costs
	mono      bool       // the font is monospace for ASCII
	pixelMode bool       // F3: disable scroll anchoring to feel the difference
	edge      edgeScroll // drag autoscroll at the top and bottom edges (pointer.go)
	grip      scrollGrip // the pointer's hold on the file pane's scrollbar (scrollbar.go)
	laneCache spanTickCache
	noLane    bool // tests: a press near the right edge is the text's (hasLane)

	focused      bool
	blinkStart   time.Time
	needReveal   bool
	revealMargin float32
	revealBelow  int   // with needReveal: lines under the caret's to bring into view too (RevealBelow)
	revealJump   bool  // with needReveal: by the jump rule (Jump, JumpScroll), not the keys' least scroll
	preScroll    Units // the person's wheel before the first frame, which scrolls by it
	revealOff    int   // with revealOn: a byte whose row the next frame brings into view, the caret staying (RevealOffset)
	revealOn     bool
	// sideReveal, in a List's item: the List placed the rows of a reveal
	// it took (List.reveal, its jump); the item's next frame scrolls
	// sideways, not wrapped: 1 to the caret, 2 a jump's (anchor, then caret)
	sideReveal int8
	msg        string // transient note in the status strip; cleared by the next command
	// ownIME is the input-method gate of an Editor that is a window's whole
	// client (TextInput); in a workspace or a List the window's gate is.
	ownIME *IMEGate
	// imeLine is the line a composition another writer's edit cancelled
	// left for a host that says lines (a List), until it is said once.
	imeLine     string
	lineCopy    string // clipboard text of the last whole-line copy
	selAt       map[buffer.Rev]selRecord
	grow        *growState // expand selection's stack (smartselect.go)
	lexMarks    *lineMarks // a long line's lexer restart places (smartselect.go)
	autoReloads uint64     // Document.reloads when the auto markers were last checked (autoindent.go)
	agent       agentSim

	noMarker bool        // tests: keep the scroll anchor as a plain mapped offset
	inOwn    atomic.Bool // the UI goroutine is inside its own Apply
	wake     atomic.Pointer[func()]
	unsub    func()
	// inFrame: a frame is past its one sync. Until it ends the editor stays
	// at that revision: sync does nothing, and advance only takes a snapshot
	// of the same revision (the one that holds a scroll anchor just placed).
	inFrame bool

	shaper port.Shaper
	host   port.Host // the host of the latest event or frame
	scale  float32
	cache  *ShapeCache
	size   port.Point
	lineH  float32
	met    port.Metrics
	charW  float32
	stats  Stats
	spans  [][2]float32 // scratch for selection extents
}

// SetTheme makes t (resolved here) what the editor paints with, from its
// next frame on: every colour and length, and the faces (t.Code for the
// text, the interface face for the status strip). It asks for no frame:
// whoever holds the editor does (ui.Workspace.SetTheme).
func (e *Editor) SetTheme(t Theme) {
	t = t.Resolve()
	e.setTheme(t, t.Code)
}

// setTheme is SetTheme with a resolved theme and the face of the text
// given apart (a list's editors and a box's flow have their owner's).
func (e *Editor) setTheme(t Theme, font port.FontSpec) {
	// new bytes under the same family are a new face too (Theme.CodeFont)
	relay := font != e.Font || t.UI(StepMicro, 400).Size != e.UIFont.Size || t.Space.Leading != e.Theme.Space.Leading ||
		t.CodeFont != e.Theme.CodeFont || t.InterfaceFont != e.Theme.InterfaceFont
	if relay {
		e.noteKeep()
		if e.Font.Size > 0 && font.Size > 0 { // the same column at the left, as far into the top row
			k := font.Size / e.Font.Size
			e.scrollX, e.anchor.dy = e.scrollX*float64(k), e.anchor.dy*k
		}
		e.goalsOK = false // an x of the old glyphs
		e.ForgetPainted()
	}
	e.Theme, e.Font, e.UIFont = t, font, t.UI(StepMicro, 400)
	if relay {
		e.reshape()
		if e.embedded {
			e.cache = NewShapeCache() // an editor that owns its cache gets a new one in reshape
		}
	}
}

// keepCaret is where the main caret's row was on screen when the face or
// the size changed: its top at y, the pointer (if it was on that row) at
// frac of the row's height. The next frame puts the row back there in the
// new rows (keepPlace), so the line read, and the line under the pointer,
// stay where they are while everything else lays out anew.
type keepCaret struct {
	ok, col    bool    // col: the caret's column was in view too
	y, frac, h float32 // h: the row height then
}

// noteKeep notes where the main caret's row is (keepCaret), before a new
// face or size: only for an editor that scrolls itself, has been laid out,
// and shows that row. Otherwise the scroll anchor (the top row) stays, as
// for any relayout.
func (e *Editor) noteKeep() {
	if e.lineH == 0 {
		return // not laid out since the last change: what that noted stands
	}
	e.keep = keepCaret{}
	if e.embedded || e.size.Y <= 0 || e.tree.Err() != nil {
		return
	}
	l, r, x := e.caretPos(e.sel.Main().Head)
	y, h := e.rowTop(l, r), e.lineMetrics(l).rowH
	if y < 0 || y >= e.viewH() {
		return
	}
	k := keepCaret{ok: true, y: y, h: h, col: x >= e.scrollX && x <= e.scrollX+float64(e.size.X-e.textLeft())}
	if p := e.btn.ptr; e.btn.ptrIn && p.Y >= y && p.Y < y+h {
		k.frac = (p.Y - y) / h
	}
	e.keep = k
}

// keepPlace scrolls so that the main caret's row is where noteKeep found
// it, the pointer's place in it scaled to the new row height (frame, after
// the new metrics and wraps, before settle).
func (e *Editor) keepPlace() {
	if !e.keep.ok {
		return
	}
	k := e.keep
	e.keep = keepCaret{}
	head := e.sel.Main().Head
	nh := e.lineMetrics(e.pt(head).Line).rowH
	// the pointer, at k.y + frac*h, stays at the same share of the row
	top := min(k.y+k.frac*(k.h-nh), e.viewH()-nh) // never out of view
	e.measureUp(head, ToUnits(float64(max(0, top))))
	l, r, _ := e.caretPos(head)
	e.setScrollU(e.heights().RowTop(l, r) - ToUnits(float64(top)))
}

// reshape forgets everything measured with the font, the row height or the
// scale: the next frame measures again (ensureMetrics) and every line is
// laid out and broken into rows anew.
func (e *Editor) reshape() {
	e.lineH, e.maxLineW, e.maxBlockW = 0, 0, 0
	e.caretPin = caretPin{}
	if !e.embedded {
		e.cache = NewShapeCache()
	}
	clear(e.long) // widths were of the old face or scale
	e.estT.ok = false
	e.proseEstT.ok = false
	e.wrapW = -1                       // rows were broken at the old widths: syncWrap breaks them again
	e.grid.env, e.grid.boxes = "", nil // grids of the old face (its bytes are no part of their key)
	if e.tree.Err() == nil && e.tree.Count() > 0 {
		if !e.treeEdit(e.tree.ResetRowHeights()) {
			e.resetTree(e.text)
		}
	}
	e.gen++
}

// NewEditor returns a view of d.
func NewEditor(d *Document, font port.FontSpec) *Editor {
	th := DefaultTheme(true)
	th.Code = font
	th = th.Resolve() // the lengths at the face's size
	e := &Editor{
		Doc: d, Src: d.Source(), Font: font, UIFont: th.UI(StepMicro, 400),
		TabWidth: 4, Theme: th, cache: NewShapeCache(),
		lines: map[int]string{}, long: map[int]*longLayout{}, selAt: map[buffer.Rev]selRecord{},
	}
	e.slot = &UndoSlot{}
	in, err := NewKeymapLayer(DemoKeymap, MacKeymap)
	if err != nil {
		panic(err) // the built-in keymap is checked by a test
	}
	e.Input = in
	e.sync()
	// An entry committed by anyone else, on whatever goroutine, must be
	// painted: ask for a frame. The editor's own entries are delivered
	// while it is inside Apply and need none; another writer's entry that
	// is delivered at that moment is not lost either, because commit reads
	// the head again after it leaves Apply.
	e.unsub = d.Buf.Subscribe(func(buffer.Event) {
		if e.inOwn.Load() {
			return
		}
		if w := e.wake.Load(); w != nil && *w != nil {
			(*w)()
		}
	})
	e.agent.seen = e.rev
	return e
}

// SetWake implements port.Wakeable: a save finishing, or an edit by another
// writer on another goroutine, asks for a frame.
func (e *Editor) SetWake(fn func()) {
	e.wake.Store(&fn)
	e.Doc.SetWake(fn)
}

// Close stops listening to the buffer.
func (e *Editor) Close() {
	e.grip.on = false
	if e.unsub != nil {
		e.unsub()
		e.unsub = nil
	}
}

// ---------------------------------------------------------------- state access

// Selections returns the selections, synced to the buffer's head.
func (e *Editor) Selections() selection.Set {
	e.sync()
	return e.sel
}

// Text returns the buffer's text at its head.
// Clear removes all the text as the editor's own edit (the close prompt's
// box drops what was typed into it). A composition ends first, as typed.
func (e *Editor) Clear() {
	e.sync()
	e.endComposition()
	if n := e.text.Len(); n > 0 {
		e.commit([]change.Replace{{Start: 0, End: n}}, buffer.GroupAuto, ownEdit{mapSel: caretsAfterRanges})
	}
}

func (e *Editor) Text() string {
	e.sync()
	return e.text.String()
}

// Say puts msg in the status strip until the next command: a note of the
// window that holds the editor (-bare's refused close, R85).
func (e *Editor) Say(msg string) { e.msg = msg }

// Message is the transient note shown in the status strip.
func (e *Editor) Message() string { return e.msg }

// ScrollY is the document y at the top of the viewport, logical px. With
// soft wrap on, rows above the viewport that were never laid out count at
// their estimates.
func (e *Editor) ScrollY() float64 {
	e.sync()
	return e.scrollYU().Px()
}

// TopLine is the first line that intersects the viewport.
func (e *Editor) TopLine() int {
	e.sync()
	return e.anchorLine()
}

// Lines is the number of lines in the buffer.
func (e *Editor) Lines() int {
	e.sync()
	return e.text.LineCount()
}

// ---------------------------------------------------------------- selections

// snapSelection moves every selection end to a caret stop of the current
// text: someone else's edit can leave an end inside what is now one
// grapheme cluster, or between a CR and its LF. Ends move back to the
// cluster's start, or with fwd to its end.
func (e *Editor) snapSelection(fwd bool) {
	rs := e.sel.Ranges()
	changed := false
	for i, r := range rs {
		a, h := e.snapOff(r.Anchor, fwd), e.snapOff(r.Head, fwd)
		if a != r.Anchor || h != r.Head {
			rs[i], changed = selection.Range{Anchor: a, Head: h}, true
		}
	}
	if changed {
		e.sel, _ = keepFirst(e.sel, e.sel.MainIndex(), rs...)
	}
	e.rs = e.sel.Ranges()
	e.gesture.idx = e.sel.MainIndex()
}

func (e *Editor) snapOff(off int, fwd bool) int {
	off = e.clampOff(max(0, min(off, e.text.Len())))
	if quickStop(e.text, off) {
		return off
	}
	p := e.text.OffsetToPoint(off)
	ls := off - p.Col
	n := e.text.LineEnd(p.Line) - ls
	return ls + e.lt().snap(p.Line, min(p.Col, n), fwd)
}

// keepFirst is selection.New for ranges made from old's: the first range
// (the cursor the person started from, which esc keeps) is carried by the
// rule in view/DECISIONS.md ("Esc keeps the first cursor"). Every rebuild
// of the view's lists range i of the new list as what old range i became
// (a motion, an edit at each cursor, the input method's commit); cursors may
// pass one another (Home on one line), and normalising carries the first
// through the sort and into whatever it merges with. As many ranges: the
// index carries. More: cursors added after old's ranges, which rs starts
// with. Fewer: old's first if rs still has it. Otherwise the main range.
func keepFirst(old selection.Set, main int, rs ...selection.Range) (selection.Set, error) {
	ors, first := old.Ranges(), main
	switch {
	case len(rs) == len(ors) || len(rs) > len(ors) && slices.Equal(rs[:len(ors)], ors):
		first = old.FirstIndex()
	case len(rs) < len(ors):
		if i := slices.Index(rs, old.First()); i >= 0 {
			first = i
		}
	}
	s, err := selection.NewFirst(main, first, rs...)
	return s, err
}

// setSelFirst is setSel for ranges not made from the current selection (a
// selection restored, or moved from another editor): their first is given.
func (e *Editor) setSelFirst(main, first int, rs ...selection.Range) {
	if s, err := selection.NewFirst(main, first, rs...); err == nil {
		e.sel = s
		e.setSel(s.MainIndex(), s.Ranges()...)
	}
}

// setSel installs a new selection (in the current revision). Whatever
// computed it, every end is put on a caret stop: no command, motion or
// gesture can leave a caret inside a grapheme cluster.
func (e *Editor) setSel(main int, rs ...selection.Range) {
	s, err := keepFirst(e.sel, main, rs...)
	if err != nil {
		return
	}
	e.sel = s
	e.setUp() // a caret is at the end of a wrapped row only if whoever moved it says so afterwards
	e.snapSelection(false)
}

// ---------------------------------------------------------------- text access

// line returns the content of line i, without its terminator.
func (e *Editor) line(i int) string {
	if s, ok := e.lines[i]; ok {
		return s
	}
	s := e.text.Line(i).String()
	if len(e.lines) >= maxLineTexts {
		// The cache is for the lines in view and the ones a command just
		// touched. It never grows with what was seen: an edit that adds or
		// removes a line renumbers it (patchLines), and that has to cost
		// the same in a file of a million lines paged through as in a new
		// one. Dropping all is as good as dropping the oldest: a frame
		// reads the lines in view again, a few microseconds.
		clear(e.lines)
	}
	e.lines[i] = s
	return s
}

func (e *Editor) pt(off int) rope.Point { return e.text.OffsetToPoint(off) }

// eol is what a new line break is made of in this file.
func (e *Editor) eol() string { return e.snap.Format().EOL.String() }

// ---------------------------------------------------------------- geometry

// The gutter of a line, from the left (Piyush, 2026-11-21):
//
//	[comment cell][line number][marker column] text
//
// The comment cell (commentW) is a square one row high holding the comment
// button and the comment marks (commentbutton.go, marks.go); the whole cell
// is their target. The number is right-aligned at numRight. The marker
// column (Theme.Space.MarkerCol, rounded up so the text starts on a whole
// char, and the gap before the text) is reserved for breakpoints and the
// like: empty now, but for a state's bar just right of the number (decorBar),
// so nothing moves the text when they come.
// None of the widths depends on whether a line has a mark or a button.
const gutterMinDig = 3 // digits a number always has room for

func (e *Editor) gutterDigits() int { return max(gutterMinDig, len(strconv.Itoa(e.text.LineCount()))) }

// commentW is the width of the comment cell: a row's height (square).
func (e *Editor) commentW() float32 {
	if e.NoGutter {
		return 0
	}
	return e.lineH
}

func (e *Editor) gutterW() float32 {
	if e.NoGutter || e.charW <= 0 {
		return 0
	}
	w := e.numRight() + max(0, e.Theme.Space.MarkerCol) + e.foldColW()
	return float32(math.Ceil(float64(w/e.charW)-1e-4)) * e.charW
}

// proseGutterOn reports whether line numbers are suppressed while keeping the
// comment button, gutter marks, and scrollbar active.
func (e *Editor) proseGutterOn() bool {
	return (e.ProseGutter || e.proseOn()) && !e.NoGutter
}

// numLeft is the left edge of the widest line number, numRight the right
// edge of every number.
func (e *Editor) numLeft() float32 { return e.commentW() }
func (e *Editor) numRight() float32 {
	if e.proseGutterOn() {
		return e.numLeft()
	}
	return e.numLeft() + float32(e.gutterDigits())*e.charW
}

// contentLeft is where column 0 of line content sits when not scrolled
// horizontally: gutterW plus any prose breathing margin (with no gutter, a
// char in). Distinct from gutterW() so blank left margin is neither gutter
// nor text.
func (e *Editor) contentLeft() float32 {
	if e.NoGutter {
		return e.charW
	}
	ml, _ := e.proseMargins(e.size.X)
	return e.gutterW() + ml
}

// textLeft is where column 0 sits when not scrolled horizontally.
func (e *Editor) textLeft() float32 { return e.contentLeft() }

func (e *Editor) textX() float32 { return e.textLeft() - float32(e.scrollX) }

func (e *Editor) anchorLine() int { return e.pt(e.anchorOff).Line }

// setScrollU puts document y (of the editor's revision, by the tree as it
// is) at the viewport top, clamped. The row found there is laid out before
// it is trusted; if that moves the tree, y is looked up again.
func (e *Editor) setScrollU(y Units) {
	for try := 0; ; try++ {
		hs := e.heights()
		y = max(0, min(y, e.maxScroll(hs)))
		line, row := hs.RowAt(y)
		if hs.RowTop(line, row) > y {
			// y is inside a block above this row (a removed line shown
			// above its place): the view rests there, below the row before
			if pl, pr, ok := e.rowAbove(line, row); ok {
				line, row = pl, pr
			}
		}
		g := e.gen
		l := e.ln(line)
		start := l.ls
		if l.wrapped() {
			start += l.row(row).c0()
		}
		if e.gen != g && try < 4 {
			continue
		}
		hs = e.heights()
		row = min(row, max(0, hs.Rows(line)-1))
		dy := y - hs.RowTop(line, row)
		firstLine := 0
		if e.windowed() {
			firstLine = e.win.First
		}
		if line > firstLine || row > 0 {
			dy = max(0, dy) // else y may be in the rows removed above the first shown line
		}
		if !e.restsAt(hs, line, row, dy) {
			dy = max(0, hs.RowHeight(line)-1)
		}
		e.placeAnchor(start, float32(dy.Px()))
		return
	}
}

// restsAt reports whether the view's top may be dy below the top of a row:
// inside the row, or inside a block under its line (a box taller than the
// view is scrolled through like text; Heights has no word for "block", and
// names the row a y inside one belongs to), or inside a block above the
// next row (a removed line shown above its place: Heights names that next
// row, whose top is below y). Without the last, no row could be kept where
// it is when a block comes to be between it and the top of the view.
func (e *Editor) restsAt(hs Heights, line, row int, dy Units) bool {
	if dy < hs.RowHeight(line) {
		return true
	}
	y := hs.RowTop(line, row) + dy
	if y >= hs.Total() {
		return false
	}
	l, r := hs.RowAt(y)
	if l == line && r == row {
		return true
	}
	if hs.RowTop(l, r) <= y {
		return false
	}
	pl, pr, ok := e.rowAbove(l, r)
	return ok && pl == line && pr == row
}

// rowAbove is the row before a row, if the view shows one.
func (e *Editor) rowAbove(line, row int) (pl, pr int, ok bool) {
	n := e.tree.RowOf(line, row)
	if n <= 0 || e.tree.Err() != nil {
		return 0, 0, false
	}
	pl, pr = e.tree.RowAt(n - 1)
	if e.windowed() && pl < e.win.First {
		return 0, 0, false
	}
	return pl, pr, pl < line || (pl == line && pr < row)
}

// maxScroll is MaxScroll, and further where blocks lie under the last
// line: they scroll up until their last row's worth is at the top. An
// embedded editor goes on into that last row, to its last Unit: its host
// (a List, a box) shows what lies below, and lets the top rest anywhere in
// what the editor shows (setInner); stopped a row short, a host's step of
// less than a row would be clamped back every time (the scroll lock of
// 2026-12-11).
func (e *Editor) maxScroll(hs Heights) Units {
	m := max(MaxScroll(hs), hs.Total()-max(1, e.rowU()))
	if e.embedded {
		m = max(m, hs.Total()-1)
	}
	return m
}

// placeAnchor makes the row starting at off the first visible one, dy below
// the viewport top. The anchor marker moves only when that row changes.
//
// The marker has to be added at the buffer's head, which another writer may
// have moved past the editor's revision. So the offset is not handed over
// raw: it is resolved from the editor's revision to the head, the marker is
// added, and the add is checked to have happened at the revision the offset
// was resolved for; otherwise it is taken back and tried again. Then the
// editor advances to a snapshot that holds the marker, so the offset it
// keeps is the marker's own, at the editor's revision.
func (e *Editor) placeAnchor(off int, dy float32) {
	e.anchor.dy = dy
	if off == e.anchorOff && (e.anchor.ok || e.noMarker) {
		return
	}
	b := e.Doc.Buf
	if e.anchor.ok {
		b.RemoveMarker(e.anchor.id)
		e.anchor.ok = false
	}
	e.anchorOff = off
	for try := 0; try < 4 && !e.noMarker; try++ {
		head := b.Snapshot()
		if e.inFrame && head.Rev() != e.rev {
			// Another writer committed since this frame's sync. The frame
			// stays at its revision, where no marker can be added; the
			// anchor is a plain offset until the next frame, which that
			// writer's entry has already asked for.
			e.hostOr().Invalidate()
			break
		}
		at, err := head.Resolve(buffer.Stamped{Rev: e.rev, Off: off, Bias: rope.Right})
		if err != nil {
			break
		}
		mk, err := b.AddMarker(marker.Spec{Start: at, End: at, Layer: ScrollLayer, Stick: marker.GrowsAfter})
		if err != nil {
			continue // the head moved and shrank under the offset: resolve again
		}
		now := b.Snapshot()
		if rev, _, ok := now.Markers().Stamp(mk.ID); ok && buffer.Rev(rev) == head.Rev() {
			e.anchor.id, e.anchor.ok = mk.ID, true
			e.advance(now, nil) // reads the marker's offset at the new revision
			return
		}
		b.RemoveMarker(mk.ID) // added at a later revision than the offset was resolved for
	}
	// No marker (a writer kept moving the head): the offset stays a plain
	// position of the editor's revision, and advance maps it.
}

// normalizeScroll clamps the scroll position and puts the anchor back on a
// row start if an edit, or a new wrap width, moved it off one: the row that
// holds the anchor's byte stays where it is. A position already in order is
// left bit for bit as it is.
func (e *Editor) normalizeScroll() {
	l, r, start := e.anchorRow()
	hs := e.heights()
	dy := e.dyU()
	firstLine := 0
	if e.windowed() {
		firstLine = e.win.First
	}
	rests := (dy >= 0 || l == firstLine && r == 0 && hs.RowTop(l, r)+dy >= 0) && e.restsAt(hs, l, r, dy)
	if (e.anchor.ok || e.noMarker) && e.anchorOff == start && rests && hs.RowTop(l, r)+dy <= e.maxScroll(hs) {
		return
	}
	if !rests {
		dy = max(0, min(dy, hs.RowHeight(l)-1))
	}
	e.setScrollU(hs.RowTop(l, r) + dy)
}

// viewH is the height of the text area (the window minus the status strip).
func (e *Editor) viewH() float32 { return max(0, e.size.Y-e.statusHeight()) }

// snap rounds a logical coordinate to a whole device pixel.
func (e *Editor) snapPx(v float32) float32 {
	if e.scale <= 0 {
		return v
	}
	return float32(math.Round(float64(v*e.scale))) / e.scale
}

// lineTop is the top of line i's first row in view coordinates.
func (e *Editor) lineTop(i int) float32 { return e.rowTop(i, 0) }

// rowTop is the top of a row's box in view coordinates: its distance from
// the anchor row, less the anchor's own offset. The distance is an exact
// integer of Units and screen-sized, so the float32 result is exact however
// far down a huge file the view is. The anchor's offset is snapped to device
// pixels, so every row box, baseline and selection edge lands on the pixel
// grid whatever the scroll position.
func (e *Editor) rowTop(line, row int) float32 {
	al, ar, _ := e.anchorRow()
	hs := e.heights()
	return float32((hs.RowTop(line, row) - hs.RowTop(al, ar)).Px()) - e.snapPx(e.anchor.dy)
}

// baseline of line i's first row in view coordinates.
func (e *Editor) baseline(i int) float32 { return e.lineTop(i) + e.lineMetrics(i).baseOff }

// baseOff is the distance from a row's top to its baseline.
func (e *Editor) baseOff() float32 {
	return e.snapPx((e.lineH-(e.met.Ascent+e.met.Descent))/2 + e.met.Ascent)
}

func (e *Editor) ensureMetrics(s port.Shaper) {
	if e.lineH != 0 {
		return
	}
	e.met = s.FontMetrics(e.Font)
	e.lineH = e.Theme.RowHeight(e.Font)
	e.initProseMetrics(s)
	if !e.treeEdit(e.tree.SetDefaultRowHeight(float64(e.lineH))) {
		e.resetTree(e.text) // rows of another height are no layout of this font
	}
	one := func(t string) float32 { return s.ShapeLine(t, []port.FontRun{{Len: len(t), Font: e.Font}}).Width }
	e.charW = one("M")
	// Monospace, as far as plain ASCII goes: then the width of unseen parts
	// of a very long line can be counted instead of shaped.
	e.mono = one("iiii") == one("MMMM") && one("MMMM") == 4*e.charW
}

// lt is the text of the current revision as caret stops and words see it.
func (e *Editor) lt() lineText {
	return lineText{r: e.text, whole: e.line, known: e.knownCluster, learn: e.learnCluster}
}

// layout is the layout of a short line (see lineRef for any line).
func (e *Editor) layout(i int) *LineLayout {
	f := e.Font
	if e.proseOn() {
		f = e.lineMetrics(i).font
	}
	return e.cache.layout(e.shaper, e.line(i), f, float32(e.TabWidth)*e.charW, false, 0, e.mdOf(i))
}

// caretX is the content x of the caret of a selection head at off.
func (e *Editor) caretX(off int) float64 {
	_, _, x := e.caretPos(off)
	return x
}

// viewX is where content x is drawn. Content x is float64 (a very long line
// is wider than float32 can count pixels); what is drawn is its distance
// from the scroll offset, which is screen-sized.
func (e *Editor) viewX(cx float64) float32 { return e.textLeft() + float32(cx-e.scrollX) }

// viewXLine is viewX for line i, accounting for any top-level ATX heading outdent.
func (e *Editor) viewXLine(i int, cx float64) float32 {
	return e.contentLeft() - e.lineOutdent(i, nil) + float32(cx-e.scrollX)
}

// hit maps a view point to a buffer offset, at a caret stop. up says the
// point is at the end of a soft-wrapped row (see positions.up).
func (e *Editor) hit(p port.Point) (off int, up bool) {
	line, row := e.rowAtY(p.Y)
	out := e.lineOutdent(line, nil)
	if t := e.gridHit(line); t != nil { // a press on a grid: the cell's text in the source, which then shows (mdtable.go)
		return e.gridOff(t, line, float64(p.X-e.contentLeft())), false
	}
	return e.offAtRowX(line, row, float64(p.X-(e.contentLeft()-out))+e.scrollX)
}

// rowAtY is the line and row painted at view y.
func (e *Editor) rowAtY(y float32) (line, row int) {
	y = max(e.bandBottom(), min(y, e.viewH()-1)) // the band is no row (sticky.go)
	al, ar, _ := e.anchorRow()
	h := e.heights()
	return h.RowAt(h.RowTop(al, ar) + ToUnits(float64(e.snapPx(e.anchor.dy))) + ToUnits(float64(y)))
}

// offAtX is the caret stop of an unwrapped line nearest to content x.
func (e *Editor) offAtX(line int, x float64) int {
	l := e.ln(line)
	col := l.hit(x)
	t := e.lt()
	if a := t.snap(line, col, false); a != col { // the shaper split a grapheme cluster: take the nearer edge
		b := t.nextStop(line, a)
		if x-l.flatX(a) > l.flatX(b)-x {
			a = b
		}
		col = a
	}
	return l.ls + col
}

// ---------------------------------------------------------------- frame

func (e *Editor) Frame(h port.Host, f port.FrameInfo, c port.Canvas, s port.Shaper) {
	t0 := time.Now()
	e.sync()
	e.autoLeave() // a caret moved by a host (a jump, a list) left its auto blanks
	e.ForgetPainted()
	// The one sync of this frame is done. From here to the end the editor
	// stays at this revision (see inFrame), so no part of the frame (the
	// status strip, a scroll anchor being placed) can move the positions
	// the rest of it was laid out with.
	e.inFrame = true
	defer func() { e.inFrame = false }()
	blinkRead := false
	defer func() {
		if blinkRead && e.focused && e.blinkStart.IsZero() {
			h.Invalidate() // the blink started again after this frame read it: the next one stamps it
		}
	}()
	e.shaper, e.size, e.host = s, f.Size, h
	if f.Scale != e.scale { // moved to a display with another scale: shaped glyphs are stale
		e.scale = f.Scale
		e.reshape()
	}
	e.checkTree()
	e.ensureMetrics(s)
	if on := e.proseOn(); on != e.proseWas {
		e.proseWas = on
		e.caretPin = caretPin{}
		clear(e.mdMemo)
		e.proseEstT.ok = false
		if e.tree.Err() == nil && e.tree.Count() > 0 {
			if !e.treeEdit(e.tree.ResetRowHeights()) {
				e.resetTree(e.text)
			}
		}
		e.wrapW = -1
		e.maxLineW, e.maxBlockW = 0, 0
		clear(e.long)
		e.gen++
	}
	e.syncBlocks() // block heights follow the row height
	if e.blkMore {
		h.Invalidate() // a block's rows still to be measured: the next frame goes on (blockrows.go)
	}
	if e.tree.Err() != nil {
		// The tree refused this text at this row height (see treeEdit): there
		// is no layout to paint from. The strip says so; no row is invented.
		c.Fill(port.R(0, 0, f.Size.X, f.Size.Y), e.Theme.Canvas)
		e.band = paintedBand{} // no band painted either (sticky.go)
		e.paintStatus(c, s, f, time.Since(t0))
		e.cache.EndFrame()
		return
	}
	W, H := f.Size.X, e.viewH()
	e.syncWrap(W)
	e.syncBoxes(f.Size.X) // after the wrap: a markdown grid is laid out at this frame's width (mdtable.go)
	keepX := e.keep.ok && e.keep.col
	e.keepPlace() // a new face or size: the caret's row where it was
	if d := e.preScroll; d != 0 {
		e.preScroll = 0
		e.scrollBy(d)
	}
	if e.embedded {
		e.needReveal = false // the List that hosts it scrolls (List.reveal)
	}
	// A drag held at the top or bottom edge scrolls on the frame's clock.
	// An embedded editor does not scroll itself: its List does (List.edgeTick).
	extend := !e.embedded && e.edgeScrollTick(h, f.Now)
	if e.grip.reaim { // a held thumb: the pointer's place by the height as it is now (scrollbar.go)
		e.grip.reaims++
		e.laneTo(e.grip.y)
	}
	// Scrolling and layout first: placing the anchor reaches the buffer's
	// head and can advance the editor, and laying out a row can change how
	// many rows its line takes. Nothing below may be computed before both
	// have come to rest.
	e.settle()
	if e.boxReveal != "" && e.showBox() {
		e.settle()
	}
	if e.blockReveal != "" && e.showBlock() {
		e.settle()
	}
	if e.caretPin.armed && e.focused && e.proseOn() && !e.embedded && !e.revealJump && !e.revealOn && !e.grip.on && !e.pixelMode {
		targetY := e.caretPin.y
		e.caretPin.armed = false
		head := e.sel.Main().Head
		for range 4 {
			cl, cr, _ := e.caretPos(head)
			curY := e.rowTop(cl, cr)
			if math.Abs(float64(curY-targetY)) <= 0.01 {
				break
			}
			e.measureUp(head, ToUnits(float64(max(0, targetY)))+e.rowU())
			cl, cr, _ = e.caretPos(head)
			want := e.heights().RowTop(cl, cr) - ToUnits(float64(targetY))
			if want < 0 {
				want = 0
			}
			e.setScrollU(want)
			e.settle()
			if want == 0 {
				break
			}
		}
	}
	if extend && e.btnDragging() { // a drag from the comment button: its lines follow
		e.btnFollow(h, e.edge.pos)
		h.Invalidate()
		extend = false
	}
	if extend { // the view moved under the pointer: the range follows the row now there
		e.dragTo(e.edge.pos)
		// No reveal: the head is on the row at the edge, which may be cut;
		// revealing it would scroll a whole row per frame whatever the rate.
		e.goalsOK = false
		e.blinkStart = f.Now
		h.Invalidate()
		e.settle() // a caret now in a long line lays out its piece
	}
	// From here on the frame works on one snapshot and one vertical layout,
	// and looks at neither the buffer nor a line it has not laid out.
	gen := e.gen
	hs := e.heights()
	gw := e.gutterW()
	textW := max(0, W-e.textLeft())
	hMargin := min(4*e.charW, textW/4)
	main := e.sel.Main()
	mainLine, mainRow, mainX := e.caretPos(main.Head)
	// revealX scrolls sideways until the main caret is in view with a margin.
	reveal := e.needReveal
	jumped := reveal && e.revealJump
	if e.sideReveal > 0 { // in a List: its rows are placed, the sides are the item's
		reveal, jumped, e.sideReveal = true, e.sideReveal == 2, 0
	}
	e.needReveal, e.revealBelow, e.revealJump, e.revealClick = false, 0, false, false
	reveal = reveal || keepX // sideways only: keepPlace placed the row
	revealX := func(cx float64) {
		if !reveal || e.wrapW > 0 {
			return
		}
		if cx-e.scrollX > float64(textW-hMargin) {
			e.scrollX = cx - float64(textW-hMargin)
		} else if cx-e.scrollX < float64(hMargin) {
			e.scrollX = cx - float64(hMargin)
		}
	}
	// A jump's range, not wrapped: its start's x. Only then: settle laid out
	// the jump's rows (jumpSpan), so asking it lays out nothing; any other
	// frame asking it could lay out an off-screen line mid-paint and drop
	// the painted record (R84, R60a).
	fromX, ranged := mainX, !main.Empty() && e.wrapW == 0 && jumped
	if ranged {
		_, _, fromX = e.caretPos(main.From())
	}
	wide := ranged && jumped && mainX-fromX > float64(textW-hMargin)
	if wide {
		// a jump to a range wider than the view shows its start, and from
		// there as much as fits (SeenRange counts that as seen)
		e.scrollX = fromX - float64(hMargin)
	} else {
		if ranged { // one that fits is shown whole: its start, then its caret (tf-cols)
			revealX(fromX)
		}
		revealX(mainX)
	}
	if e.revealOn { // sideways too, to the byte asked for (RevealOffset)
		e.revealOn, reveal = false, true
		_, _, x := e.caretPos(e.clipReveal())
		revealX(x)
	}
	al, ar, _ := e.anchorRow()
	aTop := hs.RowTop(al, ar)
	y, HU := aTop+e.dyU(), ToUnits(float64(H))
	dyS := e.snapPx(e.anchor.dy)

	// Overscan 0: painting off-screen lines is wasted work, and the shape
	// cache keeps the previous frame's lines warm for the next scroll tick.
	first, last := VisibleRange(hs, y, HU, 0)
	if e.windowed() { // rows of lines outside the window are never painted
		first, last = max(first, e.win.First), min(last, e.win.Last)
		if first > last {
			first, last = e.win.First, e.win.First
		}
	}
	tok := e.frameTokens()
	// The lines in view, looked up once: every pass below takes them from
	// here (a line's bounds are two descents of the rope).
	var lbuf [96]lineRef
	lrs := lbuf[:0]
	// Lines under a fold are not in lrs: a folded stretch is skipped in one
	// step (fold.go), so a frame costs the lines it shows, however many
	// are hidden between them. lrs is in line order; lrAt finds a line.
	for i := first; i <= last; i++ {
		if h := e.hiddenTo(i); h >= i {
			i = h
			continue
		}
		ls := e.text.LineStart(i)
		l := e.lnAt(i, ls, e.text.LineEnd(i)-ls)
		if l.long == nil && l.ll == nil {
			l.ll = e.layout(i)
		}
		lrs = append(lrs, l)
	}
	if len(lrs) == 0 { // never: line 0 is never hidden, and LineAt names shown lines
		ls := e.text.LineStart(first)
		lrs = append(lrs, e.lnAt(first, ls, e.text.LineEnd(first)-ls))
	}
	lrAt := func(i int) (lineRef, bool) {
		k := sort.Search(len(lrs), func(k int) bool { return lrs[k].i >= i })
		if k < len(lrs) && lrs[k].i == i {
			return lrs[k], true
		}
		return lineRef{}, false
	}
	if e.wrapW > 0 {
		e.scrollX = 0
	} else {
		for _, l := range lrs { // widths bound the horizontal scroll
			e.maxLineW = max(e.maxLineW, l.width())
		}
		e.maxBlockW = max(e.maxBlockW, e.blockMaxW(aTop, dyS, H))
		maxW := max(e.maxLineW, e.maxBlockW)
		// Of a long line only the pieces in view are laid out, and laying
		// one out for the first time can move what is right of it: do that
		// now, for the pieces and the carets in view, until nothing moves.
		for try := range 8 {
			g := e.gen
			switch {
			case try > 0 && wide: // laying pieces out moved x: the start again, never the end (keys-replace2)
				e.scrollX = e.caretX(main.From()) - float64(hMargin)
			case try > 0 && reveal:
				revealX(e.caretX(main.Head))
			}
			e.scrollX = max(0, min(e.scrollX, maxW+float64(hMargin-textW)))
			for _, l := range lrs {
				if l.long != nil {
					l.parts(e.scrollX, e.scrollX+float64(textW+e.charW), func(*LineLayout, float64, int) {})
					e.maxLineW = max(e.maxLineW, l.width())
					maxW = max(e.maxLineW, e.maxBlockW)
				}
			}
			if len(e.long) > 0 {
				lo, hi := lrs[0].ls, lrs[len(lrs)-1].ls+lrs[len(lrs)-1].n
				for j := sort.Search(len(e.rs), func(i int) bool { return e.rs[i].To() >= lo }); j < len(e.rs) && e.rs[j].From() <= hi; j++ {
					if h := e.rs[j].Head; h >= lo && h <= hi {
						e.caretPos(h)
					}
				}
			}
			if e.gen == g {
				break
			}
		}
		gen = e.gen
		e.scrollX = max(0, min(e.scrollX, maxW+float64(hMargin-textW)))
		if e.scale > 0 {
			e.scrollX = math.Round(e.scrollX*float64(e.scale)) / float64(e.scale)
		}
	}
	x0, x1 := e.scrollX, e.scrollX+float64(textW+e.charW) // the content x in view
	e.paintX = [3]float64{e.scrollX, e.scrollX + float64(textW), float64(min(4*e.charW, textW/4))}
	// rowsIn returns the rows of a line that meet the viewport, and top
	// the top of one of them in view coordinates: an exact distance from the
	// anchor row, in Units, so screen-sized whatever the document's height.
	rowsIn := func(i, rows int) (r0, r1 int, box rowBox) {
		lt, rh := hs.Top(i), max(1, hs.RowHeight(i))
		r0, r1 = int(max(0, (y-lt)/rh)), int(min(Units(rows-1), (y+HU-1-lt)/rh))
		return r0, r1, rowBox{lt: lt, rh: rh, aTop: aTop, dyS: dyS}
	}

	c.Fill(port.R(0, 0, W, f.Size.Y), e.Theme.Canvas)
	bandLine, bandH := e.stickyLine(), float32(0)
	e.band = paintedBand{}
	if bandLine >= 0 { // the band covers the top row: no row under it is painted whole
		bandH = e.lineH
		e.band = paintedBand{ok: true, snap: e.snap, line: bandLine, off: e.text.LineStart(bandLine), text: e.line(bandLine), r: port.R(0, 0, W, bandH)}
	} else if e.cover > 0 { // a List's pinned header over this item: a band the List paints (sticky.go)
		bandH = min(e.cover, H)
		e.band = paintedBand{ok: true, line: -1, r: port.R(0, 0, W, bandH)}
	}

	// text layer
	c.PushClip(port.R(gw, bandH, W, H)) // below the band: what it covers is not painted (sticky.go)
	e.paintBlocks(c, s, true, aTop, dyS, gw, W, bandH, H, nil)
	e.paintBoxes(c, s, aTop, dyS, gw, W, bandH, H)
	if ml, ok := lrAt(mainLine); ok && main.Empty() && (!e.embedded || e.focused) {
		// the whole line is the current line, on however many rows
		if r0, r1, box := rowsIn(mainLine, ml.rows()); r0 <= r1 {
			c.Fill(port.R(gw, box.top(r0), W, box.top(r1)+e.lineMetrics(mainLine).rowH), e.Theme.Tints.SelectedRow)
		}
	}
	marked := e.markS != e.markE
	mainIdx := e.sel.MainIndex()
	// Selections are sorted, so the ranges meeting the visible lines are
	// one run of rs: geometry is built for visible rows only, and within
	// a very long line for the pieces in view only, however much is
	// selected.
	firstOff := lrs[0].ls
	decs := e.decorations(lrs)
	e.syncMark()
	ri := sort.Search(len(e.rs), func(i int) bool { return e.rs[i].To() >= firstOff })
	for _, l := range lrs {
		i := l.i
		ls, le := l.ls, l.ls+l.n
		for ri < len(e.rs) && e.rs[ri].To() < ls {
			ri++
		}
		lm := e.lineMetrics(i)
		rowH, lineBaseOff := lm.rowH, lm.baseOff
		md := e.mdOf(i)
		out := e.lineOutdent(i, l.ll)
		lineTextW := textW + out
		rows := l.rows()
		r0, r1, box := rowsIn(i, rows)
		if t := e.gridShown(i); t != nil { // drawn as its grid row: no text, so no row is whole and none is seen
			e.paintedLines = append(e.paintedLines, PaintedLine{Line: i, Rows: rows, Y: box.top(0), RowH: float32(box.rh.Px()), R0: 1, R1: 0, Grid: true})
			gh := float32((Units(rows) * box.rh).Px())
			e.decorLine(c, decs, ls, le, gw, W, box.top(0), gh) // a change's line tint, under the grid row as under its text
			e.paintGridLine(c, t, i, box.top(0), gh)
			continue
		}
		// what of the line this frame shows whole (PaintedRows)
		pl := PaintedLine{Line: i, Rows: rows, Y: box.top(0), RowH: rowH, TextTop: lm.textTop, TextBot: lm.textBot, R0: r0, R1: r1}
		for pl.R0 <= pl.R1 && !whole(box.top(pl.R0)-bandH, box.top(pl.R0)+rowH-bandH, H-bandH) {
			pl.R0++
		}
		for pl.R1 >= pl.R0 && !whole(box.top(pl.R1)-bandH, box.top(pl.R1)+rowH-bandH, H-bandH) {
			pl.R1--
		}
		pl.SeenFrom, pl.SeenTo, pl.SeenMore = e.seenBytes(l, pl.R0, pl.R1, lineTextW, decs, ls)
		e.paintedLines = append(e.paintedLines, pl)
		lead := -1 // where the line's indentation ends, once a tab asks (tabs.go)
		for row := r0; row <= r1; row++ {
			top := box.top(row)
			if bandH > 0 && top+rowH <= bandH {
				continue // wholly under the band
			}
			base := top + lineBaseOff
			e.paintProseBlockBg(c, i, md, gw, W, top, rowH, row == 0, row == rows-1)
			e.decorLine(c, decs, ls, le, gw, W, top, rowH)
			first := l.long == nil && l.wrapped()
			var rowLL *LineLayout
			rowOX := e.contentLeft() - out - float32(e.scrollX)
			l.rowParts(row, x0, x1+float64(out), func(ll *LineLayout, px float64, pbase, from, to int) {
				if first { // the row as painted, its one part, for a press aimed at this frame (aimAt)
					at := rowAt{line: i, row: row, ll: ll, px: px, out: out, base: pbase, from: from, to: to, soft: pbase+to < l.n}
					e.paintedRowAt, first = append(e.paintedRowAt, at), false
				}
				ox := e.contentLeft() - out + float32(px-e.scrollX)
				if rowLL == nil {
					rowLL, rowOX = ll, ox
				}
				lb := ls + pbase // the offset of the layout's column 0
				ps, pe := lb+from, lb+to
				e.decorText(c, decs, ll, ox, lb, ps, pe, top, rowH)
				for j := ri; j < len(e.rs) && e.rs[j].From() <= pe; j++ {
					r := e.rs[j]
					if r.Empty() || r.To() <= ps {
						continue
					}
					e.spans = ll.SelSpans(max(r.From(), ps)-lb, min(r.To(), pe)-lb, e.spans[:0])
					for _, sp := range e.spans {
						if marked && j != mainIdx { // a suspended cursor: what it holds is not a selection
							c.Fill(port.R(ox+sp[0], base+2, ox+sp[1], base+2+e.Theme.Space.Divider), e.Theme.Tertiary) // a hairline under
							continue
						}
						c.Fill(port.R(ox+sp[0], top, ox+sp[1], top+rowH), e.Theme.Tints.Selection)
					}
				}
				e.paintUndoMarksPart(c, ll, ox, lb, ps, pe, le, top, rowH)
				vis := blanksIn(decs, ps, pe, lb, e.vis[:0])
				e.vis = vis
				if e.tabsDrawn() {
					if lead < 0 {
						lead = e.lineLead(l)
					}
					e.paintTabs(c, s, ll, ox, top, base, rowH, from, to, lead-pbase, vis)
				}
				if len(vis) > 0 {
					e.paintBlanks(c, s, ll, ox, base, e.text.Slice(ps, pe).String(), from, vis)
				}
				for _, r := range ll.Runs {
					a, b := max(r.Base+r.From, from), min(r.Base+r.To, to)
					if a >= b { // none of the run is in this row
						continue
					}
					x := ox + r.X
					if e.wrapW == 0 && (x > W || x+r.Shaped.Width < gw) { // segment scrolled out sideways
						continue
					}
					if tok.on && tok.glyphs(e, c, r, ls, le, lb, a, b, port.Point{X: x, Y: base}) {
						continue
					}
					c.Glyphs(r.Shaped, a-r.Base, b-r.Base, port.Point{X: x, Y: base}, e.proseTextColor(md, r.Style))
				}
				e.paintStrike(c, l, ll, ox, base, lm.ascent, pbase, from, to)
				e.decorUnderline(c, decs, ll, ox, lb, ps, pe, top, base, rowH)
				if marked && e.markS <= pe && e.markE >= ps { // IME composition underline
					a, b := max(e.markS, ps)-lb, min(e.markE, pe)-lb
					c.Fill(port.R(ox+ll.CaretX(a), base+2, ox+ll.CaretX(b), base+2+1.5*e.Theme.Space.Divider), e.Theme.NeedsYou)
				}
			})
			e.paintProseBlockDecor(c, s, md, rowLL, rowOX, gw, W, top, rowH, row == 0, row == rows-1)
			if e.wrapW == 0 { // a line cut by an edge fades there (note 14 §7.1)
				fw, bg := min(e.Theme.Space.Fade, textW/4), e.Theme.Canvas
				if i == mainLine && main.Empty() && (!e.embedded || e.focused) {
					bg = Over(e.Theme.Tints.SelectedRow, bg) // the current line's wash, as painted above
				}
				if e.scrollX > 0 && l.width() > e.scrollX {
					CutFade(c, &e.Theme, gw, gw+fw, top, top+rowH, false, bg)
				}
				if l.width()-e.scrollX > float64(lineTextW)+0.5 {
					CutFade(c, &e.Theme, W-fw, W, top, top+rowH, true, bg)
				}
			}
		}
		if r1 == rows-1 {
			for j := ri; j < len(e.rs) && e.rs[j].From() <= le; j++ {
				if r := e.rs[j]; !r.Empty() && r.To() > le { // the line break is selected too: show it as one cell
					x, top := e.contentLeft()-out+float32(l.endX()-e.scrollX), box.top(r1)
					c.Fill(port.R(x, top, x+e.charW, top+rowH), e.Theme.Tints.Selection)
				}
			}
			e.paintUndoMarksEOL(c, l, ls, le, box.top(r1), rowH, out)
			e.paintTails(c, s, decs, l, ls, le, out, box.top(r1), rowH, lineBaseOff, W)
		}
	}
	// carets: the full height of the row box, like the selection they end
	if e.focused {
		if e.blinkStart.IsZero() || f.Now.Before(e.blinkStart) {
			// The blink is timed by the frame clock alone: a start made since
			// the last look (restartBlink: a key, focus, between frames or
			// earlier in this one) takes this frame's time, so the caret is
			// shown whatever the host's clock is; a clock gone back starts it
			// again. One made after this look asks for the next frame (Frame).
			e.blinkStart = f.Now
		}
		blinkRead = true
		idle := f.Now.Sub(e.blinkStart)
		on := e.Theme.SolidCaret || idle >= blinkIdleStop || (idle/blinkPeriod)%2 == 0
		lastEnd := lrs[len(lrs)-1].ls + lrs[len(lrs)-1].n
		for j := sort.Search(len(e.rs), func(i int) bool { return e.rs[i].To() >= firstOff }); j < len(e.rs) && e.rs[j].From() <= lastEnd; j++ {
			suspended := marked && j != mainIdx
			if !on && !suspended {
				continue
			}
			p := e.pt(e.rs[j].Head)
			cl, shown := lrAt(p.Line)
			if !shown {
				continue
			}
			line := p.Line
			cRowH := e.lineMetrics(line).rowH
			row, cx := cl.caretRX(p.Col, e.isUp(e.rs[j].Head))
			r0, r1, box := rowsIn(line, row+1)
			if row < r0 || row > r1 {
				continue
			}
			x, top := e.snapPx(e.viewXLine(line, cx)), box.top(row)
			if suspended {
				// waiting for the composition at the main cursor: a broken
				// caret that does not blink
				for k := 0; k < 3; k++ {
					y := top + float32(k)*cRowH*2/5
					c.Fill(port.R(x-0.5, y, x+1, y+cRowH/5), e.Theme.Tertiary)
				}
				continue
			}
			c.Fill(port.R(x-0.5, top, x+1, top+cRowH), e.Theme.CaretColor())
		}
		if idle < blinkIdleStop && !e.Theme.SolidCaret {
			next := e.blinkStart.Add((idle/blinkPeriod + 1) * blinkPeriod)
			h.InvalidateAt(next)
		}
	}
	c.Pop()

	// gutter layer: a line's number stands beside its first row
	c.PushClip(port.R(0, bandH, gw, H))
	c.Fill(port.R(0, 0, gw, H), e.Theme.Canvas)
	marks := e.frameMarks(lrs)
	e.chgHits = e.chgHits[:0]
	e.paintBlocks(c, s, false, aTop, dyS, gw, W, bandH, H, marks)
	// the expand control first (expandcontrol.go): the button's hover
	// (btnWant, inBtnCol) asks where it is this frame, not the last one
	xu, xd, xPaint, xHit := e.expandRects()
	e.xc.r, e.xc.hot = xHit, [2]bool{}
	for k, r := range xHit {
		e.xc.hot[k] = r.Dx() > 0 && e.xc.ptrIn && inRect(r, e.xc.ptr)
	}
	btn := e.btnWant() // the comment button (commentbutton.go)
	e.btn.shown, e.btn.rect = btn, port.Rect{}
	heads := e.foldHeads(lrs)
	for k, l := range lrs {
		i := l.i
		gLm := e.lineMetrics(i)
		gRowH, gBaseOff := gLm.rowH, gLm.baseOff
		if r0, r1, box := rowsIn(i, l.rows()); r0 <= r1 && (bandH == 0 || box.top(r1)+gRowH > bandH) {
			if len(marks) > 0 {
				e.paintRangeBars(c, marks, l.ls, l.ls+l.n, box.top(r0), box.top(r1)+gRowH)
			}
			if btn.ok {
				e.paintButton(c, btn, i, box.top(r0), box.top(r1)+gRowH, gRowH, r0 == 0, lineHasMarks(marks, l.ls, l.ls+l.n), e.expandLeft(i, xu, xd, xPaint))
			}
			if len(decs) > 0 {
				e.decorBar(c, decs, i, l.ls, l.ls+l.n, gw, box.top(r0), box.top(r1)+gRowH, bandH, H, r0 == 0, r1 == l.rows()-1)
			}
		}
		r0, _, box := rowsIn(i, 1)
		if r0 > 0 || bandH > 0 && box.top(0)+gRowH <= bandH {
			continue
		}
		if !e.proseGutterOn() {
			num := strconv.Itoa(i + 1)
			sl := e.cache.Get(s, num, e.Font)
			col := e.Theme.LineNumber
			if i == mainLine {
				col = e.Theme.Text
			}
			c.Glyphs(sl, 0, len(num), port.Point{X: e.snapPx(e.numRight() - sl.Width), Y: box.top(0) + gBaseOff}, col)
		}
		if k < len(heads) {
			e.paintFoldCaret(c, heads[k], box.top(0), gRowH)
		}
		e.paintMarks(c, marks, e.expandLeft(i, xu, xd, xPaint), l.ls, l.ls+l.n, box.top(0), gRowH, btn.ok && btn.line == i)
	}
	for k, r := range xPaint {
		if r.Dx() > 0 {
			e.paintExpand(c, k, r, e.xc.hot[k])
		}
	}
	c.Pop()
	if bandLine >= 0 { // the sticky header, over the top row (sticky.go)
		e.paintBand(c, s, bandLine, W)
	}
	if !e.embedded && !e.NoGutter { // the file pane's scrollbar (scrollbar.go)
		e.paintScroll(c, hs, W, H, max(0, y.Px()))
	}
	if e.gen != gen {
		e.unsettled++ // a row was laid out while painting: this frame may be inconsistent
		e.ForgetPainted()
		e.ForgetAim()
		h.Invalidate()
	} else {
		e.paintedSnap = e.snap
		e.aimSnap, e.aimLines, e.aimY = e.snap, append(e.aimLines[:0], e.paintedLines...), e.scrollYU()
		e.aimRows = append(e.aimRows[:0], e.paintedRowAt...)
		e.aimX = e.paintX
		if e.focused && e.proseOn() && !e.embedded {
			cy := e.rowTop(mainLine, mainRow)
			if cy >= 0 && cy < H {
				e.caretPin = caretPin{ok: true, y: cy}
			} else {
				e.caretPin = caretPin{}
			}
		} else {
			e.caretPin = caretPin{}
		}
	}

	if e.grip.reaim || e.grid.more {
		h.Invalidate() // grid.more: a table's grid waits for this frame (mdtable.go)
	}
	e.grid.more = false
	if !e.NoStatus {
		e.paintStatus(c, s, f, time.Since(t0))
	}

	if !e.embedded {
		e.cache.EndFrame()
	}
	if e.Continuous {
		h.Invalidate()
	}
}

// StatusText is the left part of the status strip: position, selection
// size, cursors, modified flag, who changed the text last, the file's save
// state, and any note. warn says it should stand out.
func (e *Editor) StatusText() (text string, warn bool) {
	e.sync()
	return e.statusText()
}

// statusText is StatusText of the revision the editor is at.
func (e *Editor) statusText() (text string, warn bool) {
	main := e.sel.Main()
	p := e.pt(main.Head)
	col := e.text.OffsetToRune(main.Head) - e.text.OffsetToRune(e.text.LineStart(p.Line))
	text = fmt.Sprintf("Ln %d, Col %d", p.Line+1, col+1)
	n := 0
	composing := e.markS != e.markE
	for i, r := range e.rs {
		if composing && i != e.sel.MainIndex() {
			continue // a suspended cursor: what it holds is not selected
		}
		if !r.Empty() {
			n += e.text.OffsetToRune(r.To()) - e.text.OffsetToRune(r.From())
		}
	}
	if n > 0 {
		text += fmt.Sprintf(" (%d selected)", n)
	}
	if len(e.rs) > 1 {
		text += fmt.Sprintf("  ·  %d cursors", len(e.rs))
		if composing {
			text += fmt.Sprintf(" (%d wait for the input method)", len(e.rs)-1)
		}
	}
	if e.Doc.Modified() {
		text += "  ·  ● modified"
	}
	switch e.lastActor {
	case Human:
		text += "  ·  last change: human"
	case Agent:
		text += "  ·  last change: agent"
	}
	if n, w := e.notes(); n != "" {
		text, warn = text+"  ·  "+n, w
	}
	return text, warn
}

// Notes is what the status strip says after the place: the save state,
// the file on disk, notices, the last message, keys waiting for more. A
// pane with a header of its own shows them there (note 14 §4). warn says
// they should stand out.
func (e *Editor) Notes() (text string, warn bool) {
	e.sync()
	return e.notes()
}

// Position is where the main caret is: "Ln N, Col M", from 1.
func (e *Editor) Position() string {
	e.sync()
	main := e.sel.Main()
	p := e.pt(main.Head)
	col := e.text.OffsetToRune(main.Head) - e.text.OffsetToRune(e.text.LineStart(p.Line))
	return fmt.Sprintf("Ln %d, Col %d", p.Line+1, col+1)
}

// NotesAlts is shorter forms of Notes, for a header with no room for the
// whole: every warning and nothing quiet, then each warning in its shorter
// forms, down to a short word in capitals that still says what warns
// ("CONFLICT", "SAVE WARNING"); never a harmless prefix ("saved"), and no
// warning is dropped for another. Nil when nothing warns.
func (e *Editor) NotesAlts() []string {
	e.sync()
	var warns [][]string // each warning's forms, the whole first
	e.notesEach(func(s string, w bool, shorter ...string) {
		if w {
			warns = append(warns, append([]string{s}, shorter...))
		}
	})
	var alts []string
	for i := 0; ; i++ {
		var parts []string
		more := false
		for _, f := range warns {
			parts = append(parts, f[min(i, len(f)-1)])
			more = more || i < len(f)-1
		}
		if a := strings.Join(parts, "  ·  "); a != "" && (len(alts) == 0 || alts[len(alts)-1] != a) {
			alts = append(alts, a)
		}
		if !more {
			return alts
		}
	}
}

func (e *Editor) notes() (text string, warn bool) {
	e.notesEach(func(s string, w bool, _ ...string) {
		if text != "" {
			text += "  ·  "
		}
		text, warn = text+s, warn || w
	})
	return text, warn
}

// notesEach gives notes' parts in order, each with whether it warns and,
// for a warning, its shorter forms, the last a short word that still warns.
func (e *Editor) notesEach(add func(s string, warn bool, shorter ...string)) {
	switch st, reason := e.Doc.Status(); st {
	case SaveSaving:
		add("saving…", false)
	case SaveSaved:
		if !e.Doc.Modified() {
			if note := e.Doc.SavedNote(); note != "" {
				add("saved ("+note+")", true, "SAVE WARNING")
			} else {
				add("saved", false)
			}
		}
	case SaveFailed:
		add("SAVE FAILED: "+reason, true, "SAVE FAILED")
	case SaveDiskChanged:
		if !e.Doc.DiskConflict() {
			add("reloading disk changes…", false) // quiet (R40(a))
			break
		}
		why := ""
		if reason != "" {
			why = " (" + reason + ")"
		}
		var ans []string
		switch {
		case e.Doc.ClashOverwriteOffered():
			if e.Doc.ReadOnlyReason() == "" {
				if k := e.keyFor("file.save"); k != "" {
					ans = append(ans, k+" Overwrite")
				}
			}
			if k := e.keyFor("file.reload"); k != "" {
				ans = append(ans, k+" Reload")
			}
			ans = append(ans, "Save As")
		case e.Doc.clashWithoutOverwrite():
			if k := e.keyFor("file.reload"); k != "" && !e.Doc.reopenDeletedShown() {
				ans = append(ans, k+" Reload")
			}
			ans = append(ans, "Save As")
		default:
			if e.Doc.ReadOnlyReason() == "" && e.Doc.CleanRefusal() == "" { // a clean tab's save refuses: not offered
				if k := e.keyFor("file.save"); k != "" {
					ans = append(ans, k+" overwrite")
				}
			}
			if k := e.keyFor("file.reload"); k != "" {
				ans = append(ans, k+" reload from disk")
			}
		}
		what := "CHANGED ON DISK" + why
		if len(ans) > 0 {
			what += ": " + strings.Join(ans, ", ")
		}
		add(what, true, "CHANGED ON DISK"+why, "CHANGED ON DISK", "CONFLICT")
	}
	if n := e.Doc.GhostNote(); n != "" {
		add(n, true, "DISCARDED SAVE ON DISK", "DISCARDED SAVE")
	}
	if e.Doc.OverwriteOffered() {
		k := e.keyFor("file.overwriteInPlace")
		n, short := "file.overwriteInPlace overwrites in place (not crash-safe)", "NOT crash-safe"
		if k != "" {
			n, short = k+" (file.overwriteInPlace) overwrites in place (not crash-safe)", k+": NOT crash-safe"
		}
		add(n, true, short)
	}
	if n := e.Doc.MergeNote(); n != "" {
		if k := e.keyFor(ReviewCommand); k != "" {
			n += " (" + k + " reviews it)"
		}
		add(n, false) // quiet (R40(a)): not a warning
	}
	if ro := e.Doc.ReadOnlyReason(); ro != "" {
		add(ro, true, "READ-ONLY")
	}
	if e.msg != "" {
		add(e.msg, true, cutWords(e.msg, 3))
	}
	if e.treeErr != nil {
		what, short := "Layout error (some rows omitted): ", "LAYOUT REFUSED"
		if e.tree.Err() != nil {
			what, short = "Layout error (cannot display file): ", "CANNOT LAY OUT"
		}
		add(what+e.treeErr.Error(), true, short)
	}
	if p := e.Input.Pending(); p.Keys != "" {
		add(p.Keys+" …", false)
	}
}

// cutWords is s's first n words and "…" when it has more: a message cut
// says that it is cut.
func cutWords(s string, n int) string {
	f := strings.Fields(s)
	if len(f) <= n {
		return s
	}
	return strings.Join(f[:n], " ") + "…"
}

// paintStatus draws the bottom strip: StatusText on the left, frame stats on
// the right if they fit. It has its own space, so it never covers text.
func (e *Editor) paintStatus(c port.Canvas, s port.Shaper, f port.FrameInfo, build time.Duration) {
	W, top := f.Size.X, e.viewH()
	c.PushClip(port.R(0, top, W, f.Size.Y))
	c.Fill(port.R(0, top, W, f.Size.Y), e.Theme.Panel)
	um := s.FontMetrics(e.UIFont)
	base := e.snapPx(top + (e.statusHeight()-(um.Ascent+um.Descent))/2 + um.Ascent)
	pad := e.Theme.Space.Pad

	left, warn := e.statusText()
	left = Fit(left, W-2*pad, func(t string) float32 { return e.cache.Get(s, t, e.UIFont).Width })
	col := e.Theme.Secondary
	if warn {
		col = e.Theme.NeedsYou
	}
	ll := e.cache.Get(s, left, e.UIFont)
	c.Glyphs(ll, 0, len(left), port.Point{X: pad, Y: base}, col)

	e.stats.frame(f.Now, build, f.PrevSubmit, e.cache.Misses)
	right := e.stats.String()
	if e.pixelMode {
		right = "F3 anchoring OFF · " + right
	}
	rl := s.ShapeLine(right, []port.FontRun{{Len: len(right), Font: e.UIFont}})
	if x := W - pad - rl.Width; x >= pad+ll.Width+2*pad && !e.NoStats { // only if it fits beside the left part
		volatileGlyphs(c, rl, port.Point{X: e.snapPx(x), Y: base}, e.Theme.Tertiary)
	}
	c.Pop()
}

// volatileGlyphs paints text that changes every frame (the frame stats)
// with one Glyphs call per digit and one per run of other characters. A
// backend may cache a glyph run's outline by its glyphs (Gio keeps 1,000):
// drawn whole, each frame's new numbers were a new run, which filled that
// cache with paths never used again (about 45 MB) and evicted the text's.
// Cut this way the runs repeat: ten digits and the fixed words between.
func volatileGlyphs(c port.Canvas, l *port.ShapedLine, at port.Point, col port.Color) {
	t := l.Text
	for i := 0; i < len(t); {
		j := i + 1
		if !isDigit(t[i]) {
			for j < len(t) && !isDigit(t[j]) {
				j++
			}
		}
		c.Glyphs(l, i, j, at, col)
		i = j
	}
}

func isDigit(b byte) bool { return b >= '0' && b <= '9' }

// touched marks a caret change: restart the blink, reveal the main caret
// keeping margin px of context, redraw.
func (e *Editor) touched(h port.Host, margin float32) {
	e.needReveal, e.revealMargin, e.revealBelow, e.revealJump, e.revealClick = true, margin, 0, false, false
	e.revealOn = false // the caret moved: it is shown, not an offset asked while it stayed (RevealOffset)
	e.restartBlink()
	h.Invalidate()
}

// restartBlink starts the caret's blink again at the next frame, on the
// frame's clock: events carry no frame time, and a start on another clock
// than the one the blink is read on would set the caret's phase by the
// distance between the two (h6).
func (e *Editor) restartBlink() { e.blinkStart = time.Time{} }

func (e *Editor) keyMargin() float32 { return 3 * e.lineH }
