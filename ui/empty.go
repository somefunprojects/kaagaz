package ui

import (
	"path/filepath"
	"strconv"

	"github.com/somefunprojects/kaagaz/internal/display"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/view"
)

// The empty state (DECISIONS, "The empty state"): with no file open
// (NewEmpty's placeholder) and nothing on its way to the pane, the file
// side's header shows the root as its one crumb and the pane lists a few
// commands and their live keys. Nothing of it is stored: it is drawn from
// the placeholder, the keymap and the root at each frame.

// emptyUp reports whether the empty state shows: no file yet, the root
// known, and either nothing on its way to the pane (a tab a session puts
// back, an Open's or a Show's request, a read that becomes a tab) or the
// last frame painted it already. What was on screen stays till the file
// lands: the canvas alone on a Wake or an attach with an Open (frame), the
// empty state under a late Show.
func (w *Workspace) emptyUp() bool {
	if w.HasFile() || !w.onEmpty() {
		return false
	}
	select {
	case <-w.topKnown:
	default:
		return false
	}
	if w.emptyTab != nil && w.lay.tab[w.kside] == w.emptyTab {
		return true // painted by the last frame (paintSide)
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if len(w.kept) > 0 {
		return false
	}
	for _, p := range w.pending {
		if p.look == nil && !w.ended(p) {
			return false
		}
	}
	for _, f := range w.flights {
		if f.want > 0 || len(f.tabs) > 0 {
			return false
		}
	}
	return true
}

// emptyCmds is what the empty state lists, in order.
var emptyCmds = []struct{ id, label string }{
	{CmdQuickOpen, "Open File"},
	{CmdSearch, "Search in Files"},
	{CmdReviewPane, "Review Changes"},
	{CmdDefinition, "Go to Definition"},
}

// liveKey is the first key of id that runs it now and the host does not
// keep: "" for none.
func (w *Workspace) liveKey(id string) string {
	k := w.keymap()
	for _, st := range k.Keys(id) {
		if w.sharedCommand(k, st) == id && !(len(w.reserved()) > 0 && w.hostTakes(KeyString(st))) {
			return KeyString(st)
		}
	}
	return ""
}

// paintEmpty paints the empty state's list in r: a label and its key a
// row, then the terminal's commands, dim; rows that do not fit are left out.
func (w *Workspace) paintEmpty(c port.Canvas, r port.Rect) {
	if !visible(r) {
		return
	}
	c.Fill(r, w.th.Canvas)
	sp := &w.th.Space
	f := w.uiFont
	row := sp.NoticeRow + sp.Unit
	lw, kw := float32(0), float32(0)
	keys := make([]string, len(emptyCmds))
	for i, e := range emptyCmds {
		keys[i] = w.liveKey(e.id)
		lw, kw = max(lw, w.width(e.label)), max(kw, w.width(keys[i]))
	}
	const tail = "kgz open FILE · kgz tour FILE"
	bw := max(lw+2*sp.HeaderGap+kw, w.width(tail))
	n := float32(len(emptyCmds) + 2) // a blank row before the tail
	x := r.Min.X + max(sp.Side, (float32(r.Dx())-bw)/2)
	y := r.Min.Y + max(sp.Pad, (float32(r.Dy())-n*row)/3)
	room := r.Max.X - sp.Side - x
	c.PushClip(r)
	defer c.Pop()
	for i, e := range emptyCmds {
		if y+row > r.Max.Y {
			return
		}
		w.labelIn(c, e.label, f, x, y, row, min(lw, room), w.th.Secondary)
		if kx := x + lw + 2*sp.HeaderGap; keys[i] != "" && kx < x+room {
			w.labelIn(c, keys[i], f, kx, y, row, x+room-kx, w.th.Tertiary)
		}
		y += row
	}
	if y += row; y+row <= r.Max.Y {
		w.labelIn(c, tail, f, x, y, row, room, w.th.Tertiary)
	}
}

// emptyHeader is the placeholder's header: the root as its one crumb, the
// Review button and "?".
func (w *Workspace) emptyHeader() view.HeaderSpec {
	return view.HeaderSpec{Name: display.SafeLine(filepath.Base(w.crumbRoot)), Help: true, Button: w.reviewButton(), KeepButton: w.capOnly()}
}

// reviewButton is the Review button's words: with git's count while its
// list shows; none while the review is shown in a side (its own header
// is on screen) or a one-pane strip has its tab.
func (w *Workspace) reviewButton() string {
	if w.reviewShown() || w.lay.onePane && len(w.paneTabs()) > 1 && w.reviewTab() != nil { // or the one-pane strip lists it (R113)
		return ""
	}
	if n := w.GitListShown(); n >= 0 {
		return "Review " + strconv.Itoa(n)
	}
	return "Review"
}

// onReviewButton reports whether p is on a file header's Review button as
// the last frame painted it.
func (w *Workspace) onReviewButton(p port.Point) bool {
	for q := range w.sides {
		cur, b, hr := w.sides[q].cur, w.lay.fileHeads[q].Button, w.lay.head[q]
		if cur != nil && cur == w.lay.headTab[q] && cur.kind == kindFile && b.W > 0 &&
			in(port.R(hr.Min.X+b.X, hr.Min.Y, hr.Min.X+b.X+b.W, hr.Max.Y), p) {
			return true
		}
	}
	return false
}

// onPlaceholder reports whether the keys' side shows the empty pane (a
// box over it included: its commands act on the empty pane).
func (w *Workspace) onPlaceholder() bool { return w.onEmpty() }

// emptyTarget reports whether the target pane for file or overlay commands is
// the empty pane (either focused directly, or underneath an open input slot).
func (w *Workspace) emptyTarget() bool {
	if w.onEmpty() {
		return true
	}
	return w.inp != nil && w.paneEmpty(w.inp.pane)
}

// emptyCmd reports whether command id may run while no file tab is open (run):
// pane splits/moves that require a real file side refuse everywhere; when the
// target pane is the empty pane (emptyTarget), commands needing an open file
// or active list item refuse, while workspace actions (Open, Search,
// TabReopen, Review, ReviewReload, KeysList, etc.) run.
func (w *Workspace) emptyCmd(id string) bool {
	switch id {
	case CmdTabSplit, CmdTabToFirst, CmdTabToSecond, CmdSplitTurn, CmdFilePane, "":
		return false
	}
	if !w.emptyTarget() {
		return true
	}
	switch id {
	case CmdFind, CmdFindNext, CmdFindPrevious, CmdReplace, CmdGoToLine,
		CmdOutline, CmdSymbolFile, CmdRename,
		CmdSave, CmdMarkdownRaw, CmdChangeNext, CmdChangePrevious, CmdToggleRemoved,
		CmdComment, CmdCommentBox, CmdCommentEdit, CmdCommentNext, CmdCommentPrevious, CmdCommentDelete,
		CmdFollow, CmdFollowElsewhere, CmdDefinition, CmdReferences, CmdImplementations,
		CmdNavBack, CmdNavForward, CmdMbEnter,
		CmdTabClose, CmdTabNext, CmdTabPrevious,
		CmdMarkReviewed, CmdFoldItem, CmdFoldReviewed, CmdFoldClose, CmdFoldOpen, CmdFoldCloseAll, CmdFoldOpenAll, CmdFoldFile, CmdUnfoldFile,
		CmdItemToFile, CmdItemNext, CmdItemPrevious, CmdCallNext, CmdCallPrevious, CmdOpenOld, CmdOldFollow,
		CmdShowGenerated, CmdHideGenerated, CmdShowTests, CmdHideTests, CmdShowBinary, CmdHideBinary, CmdOrderByCalls, CmdOrderDefault,
		CmdExcerptAbove, CmdExcerptBelow, CmdExcerptShrink, CmdExcerptZoom:
		return false
	}
	return true
}

// emptyTakes reports whether e goes on while no file is open (Event):
// pointer/scroll events over any empty pane are stopped regardless of which
// pane holds focus, while modals always take input and focused non-empty tabs
// keep keyboard events.
func (w *Workspace) emptyTakes(e port.Event) bool {
	if w.modal != nil {
		return true // a modal over the empty state always takes its Esc and clicks (R95)
	}
	if w.onEmpty() && !w.emptyUp() {
		return false
	}
	at := func(p port.Point) bool { // in an overlay, or not over an empty pane
		if w.dropdown.open() && in(w.lay.dropR, p) || w.inp != nil && (in(w.lay.quick, p) || in(w.lay.inputBox, p) || in(w.lay.sym, p)) {
			return true
		}
		q, _ := w.sideAt(p)
		return q == noSide || !w.paneEmpty(q)
	}
	switch e := e.(type) {
	case port.PointerEvent:
		return at(e.Pos)
	case port.ScrollEvent:
		return at(e.Pos)
	case port.Stroke:
		if !w.onEmpty() {
			return true
		}
		if _, zoom := w.standalone.Zoom(e, w.codeSize, w.cfg.Font.Size); zoom && w.cfg.Keys == nil {
			return true // the window's size (R78)
		}
		if w.inp != nil || e.Key == port.KeyNone || w.dropdown.open() && e.Key == port.KeyEscape {
			return true // a box's own keys; its commands are judged in run
		}
		return w.emptyCmd(w.sharedCommand(w.keymap(), e))
	case port.PasteEvent:
		return !w.onEmpty() || w.target() == paneInput
	}
	return true
}

// emptyDismiss is what a press emptyTakes kept from the empty pane does:
// the list or the box over it closes, as a press elsewhere closes them.
func (w *Workspace) emptyDismiss(h port.Host, e port.Event) {
	if pe, ok := e.(port.PointerEvent); ok && pe.Kind == port.PointerPress && (!w.onEmpty() || w.emptyUp()) {
		w.closeDrop(h)
		w.closeInput(h, false)
		w.syncFocus(h)
	}
}

// EmptyShown reports whether the next frame paints the empty state (tests,
// a host's). UI goroutine.
func (w *Workspace) EmptyShown() bool { return w.emptyUp() }
