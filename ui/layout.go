package ui

import (
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/review/reviewdoc"
)

// The review's layout (the owner's ask: the review laid out in call
// order). Order Review by Calls lays each section out in call order, a
// file's items together, after the section's changed types as one block
// (reviewdoc.ByCalls); Order Review by Rank goes
// back to the rank. Only the order changes. The choice is one bool
// (reviewPane.byCalls), never stored: each session starts in call order
// (the owner, 2026-12-11). A switch loads nothing: the
// session's document is laid out again in memory (Session.Relayout, off
// the UI goroutine: R102) and the session keeps the layout for later
// loads; a session is opened in it. A load in flight at a switch lands
// first (its old layout shown for a frame), then the relayout. The alt-F6
// walk and `kgz review order` keep the rank-based call order (Doc.Ranked).

// layoutLens is the reviewdoc lens of a layout and whether it reads no
// marks (Options.Lens, LensReadsNoMarks): none for the rank.
func layoutLens(byCalls bool) (func([]*reviewdoc.Item) []*reviewdoc.Item, bool) {
	if byCalls {
		return reviewdoc.ByCalls, true
	}
	return nil, false
}

// setLayout lays the review out by calls, or by rank.
func (w *Workspace) setLayout(byCalls bool) {
	w.mu.Lock() // reviewTextOnce reads it off the UI goroutine
	w.rv.byCalls = byCalls
	w.mu.Unlock()
	w.fitLayout()
	if byCalls {
		w.say("Review in call order")
	} else {
		w.say("Review in default order")
	}
}

// fitLayout lays the session's document out in the layout chosen when it
// is in the other (sessCalls), and makes the call order again for its
// rows; one at a time, never beside a load (each calls it as it ends).
func (w *Workspace) fitLayout() {
	rv := &w.rv
	if rv.sess == nil || rv.sessCalls == rv.byCalls || rv.loading || rv.relaying {
		return
	}
	sess, prev, byCalls := rv.sess, rv.order, rv.byCalls
	rv.relaying = true
	w.spawnLayer("review", "review relayout", func() {
		var co *callOrder
		laid := false
		defer w.post(func(h port.Host) { // handed over whatever happens
			rv.relaying = false
			if laid {
				rv.sessCalls = byCalls
			} else { // it panicked: the layout stays as it was
				w.mu.Lock()
				rv.byCalls = rv.sessCalls
				w.mu.Unlock()
			}
			// only the load shown replaces it, and only when poll let that
			// load's order in (whole: not torn, not coarse read again)
			if co != nil && co.doc.Ledger == rv.load && rv.order != nil && rv.order.doc.Ledger == rv.load {
				rv.order = co
				w.orderAgain()
			}
			w.refreshReview()
			w.fitLayout() // switched again meanwhile
			h.Invalidate()
		})
		sess.Relayout(layoutLens(byCalls))
		laid = true
		co = nextCallOrder(prev, sess.Doc())
	})
}

// layoutCap is the review header's layout cap (the host has no key for the
// commands): its words, what a press gives, and the command a press runs.
func (w *Workspace) layoutCap() (string, string) {
	if w.rv.byCalls {
		return "By rank", CmdOrderDefault
	}
	return "By calls", CmdOrderByCalls
}

// onReviewCap reports whether p is on a Review header's cap whose rects
// (each side's) the last frame painted.
func (w *Workspace) onReviewCap(caps *[2]port.Rect, p port.Point) bool {
	for q := range w.sides {
		if cur := w.sides[q].cur; cur != nil && cur == w.lay.headTab[q] && cur.kind == kindReview && in(caps[q], p) {
			return true
		}
	}
	return false
}
