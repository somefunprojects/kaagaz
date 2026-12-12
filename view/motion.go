package view

import (
	"github.com/somefunprojects/kaagaz/text/rope"
	"github.com/somefunprojects/kaagaz/text/selection"
)

// A motion takes a position and returns a position; a text object takes a
// position and returns a range. They know the text and, for vertical moves,
// how to turn an x into a column, and nothing else: no selection, no view
// state, no keys. Commands are built from them here (cursor.X, select.X,
// delete.X for each motion X), and a modal input layer can build its own
// (operator × motion × count) from the same table.

// MotionCtx is what a motion may look at.
type MotionCtx struct {
	Text rope.Rope
	// lines answers questions about the text near a column without reading
	// whole lines; unset, it reads from Text.
	lines lineText
	// Count repeats the motion; at least 1. Horizontal motions are applied
	// Count times by the caller; vertical ones move Count lines at once.
	Count int
	// GoalX is the sticky x of the caret being moved, for vertical motions.
	GoalX float64
	// OffAtX returns the caret stop of a line nearest to x. It is nil
	// before anything is laid out; vertical motions then keep the byte
	// column.
	OffAtX func(line int, x float64) int
	// LineStep, when set, is the line n shown lines from line (folds
	// count as their head alone, fold.go), clamped to the shown lines.
	LineStep func(line, n int) int
	// PageLines is how many lines a page motion moves.
	PageLines int
	// PageMove, when set (variable-height Prose Mode), moves a caret by
	// count pages in direction dir (-1 or +1) measured in visual height
	// rather than body-row count.
	PageMove func(pos, dir, count int, x float64) (to int, up bool)
	// Rows is set when lines are soft-wrapped: vertical motions then move
	// by visual rows and line start and end are those of the row.
	Rows *RowNav
	// ContentStart, when set (Markdown Prose Mode), returns the byte column
	// where line's content starts after its list/heading/quote prefix so
	// cursor.lineStart and select.lineStart stop symmetrically there before 0.
	ContentStart func(line int) int
	// Up is set by a motion whose target is shown at the end of a
	// soft-wrapped row; the same offset is otherwise the start of the next
	// row. The caller clears it before each call.
	Up bool
	// Arg is the motion's own argument (the character to find, a pattern, a
	// mark's name). No motion here takes one yet.
	Arg string
}

// RowNav is what motions know of visual rows.
type RowNav struct {
	// Move returns the caret stop nearest x, n rows below (above for n < 0)
	// the row in which the caret at pos is shown; the start or end of the
	// text if there are not that many rows. up: it is the end of a
	// soft-wrapped row.
	Move func(pos, n int, x float64) (to int, up bool)
	// Bounds returns where the row showing the caret at pos starts and
	// ends; soft says it ends at a soft break. up is the caret's own
	// affinity (see MotionCtx.Up).
	Bounds func(pos int) (start, end int, soft, up bool)
}

// MotionKind says how an operator treats the text a motion covers (the
// distinction is vim's; nothing here reads it yet, the table carries it so
// an operator layer needs no second table).
type MotionKind uint8

const (
	Exclusive MotionKind = iota // up to, not including, the character at the target
	Inclusive                   // including it
	Linewise                    // whole lines
)

// Motion is a named caret motion.
type Motion struct {
	Name string
	Kind MotionKind
	// Fn returns where the motion takes pos. ok is false if it cannot move
	// (the start of the text for charLeft): "already there" and "failed"
	// are different answers to an operator, and in a composite document
	// "fell off this item".
	Fn func(c *MotionCtx, pos int) (to int, ok bool)
	// Jump motions go far: a jump history would record the place left.
	Jump bool
	// Vertical motions use GoalX and Count themselves.
	Vertical bool
	// Collapse says where a plain (not extending) move puts the caret when
	// there is a selection: -1 at its start, +1 at its end, 0 moves the
	// head as usual.
	Collapse int
	// Page motions take the view with them: -1 a page up, +1 a page down.
	Page int
}

// TextObject is a named range around a range. It takes a range, not a
// position, so that repeating it can grow the selection; inner asks for
// the object without its surroundings (a line without its terminator).
type TextObject struct {
	Name string
	Fn   func(c *MotionCtx, r selection.Range, inner bool) (selection.Range, bool)
}

func (c *MotionCtx) pt(off int) rope.Point { return c.Text.OffsetToPoint(off) }

// lt is the line text of the context.
func (c *MotionCtx) lt() lineText {
	if c.lines.whole == nil {
		c.lines.r = c.Text
	}
	return c.lines
}

func motionLeftTo(c *MotionCtx, off int) int {
	p := c.pt(off)
	if p.Col == 0 {
		if p.Line == 0 {
			return off
		}
		return c.Text.LineEnd(p.Line - 1)
	}
	return off - p.Col + c.lt().prevStop(p.Line, p.Col)
}

func motionRightTo(c *MotionCtx, off int) int {
	p := c.pt(off)
	if p.Col >= c.Text.LineEnd(p.Line)-(off-p.Col) {
		if p.Line+1 >= c.Text.LineCount() {
			return off
		}
		return c.Text.LineStart(p.Line + 1)
	}
	return off - p.Col + c.lt().nextStop(p.Line, p.Col)
}

func motionWordLeftTo(c *MotionCtx, off int) int {
	p := c.pt(off)
	if p.Col == 0 {
		return motionLeftTo(c, off)
	}
	return off - p.Col + c.lt().wordLeft(p.Line, p.Col)
}

func motionWordRightTo(c *MotionCtx, off int) int {
	p := c.pt(off)
	if p.Col >= c.Text.LineEnd(p.Line)-(off-p.Col) {
		return motionRightTo(c, off)
	}
	return off - p.Col + c.lt().wordRight(p.Line, p.Col)
}

// motionLineStart goes to the first non-blank character, or to column 0 if
// the caret is already there. On a continuation row of a wrapped line it
// goes to the row's start first, and from there on as for the line.
func motionLineStartTo(c *MotionCtx, off int) int {
	p := c.pt(off)
	if c.Rows != nil {
		if start, _, _, _ := c.Rows.Bounds(off); start > off-p.Col && start != off {
			return start
		}
	}
	t := c.lt()
	ws := t.snap(p.Line, t.leadingWS(p.Line), false) // a combining mark after the indentation belongs to its last space
	if c.ContentStart != nil {
		if cs := t.snap(p.Line, c.ContentStart(p.Line), false); cs > ws {
			if p.Col == cs {
				return off - p.Col
			}
			if p.Col == 0 || p.Col > cs {
				return off - p.Col + cs
			}
			return off - p.Col
		}
	}
	if p.Col == ws {
		ws = 0
	}
	return off - p.Col + ws
}

// motionLineStartHardTo goes to column 0; from inside a continuation row of
// a wrapped line, to the row's start.
func motionLineStartHardTo(c *MotionCtx, off int) int {
	if c.Rows != nil {
		if start, _, _, _ := c.Rows.Bounds(off); start != off {
			return start
		}
	}
	return off - c.pt(off).Col
}

// motionLineEndTo goes to the end of the line; in a wrapped line to the end
// of the row, and from there to the end of the line.
func motionLineEndTo(c *MotionCtx, off int) int {
	if c.Rows != nil {
		if _, end, soft, _ := c.Rows.Bounds(off); end != off {
			c.Up = soft
			return end
		}
	}
	return c.Text.LineEnd(c.pt(off).Line)
}

// moved turns a position-to-position function into a motion: it fails when
// it does not move.
func moved(f func(c *MotionCtx, off int) int) func(c *MotionCtx, off int) (int, bool) {
	return func(c *MotionCtx, off int) (int, bool) {
		to := f(c, off)
		return to, to != off
	}
}

func motionLines(dir int, page bool) func(c *MotionCtx, off int) (int, bool) {
	return func(c *MotionCtx, off int) (int, bool) {
		if page && c.PageMove != nil {
			var was bool
			if c.Rows != nil {
				_, _, _, was = c.Rows.Bounds(off)
			}
			to, up := c.PageMove(off, dir, max(1, c.Count), c.GoalX)
			c.Up = up
			return to, to != off || up != was
		}
		n := dir * max(1, c.Count)
		if page {
			n *= max(1, c.PageLines)
		}
		if c.Rows != nil { // by visual rows
			_, _, _, was := c.Rows.Bounds(off)
			to, up := c.Rows.Move(off, n, c.GoalX)
			c.Up = up
			return to, to != off || up != was
		}
		p := c.pt(off)
		l := p.Line + n
		if c.LineStep != nil {
			if l = c.LineStep(p.Line, n); l == p.Line && n > 0 && l < c.Text.LineCount()-1 {
				return c.Text.LineEnd(l), c.Text.LineEnd(l) != off // the last shown line is a head: its end
			} else if l == p.Line {
				l = p.Line + n // the text's first or last line: on to its edge
			}
		}
		to := 0
		switch {
		case l < 0: // past the first line: go to its start, as editors do
		case l >= c.Text.LineCount():
			to = c.Text.Len()
		case c.OffAtX != nil:
			to = c.OffAtX(l, c.GoalX)
		default:
			ls := c.Text.LineStart(l)
			to = ls + c.lt().snap(l, min(p.Col, c.Text.LineEnd(l)-ls), false)
		}
		return to, to != off
	}
}

// Motions is the table of motions, by name.
var Motions = buildMotions()

// TextObjects is the table of text objects, by name.
var TextObjects = buildTextObjects()

func buildMotions() map[string]Motion {
	t := map[string]Motion{}
	for _, m := range []Motion{
		{Name: "charLeft", Fn: moved(motionLeftTo), Collapse: -1},
		{Name: "charRight", Fn: moved(motionRightTo), Collapse: 1},
		{Name: "wordLeft", Fn: moved(motionWordLeftTo)},
		{Name: "wordRight", Fn: moved(motionWordRightTo)},
		{Name: "lineStart", Fn: moved(motionLineStartTo)},
		{Name: "lineStartHard", Fn: moved(motionLineStartHardTo)},
		{Name: "lineEnd", Fn: moved(motionLineEndTo), Kind: Inclusive},
		{Name: "docStart", Fn: moved(func(*MotionCtx, int) int { return 0 }), Kind: Linewise, Jump: true},
		{Name: "docEnd", Fn: moved(func(c *MotionCtx, _ int) int { return c.Text.Len() }), Kind: Linewise, Jump: true},
		{Name: "lineUp", Fn: motionLines(-1, false), Kind: Linewise, Vertical: true},
		{Name: "lineDown", Fn: motionLines(1, false), Kind: Linewise, Vertical: true},
		{Name: "pageUp", Fn: motionLines(-1, true), Kind: Linewise, Vertical: true, Page: -1},
		{Name: "pageDown", Fn: motionLines(1, true), Kind: Linewise, Vertical: true, Page: 1},
	} {
		t[m.Name] = m
	}
	return t
}

func buildTextObjects() map[string]TextObject {
	t := map[string]TextObject{}
	for _, o := range []TextObject{
		{Name: "word", Fn: func(c *MotionCtx, r selection.Range, _ bool) (selection.Range, bool) {
			p := c.pt(r.Head)
			a, b := c.lt().wordAt(p.Line, p.Col)
			ls := r.Head - p.Col
			out := selection.Range{Anchor: min(r.From(), ls+a), Head: max(r.To(), ls+b)}
			return out, out.Head > out.Anchor
		}},
		{Name: "line", Fn: func(c *MotionCtx, r selection.Range, inner bool) (selection.Range, bool) {
			l0, l1 := c.pt(r.From()).Line, c.pt(r.To()).Line
			if !r.Empty() && l1 > l0 && r.To() == c.Text.LineStart(l1) {
				l1-- // already whole lines: do not take one more
			}
			end := c.Text.Len()
			switch {
			case inner:
				end = c.Text.LineEnd(l1)
			case l1+1 < c.Text.LineCount():
				end = c.Text.LineStart(l1 + 1)
			}
			return selection.Range{Anchor: c.Text.LineStart(l0), Head: end}, true
		}},
	} {
		t[o.Name] = o
	}
	return t
}
