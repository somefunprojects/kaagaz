package view

import "github.com/somefunprojects/kaagaz/port"

// The pointer's shape (pointer-shape brief, 2026-11-24). A view does not set the shape:
// it says what a point is over, as its latest frame painted it (UnderAt),
// and the window's one function picks the shape from that (ui's shapeAt),
// after every frame and every pointer event. So the shape follows what is
// on the screen under a still pointer (a scroll, a box opening) in the
// frame that paints it, and no view remembers a shape of its own.

// UnderKind is the kind of thing a point of a view is over.
type UnderKind uint8

const (
	// UnderNothing: empty space, a gutter cell that holds nothing to press,
	// the scrollbar's lane, the status strip, below the last line.
	UnderNothing UnderKind = iota
	// UnderText: a row of text a press puts the caret in or selects.
	UnderText
	// UnderAction: a thing a press acts on whatever the host: a header
	// cell's button, the comment button, a gutter mark.
	UnderAction
	// UnderHead: a header row of a List, off its buttons. A press acts if
	// the host's OnHeadPress would: the host decides.
	UnderHead
	// UnderNote: a row of a note block (Key). The host decides.
	UnderNote
	// UnderBlock: a row of a row block, a removed line (Key). The host
	// decides.
	UnderBlock
	// UnderBox: a box (At is the point in the editor's coordinates). The
	// host that painted it decides.
	UnderBox
)

// Under is what a point of a view is over.
type Under struct {
	Kind   UnderKind
	Item   ItemID     // of a List: the item; 0 in a bare editor
	Key    uint64     // UnderNote, UnderBlock: the block's Key
	Action string     // UnderAction on a header cell: its action
	At     port.Point // the point, in the coordinates of the editor hit (UnderBox)
}

// Shape is the shape for what a host does not decide itself: an I-beam
// over text, a hand over what acts, an arrow elsewhere.
func (u Under) Shape() port.Cursor {
	switch u.Kind {
	case UnderText:
		return port.CursorText
	case UnderAction:
		return port.CursorPointer
	}
	return port.CursorDefault
}

// UnderAt is what p (a point of the view) is over, as the latest frame
// painted it. It reads only what that frame laid out and drew.
func (e *Editor) UnderAt(p port.Point) Under {
	if e.shaper == nil || e.lineH <= 0 || e.tree.Err() != nil || p.X < 0 || p.Y < 0 || p.X >= e.size.X || p.Y >= e.viewH() {
		return Under{}
	}
	if e.inLane(p) { // first, as a press there is the scrollbar's first (scrollbar.go)
		return Under{}
	}
	if _, _, ok := e.BoxAt(p); ok {
		return Under{Kind: UnderBox, At: p}
	}
	gutter := !e.NoGutter && p.X < e.gutterW()
	if _, ok := e.ExpandAt(p); ok && gutter {
		return Under{Kind: UnderAction} // a press there is the expand control's (expandcontrol.go)
	}
	if _, ok := e.MarkAt(p); ok && gutter {
		return Under{Kind: UnderAction}
	}
	if _, _, ok := e.ChangeHitAt(p); ok && gutter {
		return Under{Kind: UnderAction}
	}
	if key, ok := e.NoteRowAt(p); ok {
		return Under{Kind: UnderNote, Key: key}
	}
	if key, _, ok := e.BlockRowAt(p); ok {
		return Under{Kind: UnderBlock, Key: key}
	}
	if gutter {
		if e.foldCaretAt(p) {
			return Under{Kind: UnderAction} // a press there folds or opens (fold.go)
		}
		if _, ok := e.btnTakes(p); ok {
			return Under{Kind: UnderAction} // a press there is the comment button's
		}
		return Under{}
	}
	if p.X < e.contentLeft() {
		// Blank left margin (between gutterW() and contentLeft()): return
		// UnderNothing (arrow cursor per R87) unless an outdented top-level
		// ATX heading prefix actually sits under p.
		if line, ok := e.lineAt(p, false); ok {
			if out := e.lineOutdent(line, nil); out > 0 && p.X >= e.contentLeft()-out {
				return Under{Kind: UnderText}
			}
		}
		return Under{}
	}
	if _, ok := e.lineAt(p, false); ok {
		return Under{Kind: UnderText}
	}
	return Under{}
}

// inLane reports whether p is in the file pane's scrollbar zone
// (scrollbar.go InLane), painted or not: a press there is the lane's.
func (e *Editor) inLane(p port.Point) bool { return e.InLane(p) }

// UnderAt is what p (a point of the List) is over, as the latest frame
// painted it: a header cell's button, a header row, or what the editor of
// the text item there says (Item set, At in its coordinates).
func (l *List) UnderAt(p port.Point) Under {
	if p.X < 0 || p.Y < 0 || p.X >= l.size.X || p.Y >= l.size.Y || l.InLane(p) {
		return Under{} // the scrollbar's zone: a press there is the lane's (listlane.go)
	}
	if hit, headID, _ := l.headHitAt(p); headID != 0 {
		if hit != nil && hit.action != "" {
			return Under{Kind: UnderAction, Item: hit.id, Action: hit.action}
		}
		return Under{Kind: UnderHead, Item: headID}
	}
	v := l.visAt(p)
	if v == nil || !v.text {
		return Under{}
	}
	le := l.eds[v.id]
	if le == nil || le.ed.windowed() && le.ed.win.Hide { // noLines, without the sync: what was painted
		return Under{}
	}
	u := le.ed.UnderAt(port.Point{X: p.X, Y: p.Y - v.vt})
	u.Item = v.id
	return u
}

// Dragging is what a gesture this view owns makes of the pointer while its
// button is held, wherever the pointer goes: the release is the gesture's.
// A selection drag is text; the comment button's drag acts. ok false: the
// view owns no gesture.
func (e *Editor) Dragging() (Under, bool) {
	switch {
	case e.grip.on:
		return Under{}, true // the scrollbar's thumb held: an arrow
	case e.btn.act.on:
		return Under{Kind: UnderAction}, true
	case e.gesture.on:
		return Under{Kind: UnderText}, true
	}
	return Under{}, false
}

// Dragging is Editor.Dragging for the item a press began in.
func (l *List) Dragging() (Under, bool) {
	if l.lane.grip.on {
		return Under{}, true // the scrollbar's thumb held: an arrow
	}
	if le := l.eds[l.capture]; le != nil && l.capture != 0 {
		u, ok := le.ed.Dragging()
		u.Item = l.capture
		return u, ok
	}
	return Under{}, false
}
