package ui

import (
	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/ui/reviewcomp"
	"github.com/somefunprojects/kaagaz/view"
)

// The review pane and the last painted frame. Two rules:
//
//   - An action is aimed at what the screen shows. A finished reload is
//     taken in at the end of any event (poll), so between two frames the
//     pane's document can be one that no frame has painted. Every action
//     that finds its target through the pane's document (a mark by key or
//     press, a press on a removed row, the banner's OK) first asks
//     unpainted: if the last frame did not paint the pane as it is now, the
//     action does nothing, says so and asks for a frame. A reload is shown
//     before it can be acted on.
//
//   - A press is aimed at a place on the screen: the code view finds it
//     through what its last frame laid out (view.List: a wheel moves it in
//     the next frame).
//
// What the pane shows changes in one place (refreshReview, review.go), and
// a new load of the working tree is let in there only by poll.

// noteReviewPainted runs in a frame, after the review pane was painted (or
// was not: no room for it): what the frame showed of it.
func (w *Workspace) noteReviewPainted(shown bool) {
	rv := &w.rv
	rv.painted = false
	if !shown {
		return
	}
	if l := w.reviewCode(); l != nil {
		rv.painted = true
	}
}

// reviewPainted reports whether the last frame painted the review pane as
// it is now: the code view of the same document.
func (w *Workspace) reviewPainted() bool {
	l := w.reviewCode()
	if l == nil {
		return false
	}
	p, ok := l.Painted().(*reviewcomp.Snapshot)
	return w.rv.painted && ok && p == w.rv.code.src.Current()
}

// reviewPaintedAt reports whether the last frame painted the rows of item
// id as the pane shows them now: the same segment of the composite (a
// patch of another file since changes nothing of them, R103 Stage 0 part
// 3). A press aimed at id acts only then.
func (w *Workspace) reviewPaintedAt(id view.ItemID) bool {
	l := w.reviewCode()
	if l == nil || !w.rv.painted {
		return false
	}
	p, ok := l.Painted().(*reviewcomp.Snapshot)
	return ok && w.rv.code.src.Current().SameRows(p, id)
}

// unpaintedAt is unpainted for an action aimed at item id: it refuses only
// when id's own rows changed since the last frame (another file patched,
// an agent writing elsewhere, never refuse it).
func (w *Workspace) unpaintedAt(id view.ItemID) bool {
	if w.reviewPaintedAt(id) {
		return false
	}
	w.say("Review changed — check diff, retry")
	w.wakeUp()
	return true
}

// unpaintedItem is unpaintedAt for every row of item it (nil: the pane
// whole, unpainted).
func (w *Workspace) unpaintedItem(it *reviewdoc.Item) bool {
	if it == nil {
		return w.unpainted()
	}
	if l := w.reviewCode(); l != nil && w.rv.painted {
		if p, ok := l.Painted().(*reviewcomp.Snapshot); ok && w.rv.code.src.Current().SameItemRows(p, it.Content) {
			return false
		}
	}
	w.say("Review changed — check diff, retry")
	w.wakeUp()
	return true
}

// unpainted is asked by every action aimed at the review pane's document:
// true means the screen does not show the pane as it is now (a reload came
// in since the last frame), and the action must do nothing. It says so and
// asks for the frame.
func (w *Workspace) unpainted() bool {
	if w.reviewPainted() {
		return false
	}
	w.say("Review changed — check diff, retry")
	w.wakeUp()
	return true
}
