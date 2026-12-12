// Package decor holds what a pane may ask the text view to paint besides the
// text: backgrounds behind a range, behind whole lines, and a bar in the
// gutter. It is data only. The view asks for it once a frame, for the
// snapshot that frame paints (view.Editor.Decor), so nothing here is kept
// across an edit.
package decor

import "github.com/somefunprojects/kaagaz/port"

// Span decorates the bytes [From, To) of the snapshot it was made for. A
// colour of zero paints nothing.
type Span struct {
	From, To int
	// Bg is painted behind the text of the range, like a selection.
	Bg port.Color
	// Underline is painted as a hairline beneath the text of the range.
	Underline port.Color
	// LineBg is painted across every row of every line the range meets.
	LineBg port.Color
	// Bar is a narrow bar at the gutter's inner edge beside those lines.
	Bar port.Color
	// Dot is a small triangle where Bar goes, on an edge of the line From is
	// on: its top when From is the line's start, else its bottom. It marks
	// a place between lines where lines were removed, so it is drawn for an
	// empty span too. On a non-empty span (old lines replaced by the range)
	// it sits at the top of the range's first line, beside its Bar; only an
	// empty span with a Dot means nothing but removed lines are there.
	Dot port.Color
	// BarKey, if non-zero, makes the span's gutter Dot or Bar a clickable
	// change target (view.Editor.ChangeHitAt) identified by this key.
	BarKey uint64
	// DotOpen marks a Dot whose removed-lines block is currently open (the
	// open block itself draws the downward toggle triangle at its top seam).
	DotOpen bool
	// Blanks draws every space and tab of the range visibly and faintly: a
	// space as "·", a tab as "→" (view/tabs.go), changing no column. The
	// review pane sets it on blanks a change added (reviewdoc.ShownBlanks).
	Blanks bool
	// Tick, if set, is what the span is in the scrollbar's lane (TickChange,
	// TickFind): a view with a lane ticks the row of From in that role's
	// colour, whatever else the span paints (it may paint nothing else).
	Tick string
	// Tail, if non-empty, is faint text painted after the end of the line
	// From is on (on its last visual row), clipped to the text area. It is
	// not part of the buffer: carets, selections, find and copy ignore it,
	// and a press on it lands at the line's end.
	Tail string
	// TailBg, if non-zero, fills a rounded pill behind Tail.
	TailBg port.Color
}

// Tick roles of a span (Span.Tick). The colours are the view's theme's.
const (
	TickChange = "change" // a line changed against the review's base
	TickFind   = "find"   // a find match, or a search hit
)

// MarkShape is the drawn shape of a gutter mark. The shape, not the
// colour, says what the mark means (note 12, I25); note 14 §3: yours are
// round, the agent's square (view.DrawMark draws them).
type MarkShape uint8

const (
	MarkRing    MarkShape = iota // a ring: yours, a draft
	MarkDot                      // a disc: yours, sent
	MarkCheck                    // check mark
	MarkRingDot                  // ring with a dot
	MarkStruck                   // ring struck through
	MarkSquare                   // a 7 px square: the agent's
)

// MarkDiamond is the old name of MarkRing (the draft's mark was a diamond
// before note 14).
const MarkDiamond = MarkRing

// Mark is a mark in the gutter beside the line the byte From is on. Active
// marks are drawn stronger (their range is the tinted one).
type Mark struct {
	From, To int
	Shape    MarkShape
	Color    port.Color
	Active   bool
	// ID is the owner's name for what the mark stands for (a comment).
	ID string
	// Block, if not 0, puts the mark beside row Row of the windowed
	// editor's row block with that Key (view.RowBlock: a removed line)
	// instead of beside a line of the buffer; From and To are then unused.
	Block uint64
	Row   int
}
