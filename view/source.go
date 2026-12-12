package view

import (
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/view/decor"
)

// ItemID names one item of a display source. IDs are stable for the life of
// the source.
type ItemID uint64

// ItemKind says what an item is. Only TextWindow exists so far; blocks,
// headers and gaps arrive with the composite document (note 06).
type ItemKind uint8

const (
	TextWindow ItemKind = iota
	// Header is an owned row: cells of text and drawn controls, no buffer
	// text and no caret. A List paints it; a single editor never sees one.
	Header
)

// DocPos is a position in a display source: an item and a byte offset in
// that item's buffer. Positions are never flattened into one text.
type DocPos struct {
	Item ItemID
	Off  int
}

// Item is one entry of a source snapshot.
type Item struct {
	ID   ItemID
	Kind ItemKind
	// Buffer is the text of a TextWindow item, at one revision. The window
	// is the whole buffer; excerpt bounds (a marker pair) come with the
	// composite document.
	Buffer *buffer.Snapshot
	// Text is set for a TextWindow item of a composite source: the
	// document to paint and edit, and which of its lines.
	Text *TextItem
	// Head is set for a Header item.
	Head *HeadRow
	// EstLines is the number of rows a TextWindow item is taken to have
	// until it is laid out.
	EstLines int
	// Card groups rows: the ID of the item head this row or text belongs
	// under (the head's own ID on the head; 0 for a row of no item). A
	// style may draw a group as one card; nothing else depends on it.
	Card ItemID
	// Folded: the item is collapsed under its card's head (a reviewed item
	// that folded, R69a). The List lays it out at no height, makes it no
	// editor and paints none of it: it is in no frame's PaintedItems.
	Folded bool
}

// TextItem is the text of one item of a composite source: an excerpt of a
// document. The document is the file's own (its buffer, history and save
// state), or an owned read-only one.
type TextItem struct {
	Doc *Document
	// EnsureDoc, if set and Doc is nil, materializes Doc (and may populate
	// Decor) on first access.
	EnsureDoc func() *Document
	// Window and OwnEdit are Editor.Window and Editor.OwnEdit; a nil
	// Window shows the whole document.
	Window  func(snap *buffer.Snapshot) (Window, bool)
	OwnEdit func(snap *buffer.Snapshot, first, last int)
	// Path names the file for the pane's hooks ("" for owned text).
	Path string
	// Locked, if set, is why the text cannot be edited here.
	Locked string
	// Main: the item is its file's main editor (a file entered whole from a
	// multibuffer, R60d): its cmd-Z is that file's and takes one press for
	// a change it painted whole (Editor.fileUndo), not the List's.
	Main bool
	// UndoRefused is Editor.UndoRefused.
	UndoRefused func(why string, line int)
	// Reveal, if set, makes the item show lines first..last (from 0) of
	// snap, the head: it unfolds the item and grows its window just enough
	// (a List's undo, R51, of a change no item shows). It reports whether
	// it did; the source then hands over a new snapshot or the window says
	// so when asked again.
	Reveal func(snap *buffer.Snapshot, first, last int) bool
	// Decor, if set, decorates the item's text (Editor.Decor): what the
	// source knows of it, such as which lines are new.
	Decor func(snap *buffer.Snapshot, from, to int) []decor.Span
	// More, if set, says how many lines of snap the item could still show
	// above its first line and below its last (an excerpt short of its
	// file, up to what another item shows if the source says so): its edge
	// rows carry the expand control (Editor.More, List.OnExpand).
	More func(snap *buffer.Snapshot) (above, below int)
	// Moves promises that the item's Window, its Decor and the List's
	// Decor for it move with the text: an edit that leaves the window's
	// lines and the line ends around them alone gives the same window,
	// moved by the lines put in or taken out above it, and the same ticks
	// in it (anything else they depend on is in the List's LaneKey or goes
	// through Rewindow). The List's lane then keeps those ticks across such
	// an edit instead of asking them again (listlane.go, keepTicks); the
	// List's Marks are asked again all the same. A window of fixed lines,
	// or one clipped by its neighbours, does not move.
	Moves bool
	// Loading, if set, says whether what the item shows of snap, bytes
	// [from, to) (its window's lines), is not yet known to be decorated
	// as it is (the source still works it out off the UI goroutine). Asked
	// as the item paints: while true it paints "loading…" in place of its
	// text, no line of it shown as settled, whatever excerpt the source
	// committed.
	Loading func(snap *buffer.Snapshot, from, to int) bool
}

// HeadKind is what a header row is: it picks the row's style tokens.
type HeadKind uint8

const (
	HeadNotice HeadKind = iota // a line of the document's own text
	HeadBanner                 // a line that must not be missed
	HeadLane
	HeadFile
	HeadItem
)

// CellRole is what a cell of a header row is: it picks the cell's style.
type CellRole uint8

const (
	CellText CellRole = iota
	CellDim
	CellTitle     // a lane's name
	CellDir       // the directory part of a path
	CellPath      // the file name
	CellPlace     // where in the file ("func Key"); one row even in a head that wraps, cut at its end
	CellReason    // a reason for the item's place: a hint, drawn dim
	CellSuspicion // a reason that asks for care
	CellAdded     // "+3"
	CellRemoved   // "−1"
	CellMark      // the drawn mark control; Mark says which
	CellButton    // a drawn button; Action names what it does
	CellSpring    // empty: the cells after it are set against the right edge
	// CellFold is a head's fold control, its first cell: a chevron in the
	// row's left margin (no other cell moves), down while what the head
	// heads is shown, right while it is folded (HeadRow.Folded). Its target
	// is the head's full height and at least ListStyle.FoldW wide. Text
	// names it for scripts; it is never painted.
	CellFold
	CellWords // an agent's words (a tour's): as CellText, in ListStyle.WordsFont
)

// MarkState is the state a mark control shows, by shape.
type MarkState uint8

const (
	MarkOpen    MarkState = iota // a ring: not reviewed
	MarkDone                     // a filled disc with a check: reviewed
	MarkChanged                  // a ring with a dot: changed since
	MarkBlocked                  // a struck ring: cannot be marked
)

// HeadCell is one cell of a header row.
type HeadCell struct {
	Role CellRole
	Text string
	// Action, if set, makes the cell a pointer target: a press reports it
	// (List.OnAction).
	Action string
	Mark   MarkState
	// Code, if set on a CellPlace, paints Text in Go code colours (on the
	// single shaped line, cut with "…" at the row's width) and yields room on
	// its row so counts and badges keep their place.
	Code bool
}

// HeadRow is an owned row. It says what the row is and holds (kinds,
// roles, counts), never how it looks: a List draws it from its ListStyle,
// and another style can draw the same rows as a bar with progress, a card
// header or tags without the source changing.
type HeadRow struct {
	Kind  HeadKind
	Cells []HeadCell
	// Wrap: what the cells say goes on as many rows as it takes at the
	// view's width. Without it the row is one row, cut at the side.
	Wrap bool
	// Done, Lapsed and Total are a lane's progress as numbers (a HeadLane
	// row): items reviewed, items whose mark lapsed, items in all.
	Done, Lapsed, Total int
	// Folded: the rows under this head are folded (Item.Folded), and its
	// cells end saying so (R69).
	Folded bool
	// Reviewed: the item is reviewed; its words are drawn in the done grey
	// (R69: it stays open unless the person folds it).
	Reviewed bool
}

// DisplaySource is what a view renders: an ordered list of items. A file
// tab is a one-item source (SingleBuffer); a composite document will be a
// many-item one. The view reaches text only through Snapshot, so the same
// code paints both.
type DisplaySource interface {
	// Snapshot returns the items as they are now. It must be cheap (the
	// view calls it for every event and frame) and the result immutable.
	Snapshot() SourceSnapshot
}

// SourceSnapshot is the immutable state of a source at one moment.
type SourceSnapshot interface {
	Len() int
	Item(i int) Item
}

// SingleBuffer is the source of a file tab: one TextWindow over a whole
// buffer, no header.
type SingleBuffer struct{ Buf *buffer.Buffer }

// SingleItem is the ID of the only item of a SingleBuffer.
const SingleItem ItemID = 1

func (s SingleBuffer) Snapshot() SourceSnapshot { return singleSnap{s.Buf.Snapshot()} }

type singleSnap struct{ s *buffer.Snapshot }

func (singleSnap) Len() int { return 1 }
func (s singleSnap) Item(int) Item {
	return Item{ID: SingleItem, Kind: TextWindow, Buffer: s.s}
}
