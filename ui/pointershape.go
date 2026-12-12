package ui

import (
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/view"
)

// The pointer's shape (pointer-shape brief, 2026-11-24): an arrow by default, an I-beam
// only over text a press selects or edits, a hand over what a press acts
// on. It is picked here, in one place, from what the latest frame laid out
// and painted under the last pointer position, after every frame and
// after every pointer event; nothing else sets it, and nothing of it is
// kept across frames but that position. The views say what a point is
// over (view.Under); shapeAt follows the routing of a press (pointer,
// frame.go), so the shape never promises what the press would not do.

// pointerAt is the last pointer position, from its first event till it
// leaves the window.
type pointerAt struct {
	at   port.Point
	in   bool
	down bool      // a button is held: a press came and its release has not
	mods port.Mods // latest modifiers seen (pointer events and bare modifier changes)
}

// notePointer keeps the position of a pointer event and the current modifiers.
func (w *Workspace) notePointer(e port.Event) {
	switch e := e.(type) {
	case port.PointerEvent:
		down := w.ptr.down
		switch e.Kind {
		case port.PointerPress:
			down = true
		case port.PointerRelease, port.PointerMove: // a move: no button is held
			down = false
		}
		mods := e.Mods
		if e.Kind == port.PointerLeave {
			mods = 0
		}
		w.ptr = pointerAt{at: e.Pos, in: e.Kind != port.PointerLeave, down: down, mods: mods}
	case port.ScrollEvent: // a wheel is where the pointer is
		w.ptr.at, w.ptr.in = e.Pos, true
	case port.Stroke:
		w.ptr.mods = e.Mods
	case port.FocusEvent:
		if !e.Focused {
			w.ptr.mods = 0
		}
	}
}

// setShape gives the host the shape for the last pointer position: an
// arrow when the pointer is not in the window.
func (w *Workspace) setShape(h port.Host) {
	c := port.CursorDefault
	if w.ptr.in && !w.closed {
		c = w.shapeAt(w.ptr.at)
	}
	h.SetCursor(c)
}

// shapeAt is the shape over p (window coordinates), in the order a press
// there is routed.
func (w *Workspace) shapeAt(p port.Point) port.Cursor {
	hand, beam, arrow := port.CursorPointer, port.CursorText, port.CursorDefault
	if w.ptr.down { // a gesture that owns the release: its shape, whatever is under
		if w.dragSplit {
			return arrow
		}
		if u, ok := w.dragging(); ok {
			return u.Shape()
		}
	}
	if w.modal != nil { // only its buttons act (modal.go)
		for _, r := range w.modal.btn {
			if in(r, p) {
				return hand
			}
		}
		return arrow
	}
	if w.inp != nil && w.inp.open != nil && in(w.lay.quick, p) {
		o := w.inp.open
		k := int((p.Y - w.lay.quick.Min.Y) / w.th.Space.NoticeRow)
		if p.Y >= w.lay.quick.Min.Y && k < w.lay.quickRows && o.top+k < len(o.rows) {
			return hand // pressQuick opens its file
		}
		return arrow
	}
	if w.inp != nil && (w.inp.symFile != nil || w.inp.symWS != nil) && in(w.lay.sym, p) {
		n, _, top := w.symbolRowCount()
		k := int((p.Y - w.lay.sym.Min.Y) / w.th.Space.NoticeRow)
		if top != nil && p.Y >= w.lay.sym.Min.Y && k < w.lay.symRows && *top+k < n {
			return hand // pressSymbol jumps to its symbol
		}
		return arrow
	}
	if d := w.dropdown; d.open() {
		if in(w.lay.dropR, p) {
			if !in(w.lay.dropRows, p) {
				return arrow
			}
			i := int((p.Y - w.lay.dropRows.Min.Y + d.scroll) / w.th.Space.NoticeRow)
			if i >= 0 && i < len(d.rows) && d.rows[i].name != "" {
				return hand
			}
			return arrow
		}
		if w.crumbAt(p) != "" {
			return hand // another crumb: its list; its own: closes it (pressDrop)
		}
		return arrow // a press closes the list, nothing more (pressDrop)
	}
	if w.onDivider(p) {
		return arrow // a press drags the split (no resize shape in the port)
	}
	for _, row := range w.lay.rows {
		if in(row.kill, p) || in(row.r, p) {
			return hand // a tray row: its comment
		}
	}
	if w.comp != nil && in(w.lay.compBox, p) {
		if in(w.lay.comp, p) {
			return beam
		}
		return arrow
	}
	if w.inp != nil && in(w.lay.inputBox, p) {
		if in(w.lay.inputText, p) {
			return beam
		}
		return arrow
	}
	if w.ptr.mods == port.ModCmd && w.defHover.ed != nil {
		if tg, ok := w.textTargetAt(p); ok && w.defHoverMatches(tg, p) {
			return hand
		}
	}
	if q, r := w.sideAt(p); q != noSide {
		local := port.Point{X: p.X - r.Min.X, Y: p.Y - r.Min.Y}
		v := w.sides[q].cur
		if v == nil {
			return arrow
		}
		switch v.kind {
		case kindFile:
			if v.ed == nil || v == w.emptyTab { // the empty state's list: words only

				return arrow
			}
			return w.shapeOf(q, nil, nil, v.ed.UnderAt(local))
		case kindReview, kindResults:
			l := w.listOfTab(v)
			if l == nil {
				if v.kind == kindReview && w.rv.baseGone != "" && in(w.lay.baseGoneBtn, p) {
					return hand
				}
				return arrow
			}
			return w.shapeOf(q, l, v.res, l.UnderAt(local))
		case kindKeys:
			return arrow
		}
	}
	switch {
	case w.onHelp(p):
		return hand // a header's "?": the Keys tab
	case w.onReviewButton(p):
		return hand // a file header's Review
	case w.onOrderButton(p):
		return hand // a review header's Order
	case w.onReviewCap(&w.lay.layoutBtn, p):
		return hand // a review header's layout cap
	case in(w.lay.lanes, p):
		if w.laneAt(p) {
			return hand
		}
	case w.stripAt(p) != paneNone:
		if w.tabAt(w.stripAt(p), p) {
			return hand
		}
	case w.headAt(p) != noSide:
		if w.crumbAt(p) != "" || w.crumbStepAt(p) {
			return hand
		}
	}
	return arrow
}

// shapeOf is the shape for what a view said p is over (pane: box-hit role or
// noSide; l: the List if it is one; res: the results pane if it is one),
// deciding what the view leaves to its host as the press's handlers would.
func (w *Workspace) shapeOf(pane paneID, l *view.List, res *mbPane, u view.Under) port.Cursor {
	switch u.Kind {
	case view.UnderBox: // boxPress: a press selects its comment; on a draft's text it opens it there
		for _, hit := range w.box.hits {
			if hit.pane == pane && hit.item == u.Item && in(hit.r, u.At) {
				if hit.draft && in(hit.text, u.At) {
					return port.CursorText
				}
				return port.CursorPointer
			}
		}
		return port.CursorDefault
	case view.UnderHead: // OnHeadPress: the code view or a results list opens a folded head (ruling (b): both sides)
		if res == nil && l != nil && l == w.rv.code.list && w.foldedHead(u.Item) {
			return port.CursorPointer
		}
		if res != nil && l == res.list && res.by == byOrder && orderRowAction(res, u.Item) != "" {
			return port.CursorPointer
		}
		if res != nil && l == res.list && !res.isFileHead(u.Item) && res.m.Folded(res.keyOf(u.Item)) {
			return port.CursorPointer
		}
	case view.UnderNote: // file tab's "⋯ N more removed lines" note row is clickable
		if l == nil {
			return port.CursorPointer
		}
	case view.UnderBlock: // OnBlock: a removed row's comment
		if l != nil && l.OnBlock != nil {
			return port.CursorPointer
		}
	}
	return u.Shape()
}

// laneAt reports whether a press at p in the lane strip goes to a lane
// (pressLanes).
func (w *Workspace) laneAt(p port.Point) bool {
	if len(w.lay.said) > 0 || w.reviewCode() == nil {
		return false
	}
	for _, sr := range laneRects(w.lay.lanes, len(w.laneSegs()), w.th.Space) {
		if p.X >= sr.Min.X && p.X < sr.Max.X {
			return true
		}
	}
	return false
}

// tabAt reports whether a press at p in side's tab strip acts (pressTabs):
// an arrow that can step, or a tab (its close slot is inside it).
func (w *Workspace) tabAt(side paneID, p port.Point) bool {
	sl := &w.lay.strips[side]
	l, x := &sl.tabStrip, p.X-sl.tabs.Min.X
	on := func(q view.Piece) bool { return x >= q.X && x < q.X+q.W }
	if l.Prev.W > 0 && on(l.Prev.Piece) || l.Next.W > 0 && on(l.Next.Piece) {
		return l.Prev.W > 0 && on(l.Prev.Piece) && l.Prev.On || l.Next.W > 0 && on(l.Next.Piece) && l.Next.On
	}
	for _, t := range l.Tabs {
		if on(t.Box) {
			return true
		}
	}
	return false
}

// crumbStepAt reports whether p is on a chevron of a file header that
// steps its crumbs (pressCrumbs).
func (w *Workspace) crumbStepAt(p port.Point) bool {
	hp := w.headAt(p)
	if hp == noSide || w.sides[hp].cur == nil || w.sides[hp].cur != w.lay.headTab[hp] || w.sides[hp].cur.kind != kindFile {
		return false
	}
	l, x := &w.lay.fileHeads[hp], p.X-w.lay.head[hp].Min.X
	on := func(q view.Piece) bool { return x >= q.X && x < q.X+q.W }
	return l.Prev.On && on(l.Prev.Piece) || l.Next.On && on(l.Next.Piece)
}

// onDivider reports whether a press at p drags the split (pointer). Side
// by side, the grip reaches a unit into the left side and not into the
// right: the right side's first pixels are its gutter's, where a list's
// expand control and comment button sit (one owner per pixel, front's
// ruling 2026-12-02).
func (w *Workspace) onDivider(p port.Point) bool {
	d, u := w.lay.divider, w.th.Space.Unit
	if w.bottom { // the second side below: a bar across
		return d.Dx() > 0 && d.Dy() > 0 && p.Y >= d.Min.Y-u && p.Y < d.Max.Y+u
	}
	return d.Dy() > 0 && p.X >= d.Min.X-u && p.X < d.Max.X && p.Y < d.Max.Y
}

// dragging is what the gesture of the pane that took the press makes of
// the pointer (view.Editor.Dragging), if it owns one.
func (w *Workspace) dragging() (view.Under, bool) {
	ed, l := w.captureView(w.capture)
	if l != nil {
		return l.Dragging()
	}
	if ed != nil {
		return ed.Dragging()
	}
	return view.Under{}, false
}
