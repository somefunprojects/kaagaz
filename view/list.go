package view

import (
	"math"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/somefunprojects/kaagaz/internal/work"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/rope"
	"github.com/somefunprojects/kaagaz/text/selection"
	"github.com/somefunprojects/kaagaz/view/decor"
	"github.com/somefunprojects/kaagaz/view/syntax"
	"github.com/somefunprojects/kaagaz/view/syntax/goscan"
)

// List is the view of a composite source: an ordered list of header rows
// and excerpts of documents, in one scrolling column (note 12, Revision
// R5). It is a port.Client like Editor.
//
// Text is painted by the text view and by nothing else: every materialised
// TextWindow item has a windowed, embedded Editor on the item's document,
// and the List only says where on the canvas it paints and which of its
// rows is first. What the List owns is what there must be one of in a pane:
// the scroll position, the focus, the input-method client, the header rows
// and their pointer targets.
//
// The scroll position is content, as in Editor: "this item, this far into
// it". For a text item the far-into is the item's own editor's anchor row,
// which moves with the text; so no edit above the first visible row, in
// this item or any other, moves a pixel of it.
type List struct {
	Src   DisplaySource
	Font  port.FontSpec
	Style ListStyle
	// Theme is what the list and its editors paint with, and Style the
	// list's own tokens made of it. Read them; change them with SetTheme.
	Theme    Theme
	TabWidth int
	Wrap     bool
	// TabMarks is every item's editor's (Editor.TabMarks, tabs.go).
	TabMarks *bool
	// KeepCaret: while the list has the keys it has a caret. After a frame
	// with none (just opened, or its item went), the first text item in
	// view takes it, an editable one if any: having the keys and having a
	// caret are one decision, and a key never lands in no item.
	KeepCaret bool
	// Syntax, Decor and Marks are set on every item's editor; Decor and
	// Marks are asked per item for that item's hooks. Marks and Boxes are
	// told which item asks: two items may show the same line of one file,
	// and a mark or a box of that line belongs in one of them.
	Syntax *syntax.Service
	Decor  func(it *TextItem) func(snap *buffer.Snapshot, from, to int) []decor.Span
	Marks  func(id ItemID, it *TextItem) func(snap *buffer.Snapshot, from, to int) []decor.Mark
	// LaneKey is Editor.LaneKey for the list's scrollbar: what its items'
	// Decor and Marks depend on besides the texts. Unset, the ticks are
	// asked again only when the source's snapshot or a text changes.
	LaneKey func() any
	// Boxes is asked per item for that item's boxes (Editor.Boxes).
	Boxes func(id ItemID, it *TextItem) func(snap *buffer.Snapshot, width float32) []Box
	// Tables: a Markdown item's tables that the item shows whole and
	// marks in no part show as a read-only box under their source, as in
	// Prose (mdtable.go, reviewTableOK). The review's list sets it.
	Tables bool
	// Keys makes the input layer of an item's editor; nil is the editor's
	// default keymap.
	Keys func() InputLayer
	// OnAction is told of a press on a header cell that has an Action.
	OnAction func(h port.Host, id ItemID, action string)
	// OnPathClick, if set, is told of a plain primary single-click on a file
	// header's path (CellDir or CellPath with an Action); pinned is true when
	// the press landed on a pinned header copy (listpin.go). A double-click on
	// the path does not fire a second time.
	OnPathClick func(h port.Host, id ItemID, pinned bool)
	// OnPlaceDouble, if set, is told of a plain primary double-click on an
	// item heading's name (CellPlace on HeadItem), real or pinned.
	OnPlaceDouble func(h port.Host, id ItemID) bool
	// OnLineNumDouble, if set, is told of a plain primary double-click on a
	// text item's line number (Editor.LineNumAt): the 0-based buffer line.
	OnLineNumDouble func(h port.Host, id ItemID, ed *Editor, line int) bool
	// OnGutter is told of a press in a text item's gutter: the buffer line
	// and the gutter mark there, if any. If it reports true the press is
	// not passed on to the text.
	OnGutter func(h port.Host, id ItemID, ed *Editor, line int, mark string) bool
	// OnBlock is told of a press on a row of a text item's row block (a
	// removed line): the block's Key, the row, the gutter mark pressed
	// there if any, and the modifiers. If it reports true the press is not
	// passed on.
	OnBlock func(h port.Host, id ItemID, ed *Editor, key uint64, row int, mark string, mods port.Mods) bool
	// OnBox is told of a press on a box (Box) of a text item, at p in the
	// item's editor's coordinates. If it reports true the press is not
	// passed on (a box takes no caret of the item's).
	OnBox func(h port.Host, id ItemID, p port.Point) bool
	// OnNote is told of a press on a row of a text item's Note block (a
	// note such as "last change at line N · Open") with the block's Key. If
	// it reports true the press is not passed on.
	OnNote func(h port.Host, id ItemID, key uint64) bool
	// OnHover is told which gutter mark the pointer is on ("" for none).
	OnHover func(mark string)
	// OnComment, if set, is asked per text item for that item's comment
	// handler: the item's editor then has the comment button in its gutter
	// (R47.7, commentbutton.go), as a file's tab does. A nil handler gives
	// the item none. CommentReady is set on every item's editor
	// (Editor.CommentReady).
	OnComment    func(id ItemID, it *TextItem) CommentHandler
	CommentReady func() bool
	// OnExpand, if set, is told of a press on a text item's expand control
	// (expandcontrol.go): the gutter of its first row while lines remain
	// above it (above), of its last while lines remain below (TextItem.More
	// says). The List has already asked to keep the line beside the control
	// where it is (HoldLine), so the new lines come in on the side asked
	// for. Without it, no item has the control.
	OnExpand func(h port.Host, id ItemID, above bool)
	// ViewUndo: cmd-Z and cmd-shift-Z in any item undo (redo) the person's
	// latest group among all the documents the List shows, in the order
	// they were made, through that document's own history (R51, R52, R110,
	// viewundo.go); off, among the item's file's only.
	ViewUndo bool
	// EnterFile, if set, is asked to show the file of text item id whole,
	// with a way back (a multibuffer's mb.enterFile): where an undo's
	// change is in no item, it reports whether it did.
	EnterFile func(h port.Host, id ItemID) bool
	// Unfold, if set, is asked to open the fold of text item id (a mark
	// that folded it: the review's), where an undo's change is in that
	// item and no other shows it; it reports whether it did.
	Unfold func(h port.Host, id ItemID) bool
	// OnHeadDouble is told of a double press on a header row outside its
	// cells. If it reports true the press is not passed on.
	OnHeadDouble func(h port.Host, id ItemID) bool
	// OnHeadPress is told of a press (a click or a tap) on a header row
	// outside its action cells, after OnHeadDouble. If it reports true the
	// press is not passed on.
	OnHeadPress func(h port.Host, id ItemID) bool
	// OnFocus, if set, is told that the caret moves to another item, or to
	// none (Unfocus), by any way.
	OnFocus func()
	// OffText: the last press was on none of the items' code, and no press,
	// key or jump has put the caret since. The pane sets it at every press
	// in it, the list clears it; a command at the caret asks it (R80.1).
	OffText bool
	Refused bool // while OffText, nothing is typed there: a key was refused, or the pane holds edits
	// Say, if set, is told a quiet note for the pane's strip: an edit or a
	// command of the item with the keys was refused and why (an embedded
	// editor has no status line), or the caret moved because its line is no
	// longer shown (keepFocusShown). A typed key is never refused silently.
	Say func(note string)

	snap SourceSnapshot
	// index is each item's place in snap, by ID, unless snap keeps its own
	// (indexed: Indexed); order is snap's IDs with index, to find a
	// neighbour of one that left; taken says snap is taken in
	index   map[ItemID]int
	order   []ItemID
	indexed Indexed
	taken   bool

	eds     map[ItemID]*listEd
	frameNo uint64
	made    int // editors made (EditorsMade)

	anchorID ItemID
	anchorDy Units // into a header item, or into a text item not laid out yet
	pending  Units // scroll asked for by events since the last frame
	toTop    ItemID
	toTopDy  Units
	hasTop   bool
	// revealID, revealOff: the byte whose row the next frame brings into
	// view (RevealOffset), while revealOn
	revealID  ItemID
	revealOff int
	revealOn  bool

	focusID     ItemID
	focused     bool
	capture     ItemID
	pathClickID ItemID // header ID whose path fired on click 1: suppress Clicks>1 on that same header so a double-click never opens twice
	hover       string
	// where the pointer was last heard of in this view, and whether it is
	// still here (PointerGone)
	ptr   port.Point
	ptrIn bool
	// ptrEd is the item whose editor was last told where the pointer is
	// (its comment button follows it), until it is told it left
	ptrEd ItemID
	// mouse: a mouse is over the List, a move or a wheel heard since it
	// came in (never on a touch screen, which sends neither): each frame
	// tells the text item under it where it is (rehover), wherever it
	// came in. ptr and ptrIn alone cannot say it: a finger's press sets
	// them too
	mouse bool
	// hold is the row to keep where it is in the frame after the source
	// changed (holdRow); holdMade, the editors applying it made
	// (dropHoldMade)
	hold     *listHold
	holdMade []ItemID
	// rewin: the items' windows are to be asked again at the next frame
	// (Rewindow); boxShow: a box to bring into view there (RevealBox)
	rewin   bool
	boxShow struct {
		id  ItemID
		key string
	}
	blockShow struct {
		id  ItemID
		key uint64
		row int
	}
	// drag autoscroll (edgeTick): where the pointer of the drag in progress
	// is, the frame time of the last tick, and whether a wheel moved the
	// view under it
	dragPos  port.Point
	edgeLast time.Time
	edgeRedo bool
	lane     listLane    // the scrollbar (listlane.go)
	heights  heightIndex // the items' heights as prefix sums (heights.go)
	ime      *IMEGate    // the input method's client, when the List is the window's (TextInput)

	shaper port.Shaper
	scale  float32
	size   port.Point
	lineH  float32
	cache  *ShapeCache
	wake   func()

	vis  []visItem
	hits []headHit
	// pin, cardPin: the headers the last frame painted pinned, a group's
	// and a card's under it (listpin.go)
	pin, cardPin listPin
	// heads: how each header row is laid out at the view's width (layHead)
	heads map[ItemID]*headLay
	// pend: a selection to install in an item once it has an editor
	// (Restore, Carry)
	pend *pendSel
	// slot: the window's one post-undo highlight owner (UndoSlot), its
	// items' editors' too
	slot *UndoSlot
}

type listEd struct {
	ed   *Editor
	used uint64 // List.frameNo when last painted or asked
	// wrap: how far measureWraps has laid out the editor's window, at
	// the text, width and window in key (listwrap.go)
	wrap wrapWalk
	// boxFrame, boxRev: the frame and text its boxes were last synced for
	// (List.boxesNow)
	boxFrame uint64
	boxRev   buffer.Rev
}

// visItem is where an item was painted in the last frame.
type visItem struct {
	id     ItemID
	idx    int
	top    float32 // screen y of the item's top (may be above the view)
	h      float32
	vt, vh float32 // the part of a text item its editor painted: top and height
	text   bool
	rows   int // a header: the rows it was painted on
	cut    bool
}

type headHit struct {
	r      port.Rect
	id     ItemID
	action string
	role   CellRole
	box    bool // a head's box (CellMark): over the scrollbar's place, the box's (InLane)
	pinned bool // painted on a pinned header copy (listpin.go)
}

// maxListEditors bounds the editors kept for items out of view.
const maxListEditors = 64

// NewList returns a view of src.
func NewList(src DisplaySource, font port.FontSpec) *List {
	th := DefaultTheme(true)
	th.Code = font
	th = th.Resolve() // the lengths at the face's size
	return &List{
		Src: src, Font: font, Style: th.ListStyle(), Theme: th, TabWidth: 4,
		eds: map[ItemID]*listEd{}, cache: NewShapeCache(), slot: &UndoSlot{},
	}
}

// SetTheme makes t (resolved here) what the list paints with from its next
// frame on: its own tokens (Theme.ListStyle), and the colours, faces and
// rows of the editors of its items.
func (l *List) SetTheme(t Theme) {
	t = t.Resolve()
	if l.hold == nil && l.snap != nil && (t.Code.Size != l.Font.Size || t.UI(StepUI, 400).Size != l.Theme.UI(StepUI, 400).Size) {
		l.hold = l.holdRow() // the reader's row stays, the caret's when it is in view
		if c := l.caretRow(); c != nil && c.y >= 0 && c.y < l.size.Y {
			l.hold = c
		} else if le := l.eds[l.anchorID]; le != nil {
			if _, row, _ := le.ed.anchorRow(); row > 0 {
				l.hold = &listHold{} // inside a wrapped line: no row is held, the anchor keeps its byte (also over a rebuild's take)
				if l.pinRowHold() {
					l.hold = &listHold{id: l.anchorID, lift: true} // the anchor's byte was under the pins: the row at their foot keeps its place
				}
			}
		}
		if l.hold != nil {
			l.hold.fit = true
		}
	}
	if t.Code != l.Theme.Code || t.Interface != l.Theme.Interface || t.Space != l.Theme.Space {
		l.heights.snap = nil // heads are measured in the faces: every height again (syncHeights)
	}
	l.Theme, l.Style, l.Font = t, t.ListStyle(), t.Code
	l.cache, l.heads = NewShapeCache(), nil // heads are laid out in the faces
	for _, le := range l.eds {
		le.ed.setTheme(t, l.Font)
		le.ed.reshape()
		le.ed.cache = l.cache
		le.ed.Blocks = l.Style.Blocks
	}
}

// SetWake implements port.Wakeable.
func (l *List) SetWake(fn func()) {
	l.wake = fn
	for _, le := range l.eds {
		le.ed.SetWake(fn)
	}
}

// Close closes the item editors.
func (l *List) Close() {
	for id, le := range l.eds {
		le.ed.Close()
		delete(l.eds, id)
	}
}

// TextInput is the input method's client when the List is a window's
// whole client: a gate (imegate.go) whose editor is the focused item's. A
// workspace that hosts the List has its own gate and names the same editor.
func (l *List) TextInput() port.TextInputClient {
	if l.ime == nil {
		l.ime = NewIMEGate(func() (*Editor, *List) { return l.focusEd(), l })
	}
	return l.ime
}

// ---------------------------------------------------------------- items and their editors

// take reads the source. It is cheap when nothing changed.
func (l *List) take() {
	s := l.Src.Snapshot()
	if s == l.snap && l.taken {
		return
	}
	oldSnap, oldOrder := l.snap, l.order
	if l.snap != nil && l.hold == nil {
		// the source changed under the reader: the row he is at stays
		// where it is (before the editors of the old items are let go):
		// the caret's line if the last frame painted it in view, else the
		// reader's row. A row a pane asked to hold since the last frame
		// (Hold, HoldCaret, HoldItem) is that row.
		l.hold = l.changeHold(s)
	}
	l.snap, l.taken = s, true
	n := s.Len()
	l.index, l.order, l.indexed = nil, nil, nil
	if ix, ok := s.(Indexed); ok {
		l.indexed = ix // its own index: nothing read here (R102)
	} else {
		l.index = make(map[ItemID]int, n)
		l.order = make([]ItemID, n)
		shape := s.Item
		if sh, ok := s.(Shaped); ok {
			shape = sh.Shape // the IDs only: not the work Item does for the screen
		}
		work.Add(work.Items, n)
		for i := 0; i < n; i++ {
			id := shape(i).ID
			l.index[id], l.order[i] = i, id
		}
	}
	// the anchor item left: the nearest later item of the old order that
	// still exists, else the nearest earlier, else the top
	if _, ok := l.at(l.anchorID); !ok {
		l.anchorID, l.anchorDy = l.neighbour(oldSnap, oldOrder, l.anchorID), 0
	}
	if _, ok := l.at(l.focusID); !ok {
		l.focusID = 0
	}
	for id, le := range l.eds {
		i, ok := l.at(id)
		if ok {
			if it := s.Item(i); it.Kind == TextWindow && !it.Folded && it.Text != nil && it.Text.Doc == le.ed.Doc {
				// the same item over the same document: its editor stays,
				// with its caret and any composition; only the bounds may
				// be other ones
				l.hook(le.ed, id, it.Text)
				le.ed.syncWindow(false, 0)
				continue
			}
		}
		l.endComposition(le.ed, "its excerpt is gone")
		le.ed.Close()
		delete(l.eds, id)
		l.heightChanged(id)
	}
}

// neighbour is the item of the new snapshot nearest to gone in the old one
// (old, or its IDs in order: oldOrder): the next that is still there, else
// the one before, else the first. From gone's place outwards: an old
// snapshot that keeps its own index finds gone without a pass.
func (l *List) neighbour(old SourceSnapshot, oldOrder []ItemID, gone ItemID) ItemID {
	idOf := func(i int) ItemID { return oldOrder[i] }
	n := len(oldOrder)
	at := -1
	if ix, ok := old.(Indexed); ok && oldOrder == nil {
		shape := old.Item
		if sh, ok := old.(Shaped); ok {
			shape = sh.Shape
		}
		idOf, n = func(i int) ItemID { return shape(i).ID }, old.Len()
		if i, ok := ix.Index(gone); ok {
			at = i
		}
	} else {
		for i, id := range oldOrder {
			if id == gone {
				at = i
				break
			}
		}
	}
	if at >= 0 {
		for i := at; i < n; i++ {
			if id := idOf(i); l.has(id) {
				return id
			}
		}
		for i := at - 1; i >= 0; i-- {
			if id := idOf(i); l.has(id) {
				return id
			}
		}
	}
	if l.snap.Len() > 0 {
		if l.indexed != nil {
			if sh, ok := l.snap.(Shaped); ok {
				return sh.Shape(0).ID
			}
			return l.snap.Item(0).ID
		}
		return l.order[0]
	}
	return 0
}

// Indexed is a SourceSnapshot that knows each item's place by its ID (made
// with it, as a review's composite is built in slices): the list asks it
// and makes no index of its own, which would read every item of a new
// snapshot in the frame that takes it in (R102).
type Indexed interface {
	Index(id ItemID) (int, bool)
}

// at is item id's place in the snapshot taken in.
func (l *List) at(id ItemID) (int, bool) {
	if l.indexed != nil {
		return l.indexed.Index(id)
	}
	i, ok := l.index[id]
	return i, ok
}

// place is at's place alone (0 for an id not there).
func (l *List) place(id ItemID) int {
	i, _ := l.at(id)
	return i
}

// has reports whether item id is in the snapshot taken in.
func (l *List) has(id ItemID) bool {
	_, ok := l.at(id)
	return ok
}

// editor returns the editor of text item it, making it if need be. It
// returns nil before the first frame.
func (l *List) editor(it Item) *Editor {
	if it.Kind != TextWindow || it.Folded || it.Text == nil || l.shaper == nil {
		return nil
	}
	if it.Text.Doc == nil && it.Text.EnsureDoc != nil {
		it.Text.Doc = it.Text.EnsureDoc()
	}
	if it.Text.Doc == nil {
		return nil
	}
	if le := l.eds[it.ID]; le != nil {
		le.used = l.frameNo
		return le.ed
	}
	ed := NewEditor(it.Text.Doc, l.Font)
	ed.NoStatus, ed.embedded, ed.noMarker = true, true, true
	ed.slot = l.slot // one pending undo for the List and its items (UndoSlot)
	ed.caretPut, ed.refused = func() { l.OffText = false }, func() bool { return l.OffText && l.Refused }
	ed.setTheme(l.Theme, l.Font)
	ed.cache = l.cache // after setTheme, which gives an embedded editor a cache of its own: the List's, whose frames it ends
	ed.TabWidth, ed.Wrap, ed.WrapIndent = l.TabWidth, l.Wrap, 4
	ed.TabMarks = l.TabMarks
	ed.Syntax, ed.Markdown = l.Syntax, true
	ed.Blocks = l.Style.Blocks
	if l.Keys != nil {
		ed.Input = l.Keys()
	}
	l.hook(ed, it.ID, it.Text)
	if l.wake != nil {
		ed.SetWake(l.wake)
	}
	// metrics before the first frame, so that its height can be asked
	ed.shaper, ed.scale, ed.size = l.shaper, l.scale, port.Point{X: l.size.X, Y: l.size.Y}
	ed.ensureMetrics(l.shaper)
	ed.syncWindow(false, 0)
	ed.syncWrap(l.size.X)
	s0, _ := ed.bounds()
	ed.setSel(0, selection.Caret(s0))
	ed.placeAnchor(s0, 0)
	l.eds[it.ID] = &listEd{ed: ed, used: l.frameNo}
	l.made++
	return ed
}

// EditorsMade counts the item editors the List has made since it was
// made, and EditorsLive those it keeps now: the work of laying items out,
// which a budget test counts (a clock would measure the machine).
func (l *List) EditorsMade() int { return l.made }

// EditorsLive is the number of item editors kept now.
func (l *List) EditorsLive() int { return len(l.eds) }

// Visible returns the items the last frame painted, in order, but those
// wholly under a pinned header (listpin.go): what the reader sees.
func (l *List) Visible() []ItemID {
	out := make([]ItemID, 0, len(l.vis))
	top := l.pinBottom()
	for _, v := range l.vis {
		if v.top+v.h > top || v.h <= 0 {
			out = append(out, v.id)
		}
	}
	return out
}

// hook sets on an item's editor what the item and the pane add to it.
func (l *List) hook(ed *Editor, id ItemID, it *TextItem) {
	ed.Window, ed.OwnEdit, ed.Locked, ed.UndoRefused = it.Window, it.OwnEdit, it.Locked, it.UndoRefused
	ed.viewUndo = func(redo bool) bool { return l.undo(ed, redo) }
	if it.Main {
		ed.viewUndo = nil // its file's, as the main editor's (R52(1))
	}
	var pane func(snap *buffer.Snapshot, from, to int) []decor.Span
	if l.Decor != nil {
		pane = l.Decor(it)
	}
	own := it.Decor
	switch {
	case own != nil && pane != nil:
		ed.Decor = func(snap *buffer.Snapshot, from, to int) []decor.Span {
			return append(own(snap, from, to), pane(snap, from, to)...)
		}
	case own != nil:
		ed.Decor = own
	default:
		ed.Decor = pane
	}
	ed.Marks = nil
	if l.Marks != nil {
		ed.Marks = l.Marks(id, it)
	}
	ed.Boxes = nil
	if l.Boxes != nil {
		ed.Boxes = l.Boxes(id, it)
	}
	ed.OnComment, ed.CommentReady = nil, l.CommentReady
	if l.OnComment != nil {
		ed.OnComment = l.OnComment(id, it)
	}
	ed.More = nil
	if l.OnExpand != nil {
		ed.More = it.More
	}
	ed.grid.review, ed.grid.hold = l.Tables, it.Loading
}

// evict closes editors not used lately, beyond the cap.
func (l *List) evict() {
	for len(l.eds) > maxListEditors {
		var worst ItemID
		at := l.frameNo
		for id, le := range l.eds {
			if id != l.focusID && id != l.anchorID && le.used < at {
				worst, at = id, le.used
			}
		}
		if at == l.frameNo {
			return
		}
		l.endComposition(l.eds[worst].ed, "its excerpt is no longer kept")
		l.eds[worst].ed.Close()
		delete(l.eds, worst)
		l.heightChanged(worst)
	}
}

// height is the height of item it in Units. A text item is laid out if it
// has an editor, and estimated if not.
func (l *List) height(it Item) Units {
	if it.Folded {
		return 0
	}
	switch it.Kind {
	case Header:
		if it.Head == nil {
			return 0
		}
		gap, h := l.Style.headSize(it.Head.Kind)
		rows := 1
		if l.snap != nil && l.snap.Len() <= 200 {
			rows = l.layHead(it).rows
		} else if hl := l.heads[it.ID]; hl != nil && hl.W == l.size.X && hl.sig == HeadSig(it.Head) {
			rows = hl.rows
		}
		return ToUnits(float64(gap + Px(rows)*h))
	case TextWindow:
		if le := l.eds[it.ID]; le != nil {
			return max(1, l.boxesNow(le).embedHeight())
		}
		return ToUnits(float64(max(1, it.EstLines)) * float64(l.lineH))
	}
	return 0
}

func (l *List) item(id ItemID) (Item, int, bool) {
	i, ok := l.at(id)
	if !ok {
		return Item{}, 0, false
	}
	return l.snap.Item(i), i, true
}

// ---------------------------------------------------------------- scrolling

// inner is how far the anchor item is scrolled into.
func (l *List) inner(it Item) Units {
	if le := l.eds[it.ID]; le != nil && it.Kind == TextWindow {
		return l.boxesNow(le).innerY()
	}
	return max(0, min(l.anchorDy, l.height(it)-1))
}

// scrollTo puts the point dy Units into item idx at the top of the view,
// walking over items as needed: dy may be negative or beyond the item.
//
// Items within two screens of where the walk starts are laid out on the
// way (exact: a wheel or a reveal lands where it is aimed); items further
// away are crossed on their heights as they are, estimated if they have
// no editor, and get none (note 06 plan §2: a jump across 500 excerpts
// makes the editors of the view, not of every item it crosses).
func (l *List) scrollTo(idx int, dy Units) {
	n := l.snap.Len()
	if n == 0 {
		return
	}
	idx = max(0, min(idx, n-1))
	near := 2 * ToUnits(float64(l.size.Y))
	// from: where the view's top is in idx now (the anchor's place, if idx
	// is the anchor); went: how far the item being crossed is from there
	var from Units
	ai, ok := l.at(l.anchorID)
	if ok && ai == idx {
		from = l.inner(l.snap.Item(idx))
	}
	went, up := from, false
	for dy < 0 && idx > 0 {
		idx--
		it := l.snap.Item(idx)
		if went <= near {
			if it.Kind == Header && it.Head != nil {
				l.layHead(it)
			} else {
				l.boxed(it) // exact, where it can be: the reader is about to see it
			}
		}
		h := l.height(it)
		dy += h
		went += h
		up = true
	}
	went = -from
	if up {
		went = -dy
	}
	for idx < n-1 {
		it := l.snap.Item(idx)
		if went <= near {
			if it.Kind == Header && it.Head != nil {
				l.layHead(it)
			} else {
				l.boxed(it)
			}
		}
		h := l.height(it)
		went += h
		if dy < h {
			break
		}
		dy -= h
		idx++
	}
	it := l.snap.Item(idx)
	if it.Kind == Header && it.Head != nil {
		l.layHead(it)
	}
	ed := l.boxed(it)
	dy = max(0, min(dy, l.height(it)-1))
	l.anchorID, l.anchorDy = it.ID, dy
	if ed != nil {
		ed.setInner(dy)
		// a step down the item's editor cannot take at all, standing within
		// a row of the item's end (a clamp of its own there; deeper in, a
		// stall is float32's, not an end): on into the next item, never
		// undone at every step (the scroll lock of 2026-12-11). Read back,
		// not probed: nothing off the screen is laid out.
		if ok && idx == ai && idx < n-1 && dy > from && ed.innerY() <= from && l.height(it)-from <= ed.rowU() {
			l.scrollTo(idx+1, 0)
		}
	}
}

// reveal scrolls as little as brings the focused editor's caret row into
// view, with margin.
func (l *List) reveal(ed *Editor, idx int, margin Units) {
	ct, cb := ed.caretSpan()
	l.revealSpan(idx, ct, min(cb, ct+ToUnits(float64(l.size.Y))), margin)
}

// revealSpan scrolls as little as brings the span ct..cb of item idx (Units
// from the item's top) into view, with margin: into the view below a pin
// that may cover it there (pinRes).
func (l *List) revealSpan(idx int, ct, cb, margin Units) {
	ai, ok := l.at(l.anchorID)
	if !ok {
		return
	}
	res := l.pinRes(idx)
	ct, cb = ct-res, cb-res // as if the view began below the pin
	H := ToUnits(float64(l.size.Y)) - res
	margin = min(margin, max(0, (H-(cb-ct))/2)) // a short view: the span first, the margin what is left
	// the caret's distance below the view's top
	var d Units
	switch {
	case idx == ai:
		d = -l.inner(l.snap.Item(ai))
	case idx > ai:
		a := l.snap.Item(ai)
		if a.Kind == Header && !a.Folded && a.Head != nil {
			l.layHead(a)
		}
		d = l.height(a) - l.inner(a)
		for i := ai + 1; i < idx && d+cb+margin <= H; i++ {
			it := l.snap.Item(i)
			if it.Kind == Header && !it.Folded && it.Head != nil {
				l.layHead(it)
			}
			d += l.height(it)
		}
	default:
		l.scrollTo(idx, ct-margin)
		return
	}
	switch {
	case d+ct-margin < 0:
		l.scrollTo(idx, ct-margin)
	case d+cb+margin > H:
		l.scrollTo(idx, cb+margin-H)
	}
}

// jumpSpan scrolls by the jump rule (JumpScroll) to the span ct..cb of
// item idx (Units from the item's top): wholly in view, nothing scrolls;
// otherwise its middle at the view's middle (its top at the top when it is
// taller), the List's own end clamping as for any scroll. The view is the
// one below a pin that may cover the span there (pinRes).
func (l *List) jumpSpan(idx int, ct, cb Units) {
	ai, ok := l.at(l.anchorID)
	if !ok {
		return
	}
	res := l.pinRes(idx)
	ct, cb = ct-res, cb-res // as if the view began below the pin
	H := ToUnits(float64(l.size.Y)) - res
	if idx >= ai {
		d := -l.inner(l.snap.Item(ai)) // the item's top below the view's top
		for i := ai; i < idx && d+ct <= H; i++ {
			it := l.snap.Item(i)
			if it.Kind == Header && !it.Folded && it.Head != nil {
				l.layHead(it)
			}
			d += l.height(it)
		}
		if d+ct >= 0 && d+cb <= H {
			return
		}
	}
	l.scrollTo(idx, JumpTop(H, ct, cb))
}

// RevealOffset asks the next frame to bring the row of byte off of text
// item id's document into view by the jump rule (List.jumpSpan); no caret
// moves and no item takes the caret (find's current match). A press, or
// the focused item's caret moving, before the frame takes it back.
func (l *List) RevealOffset(id ItemID, off int) {
	l.revealID, l.revealOff, l.revealOn = id, off, true
}

// ScrollToItem brings item id to the top of the view at the next frame:
// below the pinned header that heads it, if one does (pinRes).
func (l *List) ScrollToItem(id ItemID) { l.ScrollToItemAt(id, 0) }

// ScrollToItemAt brings the place dy below the top of item id to the top of
// the view at the next frame (below a pin, as ScrollToItem).
func (l *List) ScrollToItemAt(id ItemID, dy Units) {
	l.toTop, l.toTopDy, l.hasTop = id, max(0, dy), true
	l.slot.Cancel() // a host's jump, on the person's behalf: a pending undo is off
}

// ---------------------------------------------------------------- keeping the reader's row

// listHold names a row by content and says where it was on the screen. When
// the source hands the List another snapshot (a review loaded again while
// the reader is in it), the frame after scrolls so that this row is where
// it was: the row under the pointer, the one he is pointing at; or, with
// the pointer elsewhere, the first row wholly in view. The anchor alone
// (the row cut by the top edge) does not do that: rows that come to be
// between it and the row being read (a removed line now shown above it)
// would push the row down.
type listHold struct {
	id   ItemID
	y    float32 // the top of the row, in the view, as last painted
	fit  bool    // a new size: if that is out of the view now, its nearest edge
	text bool    // a line of a text item: at is its start, in buf
	buf  *buffer.Buffer
	at   buffer.Stamped
	lift bool // the anchor's byte is the row at the pins' foot (pinRowHold): the view goes up by the pins over it
}

// rehover tells ed, the editor of text item id about to paint at vt (vh
// tall, in the List), where a still pointer is now, as a move there
// would (pointer, PointerMove): a scroll or a change above moves the text
// under the pointer, and the comment button goes with the line under it,
// never stays on the line that was. It reports whether the pointer is
// over ed's text: not over the part a pin covers (Editor.cover). The frame
// is being painted: no host to wake.
func (l *List) rehover(id ItemID, ed *Editor, vt, vh float32) bool {
	if l.ptr.Y < vt+max(0, ed.cover) || l.ptr.Y >= vt+vh || ed.noLines() {
		if l.ptrEd == id {
			ed.PointerGone(noHost{})
			l.ptrEd = 0
		}
		return false
	}
	l.hoverItem(noHost{}, id, port.PointerEvent{Kind: port.PointerMove, Pos: port.Point{X: l.ptr.X, Y: l.ptr.Y - vt}})
	return true
}

// PointerGone tells the List that the pointer left it: the comment
// button of the line it was over goes.
func (l *List) PointerGone(h port.Host) {
	l.ptrIn = false
	if l.lane.grip.setNear(false) {
		h.Invalidate()
	}
	l.mouse = false
	l.hoverItem(h, 0, port.PointerEvent{})
}

// hoverItem tells the editor of item id where the pointer is (ev, in that
// editor's coordinates), and the one told before, if another, that the
// pointer left it. id 0 is none.
func (l *List) hoverItem(h port.Host, id ItemID, ev port.PointerEvent) {
	if l.ptrEd != id {
		if le := l.eds[l.ptrEd]; le != nil {
			le.ed.PointerGone(listHost{h})
		}
		l.ptrEd = id
	}
	if le := l.eds[id]; le != nil && id != 0 {
		le.ed.Event(listHost{h}, ev)
	}
}

// holdRow picks the row to keep, from what the last frame painted.
// Hold has the next frame keep the reader's row (the one under the
// pointer, else the first wholly in view) where the last frame painted it.
// A pane calls it before it opens or closes a comment box that may be in
// another item than the one pointed at (R33: opening a box never moves the
// line under the pointer).
func (l *List) Hold() {
	if l.hold == nil && l.snap != nil {
		l.hold = l.holdRow()
	}
}

func (l *List) holdRow() *listHold { return l.holdRowSkip(false) }

func (l *List) holdRowSkip(skipPin bool) *listHold {
	top := l.pinBottom() // the rows under the pin are not read
	if l.ptrIn && l.ptr.Y >= top && l.ptr.Y < l.size.Y {
		if v := l.visAt(l.ptr); v != nil {
			if hd := l.rowOf(v, l.ptr.Y, false); hd != nil {
				return hd
			}
		}
	}
	var pn Pinning
	if skipPin {
		pn, _ = l.snap.(Pinning)
	}
	for i := range l.vis {
		v := &l.vis[i]
		if v.top+v.h <= top || v.top >= l.size.Y {
			continue
		}
		hd := l.rowOf(v, max(v.top, top), true)
		if hd == nil {
			continue
		}
		if pn != nil && !v.text && l.pinHeaderSkipped(pn, i, top) {
			continue
		}
		return hd
	}
	return nil
}

// rowOf is the row of item v at view y: a header row, or the line of a
// text item whose rows hold y. With whole, a row cut above y (the top
// edge, or the pin's foot) is not taken: the next line is, if the item has
// one.
func (l *List) rowOf(v *visItem, y float32, whole bool) *listHold {
	hd, _ := l.rowOfSpan(v, y, whole)
	return hd
}

func (l *List) rowOfSpan(v *visItem, y float32, whole bool) (*listHold, float32) {
	le := l.eds[v.id]
	if !v.text || le == nil {
		if whole && v.top < y {
			return nil, 0
		}
		bot := v.top + v.h
		if vi, ok := l.at(v.id); ok {
			it := l.snap.Item(vi)
			if it.Kind == Header && it.Head != nil {
				gap, h := l.Style.headSize(it.Head.Kind)
				bot = v.top + float32(gap) + float32(h)
			} else if l.lineH > 0 {
				bot = v.top + l.lineH
			}
		}
		return &listHold{id: v.id, y: v.top}, bot
	}
	ed := le.ed
	if ed.snap == nil || ed.tree.Err() != nil {
		return nil, 0
	}
	hs := ed.heights()
	n := hs.Count()
	if n == 0 {
		return nil, 0
	}
	first, last := 0, n-1
	if ed.windowed() {
		first, last = min(ed.win.First, n-1), min(ed.win.Last, n-1)
	}
	wt, _ := ed.winSpan()
	top := func(line int) float32 { return v.top + float32((hs.RowTop(line, 0) - wt).Px()) }
	line, _ := hs.RowAt(wt + ToUnits(float64(y-v.top)))
	line = max(first, min(line, last))
	if whole && top(line) < y {
		if line++; line > last {
			return nil, 0
		}
	}
	rowTop := top(line)
	rowBot := rowTop + float32(hs.RowHeight(line).Px())
	return &listHold{id: v.id, y: rowTop, text: true, buf: ed.Doc.Buf, at: buffer.Stamped{Rev: ed.rev, Off: ed.text.LineStart(line), Bias: rope.Right}}, rowBot
}

// CaretHolding is a SourceSnapshot whose changes are rebuilds of what the
// reader is reading (a review reloaded: its items made fresh, rows above
// the caret within its item grown or shrunk): with HoldsCaret, a change to
// it holds the caret's line, not the reader's row (changeHold). A source
// whose changes grow what is shown from a key (a multibuffer's excerpt) is
// not one: the reader's row holds and new rows come in around it.
type CaretHolding interface {
	HoldsCaret() bool
}

// changeHold is the row a change of the source to now holds when no pane
// asked for one: with a CaretHolding now, the caret's line, if the last
// frame painted it in view (the line being typed at stays put, whatever
// the rebuild did above it in its item);
// else the first row wholly in view below the pins (holdRow), adjusted via
// pinHoldFor when a held pinnable header left now or separated from its
// reader row (e.g. a ghost left behind): a caret scrolled away from does
// not pull the view back.
func (l *List) changeHold(now SourceSnapshot) *listHold {
	if ch, ok := now.(CaretHolding); ok && ch.HoldsCaret() {
		if c := l.caretRow(); c != nil && c.y >= 0 && c.y < l.size.Y {
			return c
		}
	}
	hd := l.holdRow()
	if hd != nil && !hd.text {
		return l.pinHoldFor(now, hd)
	}
	return hd
}

func itemIndex(s SourceSnapshot, id ItemID) (int, bool) {
	if s == nil {
		return 0, false
	}
	if ix, ok := s.(Indexed); ok {
		return ix.Index(id)
	}
	shape := s.Item
	if sh, ok := s.(Shaped); ok {
		shape = sh.Shape
	}
	for i := range s.Len() {
		if shape(i).ID == id {
			return i, true
		}
	}
	return 0, false
}

// HoldLine has the next frame keep the first line text item id shows (with
// last, its last line) where the last frame painted it, whatever is above
// or under the pointer: a pane calls it before it grows an excerpt from a
// control that is not one of its lines (an edge row, a head's cell), so
// the lines the reader was reading stay put and the new ones come in on
// the far side (FASTLANE 2). The line may be out of view. With item id not
// painted in the last frame, it is Hold.
func (l *List) HoldLine(id ItemID, last bool) {
	if l.hold != nil || l.snap == nil {
		return
	}
	for i := range l.vis {
		v := &l.vis[i]
		le := l.eds[v.id]
		if v.id != id || !v.text || le == nil {
			continue
		}
		ed := le.ed
		if ed.snap == nil || ed.tree.Err() != nil || ed.heights().Count() == 0 {
			break
		}
		hs := ed.heights()
		n := hs.Count()
		first, end := 0, n-1
		if ed.windowed() {
			first, end = min(ed.win.First, n-1), min(ed.win.Last, n-1)
		}
		line := first
		if last {
			line = end
		}
		wt, _ := ed.winSpan()
		y := v.top + float32((hs.RowTop(line, 0) - wt).Px())
		l.hold = &listHold{id: v.id, y: y, text: true, buf: ed.Doc.Buf, at: buffer.Stamped{Rev: ed.rev, Off: ed.text.LineStart(line), Bias: rope.Right}}
		return
	}
	l.Hold()
}

// holdOverWrites keeps the caret's line where the last frame painted it
// when the focused item's text changed since by entries its editor did not
// make (a write merged in, an agent's edit): the rows its item shows above
// the caret may change with them (a review's removed rows come from the
// file's diff, R117), and the line the reader is at stays put, as over a
// change of the source (changeHold). Only for a CaretHolding source (a
// review); a multibuffer's excerpts grow from their keys and the reader's
// row holds as before. The reader's own typing in the item is the
// editor's, synced as it is made: it holds nothing here.
func (l *List) holdOverWrites() {
	if l.hold != nil || l.snap == nil {
		return
	}
	if ch, ok := l.snap.(CaretHolding); !ok || !ch.HoldsCaret() {
		return
	}
	le := l.eds[l.focusID]
	if le == nil || le.ed.snap == nil || le.ed.Doc.Buf.Snapshot().Rev() <= le.ed.rev {
		return
	}
	if c := l.caretRow(); c != nil && c.y >= 0 && c.y < l.size.Y {
		l.hold = c
	}
}

// HoldCaret has the next frame keep the caret's line where the last frame
// painted it: a pane calls it before a key changes the lines an item shows
// (an excerpt grown, shrunk or zoomed: the line the reader is typing at
// stays put). With no caret in an item the last frame painted, it is Hold.
func (l *List) HoldCaret() {
	if l.hold != nil || l.snap == nil {
		return
	}
	if l.hold = l.caretRow(); l.hold == nil {
		l.Hold()
	}
}

// HoldFold is the hold for a change of the source that folded rows; a pane
// calls it after the change, before it moves the caret. If the caret's
// item folded and some of it was in view, its head stays where it was, or
// comes to the top if that was above the view: the rows under it move up.
// Otherwise the caret's row, if in view, else the reader's (Hold) stays,
// its head in its place if it folded.
func (l *List) HoldFold() {
	if l.snap == nil {
		return
	}
	// under is a folded row's head in the source's snapshot now (0: not
	// folded), asked of the rows the hold looks at only (the caret's, those
	// in view): a snapshot with its own index is not read whole (R102
	// follow-up); another's folded rows are listed, as before
	now := l.Src.Snapshot()
	ix, indexed := now.(Indexed)
	var all map[ItemID]ItemID
	if !indexed {
		all = map[ItemID]ItemID{}
		for i := range now.Len() {
			if it := now.Item(i); it.Folded {
				all[it.ID] = it.Card
			}
		}
	}
	var self ItemID // the caret's folded head, held as its own
	under := func(id ItemID) ItemID {
		switch {
		case id == 0:
			return 0
		case id == self:
			return id
		case !indexed:
			return all[id]
		}
		if i, ok := ix.Index(id); ok {
			if it := now.Item(i); it.Folded {
				return it.Card
			}
		}
		return 0
	}
	hd := l.holdRow()
	if c := l.caretRow(); c != nil && c.y >= 0 && c.y < l.size.Y {
		hd = c
	}
	if head := under(l.focusID); head != 0 && slices.ContainsFunc(l.vis, func(v visItem) bool { return v.id == head || under(v.id) == head }) {
		hd = &listHold{id: head}
		self = head
	}
	if hd == nil {
		return
	}
	if head := under(hd.id); head != 0 {
		hd = &listHold{id: head}
		for _, v := range l.vis {
			if v.id == head {
				hd.y = max(0, v.top)
			}
		}
	}
	l.hold = hd
}

// HoldItem has the next frame keep header row id where the last frame
// painted it, whatever the pointer is on: the caret is on it (R69a).
func (l *List) HoldItem(id ItemID) {
	for _, v := range l.vis {
		if v.id == id {
			l.hold = &listHold{id: id, y: v.top}
			return
		}
	}
}

// caretRow is the caret's line where the last frame painted its item, or
// nil if it painted none of it.
func (l *List) caretRow() *listHold {
	for i := range l.vis {
		v := &l.vis[i]
		le := l.eds[v.id]
		if v.id != l.focusID || !v.text || le == nil {
			continue
		}
		ed := le.ed
		if ed.snap == nil || ed.tree.Err() != nil || ed.heights().Count() == 0 {
			break
		}
		hs := ed.heights()
		n := hs.Count()
		line := min(ed.text.OffsetToPoint(min(ed.sel.Main().Head, ed.text.Len())).Line, n-1)
		if ed.windowed() {
			line = max(min(ed.win.First, n-1), min(line, min(ed.win.Last, n-1)))
		}
		wt, _ := ed.winSpan()
		y := v.top + float32((hs.RowTop(line, 0) - wt).Px())
		return &listHold{id: v.id, y: y, text: true, buf: ed.Doc.Buf, at: buffer.Stamped{Rev: ed.rev, Off: ed.text.LineStart(line), Bias: rope.Right}}
	}
	return nil
}

// Rewindow has every item's editor ask its item for its window again at the
// next frame: the source changed what an item shows (its counts) without
// handing over another snapshot.
func (l *List) Rewindow() { l.rewin = true }

// RevealBox brings box key of text item id into view at the next frame
// (the comment box just opened under a line: R33, what is being typed is
// in view), as little as it takes; the line above the box stays in view.
func (l *List) RevealBox(id ItemID, key string) {
	l.boxShow.id, l.boxShow.key = id, key
}

// showBox does what RevealBox asked for, once the box is laid out.
func (l *List) showBox(W float32) {
	id, key := l.boxShow.id, l.boxShow.key
	l.boxShow.id, l.boxShow.key = 0, ""
	idx, ok := l.at(id)
	if !ok {
		return
	}
	ed := l.exact(l.snap.Item(idx), W)
	if ed == nil {
		return
	}
	top, bot, line, ok := ed.boxSpan(key)
	if !ok {
		return
	}
	wt, _ := ed.winSpan()
	l.revealSpan(idx, top-wt-ed.heights().RowHeight(line), bot-wt, 0)
}

// RevealBlockRow brings 0-based row of row block key in text item id into
// view at the next frame by the jump rule.
func (l *List) RevealBlockRow(id ItemID, key uint64, row int) {
	l.blockShow.id, l.blockShow.key, l.blockShow.row = id, key, row
}

// showBlockRow does what RevealBlockRow asked for, once the block is laid out.
func (l *List) showBlockRow(W float32) {
	id, key, row := l.blockShow.id, l.blockShow.key, l.blockShow.row
	l.blockShow.id, l.blockShow.key, l.blockShow.row = 0, 0, 0
	idx, ok := l.at(id)
	if !ok {
		return
	}
	ed := l.exact(l.snap.Item(idx), W)
	if ed == nil {
		return
	}
	top, bot, ok := ed.blockRowSpan(key, row)
	if !ok {
		return
	}
	l.jumpSpan(idx, top, bot)
}

// exact lays item it out as the frame will: its editor at the head of its
// buffer, with the window and the boxes of now.
func (l *List) exact(it Item, W float32) *Editor {
	if it.Kind == Header && !it.Folded && it.Head != nil {
		l.layHead(it)
		return nil
	}
	ed := l.editor(it)
	if ed != nil {
		ed.sync()
		ed.syncWindow(false, 0)
		le := l.eds[it.ID]
		le.boxFrame = 0 // its window asked again: its boxes too
		l.boxesNow(le)
	}
	return ed
}

// boxed is item it's editor (editor, made if need be) with its boxes of
// this frame (boxesNow).
func (l *List) boxed(it Item) *Editor {
	ed := l.editor(it)
	if ed != nil {
		l.boxesNow(l.eds[it.ID])
	}
	return ed
}

// boxesNow is le's editor with its boxes of this frame, its scroll anchor
// where they leave it: a box opened or closed since the last frame is part
// of the item's height and of where its rows are in this frame, not in the
// next. Every reading of an item's rows the List does goes through it
// (inner, height, the anchor, a reveal's span); it syncs once a frame and
// text.
func (l *List) boxesNow(le *listEd) *Editor {
	ed := le.ed
	ed.sync()
	if le.boxFrame == l.frameNo && le.boxRev == ed.rev || ed.Boxes == nil && !ed.grid.review {
		return ed
	}
	le.boxFrame, le.boxRev = l.frameNo, ed.rev
	g := ed.gen
	ed.syncBoxes(l.size.X)
	if ed.gen != g {
		ed.normalizeScroll() // an anchor inside a box that went rests on the row the box was under
	}
	return ed
}

// applyHold scrolls so that the held row is where it was. A row that is
// gone (its item left the source) holds nothing: the anchor's rule stands.
func (l *List) applyHold(W float32) {
	hd := l.hold
	l.hold = nil
	had := make(map[ItemID]bool, len(l.eds))
	for id := range l.eds {
		had[id] = true
	}
	defer func() { // editors made only to place the held row (exact): dropHoldMade
		for id := range l.eds {
			if !had[id] {
				l.holdMade = append(l.holdMade, id)
			}
		}
	}()
	if hd.lift {
		l.liftHold(hd)
		return
	}
	idx, ok := l.at(hd.id)
	ai, ok2 := l.at(l.anchorID)
	if !ok || !ok2 || idx-ai > 4096 || ai-idx > 4096 {
		return
	}
	var d Units // the row's distance below the view's top, as the items are now
	if ed := l.exact(l.snap.Item(idx), W); hd.text && ed != nil && ed.Doc.Buf == hd.buf {
		off, err := ed.snap.Resolve(hd.at)
		if err != nil {
			return
		}
		hs := ed.heights()
		n := hs.Count()
		if n == 0 {
			return
		}
		line := max(0, min(ed.text.OffsetToPoint(off).Line, n-1))
		if ed.windowed() {
			line = max(ed.win.First, min(line, ed.win.Last))
		}
		wt, _ := ed.winSpan()
		d = hs.RowTop(line, 0) - wt
	}
	a := l.snap.Item(ai)
	l.exact(a, W)
	in := l.inner(a)
	d -= in
	for i := min(ai, idx); i < max(ai, idx); i++ {
		it := l.snap.Item(i)
		l.exact(it, W)
		if idx > ai {
			d += l.height(it)
		} else {
			d -= l.height(it)
		}
	}
	if hd.fit {
		hd.y = max(0, min(hd.y, l.size.Y-l.lineH))
	}
	// no row is held under the pins that head it (listpin.go): a folded
	// head that was above the view, a row under pins grown taller (a size)
	if res := l.pinRes(idx); res > 0 {
		hd.y = max(hd.y, float32(res.Px()))
	}
	if delta := d - ToUnits(float64(hd.y)); delta != 0 {
		l.scrollTo(ai, in+delta)
	}
}

// ---------------------------------------------------------------- frame

func (l *List) Frame(h port.Host, f port.FrameInfo, c port.Canvas, s port.Shaper) {
	l.frameNo++
	if f.Scale != l.scale {
		l.scale, l.cache = f.Scale, NewShapeCache()
		l.heads = nil
		l.shaper, l.size = s, f.Size
		old := l.eds
		l.eds = make(map[ItemID]*listEd, len(old))
		for id, le := range old { // shaped at the old scale: made again, the selections and any composition kept
			if it, _, ok := l.item(id); ok {
				if ed := l.editor(it); ed != nil {
					if !ed.takeComposition(le.ed) {
						l.endComposition(le.ed, "the view was made again at a new scale")
						ed.sync()
						ed.setSel(le.ed.sel.MainIndex(), le.ed.sel.Ranges()...)
					}
					l.sayIME(le.ed) // what its composition left (cancelled as it was synced)
					l.sayIME(ed)
					if id == l.focusID {
						ed.Event(listHost{h}, port.FocusEvent{Focused: l.focused})
					}
				}
			}
			l.endComposition(le.ed, "its excerpt is gone")
			le.ed.Close()
		}
	}
	l.shaper, l.size = s, f.Size
	l.lineH = l.Theme.RowHeight(l.Font)
	l.holdOverWrites()
	for _, le := range l.eds {
		le.ed.ForgetAim() // painted again below, or not on the screen (R36)
		le.ed.ForgetPainted()
		le.ed.cover = 0 // set again below for an item under the pin (listpin.go)
	}
	for _, le := range l.eds {
		if le.ed.lineH == 0 { // reshaped: its height is asked before it paints
			le.ed.sync()
			le.ed.ensureMetrics(s)
			le.ed.syncWrap(f.Size.X) // its blocks' rows with it
		}
	}
	l.settle(h)
	W, H := f.Size.X, f.Size.Y
	c.Fill(port.R(0, 0, W, H), l.Style.Bg)
	pinTop := l.pinBottom() // the last frame's: where a drag's top edge is (edgeTick)
	l.vis, l.hits, l.pin, l.cardPin = l.vis[:0], l.hits[:0], listPin{}, listPin{}
	n := l.snap.Len()
	if n == 0 {
		l.lane.settling = false // nothing to place or measure
		l.cache.EndFrame()
		return
	}
	ai, ok := l.at(l.anchorID)
	if !ok {
		ai = 0
		l.anchorID, l.anchorDy = l.snap.Item(0).ID, 0
	}
	if l.hold != nil {
		// first: anything asked for since (a reveal, a wheel) is on top of it
		l.applyHold(W)
		ai = l.place(l.anchorID)
	}
	if l.hasTop {
		if i, ok := l.at(l.toTop); ok {
			l.scrollTo(i, l.toTopDy-l.pinRes(i)) // below the pin that heads it, if one does
			l.pending = 0
		}
		l.hasTop = false
		ai = l.place(l.anchorID)
	}
	if l.boxShow.key != "" {
		l.showBox(W)
		ai = l.place(l.anchorID)
	}
	if l.laneScroll() { // the scrollbar's grip (listlane.go)
		ai = l.place(l.anchorID)
	}
	extend := l.edgeTick(h, f.Now, pinTop)
	if l.pending != 0 {
		l.scrollTo(ai, l.inner(l.snap.Item(ai))+l.pending)
		l.pending = 0
		ai = l.place(l.anchorID)
	}
	caretShown := false // a caret moved since RevealOffset: it is what is shown, not the offset
	if le := l.eds[l.focusID]; le != nil && le.ed.needReveal {
		caretShown = true
		// the rows are the List's; the sides the item's, at its frame (Editor.sideReveal)
		le.ed.needReveal, le.ed.sideReveal = false, 1
		if le.ed.revealJump { // Editor.Jump or undo in an item: the one rule of a jump
			le.ed.revealJump, le.ed.sideReveal = false, 2
			l.boxesNow(le)
			m := le.ed.sel.Main()
			t, b := le.ed.rangeSpan(m.From(), m.To(), m.Head, ToUnits(float64(l.size.Y)))
			l.jumpSpan(l.place(l.focusID), t, b)
		} else {
			l.reveal(l.boxesNow(le), l.place(l.focusID), ToUnits(float64(le.ed.revealMargin)))
		}
		ai = l.place(l.anchorID)
	}
	if l.revealOn {
		l.revealOn = false
		if it, i, ok := l.item(l.revealID); ok && !caretShown {
			if ed := l.boxed(it); ed != nil {
				t, b := ed.offsetSpan(l.revealOff)
				l.jumpSpan(i, t, b)
				ai = l.place(l.anchorID)
			}
		}
	}
	if l.blockShow.key != 0 {
		l.showBlockRow(W)
		ai = l.place(l.anchorID)
	}
	// never past the end: the last item's last row stays in view (the
	// last item that is not folded: a folded one has no rows)
	last := n - 1
	for last > 0 && l.snap.Item(last).Folded {
		last--
	}
	if ai >= last {
		it := l.snap.Item(last)
		l.boxed(it)
		if in, hh := l.inner(it), l.height(it); ai > last || in > max(0, hh-ToUnits(float64(l.lineH))) {
			l.scrollTo(last, max(0, hh-ToUnits(float64(l.lineH))))
		}
		ai = l.place(l.anchorID)
	}

	first := l.snap.Item(ai)
	if first.Kind == Header && first.Head != nil {
		l.layHead(first)
	}
	l.boxed(first)                     // its boxes of this frame before its inner offset is read
	pin, pinned := l.pinFor(ai, first) // the header of the top row's group, if it pins (listpin.go)
	y := -float32(l.inner(first).Px())
	if l.scale > 0 {
		y = float32(math.Round(float64(y*l.scale))) / l.scale
	}
	again := false
	hover := l.mouse && l.capture == 0 // a mouse over the List: the button follows the text under it
	took := false
	for i := ai; i < n && y < H; i++ {
		it := l.snap.Item(i)
		work.Add(work.Rows, 1)
		if it.Folded {
			continue // no rows: not painted, not in vis, so never "seen"
		}
		if it.Kind == Header && it.Head != nil {
			l.layHead(it)
		}
		ed := l.boxed(it)
		hU := l.height(it)
		hh := float32(hU.Px())
		v := visItem{id: it.ID, idx: i, top: y, h: hh}
		var cover float32 // how far the pins cover its rows
		if pinned {
			cover = pin.meet(i, it, y, hh)
		}
		appended := false
		switch {
		case it.Kind == Header && it.Head != nil:
			if cover > y { // its rows under the pins are not painted: theirs (listpin.go)
				c.PushClip(port.R(0, cover, W, H))
			}
			v.rows, v.cut = l.paintHead(c, s, it, y, W)
			if cover > y {
				c.Pop()
			}
		case ed != nil:
			vt := max(y, 0)
			vh := min(y+hh, H) - vt
			if vh > 0 {
				if i != ai {
					ed.setInner(0)
				}
				if cover > vt {
					ed.cover = cover - vt // its rows under the pins are theirs (Editor.cover)
				}
				if l.loading(it, ed) {
					// its text is not known to be decorated as it is: none
					// of it painted, pressed or hovered (TextItem.Loading;
					// v.text false, no rehover)
					l.text(c, s, "loading…", l.Style.NoteFont, l.Style.NoteFont, ed.gutterW(), vt, min(vh, l.lineH), l.Style.Dim)
					v.vt, v.vh = vt, vh
					l.vis = append(l.vis, v)
					y += hh
					continue
				}
				if hover {
					took = l.rehover(it.ID, ed, vt, vh) || took
				}
				v.vt, v.vh, v.text = vt, vh, true
				l.vis = append(l.vis, v)
				appended = true
				c.PushTransform(port.Translate(0, vt))
				c.PushClip(port.R(0, 0, W, vh))
				ed.Frame(listHost{h}, port.FrameInfo{Now: f.Now, Size: port.Point{X: W, Y: vh}, Scale: f.Scale, PrevSubmit: f.PrevSubmit}, c, s)
				c.Pop()
				c.Pop()
				if ed.embedHeight() != hU {
					again = true // rows were counted while it painted
				}
			}
		}
		if !appended {
			l.vis = append(l.vis, v)
		}
		y += hh
	}
	if hover && !took {
		l.hoverItem(noHost{}, 0, port.PointerEvent{}) // over no text now: a head, or past the last item
	}
	if pinned {
		l.paintPin(c, s, &pin, W)
	}
	if extend {
		l.dragExtend(h)
	}
	if l.KeepCaret && l.focused && l.focusEd() == nil && l.caretIntoView(h) {
		again = true // the caret is painted at the next frame
	}
	if again {
		h.Invalidate()
	}
	l.dropHoldMade()
	// the lines laid out off the screen this frame are in the heights and
	// ticks the lane paints now (it measures the kept editors): a walk that
	// ends in this frame leaves no height to move in a frame nobody asks for
	wrapMore, _ := l.measureWraps(listWrapLines)
	l.paintLane(c, h, f.Now, ai, W, H)
	if wrapMore {
		l.lane.settling = true // the heights move in the frames after: the ticks with them
		h.Invalidate()
	}
	l.evict()
	l.cache.EndFrame()
}

// dropHoldMade closes the editors applyHold made to place the held row
// that this frame did not paint (the view moved on: a jump on top of the
// hold): an item off the screen keeps no editor it was not painted with,
// so its height is the one a list taken in afresh has (heights.go).
func (l *List) dropHoldMade() {
	for _, id := range l.holdMade {
		le := l.eds[id]
		if le == nil || id == l.focusID || id == l.capture || slices.ContainsFunc(l.vis, func(v visItem) bool { return v.id == id }) {
			continue
		}
		le.ed.Close()
		delete(l.eds, id)
		l.heightChanged(id)
	}
	l.holdMade = l.holdMade[:0]
}

// settle brings the List to the source's snapshot of now (take, Rewindow)
// and holds the caret invariant (keepFocusShown). Each frame does it first,
// and so does each key and each typed text before it reaches an item: a key
// that folded or shrank an excerpt is followed by typing before any frame.
func (l *List) settle(h port.Host) {
	l.take()
	if l.rewin {
		l.rewin = false
		for _, le := range l.eds {
			le.ed.syncWindow(false, 0)
		}
		for _, e := range l.lane.items {
			e.win.src = rewound // the lane's windows asked again, never kept (keepTicks)
		}
	}
	l.applyPend(h)
	l.keepFocusShown(h)
}

// keepFocusShown holds the caret invariant for the item with the keys:
// every caret and selection end lies on a line the item shows. The editor
// keeps its ends in its window as each window is installed (Editor.keepShown,
// which moves them to the nearest shown line); this says so in the strip. An
// item that shows none of its lines ("shown above": another item grew over
// it) can hold no caret: the caret goes, at the same offsets, to the nearest
// item of the same document that shows its line, else to the nearest item
// with a line, and the strip says so.
func (l *List) keepFocusShown(h port.Host) {
	if it, _, ok := l.item(l.focusID); ok && it.Folded {
		// the item folded under its head (marked): the caret goes to the
		// nearest text below, else above
		if !l.cross(h, false, func(e *Editor) { e.enterEnd(listHost{h}, false) }) &&
			!l.cross(h, true, func(e *Editor) { e.enterEnd(listHost{h}, true) }) {
			l.setFocus(h, 0)
		}
		return // the reader's own act (a mark): nothing to say
	}
	ed := l.focusEd()
	if ed == nil {
		return
	}
	ed.sync()
	l.sayIME(ed)
	ed.syncWindow(false, 0)
	if ed.dropHiddenComposition() {
		l.say("IME composition cancelled: line not in excerpt")
	}
	if !ed.noLines() {
		if ed.winMoved != "" {
			l.say(ed.winMoved)
			ed.winMoved = ""
		}
		return
	}
	ed.winMoved = ""
	main, first, rs := ed.sel.MainIndex(), ed.sel.FirstIndex(), ed.sel.Ranges()
	line := ed.pt(min(ed.sel.Main().Head, ed.text.Len())).Line
	i := l.place(l.focusID)
	n := l.snap.Len()
	for d := 1; d < n; d++ {
		for _, j := range [2]int{i - d, i + d} {
			if j < 0 || j >= n {
				continue
			}
			it := l.snap.Item(j)
			if it.Kind != TextWindow || it.Text == nil || it.Text.Doc != ed.Doc {
				continue
			}
			to := l.editor(it)
			if to == nil {
				continue
			}
			to.sync()
			to.syncWindow(false, 0)
			if to.noLines() || to.rev != ed.rev || line < to.win.First || line > to.win.Last {
				continue
			}
			l.setFocus(h, it.ID)
			to.setSelFirst(main, first, rs...)
			to.keepShown()
			to.winMoved = ""
			to.goalsOK = false
			to.touched(listHost{h}, 0)
			l.say("Cursor moved to another excerpt showing this line")
			return
		}
	}
	// no item shows the line: the nearest item with a line takes the caret
	if l.cross(h, false, func(e *Editor) { e.enterEnd(listHost{h}, false) }) ||
		l.cross(h, true, func(e *Editor) { e.enterEnd(listHost{h}, true) }) {
		l.say("Cursor line hidden — moved to nearest excerpt")
		return
	}
	l.setFocus(h, 0)
	l.say("Cursor line is not shown in any excerpt")
}

func (l *List) say(note string) {
	if l.Say != nil && note != "" {
		l.Say(note)
	}
}

// caretIntoView puts the caret at the start of the first text item in
// view: an editable one if there is one, the first otherwise. It reports
// whether there was a text item.
func (l *List) caretIntoView(h port.Host) bool {
	defer func(off bool) { l.OffText = off }(l.OffText) // the list's doing, not the person's
	var pick ItemID
	found := false
	for _, v := range l.vis {
		if !v.text {
			continue
		}
		it, _, ok := l.item(v.id)
		if !ok {
			continue
		}
		if le := l.eds[v.id]; le == nil || le.ed.noLines() {
			continue
		}
		editable := it.Text != nil && it.Text.Locked == "" && it.Text.Doc != nil && it.Text.Doc.ReadOnlyReason() == ""
		if !found || editable {
			pick, found = v.id, true
		}
		if editable {
			break
		}
	}
	if !found {
		return false
	}
	return l.EnterItem(h, pick)
}

// EnterItem gives item id the caret at the start of what it shows, as
// KeepCaret does; false while it has no editor (no frame laid it out).
func (l *List) EnterItem(h port.Host, id ItemID) bool {
	le := l.eds[id]
	if le == nil || le.ed.noLines() {
		return false
	}
	l.setFocus(h, id)
	l.OffText = false
	le.ed.enterAt(listHost{h}, false, 0)
	return true
}

// edgeTick is the drag autoscroll of the List (as Editor.edgeScrollTick is
// a file tab's, with its rates and its clock, the frame's): while a drag
// that began in an item is held at or past the top (the pins' foot, as
// last painted) or the bottom of the view, each frame scrolls the list for the time since the last tick. It reports
// whether the dragged range must then follow the pointer (dragExtend). An
// item's editor never scrolls itself; a drag stays in the item it began in.
func (l *List) edgeTick(h port.Host, now time.Time, top float32) bool {
	redo := l.edgeRedo && l.capture != 0
	l.edgeRedo = false
	dir, dist := 0, float32(0)
	if bottom := l.size.Y - 1; l.capture != 0 && bottom > 0 {
		// top: the pins' foot as last painted; on them is past the top
		// edge, as on a file tab's band (edgeDir)
		switch y := l.dragPos.Y; {
		case y <= top:
			dir, dist = -1, top-y
		case y >= bottom:
			dir, dist = 1, y-bottom
		}
	}
	if dir == 0 || l.lineH <= 0 {
		l.edgeLast = time.Time{}
		return redo
	}
	h.InvalidateAt(now.Add(edgeTick))
	if l.edgeLast.IsZero() || !now.After(l.edgeLast) {
		if l.edgeLast.IsZero() {
			l.edgeLast = now
		}
		return redo
	}
	dt := min(now.Sub(l.edgeLast), edgeMaxStep)
	l.edgeLast = now
	px := float64(l.lineH) * (edgeLinesPerSec + edgeLinesPerPx*float64(dist)) * dt.Seconds()
	l.pending += ToUnits(float64(dir) * px)
	return true
}

// dragExtend extends the range being dragged to the row now under the
// pointer, after the view moved under it. No reveal: the row at the edge
// may be cut.
func (l *List) dragExtend(h port.Host) {
	le := l.eds[l.capture]
	if le == nil || !le.ed.gesture.on {
		return
	}
	for _, v := range l.vis {
		if v.id == l.capture && v.text {
			le.ed.sync()
			le.ed.dragTo(port.Point{X: l.dragPos.X, Y: l.dragPos.Y - v.vt})
			le.ed.goalsOK = false
			le.ed.restartBlink()
			h.Invalidate()
			return
		}
	}
}

// loading reports whether item it, shown by ed, paints "loading…" this
// frame (TextItem.Loading), asked of the text ed is at now and its
// window's lines.
func (l *List) loading(it Item, ed *Editor) bool {
	if it.Text == nil || it.Text.Loading == nil {
		return false
	}
	ed.sync()
	if ed.snap == nil {
		return false
	}
	from, to := ed.bounds()
	return it.Text.Loading(ed.snap, from, to)
}

// listHost is the host an item's editor sees: the pane has the focus, an
// item does not ask for it.
type listHost struct{ port.Host }

func (listHost) RequestFocus() {}

// ---------------------------------------------------------------- header rows

// text paints t in f from x on the baseline that centres face bf in the
// band top..top+h (a header row's face, Style.rowFont: the cells of a row
// share one line).
func (l *List) text(c port.Canvas, s port.Shaper, t string, f, bf port.FontSpec, x, top, h float32, col port.Color) float32 {
	if t == "" {
		return 0
	}
	sl := l.cache.Get(s, t, f)
	m := s.FontMetrics(bf)
	base := top + (h-(m.Ascent+m.Descent))/2 + m.Ascent
	if l.scale > 0 {
		base = float32(math.Round(float64(base*l.scale))) / l.scale
	}
	c.Glyphs(sl, 0, len(t), port.Point{X: x, Y: base}, col)
	return sl.Width
}

// codeText paints a code heading cell (CellPlace with Code set) on one shaped
// line (l.cache.Get, the same shaping path as code rows), slicing c.Glyphs by
// spans (from goscan.ScanDecl on the full text) and painting any trailing "…"
// in the dim colour.
func (l *List) codeText(c port.Canvas, s port.Shaper, shown string, spans []syntax.Span, f, bf port.FontSpec, x, top, h float32) float32 {
	if shown == "" {
		return 0
	}
	sl := l.cache.Get(s, shown, f)
	m := s.FontMetrics(bf)
	base := top + (h-(m.Ascent+m.Descent))/2 + m.Ascent
	if l.scale > 0 {
		base = float32(math.Round(float64(base*l.scale))) / l.scale
	}
	at := port.Point{X: x, Y: base}
	bodyLen, hasEll := len(shown), false
	if strings.HasSuffix(shown, "…") {
		bodyLen = len(shown) - len("…")
		hasEll = true
	}
	p := 0
	draw := func(from, to int, col port.Color) {
		if from < to {
			c.Glyphs(sl, from, to, at, col)
		}
	}
	for _, sp := range spans {
		if sp.From >= bodyLen {
			break
		}
		from, to := max(p, sp.From), min(sp.To, bodyLen)
		if from >= to {
			continue
		}
		draw(p, from, l.Theme.Text)
		st := StyleText
		if int(sp.Class) < len(classStyle) {
			st = classStyle[sp.Class]
		}
		draw(from, to, l.Theme.Style(st))
		p = to
	}
	draw(p, bodyLen, l.Theme.Text)
	if hasEll {
		draw(bodyLen, len(shown), l.Style.Dim)
	}
	return sl.Width
}

func (l *List) width(s port.Shaper, t string, f port.FontSpec) float32 {
	if t == "" {
		return 0
	}
	return l.cache.Get(s, t, f).Width
}

// cellWidth is the width a cell takes.
func (l *List) cellWidth(s port.Shaper, kind HeadKind, cl HeadCell) float32 {
	st := &l.Style
	switch cl.Role {
	case CellMark:
		return float32(2*st.MarkR + st.MarkGap)
	case CellReason, CellSuspicion:
		return float32(st.ReasonMark+st.MarkGap) + l.width(s, cl.Text, st.ReasonFont)
	case CellButton:
		return l.width(s, cl.Text, st.ButtonFont) + 2*float32(st.ButtonPadX)
	case CellSpring:
		return 0
	case CellFold:
		return float32(st.FoldW)
	}
	f, _ := st.cellFont(kind, cl.Role)
	return l.width(s, cl.Text, f)
}

// cellGapAfter is the gap after cell i of cs: the style's CellGap, but none
// between a folder and the file name that follows it, which read as one path.
func cellGapAfter(cs []HeadCell, i int, cg float32) float32 {
	if folderOfName(cs, i) {
		return 0
	}
	return cg
}

// folderOfName is whether cell i is a folder and the next one its file name.
func folderOfName(cs []HeadCell, i int) bool {
	return cs[i].Role == CellDir && i+1 < len(cs) && cs[i+1].Role == CellPath
}

// headPiece is a cell of a header row, or the part of its text that one of
// the header's rows holds.
type headPiece struct {
	cell, row int
	x, w      float32
	end       float32 // where the piece is clipped: the right end of its room
	text      string
	off       int // where text starts in the cell's text
}

// headLay is a header row laid out at a width. One that wraps
// (HeadRow.Wrap) has nothing cut at the side of the view: what does not
// fit goes on a further row. One that does not is one row, clipped; cut
// says that some of what its cells say is not on it.
type headLay struct {
	W         float32
	sig       uint64
	rows      int
	cut       bool
	pieces    []headPiece
	codeSpans [][]syntax.Span // lazily populated on paintHead for visible Code cells
}

// fit is the length of the longest prefix of t (whole runes) that is no
// wider than avail.
func (l *List) fit(s port.Shaper, t string, f port.FontSpec, avail float32) int {
	full := l.width(s, t, f)
	if avail <= 0 || full <= 0 {
		return 0
	}
	if full <= avail {
		return len(t)
	}
	n := min(len(t), int(float32(len(t))*avail/full))
	for n > 0 && n < len(t) && !utf8.RuneStart(t[n]) {
		n--
	}
	for n > 0 && l.width(s, t[:n], f) > avail {
		_, k := utf8.DecodeLastRuneInString(t[:n])
		n -= k
	}
	for n < len(t) {
		_, k := utf8.DecodeRuneInString(t[n:])
		if l.width(s, t[:n+k], f) > avail {
			break
		}
		n += k
	}
	return n
}

// layHead lays a header's cells out at the view's width: left to right,
// the cells after a spring against the right edge of the first row. In a
// row that wraps, a cell that does not fit on the row is moved to the next
// one, or, if it is text wider than a row, broken over rows (after a space
// where it can be), but a place is cut at the row's end; in one that does
// not, it is clipped or left out.
// Before the first frame (no width, no shaper) a header is one row.
func (l *List) layHead(it Item) *headLay {
	hd, W, s := it.Head, l.size.X, l.shaper
	if hd == nil || s == nil || W <= 0 {
		return &headLay{rows: 1}
	}
	sig := HeadSig(hd)
	if hl := l.heads[it.ID]; hl != nil && hl.W == W && hl.sig == sig {
		return hl
	}
	st := &l.Style
	pad, cg := float32(st.PadX), float32(st.CellGap)
	hl := &headLay{W: W, sig: sig}
	spring := len(hd.Cells)
	rightW := float32(0)
	for i, cl := range hd.Cells {
		if cl.Role == CellSpring {
			spring = i
			for j := i + 1; j < len(hd.Cells); j++ {
				rightW += l.cellWidth(s, hd.Kind, hd.Cells[j]) + cellGapAfter(hd.Cells, j, cg)
			}
			break
		}
	}
	// clear of the fold chevron's target [0, max(pad,FoldW)) on every row:
	// one owner per pixel at any zoom or density without shifting default layout.
	leftX := pad
	if slices.ContainsFunc(hd.Cells[:spring], func(c HeadCell) bool { return c.Role == CellFold }) {
		leftX = max(pad, float32(st.FoldW))
	}
	row, x := 0, leftX
	limit := func() float32 {
		if row == 0 {
			return W - pad - rightW // the cells set against the right edge keep their room
		}
		return W - pad
	}
	// a box first on a row has its glyph (from 2 px in) clear of the
	// fold's target, whose floor (FoldW) reaches past the margin: one owner
	// per pixel; on a row with no fold too (a section's), so that every box
	// is in one column, and on a row it wraps to (the fold's target is the
	// head's every row)
	boxAt := max(pad, float32(st.FoldW), float32(st.MarkGap)+max(pad, float32(st.FoldW))-2)
	// a box is laid first wherever it is listed (a section's row lists it
	// after its name and chevron, which its readers find by place)
	at := func(k int) int { return k }
	if mk := slices.IndexFunc(hd.Cells[:spring], func(c HeadCell) bool { return c.Role == CellMark }); mk > 0 {
		at = func(k int) int {
			switch {
			case k == 0:
				return mk
			case k <= mk:
				return k - 1
			}
			return k
		}
	}
	for k := range spring {
		i := at(k)
		cl := hd.Cells[i]
		if cl.Role == CellMark {
			if x == leftX {
				x = boxAt
			}
			w := l.cellWidth(s, hd.Kind, cl)
			if x+w > limit() && hd.Wrap && (x > boxAt || row == 0 && rightW > 0) {
				row, x = row+1, boxAt // whole, at a row's start
			}
			// never clipped by the margin: in a pane too narrow for it at a
			// row's start it reaches into the right margin, up to the edge,
			// and over the scrollbar's place it is the box's (InLane)
			end := limit()
			if x+w > end {
				end = max(end, min(W, x+w))
				hl.cut = hl.cut || x+w > end
			}
			if x < end {
				hl.pieces = append(hl.pieces, headPiece{cell: i, row: row, x: x, w: w, end: end, text: cl.Text})
			}
			x += w + cellGapAfter(hd.Cells, i, cg)
			continue
		}
		if cl.Role == CellFold {
			// in the row's left margin, nothing else on the row moves; its
			// outer edge (MarkGap) left to the pane's border, where a host
			// may grab a divider
			// first among the pieces: its target wins where it meets the next
			// cell's (a checkbox's, whose glyph starts past it)
			fx, fw := float32(st.MarkGap), max(pad, float32(st.FoldW))
			hl.pieces = append([]headPiece{{cell: i, row: 0, x: fx, w: fw, end: fx + fw, text: cl.Text}}, hl.pieces...)
			continue
		}
		w := l.cellWidth(s, hd.Kind, cl)
		if cl.Role == CellPlace && cl.Code {
			// A declaration signature stays on one row, cut with "…" at its
			// room, never wrapped; counts and badges after it keep their place
			// on the row and win the room while leaving a readable prefix.
			pf, _ := st.cellFont(hd.Kind, cl.Role)
			ellW := l.width(s, "…", pf)
			if room := limit() - x; hd.Wrap && (room <= 0 || room < ellW && (x > leftX || row == 0 && rightW > 0)) {
				row, x = row+1, leftX
			}
			avail := limit() - x
			minBadge := min(w, l.width(s, "func F…", pf))
			keep := float32(0)
			for j := k + 1; j < spring; j++ {
				nc := hd.Cells[at(j)]
				if nc.Role == CellFold {
					continue
				}
				nw := cg + l.cellWidth(s, hd.Kind, nc)
				floor := minBadge
				if nc.Role == CellAdded || nc.Role == CellRemoved {
					floor = min(w, ellW)
				}
				if avail-keep-nw < floor {
					break
				}
				keep += nw
			}
			pw := w
			if room := avail - keep; room < pw {
				pw = max(0, float32(int(room)))
				hl.cut = true
			}
			if pw > 0 {
				hl.pieces = append(hl.pieces, headPiece{cell: i, row: row, x: x, w: pw, end: x + pw, text: cl.Text})
			}
			x += pw + cellGapAfter(hd.Cells, i, cg)
			continue
		}
		if !hd.Wrap && folderOfName(hd.Cells, i) {
			// a head cut short keeps the name: the folder gives way
			if room := limit() - x - l.cellWidth(s, hd.Kind, hd.Cells[i+1]); w > room {
				w, hl.cut = max(room, 0), true
			}
		}
		if x+w <= limit() {
			hl.pieces = append(hl.pieces, headPiece{cell: i, row: row, x: x, w: w, end: limit(), text: cl.Text})
			x += w + cellGapAfter(hd.Cells, i, cg)
			continue
		}
		if !hd.Wrap {
			hl.cut = true
			if x < limit() {
				hl.pieces = append(hl.pieces, headPiece{cell: i, row: row, x: x, w: w, end: limit(), text: cl.Text})
				x = limit() + cellGapAfter(hd.Cells, i, cg)
			}
			continue
		}
		if cl.Role == CellPlace {
			// a name is read at a glance: on one row, beside what is before
			// it, cut at the row's end (Fit paints the "…"), never broken
			pf, _ := st.cellFont(hd.Kind, cl.Role)
			// on to the next row when this one has no room for even a
			// "…" (a folded head's right cells, a high zoom): a cut there
			// would paint nothing of the name
			if room := limit() - x; room <= 0 || room < l.width(s, "…", pf) && (x > leftX || row == 0 && rightW > 0) {
				row, x = row+1, leftX
			}
			// (reached only when it does not fit: a place that fits took
			// its own width above)
			pw := min(w, limit()-x)
			hl.cut = hl.cut || pw < w
			hl.pieces = append(hl.pieces, headPiece{cell: i, row: row, x: x, w: pw, end: limit(), text: cl.Text})
			x += pw + cellGapAfter(hd.Cells, i, cg)
			continue
		}
		if cl.Role == CellMark || cl.Role == CellButton || cl.Role == CellFold || w <= W-leftX-pad {
			// whole, on a row of its own start
			if x > leftX || row == 0 && rightW > 0 {
				row, x = row+1, leftX
			}
			hl.pieces = append(hl.pieces, headPiece{cell: i, row: row, x: x, w: w, end: limit(), text: cl.Text})
			x += w + cellGapAfter(hd.Cells, i, cg)
			continue
		}
		var f port.FontSpec
		switch cl.Role {
		case CellReason, CellSuspicion:
			f = st.ReasonFont
		default:
			f, _ = st.cellFont(hd.Kind, cl.Role)
		}
		extra := w - l.width(s, cl.Text, f) // a reason's mark
		for rest := cl.Text; rest != ""; {
			n := l.fit(s, rest, f, limit()-x-extra)
			if n == 0 {
				if x > leftX || row == 0 && rightW > 0 {
					row, x = row+1, leftX
					continue
				}
				_, n = utf8.DecodeRuneInString(rest) // a view narrower than a letter
			}
			if n < len(rest) {
				if sp := strings.LastIndexByte(rest[:n], ' '); sp > 0 {
					n = sp + 1
				}
			}
			pw := l.width(s, rest[:n], f) + extra
			hl.pieces = append(hl.pieces, headPiece{cell: i, row: row, x: x, w: pw, end: limit(), text: rest[:n], off: len(cl.Text) - len(rest)})
			x += pw + cellGapAfter(hd.Cells, i, cg)
			if rest = rest[n:]; rest != "" {
				row, x = row+1, leftX
			}
		}
	}
	hl.rows = row + 1
	if spring < len(hd.Cells) {
		x = max(leftX, W-pad-rightW+cg)
		for i := spring + 1; i < len(hd.Cells); i++ {
			w := l.cellWidth(s, hd.Kind, hd.Cells[i])
			if x >= W-pad {
				hl.cut = true
				break
			}
			hl.cut = hl.cut || x+w > W-pad
			hl.pieces = append(hl.pieces, headPiece{cell: i, row: 0, x: x, w: w, end: W - pad, text: hd.Cells[i].Text})
			x = min(x+w, W-pad) + cellGapAfter(hd.Cells, i, cg)
		}
	}
	if l.heads == nil || len(l.heads) > 4*(l.snap.Len()+64) {
		l.heads = map[ItemID]*headLay{} // rows of sources long gone
	}
	l.heads[it.ID] = hl
	return hl
}

// paintHead paints a header row with its top at y and returns the rows it
// takes and whether some of what it says is cut at the side.
func (l *List) paintHead(c port.Canvas, s port.Shaper, it Item, y, W float32) (rows int, cut bool) {
	st := &l.Style
	hd := it.Head
	hl := l.layHead(it)
	gap, h := st.headSize(hd.Kind)
	top := y + float32(gap)
	hh := float32(h)
	bot := top + float32(hl.rows)*hh
	if bg := st.headBg(hd); bg != 0 {
		c.Fill(port.R(0, top, W, bot), bg)
	}
	if hd.Kind == HeadFile {
		c.Fill(port.R(0, top, W, top+1), st.Rule)
	}
	c.PushClip(port.R(0, top, W, bot))
	defer c.Pop()
	rf := st.rowFont(hd) // one baseline for the row's words
	for _, p := range hl.pieces {
		cl := hd.Cells[p.cell]
		x, rt := p.x, top+float32(p.row)*hh
		r := port.R(x, rt, min(x+p.w, p.end), rt+hh)
		if r.Max.X <= r.Min.X {
			continue
		}
		c.PushClip(r)
		show := func(f port.FontSpec, in float32) string { // whole glyphs
			return Fit(p.text, r.Dx()-in, func(t string) float32 { return l.width(s, t, f) })
		}
		var drawnW float32
		switch cl.Role {
		case CellFold:
			Chevron(c, &l.Theme, port.Point{X: x + p.w/2, Y: rt + hh/2}, !hd.Folded, st.Dim)
		case CellMark:
			Checkbox(c, &l.Theme, port.Point{X: x + float32(st.MarkR) + 2, Y: rt + hh/2}, boxOf[cl.Mark], false, false)
		case CellReason, CellSuspicion:
			fg := st.ReasonText
			if cl.Role == CellSuspicion && !hd.Reviewed {
				fg = st.SuspicionText
			}
			if p.off == 0 { // the mark goes before the first piece only
				ReasonMark(c, &l.Theme, port.Point{X: x + float32(st.ReasonMark)/2, Y: rt + hh/2}, cl.Role)
			}
			in := float32(st.ReasonMark + st.MarkGap)
			l.text(c, s, show(st.ReasonFont, in), st.ReasonFont, rf, x+in, rt, hh, fg)
		case CellButton:
			bh := min(float32(st.ButtonH), hh) // inside its row
			c.FillPath(rrect(port.R(x, rt+(hh-bh)/2, r.Max.X, rt+(hh+bh)/2), float32(st.ButtonRadius)), st.ButtonBg)
			l.text(c, s, show(st.ButtonFont, float32(st.ButtonPadX)), st.ButtonFont, st.ButtonFont, x+float32(st.ButtonPadX), rt, hh, st.ButtonText) // centred in its pill
		default:
			f, col := st.cellFont(hd.Kind, cl.Role)
			if hd.Reviewed {
				col = st.Reviewed // done is grey (R69)
				drawnW = l.text(c, s, show(f, 0), f, rf, x, rt, hh, col)
			} else if cl.Code {
				if len(hl.codeSpans) <= p.cell {
					next := make([][]syntax.Span, len(hd.Cells))
					copy(next, hl.codeSpans)
					hl.codeSpans = next
				}
				if hl.codeSpans[p.cell] == nil {
					sp := goscan.ScanDecl(cl.Text)
					if sp == nil {
						sp = []syntax.Span{}
					}
					hl.codeSpans[p.cell] = sp
				}
				drawnW = l.codeText(c, s, show(f, 0), hl.codeSpans[p.cell], f, rf, x, rt, hh)
			} else {
				drawnW = l.text(c, s, show(f, 0), f, rf, x, rt, hh, col)
			}
		}
		c.Pop()
		switch {
		case cl.Action != "" && (cl.Role == CellDir || cl.Role == CellPath):
			// Exact painted glyph bounds: never widened into CellGap/padding,
			// and never overshooting ellipsized text or wide characters.
			if drawnW > 0 {
				hr := port.R(x, rt, min(x+drawnW, r.Max.X), rt+hh)
				l.hits = append(l.hits, headHit{r: hr, id: it.ID, action: cl.Action, role: cl.Role})
			}
		case cl.Action == "" && hd.Kind == HeadItem && cl.Role == CellPlace:
			// Item heading's name: double-click target only (action == "" so UnderAt stays UnderHead).
			if drawnW > 0 {
				hr := port.R(x, rt, min(x+drawnW, r.Max.X), rt+hh)
				l.hits = append(l.hits, headHit{r: hr, id: it.ID, role: CellPlace})
			}
		case cl.Action != "":
			// the target is the full height of the row, and at least as
			// wide as it is tall: a finger finds it; never over the next
			// cell on its row (a section's box once reached into its
			// title, and a press on the name ticked the section)
			hr := r
			if cl.Role == CellMark && p.row == 0 {
				hr.Min.Y = y // and the blank gap above it: gap and row are the box's height (ItemGap+ItemHead, LaneGap+LaneHead)
			}
			if hr.Dx() < hr.Dy() {
				hr.Max.X = hr.Min.X + hr.Dy()
				for _, q := range hl.pieces {
					if q.row == p.row && q.x >= r.Max.X && q.x < hr.Max.X {
						hr.Max.X = q.x
					}
				}
			}
			if cl.Role == CellFold { // the head's whole height, its gap and every row; FoldW wide at least, stopping before leftX
				hr = port.R(0, y, p.w, bot)
			}
			l.hits = append(l.hits, headHit{r: hr, id: it.ID, action: cl.Action, role: cl.Role, box: cl.Role == CellMark})
		}
	}
	return hl.rows, hl.cut
}

// PaintedItems is what the last frame painted of each item in view: for a
// header the rows it shows whole; a text item is listed by its ID (its
// editor's PaintedRows say what it painted).
func (l *List) PaintedItems() []PaintedItem {
	H, top := l.size.Y, l.pinBottom() // rows under the pin are not shown
	out := make([]PaintedItem, 0, len(l.vis))
	for _, v := range l.vis {
		it := l.snap.Item(v.idx)
		if it.Kind == Header && it.Head != nil {
			gap, h := l.Style.headSize(it.Head.Kind)
			p := PaintedItem{ID: v.id, Head: true, Rows: v.rows, R0: 0, R1: v.rows - 1, Cut: v.cut}
			rowTop := func(r int) float32 { return v.top + float32(gap) + float32(r)*float32(h) }
			for p.R0 <= p.R1 && !whole(rowTop(p.R0)-top, rowTop(p.R0+1)-top, H-top) {
				p.R0++
			}
			for p.R1 >= p.R0 && !whole(rowTop(p.R1)-top, rowTop(p.R1+1)-top, H-top) {
				p.R1--
			}
			out = append(out, p)
			continue
		}
		le := l.eds[v.id]
		if !v.text || le == nil {
			continue
		}
		if snap, _ := le.ed.PaintedRows(); snap != nil {
			out = append(out, PaintedItem{ID: v.id})
		}
	}
	return out
}

// ---------------------------------------------------------------- events

func (l *List) visAt(p port.Point) *visItem {
	for i := range l.vis {
		if v := &l.vis[i]; p.Y >= v.top && p.Y < v.top+v.h {
			return v
		}
	}
	return nil
}

func (l *List) setFocus(h port.Host, id ItemID) {
	if id == l.focusID {
		return
	}
	if le := l.eds[l.focusID]; le != nil {
		le.ed.Event(listHost{h}, port.FocusEvent{Focused: false})
		le.ed.dropSelection()
	}
	l.focusID = id
	if l.OnFocus != nil {
		l.OnFocus()
	}
	if le := l.eds[id]; le != nil {
		le.ed.Event(listHost{h}, port.FocusEvent{Focused: l.focused})
	}
}

// focusEd is the editor that has the keys, or nil.
// ScrolledVertically says the person moved the List up or down (the
// wheel, a scrollbar drag): a jump's scroll not yet shown, the focused
// item's Editor.Jump or List.RevealOffset, is taken back.
func (l *List) ScrolledVertically() {
	if ed := l.focusEd(); ed != nil {
		ed.ScrolledVertically()
	}
	l.revealOn = false
}

func (l *List) focusEd() *Editor {
	if le := l.eds[l.focusID]; le != nil {
		return le.ed
	}
	return nil
}

func (l *List) Event(h port.Host, ev port.Event) {
	defer l.undoAct(ev)()
	if l.shaper == nil || l.snap == nil {
		switch ev := ev.(type) {
		case port.FocusEvent:
			l.focused = ev.Focused
		case port.ScrollEvent: // no frame yet: the person's scroll still wins over a pending jump
			if ev.Delta.Y != 0 {
				l.ScrolledVertically()
			}
			l.pending += ToUnits(float64(ev.Delta.Y))
		}
		return
	}
	if _, key := ev.(port.Stroke); key {
		l.lane.grip.on, l.lane.grip.reaim = false, false // a key ends a drag of the scrollbar (Editor.Event)
	}
	switch ev := ev.(type) {
	case port.FocusEvent:
		l.focused = ev.Focused
		l.lane.grip.on = l.lane.grip.on && ev.Focused // a drag of the scrollbar ends with the focus
		if ed := l.focusEd(); ed != nil {
			ed.Event(listHost{h}, ev)
		}
		h.Invalidate()
	case port.ScrollEvent:
		l.ptr, l.ptrIn, l.mouse = ev.Pos, true, true
		if ev.Delta.Y != 0 {
			l.ScrolledVertically() // the person's scroll wins over a jump not yet shown
		}
		l.pending += ToUnits(float64(ev.Delta.Y))
		l.edgeRedo = l.capture != 0 // a wheel during a drag: the range follows the row under the pointer
		h.Invalidate()
	case port.PointerEvent:
		l.pointer(h, ev)
	case port.PasteEvent:
		l.settle(h)
		if ed := l.focusEd(); ed != nil {
			ed.msg = ""
			ed.Event(listHost{h}, ev)
			l.say(ed.msg)
		}
	case port.Stroke:
		l.settle(h)
		defer func(id ItemID) { l.OffText = l.OffText && id == l.focusID }(l.focusID)
		ed := l.focusEd()
		if ed == nil {
			if l.undoKey(h, ev) {
				return
			}
			// no caret yet: an arrow key puts one in the first text in view
			// (below the pins: one wholly under them is not in view)
			if ev.Key == port.KeyDown || ev.Key == port.KeyUp {
				for _, v := range l.vis {
					if v.text && v.top+v.h > l.pinBottom() {
						l.setFocus(h, v.id)
						break
					}
				}
				h.Invalidate()
			}
			return
		}
		if (ev.Key == port.KeyUp || ev.Key == port.KeyDown) && ev.Mods == 0 && ed.markS == ed.markE {
			if edge, x := ed.atEdge(ev.Key == port.KeyUp); edge && l.cross(h, ev.Key == port.KeyUp, func(ed *Editor) { ed.enterAt(listHost{h}, ev.Key == port.KeyUp, x) }) {
				return
			}
		}
		if (ev.Key == port.KeyLeft || ev.Key == port.KeyRight) && ev.Mods == 0 && ed.markS == ed.markE {
			// Left at the window's start, Right at its end: to the end of
			// the text item above, or the start of the one below
			left := ev.Key == port.KeyLeft
			if ed.atEnd(left) && l.cross(h, left, func(ed *Editor) { ed.enterEnd(listHost{h}, left) }) {
				return
			}
		}
		ed.msg = "" // what this key says, if anything, goes to the strip
		ed.Event(listHost{h}, ev)
		l.say(ed.msg)
	}
}

// undoKey is cmd-Z or cmd-shift-Z (the keys bound to edit.undo and
// edit.redo) with no item holding the caret: a mark that folded the
// caret's item leaves none, and the view's undo still answers (R51, R60a).
// It asks the List's undo from the editor of a text item, the first in
// view, else the first in the list, else (every one folded) a stand-in on
// the first one's document; it reports whether the key was one.
func (l *List) undoKey(h port.Host, ev port.Stroke) bool {
	if !l.ViewUndo || l.Keys == nil {
		return false
	}
	n, ok := l.Keys().(KeyNamer)
	if !ok {
		return false
	}
	redo := false
	switch KeyName(ev) {
	case "":
		return false
	case n.KeyFor("edit.undo"):
	case n.KeyFor("edit.redo"):
		redo = true
	default:
		return false
	}
	var from *Editor
	for _, v := range l.vis {
		if i, ok := l.at(v.id); ok && v.text {
			if from = l.editor(l.snap.Item(i)); from != nil {
				break
			}
		}
	}
	for i := 0; i < l.snap.Len() && from == nil; i++ {
		from = l.editor(l.snap.Item(i))
	}
	for i := 0; i < l.snap.Len() && from == nil; i++ {
		// every text item folded: no editor, a stand-in to ask from (the
		// undo reads its Doc, host and msg alone)
		if it := l.snap.Item(i); it.Kind == TextWindow && it.Text != nil && it.Text.Doc != nil {
			from = &Editor{Doc: it.Text.Doc}
		}
	}
	if from == nil {
		l.say("nothing to " + undoName(redo))
		return true
	}
	from.host, from.msg = listHost{h}, ""
	l.undo(from, redo)
	l.say(from.msg)
	h.Invalidate()
	return true
}

// cross moves the caret from the focused item to the text item above (up)
// or below it, where enter puts it. It reports whether there was one.
func (l *List) cross(h port.Host, up bool, enter func(ed *Editor)) bool {
	i, ok := l.at(l.focusID)
	return ok && l.crossFrom(h, i, up, enter)
}

// EnterBeside puts the caret in the text nearest header row id, above it
// (up) or below: an arrow's move off a row that holds no caret.
func (l *List) EnterBeside(h port.Host, id ItemID, up bool) bool {
	l.settle(h)
	i, ok := l.at(id)
	return ok && l.crossFrom(h, i, up, func(ed *Editor) { l.OffText = false; ed.enterAt(listHost{h}, up, 0) })
}

// crossFrom is cross from item i.
func (l *List) crossFrom(h port.Host, i int, up bool, enter func(ed *Editor)) bool {
	step := 1
	if up {
		step = -1
	}
	for j := i + step; j >= 0 && j < l.snap.Len(); j += step {
		it := l.snap.Item(j)
		if it.Kind != TextWindow {
			continue
		}
		ed := l.editor(it)
		if ed == nil || ed.noLines() {
			continue
		}
		l.setFocus(h, it.ID)
		enter(ed)
		h.Invalidate()
		return true
	}
	return false
}

// CancelPress is Editor.CancelPress for the item a press began in.
func (l *List) CancelPress() {
	if le := l.eds[l.capture]; le != nil {
		le.ed.CancelPress()
	}
	l.capture, l.edgeLast, l.edgeRedo = 0, time.Time{}, false
	l.lane.grip.on = false
}

// headHitAt is the one header hit-testing function for both real header rows
// and pinned header copies (UnderAt, pointer, InLane): it returns the hit
// cell at p (if any), the header item's ID (0 when p is not on any header),
// and the pinned header record if p landed on a pinned copy.
func (l *List) headHitAt(p port.Point) (hit *headHit, headID ItemID, pn *listPin) {
	if pn = l.onPin(p); pn != nil {
		for i := pn.from; i < pn.to; i++ {
			if h := &l.hits[i]; inRect(h.r, p) {
				return h, pn.id, pn
			}
		}
		return nil, pn.id, pn
	}
	for i := range l.hits {
		if h := &l.hits[i]; !h.pinned && inRect(h.r, p) {
			return h, h.id, nil
		}
	}
	if v := l.visAt(p); v != nil && !v.text {
		if it, _, ok := l.item(v.id); ok && it.Kind == Header {
			return nil, v.id, nil
		}
	}
	return nil, 0, nil
}

// headPress handles a press on a header row (real or pinned) found by
// headHitAt. Only plain primary presses act: modifiers and non-primary
// buttons do nothing. On a file header (HeadFile, real or pinned) of a list
// with OnPathClick set (review, results, tours), only its cells (path, fold,
// tick, buttons) act; the rest of the row does nothing. Lists without
// OnPathClick (such as git's file list before the first review) still deliver
// whole-row HeadFile presses through OnHeadPress. On a pinned copy of any
// header, only its cells (and CellPlace double-click) act; clicking elsewhere
// on the pin does nothing.
func (l *List) headPress(h port.Host, ev port.PointerEvent, hit *headHit, headID ItemID, pn *listPin) {
	if ev.Mods != 0 || ev.Button != port.ButtonPrimary {
		return
	}
	if hit != nil && hit.action != "" {
		isPath := hit.role == CellDir || hit.role == CellPath
		if isPath && ev.Clicks > 1 && l.pathClickID == hit.id {
			return // click 1 already opened this header's path; a double-click must not open twice
		}
		if isPath && l.OnPathClick != nil {
			l.pathClickID = hit.id
			l.OnPathClick(h, hit.id, pn != nil)
			h.Invalidate()
			return
		}
		if l.OnAction != nil {
			if isPath {
				l.pathClickID = hit.id
			}
			l.OnAction(h, hit.id, hit.action)
			if pn != nil {
				// Pinned fold/tick holds the header where the pin painted it: no jump.
				l.hold = &listHold{id: pn.id, y: pn.y}
			} else if !isPath {
				// what the press changed keeps the row under the
				// pointer (R33), not the caret's line: a second press
				// lands on the same control. A hold the pane asked
				// for in OnAction (HoldLine, HoldItem) is kept.
				l.Hold()
			}
		}
		h.Invalidate()
		return
	}
	if hit != nil && hit.role == CellPlace && ev.Clicks == 2 && l.OnPlaceDouble != nil {
		if l.OnPlaceDouble(h, hit.id) {
			h.Invalidate()
			return
		}
	}
	if pn == nil {
		if it, _, ok := l.item(headID); !ok || it.Head == nil || it.Head.Kind != HeadFile || l.OnPathClick == nil {
			if ev.Clicks == 2 && l.OnHeadDouble != nil && l.OnHeadDouble(h, headID) {
				h.Invalidate()
				return
			}
			if l.OnHeadPress != nil && l.OnHeadPress(h, headID) {
				h.Invalidate()
				return
			}
		}
	}
}

func (l *List) pointer(h port.Host, ev port.PointerEvent) {
	l.ptr, l.ptrIn = ev.Pos, true
	if l.lanePointer(h, ev) {
		return // the scrollbar's: never an item's (listlane.go)
	}
	switch ev.Kind {
	case port.PointerPress:
		if ev.Clicks <= 1 {
			l.pathClickID = 0
		}
		was := l.OffText
		l.capture, l.OffText, l.Refused = 0, true, false
		l.revealOn = false // a press acts on what is painted: a reveal not yet shown is taken back
		if hit, headID, pn := l.headHitAt(ev.Pos); headID != 0 {
			l.headPress(h, ev, hit, headID, pn)
			return
		}
		v := l.visAt(ev.Pos)
		if v == nil || !v.text {
			return
		}
		if l.foldedSince(v.id) {
			l.say("Row folded — try again")
			return
		}
		le := l.eds[v.id]
		if le == nil || le.ed.noLines() {
			return // no line of its own here ("shown above"): nothing to press
		}
		p := port.Point{X: ev.Pos.X, Y: ev.Pos.Y - v.vt}
		key, note := le.ed.NoteRowAt(p)
		if note && l.OnNote != nil && l.OnNote(h, v.id, key) {
			h.Invalidate()
			return
		}
		if key, row, ok := le.ed.BlockRowAt(p); ok && l.OnBlock != nil {
			mark, _ := le.ed.MarkAt(p)
			if l.OnBlock(h, v.id, le.ed, key, row, mark, ev.Mods) {
				h.Invalidate()
				return
			}
		}
		l.OffText = was // a +, a gutter mark, an expand control or a box of a line is code: it never sets it
		if above, ok := le.ed.ExpandAt(p); ok && l.OnExpand != nil && ev.Mods == 0 && ev.Button == port.ButtonPrimary {
			// the line beside the control stays put; the new lines come in
			// on the side asked for (as a head's ↑ ↓, FASTLANE 2). Only a
			// plain primary press, as the comment button's (btnPress): a
			// shift-, cmd- or other button's press goes on to the gutter.
			l.HoldLine(v.id, !above)
			l.OnExpand(h, v.id, above)
			h.Invalidate()
			return
		}
		if _, _, ok := le.ed.BoxAt(p); ok && l.OnBox != nil && l.OnBox(h, v.id, p) {
			h.Invalidate()
			return
		}
		if ev.Clicks == 2 && ev.Mods == 0 && ev.Button == port.ButtonPrimary && l.OnLineNumDouble != nil {
			if line, ok := le.ed.LineNumAt(p); ok && l.OnLineNumDouble(h, v.id, le.ed, line) {
				h.Invalidate()
				return
			}
		}
		if line, ok := le.ed.GutterAt(p); ok && l.OnGutter != nil {
			mark, _ := le.ed.MarkAt(p)
			if l.OnGutter(h, v.id, le.ed, line, mark) {
				h.Invalidate()
				return
			}
		}
		_, _, box := le.ed.BoxAt(p)
		l.setFocus(h, v.id)
		l.capture, l.dragPos, l.edgeLast = v.id, ev.Pos, time.Time{}
		ev.Pos = p
		le.ed.gesture.on = false // set again by a press that puts the caret
		le.ed.Event(listHost{h}, ev)
		l.OffText = note || l.OffText && (box || ev.Mods == 0 && !le.ed.gesture.on) // cleared by the caret put
	case port.PointerDrag, port.PointerRelease:
		le := l.eds[l.capture]
		l.dragPos = ev.Pos
		if ev.Kind == port.PointerRelease {
			defer func() { l.capture, l.edgeLast = 0, time.Time{} }()
		}
		if le == nil {
			return
		}
		for _, v := range l.vis {
			if v.id == l.capture {
				ev.Pos.Y -= v.vt
				le.ed.Event(listHost{h}, ev)
				return
			}
		}
		if ev.Kind == port.PointerRelease {
			// the item pressed was scrolled out of view: its gesture
			// ends with nothing selected further or commented on
			le.ed.CancelPress()
			h.Invalidate()
		}
	case port.PointerMove:
		l.mouse = true
		mark := ""
		over := ItemID(0)
		var at port.PointerEvent
		if v := l.visAt(ev.Pos); v != nil && v.text && l.onPin(ev.Pos) == nil {
			if le := l.eds[v.id]; le != nil && !le.ed.noLines() {
				at = ev
				at.Pos = port.Point{X: ev.Pos.X, Y: ev.Pos.Y - v.vt}
				mark, _ = le.ed.MarkAt(at.Pos)
				over = v.id
			}
		}
		// the comment button follows the pointer, in the item it is over
		l.hoverItem(h, over, at)
		if mark != l.hover {
			l.hover = mark
			if l.OnHover != nil {
				l.OnHover(mark)
			}
			h.Invalidate()
		}
	case port.PointerLeave:
		l.PointerGone(h)
	}
}

// foldedSince reports whether text item id, painted in the last frame, is
// folded in the source now: a press on it has nothing to be on, and would
// hand the caret to the text below (keepFocusShown).
func (l *List) foldedSince(id ItemID) bool { return l.itemNow(id).Folded }

// ---------------------------------------------------------------- the input method

// endComposition ends a composition open in ed before the List lets ed go
// (an item gone, an editor not kept): cancelled, nothing of it lands, and
// the strip says why. An editor that is made again takes its composition
// instead (takeComposition); none is ever kept half, its cursors without it.
func (l *List) endComposition(ed *Editor, why string) {
	ed.sync()
	if ed.composing() {
		ed.cancelComposition("input method: composition cancelled: " + why)
	}
	l.sayIME(ed)
}

// sayIME says, once, the line a composition cancelled in ed left (an agent's
// edit touched it, or the List let its editor go).
func (l *List) sayIME(ed *Editor) {
	if line := ed.takeIMELine(); line != "" {
		l.say(line)
	}
}

// beforeText is the List's part before typed text reaches its focused
// item: the text never lands on a line the item does not show.
func (l *List) beforeText() {
	if l.shaper != nil && l.snap != nil {
		l.settle(noHost{})
	}
}

// caretGeom is the caret of e, the focused item's editor, in the List's
// coordinates, for the candidate window.
func (l *List) caretGeom(e *Editor) (g port.CaretGeom, ok bool) {
	for _, v := range l.vis {
		if v.id == l.focusID && v.text {
			g, ok = e.CaretGeom()
			g.Baseline += v.vt
			return g, ok
		}
	}
	return g, false
}

// ---------------------------------------------------------------- for panes, scripts and tests

// ReaderRow returns the item whose row the reader is at, by what the last
// frame painted: the row under the pointer (when below the pins), or the
// first row wholly in view below the pins, skipping a pinnable header row
// whose own group or card has a whole row visible in [pinBottom, size.Y).
func (l *List) ReaderRow() (ItemID, bool) {
	if hd := l.holdRowSkip(true); hd != nil {
		return hd.id, true
	}
	return 0, false
}

// Painted returns the snapshot of the source that the last frame painted:
// what a press is aimed at. The source may have moved on since.
func (l *List) Painted() SourceSnapshot { return l.snap }

// Focused returns the item that has the caret and its editor, if any.
func (l *List) Focused() (ItemID, *Editor) { return l.focusID, l.focusEd() }

// HasFocus reports whether the list was last told it has the keyboard
// (a FocusEvent).
func (l *List) HasFocus() bool { return l.focused }

// EditorOf returns the editor of text item id, making it if the item
// exists and a frame was painted. An item folded when painted and opened
// since (find opening the fold of its match) has its editor now: the
// next frame keeps it (take: same item, same document), so the caret a
// host puts there before that frame is not lost.
func (l *List) EditorOf(id ItemID) *Editor {
	if l.snap == nil {
		return nil
	}
	it, _, ok := l.item(id)
	if !ok || it.Folded || (it.Text != nil && it.Text.Doc == nil && it.Text.EnsureDoc != nil) {
		it = l.itemNow(id)
		if it.ID == 0 {
			return nil
		}
	}
	return l.editor(it)
}

// itemNow is item id as the source has it now (Item{} if gone).
func (l *List) itemNow(id ItemID) Item {
	if l.Src == nil {
		return Item{}
	}
	now := l.Src.Snapshot()
	if idx, ok := now.(Indexed); ok {
		if i, found := idx.Index(id); found {
			return now.Item(i)
		}
		return Item{}
	}
	for i := range now.Len() {
		if it := now.Item(i); it.ID == id {
			return it
		}
	}
	return Item{}
}

// FocusItem gives item id the caret. A folded item takes none, one folded
// since the last frame neither.
func (l *List) FocusItem(h port.Host, id ItemID) {
	if l.EditorOf(id) != nil && !l.foldedSince(id) {
		l.setFocus(h, id)
		l.OffText = false
	}
}

// Unfocus takes the caret from every item: no item has the keys.
func (l *List) Unfocus(h port.Host) { l.setFocus(h, 0) }

// ActionPoint returns a point to press for the action of a header cell of
// item id, as painted in the last frame.
func (l *List) ActionPoint(id ItemID, action string) (port.Point, bool) {
	for _, hit := range l.hits {
		if hit.id == id && hit.action == action {
			return port.Point{X: (hit.r.Min.X + hit.r.Max.X) / 2, Y: (hit.r.Min.Y + hit.r.Max.Y) / 2}, true
		}
	}
	return port.Point{}, false
}

// PathRects returns the hit rects of the path cells (CellDir, CellPath) of
// header item id as painted in the last frame (real row or pinned copy).
func (l *List) PathRects(id ItemID) []port.Rect {
	var out []port.Rect
	for _, hit := range l.hits {
		if hit.id == id && hit.action != "" && (hit.role == CellDir || hit.role == CellPath) {
			out = append(out, hit.r)
		}
	}
	return out
}

// PlaceRect returns the hit rect of the item heading's name (CellPlace) of
// header item id as painted in the last frame (real row or pinned copy).
func (l *List) PlaceRect(id ItemID) (port.Rect, bool) {
	for _, hit := range l.hits {
		if hit.id == id && hit.role == CellPlace {
			return hit.r, true
		}
	}
	return port.Rect{}, false
}

// ItemRect returns where item id was painted in the last frame.
func (l *List) ItemRect(id ItemID) (port.Rect, bool) {
	for _, v := range l.vis {
		if v.id == id {
			return port.R(0, v.top, l.size.X, v.top+v.h), true
		}
	}
	return port.Rect{}, false
}

// TextAt is the item whose text the last frame painted under p (a point of
// the List), its editor, and p in that editor's coordinates.
func (l *List) TextAt(p port.Point) (ItemID, *Editor, port.Point, bool) {
	if _, headID, _ := l.headHitAt(p); headID != 0 {
		return 0, nil, port.Point{}, false
	}
	v := l.visAt(p)
	if v == nil || !v.text || l.eds[v.id] == nil || l.eds[v.id].ed.noLines() {
		return 0, nil, port.Point{}, false
	}
	return v.id, l.eds[v.id].ed, port.Point{X: p.X, Y: p.Y - v.vt}, true
}

// TextOrigin returns the top of what item id's editor painted in the last
// frame: add it to a point of that editor to get a point of the List.
func (l *List) TextOrigin(id ItemID) (float32, bool) {
	for _, v := range l.vis {
		if v.id == id && v.text {
			return v.vt, true
		}
	}
	return 0, false
}

// CommentButton reports the comment button the last frame painted in an
// item in view (Editor.CommentButton): the item, the line (from 0), a
// point on it in list coordinates, and whether it is a selection's.
func (l *List) CommentButton() (id ItemID, line int, at port.Point, sel, ok bool) {
	for _, v := range l.vis {
		le := l.eds[v.id]
		if !v.text || le == nil {
			continue
		}
		if ln, p, s, has := le.ed.CommentButton(); has && p.Y >= 0 && p.Y < v.vh && p.Y+v.vt >= l.pinBottom() { // under a pin: none (its press is the pin's)
			return v.id, ln, port.Point{X: p.X, Y: p.Y + v.vt}, s, true
		}
	}
	return 0, 0, port.Point{}, false, false
}

// ExpandHot is Editor.ExpandHot for the items in view.
func (l *List) ExpandHot() (above, ok bool) {
	above, _, ok = l.ExpandHotCount()
	return above, ok
}

// ExpandHotCount is ExpandHot with the count of lines that control would
// show (Editor.ExpandCount): the pane's hint says it.
func (l *List) ExpandHotCount() (above bool, n int, ok bool) {
	for _, v := range l.vis {
		if le := l.eds[v.id]; v.text && le != nil {
			if above, ok := le.ed.ExpandHot(); ok {
				return above, le.ed.ExpandCount(above), true
			}
		}
	}
	return false, 0, false
}

// ExpandControl is where the last frame painted text item id's expand
// control of direction above, as a point on it in List coordinates.
func (l *List) ExpandControl(id ItemID, above bool) (port.Point, bool) {
	for _, v := range l.vis {
		if le := l.eds[v.id]; v.id == id && v.text && le != nil {
			if p, ok := le.ed.ExpandControl(above); ok && p.Y >= 0 && p.Y < v.vh && p.Y+v.vt >= l.pinBottom() { // under a pin: none (its press is the pin's)
				return port.Point{X: p.X, Y: p.Y + v.vt}, true
			}
		}
	}
	return port.Point{}, false
}

// CommentButtonHot is Editor.CommentButtonHot for the items in view.
func (l *List) CommentButtonHot() bool {
	for _, v := range l.vis {
		if le := l.eds[v.id]; v.text && le != nil && le.ed.CommentButtonHot() {
			return true
		}
	}
	return false
}

// PaintedMark is a gutter mark as the last frame painted it: the item, the
// line (from 0) it is on, its ID, and a point on it in list coordinates.
type PaintedMark struct {
	Item ItemID
	Line int
	ID   string
	At   port.Point
}

// PaintedMarks returns the gutter marks of lines the last frame painted,
// in the order of the items, then of the lines.
func (l *List) PaintedMarks() []PaintedMark {
	var out []PaintedMark
	for _, v := range l.vis {
		le := l.eds[v.id]
		if !v.text || le == nil {
			continue
		}
		var its []PaintedMark
		for _, d := range le.ed.drawn {
			p := port.Point{X: d.x, Y: (d.r.Min.Y + d.r.Max.Y) / 2}
			if p.Y < 0 || p.Y >= v.vh || p.Y+v.vt < l.pinBottom() { // under a pin: its press is the pin's
				continue
			}
			line, ok := le.ed.lineAt(p, false)
			if !ok {
				continue // a removed row's mark
			}
			for _, id := range d.ids { // a line's one mark stands for each of them
				its = append(its, PaintedMark{Item: v.id, Line: line, ID: id, At: port.Point{X: p.X, Y: p.Y + v.vt}})
			}
		}
		sort.SliceStable(its, func(i, j int) bool { return its[i].Line < its[j].Line })
		out = append(out, its...)
	}
	return out
}

// MarkPoint returns a point on the gutter mark id as the last frame drew
// it in an item in view.
func (l *List) MarkPoint(id string) (port.Point, bool) {
	for _, v := range l.vis {
		le := l.eds[v.id]
		if !v.text || le == nil {
			continue
		}
		if p, ok := le.ed.MarkPoint(id); ok && p.Y >= 0 && p.Y < v.vh && p.Y+v.vt >= l.pinBottom() {
			return port.Point{X: p.X, Y: p.Y + v.vt}, true
		}
	}
	return port.Point{}, false
}

// BlockRowPoint returns a point (in the list) on the gutter of the first
// row of a row block in view that match accepts, in the text item it is in.
func (l *List) BlockRowPoint(match func(id ItemID, key uint64, row int, text string) bool) (port.Point, bool) {
	for _, v := range l.vis {
		le := l.eds[v.id]
		if !v.text || le == nil {
			continue
		}
		id := v.id
		if p, ok := le.ed.BlockRowPoint(func(key uint64, row int, text string) bool { return match(id, key, row, text) }); ok && p.Y < v.vh {
			return port.Point{X: p.X, Y: p.Y + v.vt}, true
		}
	}
	return port.Point{}, false
}

// NotePoint is a point on the first Note row painted in the last frame
// whose text match accepts (list coordinates).
func (l *List) NotePoint(match func(id ItemID, key uint64, text string) bool) (port.Point, bool) {
	for _, v := range l.vis {
		le := l.eds[v.id]
		if !v.text || le == nil {
			continue
		}
		id := v.id
		if p, ok := le.ed.NoteRowPoint(func(key uint64, text string) bool { return match(id, key, text) }); ok && p.Y < v.vh {
			return port.Point{X: p.X, Y: p.Y + v.vt}, true
		}
	}
	return port.Point{}, false
}

// Dump returns what the last frame showed, one string per row: header
// rows as their cells, text rows with their line numbers, removed rows
// with a minus. For tests and for reading a frame without pixels.
func (l *List) Dump() []string {
	var out []string
	for _, v := range l.vis {
		it := l.snap.Item(v.idx)
		if it.Kind == Header && it.Head != nil {
			var b strings.Builder
			b.WriteString(headNames[it.Head.Kind])
			fold := ""
			// a box first, as it is drawn wherever it is listed (layHead)
			mk := slices.IndexFunc(it.Head.Cells, func(c HeadCell) bool { return c.Role == CellMark })
			if mk >= 0 {
				b.WriteString(" (" + markNames[it.Head.Cells[mk].Mark] + ")")
			}
			for i, cl := range it.Head.Cells {
				if i == mk {
					continue
				}
				switch cl.Role {
				case CellFold: // named last, and only open: a folded head's count says it; a nameless one (a file's) is not named
					if !it.Head.Folded && cl.Text != "" {
						fold = " " + cl.Text
					}
					continue
				case CellSpring:
					continue
				case CellMark:
					b.WriteString(" (" + markNames[cl.Mark] + ")")
				case CellReason, CellSuspicion, CellButton:
					b.WriteString(" [" + cl.Text + "]")
				default:
					b.WriteString(" " + cl.Text)
				}
			}
			out = append(out, b.String()+fold)
			continue
		}
		le := l.eds[v.id]
		if le == nil {
			continue
		}
		out = append(out, le.ed.dumpWindow(ToUnits(float64(v.vt-v.top)), ToUnits(float64(v.vh)))...)
	}
	return out
}

var headNames = [...]string{HeadNotice: "note:", HeadBanner: "banner:", HeadLane: "lane:", HeadFile: "file:", HeadItem: "item:"}
var markNames = [...]string{MarkOpen: "open", MarkDone: "done", MarkChanged: "changed", MarkBlocked: "blocked"}

// dumpWindow is the lines the editor shows in the h Units from skip Units
// into its window, blocks included, as text.
func (e *Editor) dumpWindow(skip, h Units) []string {
	e.sync()
	hs := e.heights()
	wt, _ := e.winSpan()
	n := e.text.LineCount()
	f, last := 0, n-1
	if e.windowed() {
		f, last = e.win.First, e.win.Last
	}
	blocks := func(line int, below bool) (out []string) {
		if !e.windowed() {
			return nil
		}
		for _, b := range e.win.Blocks {
			if b.Line == line && b.Below == below {
				for _, t := range b.Lines {
					if b.Note {
						out = append(out, "  · "+t)
						continue
					}
					out = append(out, "  − \t"+t) // no number (note 14 §7.2)
				}
			}
		}
		return out
	}
	if e.windowed() && e.win.Hide { // no line: its blocks only
		return append(blocks(f, false), blocks(f, true)...)
	}
	var out []string
	for i := f; i <= last && i < n; i++ {
		top := hs.Top(i) - wt
		if top+hs.Height(i) <= skip || top >= skip+h {
			continue
		}
		out = append(out, blocks(i, false)...)
		out = append(out, e.dumpBoxes(i, true)...)
		out = append(out, "    "+strconv.Itoa(i+1)+"\t"+e.line(i))
		out = append(out, blocks(i, true)...)
		out = append(out, e.dumpBoxes(i, false)...)
	}
	return out
}
