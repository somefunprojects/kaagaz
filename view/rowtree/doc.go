// Package rowtree is the vertical layout of one text window: which pixel
// rows each buffer line occupies, and what sits between the lines.
//
// A Tree is keyed by buffer line and answers, in O(log n):
//
//   - the y of a line, of a wrap row within it, and of a block; the height
//     of a line and of the whole window;
//   - which line, wrap row and offset within the row lie at a given y;
//   - conversions between a row number and (line, wrap row).
//
// # What it stores
//
// Every line has a wrap row count (1 unless set), a row height (the tree's
// default unless set) and a fold depth. A line's text is rows × row height
// tall. Consecutive lines that agree on all three and have no blocks
// between them are one tree node, so a plain file of any length is a single
// node, and the tree grows with the number of exceptions, not of lines.
//
// A line may have zero wrap rows. It then has no height but is not hidden:
// its blocks still show, and none of the fold rules apply to it. This is
// for layouts in which rows and source lines do not coincide: a paragraph
// wrapped as one flow gives each line the rows that start in it, which for
// a line that begins in the middle of a row is none; and a widget that
// stands in for a range of lines, the first included, is a block above the
// first of them with all of them set to zero rows (SetWraps).
//
// Folds. Fold(first, last) hides lines first+1..last: they keep their wrap
// count and row height but take no rows and no height. Line first, the
// header, stays visible with its own rows; the view draws the fold
// placeholder at the end of the header's last row, so a fold never adds a
// row of its own. Folds nest by depth: a line is hidden while any fold
// covers it. Line 0 is never hidden, and the line above a stretch of
// hidden lines always has at least one row: every hidden line has a header
// with a row to draw the placeholder on. An edit that would leave hidden
// lines under a visible line without rows (zero rows for a header, a fold
// under a line without rows, an Unfold that shows such a line and not the
// lines after it) is refused with ErrHeaderRows; see Errors below.
//
// Blocks are items of any pixel height attached above or below a line:
// comment threads, file headers, tour notes. Each has a stable BlockID.
// Around one line, top to bottom: its Above blocks, its text rows, its
// Below blocks; blocks on the same side are ordered by (Order, ID). A block
// on a hidden line is kept but takes no height until the line shows again.
//
// # Edits
//
// A Tree is an immutable value. Every edit returns a new Tree that shares
// all untouched nodes with the old one, so a painter can keep reading a
// snapshot while the next edit is computed; taking a snapshot is copying
// the Tree. A Tree may be read from several goroutines at once.
//
// Splice(at, del, ins) follows a buffer change: del lines are removed at
// line at and ins new lines put there. The new lines have one row at the
// default height, unless the lines on both sides of them have no rows:
// then they have none either, as they are inside a flow or behind a widget
// (hidden or not; the fold depth is decided separately, below). The caller
// that gave the neighbours zero rows gives the new lines theirs when it
// lays the range out again. What was attached to the removed lines:
//
//   - Wrap counts and row heights go with their lines.
//   - Blocks never go, and never jump over a line that stays. They move
//     to the gap: an Above block onto the line after it (line at, the
//     first new line if there are new lines), a Below block onto the line
//     before it (line at+ins-1, the last new line if there are new lines).
//     Either way the block is drawn where the removed lines were. At the
//     start or end of the window the gap has a line on one side only; that
//     line takes all the blocks, and those that had to change side to get
//     there report their new Side. Moved blocks are merged into the blocks
//     already there in (Order, ID) order. If no lines remain at all, the
//     blocks stay in the tree, stacked Above ones first, and attach to the
//     first lines inserted later: Above blocks to the first of them, Below
//     blocks to the last.
//   - Hidden lines that are removed are simply gone. If a visible line was
//     removed and the line now following the gap is hidden, the fold lost
//     its header: the hidden lines after the gap, up to the next visible
//     line, are shown. New lines are hidden only when the lines on both
//     sides of them are (they take the smaller fold depth).
//
// # Scroll positions
//
// A scroll position is a Pos: a line, a wrap row and a pixel offset, never
// a y. At(y) makes one, Y resolves it against any later Tree, and
// Pos.Splice carries it through a buffer change. Content at and below a
// Pos does not move when anything above it changes height.
//
// Where rows are re-broken by edits (flows), a row number does not keep
// naming the same text. An Anchor is a Pos that also carries the buffer
// byte at which its row starts; the caller supplies and maintains the
// byte and translates it back to a row when the anchor is resolved
// (AnchorAt, AnchorY).
//
// # Units, exactness and limits
//
// The tree stores every height in whole Units of 1/64 px. A height is
// rounded to that grid once, when it is set (17.1 is kept as 17.09375, and
// Line reports it so), and from then on all arithmetic is in integers.
// Consequently:
//
//   - answers do not depend on the order of edits or on the shape of the
//     tree;
//   - the queries agree with each other exactly: At(LineTop(i)) is line i
//     with Dy 0, RowTop(i, r) is LineTop(i) plus r row heights, each line
//     starts at or below the bottom of the one before, and TotalHeight is
//     the bottom of the last thing.
//
// That holds for every tree there can be, because the numbers have room
// by construction, not by luck:
//
//   - a tree holds at most MaxLines (2^31-1) lines of at most MaxInt32
//     rows each, so a row count is below 2^62;
//   - a window is at most MaxTotalHeight tall, 2^53 units. The edit that
//     would make it taller is refused. No sum of heights in a tree is
//     above its total, so none overflows or stops short, and all of them
//     are exact as float64 too;
//   - a line is under at most MaxFoldDepth folds. The fold that would be
//     one more is refused.
//
// One number is still adjusted on the way in: a finite height above
// MaxHeight (2^30 px) for a row or a block is taken as MaxHeight, and a
// positive height below one unit as one unit; Line and Block report what
// was stored. A height that is negative, infinite or NaN is a bug in the
// caller and panics. Queries accept any y and any line: they clamp.
//
// # One contract, in units
//
// The layout is read in one way, in whole Units, through Exact:
//
//	x := tree.Exact()
//	x.Count()            x.Total()
//	x.Top(line)          x.Height(line)       x.LineAt(y)
//	x.Rows(line)         x.RowHeight(line)
//	x.RowTop(line, row)  x.RowAt(y)
//
// which is the text view's Heights interface. Top is the top of the
// line's first text row (below its Above blocks), Height the height of its
// text rows (0 for a hidden line), and LineAt of a y inside a block the
// line the block is attached to.
//
// The methods of Tree that speak float64 pixels (LineTop, RowTop,
// LineHeight, TotalHeight, At, Y, Block) are the same numbers divided by
// 64, which is exact for every one of them because of MaxTotalHeight; they
// are a second spelling, not a second contract. The float32 methods Top,
// Height, LineAt and Total are a lossy convenience for a caller that draws
// a small window, and nothing is computed from them.
//
// # Errors
//
// An edit either does what it says or does nothing. There are three
// things it can be refused for: ErrTooTall, ErrFoldDepth and
// ErrHeaderRows. A refused edit returns the tree it was applied to,
// unchanged but for Err, which reports the refusal as an *EditError and
// stays on every tree made from that one. So a chain of edits can be
// written as before and checked at its end, and the tree from before an
// edit is the way back from it:
//
//	if u := t.Fold(first, last); u.Err() == nil {
//		t = u
//	}
//
// After a refused New or Splice the tree does not have the lines of the
// caller's text, and it refuses every later edit: make a new one.
//
// Edits panic on arguments that are out of range or not one of an
// enumeration's values: those are bugs in the caller, and carrying on
// would corrupt the layout.
package rowtree
