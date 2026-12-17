package ui

import (
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/somefunprojects/kaagaz/comments"
	"github.com/somefunprojects/kaagaz/internal/diskguard"
	"github.com/somefunprojects/kaagaz/internal/display"
	"github.com/somefunprojects/kaagaz/internal/work"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/view"
)

// Lengths that are not looks: how many, and when a thing is not shown at
// all. Every length that is a look is a role of the theme (view.Space).
const (
	trayMax = 6
	minPane = 60 // a pane smaller than this is not painted
)

// layout is where everything was put in the last frame, in window
// coordinates; pointer events are routed by it.
type layout struct {
	tray, hint, divider, comp, compBox, lanes port.Rect
	onePane                                   bool      // one side on screen: one strip of every tab (R113)
	inputBox, inputText                       port.Rect // the input slot's row, and its text (find.go)
	inputOther, inputAll                      port.Rect // replace: the line without the keys, and the clickable "replace all" (replace.go)
	quick                                     port.Rect // quick open's list under it (quickopen.go)
	quickRows                                 int       // the file rows it painted (the note aside)
	sym                                       port.Rect // symbol picker's list under it (symbol.go)
	symRows                                   int       // the symbol rows it painted (the note aside)
	rows                                      []trayRow
	carry                                     []view.Counter // the file header's, for the key line (paintHeaders)
	carried                                   string         // the form of the strip's note a header painted, if it carried it too
	said                                      [][2]string    // in the lane strip's place (stripSays)

	fileHead        view.HeaderLayout    // mirror of fileSide's fileHeads (for tests)
	dirs            []string             // mirror of fileSide's sideDirs (for tests)
	fileHeads       [2]view.HeaderLayout // each side's file header as painted (crumbs.go)
	sideDirs        [2][]string          // each side's crumb dirs as painted (crumbs.go)
	helpRects       [2]port.Rect         // each side's "?" button as painted (keystab.go)
	orderBtn        [2]port.Rect         // each side's review "Order" button as painted (orderlist.go)
	layoutBtn       [2]port.Rect         // each side's review layout button as painted (layout.go)
	dropR, dropRows port.Rect            // the open dropdown, and its rows

	strips      [2]stripLay  // each side's tab strip (tabs.go)
	body, head  [2]port.Rect // each side's view and header (file, fileTitle, review, reviewTitle: the roles', sides.go)
	tab         [2]*vtab     // the tab painted in body[p] by the last frame (R36, sideAt)
	headTab     [2]*vtab     // the tab painted in head[p] by the last frame (R36, crumbs/help)
	helps       []port.Rect  // each header's "?" as painted: a press opens the Keys tab (keystab.go)
	baseGoneBtn port.Rect    // "Use HEAD as base" button in paintReviewNote (window coords)

	asking *pendingQ // the agent's question as the frame began,
	asks   string    // and its line (sawQuestion)
}

type trayRow struct {
	id   comments.ID
	r    port.Rect
	kill port.Rect
	cut  bool // a comment on removed lines whose words the row has no room for
}

func in(r port.Rect, p port.Point) bool {
	return p.X >= r.Min.X && p.X < r.Max.X && p.Y >= r.Min.Y && p.Y < r.Max.Y
}

func visible(r port.Rect) bool { return r.Dx() >= minPane && r.Dy() >= minPane }

// ---------------------------------------------------------------- port.Client

// Frame implements port.Client.
func (w *Workspace) Frame(h port.Host, f port.FrameInfo, c port.Canvas, s port.Shaper) {
	defer diskguard.UI("Frame")() // the host's UI thread waits: no file system call (R102)
	defer work.Call()()           // what it does, counted for tests (R102: flat as the review grows)
	w.rv.code.spent = 0           // this call's slice of the review's build (stepCode)
	// the host's UI goroutine is the one in this call, from its first
	// line, and the frames' goroutine stays it (onUI): the review's poll
	// runs before the frame's jobs, and rel on any other goroutine asks
	// the file system (R102; check fast, an event from another goroutine
	// before this frame)
	if !port.Offscreen(h) { // a picture's frame, on its caller's goroutine: on the UI for this frame only (enterUI)
		w.noteFrame()
	}
	defer w.enterUI()()
	w.runPosted(h) // before anything of the frame (a Run's comment key judges the last frame's paint)
	if !w.capturePinned {
		w.syncCapture()
		w.capturePinned = true
		defer func() { w.capturePinned = false }()
	}
	dc := &depthCanvas{Canvas: c}
	w.guard("frame", func() { w.frame(h, f, dc, s) })
	for dc.depth > 0 { // a panic left clips or transforms open
		dc.Pop()
	}
	if w.ptr.mods == port.ModCmd || w.defHover.ed != nil {
		w.guard("def hover", func() { w.updateDefHover(h) })
	}
	w.guard("hover", w.hoverCheck)                     // after this frame's layout
	w.guard("pointer shape", func() { w.setShape(h) }) // from what this frame painted
	w.changed()
}

func (w *Workspace) frame(h port.Host, f port.FrameInfo, c port.Canvas, s port.Shaper) {
	if w.closed {
		return
	}
	// the frames begun and ended, for the full load owed behind a save's
	// rows (fullStarts): the next frame is asked for only when the next poll
	// starts it (not with the review hidden or off: it waits, at rest)
	w.rv.begun++
	defer func() {
		w.rv.ended++
		if w.fullStarts() {
			h.Invalidate() // the owed full load starts at the next poll
		}
	}()
	if f.Scale != w.scale {
		w.scale, w.cache = f.Scale, view.NewShapeCache()
	}
	w.size, w.shaper, w.now, w.host = f.Size, s, f.Now, h
	w.keepStale() // the Stale mark of a definition not confirmed (defconfirm.go)
	if w.pasteAsk == pasteDone {
		w.pasteAsk = nil // a later paste with no request is the host's own (a test's, a menu's)
	}
	w.setShown(nil) // till a strip of this frame paints it (sawQuestion)
	w.loadFonts(s)  // before anything is shaped with the theme's faces
	w.box.hits = w.box.hits[:0]
	if w.script != nil {
		w.script.tick(w, h, f.Now) // its keys come between frames, as a person's
	}
	w.forgetPainted(true) // a main editor's paint record is of this frame only (R60c), and a file entered's (R60d)
	w.poll(h)
	w.gitSwap(h) // git's list gives way to the review at a frame with no press
	w.pollAgent(h)
	w.runJobs(h)
	w.oldFollowStep(h)
	w.stepFold()      // a fold-all under way: a slice (R102 follow-up)
	w.stepBulkFolds() // a bulk tick's folds: a slice (R102)
	w.closeStep(h)    // outside any delivery: the modal settles, an answered quit is checked (R97, R98)
	if w.closed {
		return // closeStep's quit closed the workspace (a test's Config.Quit)
	}
	if w.onEmpty() && w.modal == nil && !w.emptyUp() {
		// no file yet (NewEmpty) and one may be on its way (a session's
		// tabs, an Open's read): the canvas alone, as an editor with no
		// workspace drew it (embed); nothing laid out, nothing shaped.
		// Else the empty state (empty.go) is painted as any pane is.
		c.Fill(port.R(0, 0, f.Size.X, f.Size.Y), w.th.Canvas)
		return
	}
	if w.rv.code.dirty && !w.codeBuilding() {
		w.rv.code.dirty = false
		if !w.patchLanded() {
			w.rv.code.doc = nil
			w.refreshCode() // sweepPending once the build is done (stepCode)
		}
	} else {
		// a build under way: this frame's slice (R102); files read for the
		// view meanwhile are taken in by one build after it (dirty stays)
		w.stepCode()
	}
	// every shown file's added lines brought to its buffer before this
	// frame paints (the composite this frame's slice may have ended
	// included): a file a region of which cannot be diffed in a frame has
	// its items made again, "loading…", in this frame
	w.patchTinted()
	w.gitSwapDue(h)                   // a composite finished in this frame's slice: the swap at the next frame
	if w.codeSize != w.th.Code.Size { // a size key since the last frame (a script's, in this one): presses till now were aimed at that frame
		th := w.th
		th.Code.Size, th.Interface.Size = w.codeSize, 0
		w.applyTheme(th.Resolve())
	}
	w.hostComposer(h) // after whatever moved the views
	w.hostInput(h)
	w.findSync(h) // the count and the tints of the texts this frame paints
	w.doLayout()
	c.Fill(port.R(0, 0, f.Size.X, f.Size.Y), w.th.Panel)

	w.noteCaretComment()
	w.stepBlame(h)
	if w.comp != nil { // painted anew below, if in view
		w.comp.local, w.comp.localBox = port.Rect{}, port.Rect{}
	}
	w.paintSide(h, f, c, s, paneLeft)
	w.paintSide(h, f, c, s, paneRight)
	w.noteOpened() // after both: the file's view is in either side
	// another tab shown in the review's place: the review was not painted
	v := w.reviewTab()
	at := w.whereIs(v)
	w.noteReviewPainted(at != paneNone && w.sides[at].cur == v && visible(w.lay.body[at]))
	w.landPending() // a landing in a folded file opened: the list took its rows in this paint
	w.paintLanes(c)
	w.paintInput(c, s)
	w.placeComposer()
	w.mbPainted(h)
	w.paintHeaders(c)
	w.paintHover(c) // after this frame's layout of both panes; under the tray, the strip and every popup
	w.paintTabs(c)
	if w.lay.divider.Dy() > 0 {
		c.Fill(w.lay.divider, w.th.Hairline)
	}
	w.paintTray(c)
	w.paintHint(c)
	w.paintRemovedHover(c)
	w.paintQuick(c)
	w.paintSymbol(c)
	w.paintDrop(c) // over everything else
	// but the close modal, over the whole window (modal.go)
	w.paintModal(c)
	w.sweepFlows()
	switch {
	case w.msg != "" && w.msgAt.IsZero():
		h.Invalidate() // said after this frame's last look at the note: the next frame shows it
	case w.noteUp():
		h.InvalidateAt(w.msgAt.Add(msgFor))
	}
	w.cache.EndFrame()
}

const msgFor = 6 * time.Second

// noteUp reports whether the note is shown in this frame. A note is timed
// by the frame clock alone (sayNote): the first frame that looks at it
// after it was said (wherever in the frame it was said: between frames, a
// job, poll, a script step) stamps it with its time; a clock gone back
// stamps it again.
func (w *Workspace) noteUp() bool {
	if w.msg == "" {
		return false
	}
	if w.msgAt.IsZero() || w.now.Before(w.msgAt) {
		w.msgAt = w.now
	}
	return w.now.Sub(w.msgAt) < msgFor
}

const pressCodeFirst = "click a code line first" // how a refused comment key's sentence ends

// framer is what paints a pane: a text view, or the list of the code view.
type framer interface {
	Frame(h port.Host, f port.FrameInfo, c port.Canvas, s port.Shaper)
}

// paintSide paints the tab side p shows.
func (w *Workspace) paintSide(h port.Host, f port.FrameInfo, c port.Canvas, s port.Shaper, p paneID) {
	r := w.lay.body[p]
	v := w.sides[p].cur
	if v == nil && p == paneLeft && !w.hasFileTabs() {
		v = w.emptyTab
	}
	if v != nil && visible(r) {
		w.lay.tab[p] = v
	}
	w.box.painting = p
	defer func() { w.box.painting = noSide }()
	switch {
	case v == nil: // no second side
	case v == w.emptyTab:
		w.paintEmpty(c, r)
	case v.kind == kindFile:
		w.paneFrame(h, f, c, s, v.ed, r)
	case v.kind == kindKeys:
		w.paintKeys(c, r, v.keys, w.keysFocused() == v.keys && w.winFocused)
	case v.kind == kindReview && w.gitUp():
		w.paneFrame(h, f, c, s, w.rv.git.list, r) // git's list until the first composite
	case v.kind == kindReview && w.firstBuild():
		w.paintReviewNote(h, c, r) // no composite yet: how far its build is (R102)
	case v.kind == kindResults:
		v.res.tourMarks() // a tour's "code changed" marks, of the text this frame shows
		v.res.m.Recount() // an edge row's count follows its file before the frame shows it
		fallthrough
	case w.listOfTab(v) != nil:
		w.paneFrame(h, f, c, s, w.listOfTab(v), r)
	default:
		w.paintReviewNote(h, c, r)
	}
}

// paneFrame paints one view into r.
func (w *Workspace) paneFrame(h port.Host, f port.FrameInfo, c port.Canvas, s port.Shaper, ed framer, r port.Rect) {
	if !visible(r) {
		return
	}
	c.PushTransform(port.Translate(r.Min.X, r.Min.Y))
	c.PushClip(port.R(0, 0, r.Dx(), r.Dy()))
	ed.Frame(paneHost{h}, port.FrameInfo{Now: f.Now, Size: port.Point{X: r.Dx(), Y: r.Dy()}, Scale: f.Scale, PrevSubmit: f.PrevSubmit}, c, s)
	c.Pop()
	c.Pop()
}

func (w *Workspace) doLayout() {
	W, H := w.size.X, w.size.Y
	var l layout
	ks := w.th.Space.KeyStrip
	if said := w.refusal(W - 2*w.th.Space.Side); w.width(said) > W-2*w.th.Space.Side && w.noteUp() {
		ks *= 2 // a refusal that does not fit takes a second row: its to-do is never cut (R84)
	}
	bottom := max(0, H-ks)
	l.hint = port.R(0, bottom, W, H)
	top := min(w.th.Space.PaneHeader, bottom)
	least := 6 * w.th.Space.Side // the narrowest the divider lets a pane be: a gutter and four characters (120 at 13)
	narrow := w.cfg.Layout == LayoutFile
	var outer [2]port.Rect // each side's place: its strip, header and body
	switch {
	case !w.twoSides():
		outer[paneLeft] = port.R(0, 0, W, bottom)
	case w.bottom: // the second side below (job D)
		sy := float32(int(bottom * w.split))
		sy = max(min(sy, bottom-least-w.th.Space.Divider), min(least, bottom))
		if narrow || bottom < 2*least+w.th.Space.Divider {
			outer[w.kside] = port.R(0, 0, W, bottom) // one side at a time: the focused one
			break
		}
		l.divider = port.R(0, sy, W, min(bottom, sy+w.th.Space.Divider))
		outer[paneLeft], outer[paneRight] = port.R(0, 0, W, sy), port.R(0, l.divider.Max.Y, W, bottom)
	default:
		sx := float32(int(W * w.split))
		sx = max(min(sx, W-least-w.th.Space.Divider), min(least, W))
		if narrow || W < 2*least+w.th.Space.Divider { // one pane at a time: the focused one gets the window
			if w.kside == paneRight {
				sx = 0
			} else {
				sx = W
			}
		}
		l.divider = port.R(sx, 0, min(W, sx+w.th.Space.Divider), bottom)
		rx := min(W, sx+w.th.Space.Divider)
		if narrow {
			rx, l.divider = sx, port.Rect{} // no divider: the right side, when asked for, has the whole pane; nothing to drag
		}
		outer[paneLeft], outer[paneRight] = port.R(0, 0, sx, bottom), port.R(rx, 0, W, bottom)
	}
	var stripR [2]port.Rect
	l.onePane = !visible(outer[paneLeft]) || !visible(outer[paneRight])
	for p, o := range outer {
		st := float32(0)
		n := len(w.sides[p].tabs)
		if l.onePane {
			n = len(w.paneTabs()) // every tab of both sides (R113)
		}
		if o.Dx() > 0 && n > 1 { // two tabs or more: the side's strip (R82), same height as review headings
			st = min(w.th.Space.TabStrip, max(0, o.Dy()-top)/2)
		}
		stripR[p] = port.R(o.Min.X, o.Min.Y, o.Max.X, o.Min.Y+st)
		l.head[p] = port.R(o.Min.X, o.Min.Y+st, o.Max.X, o.Min.Y+st+top)
		l.body[p] = port.R(o.Min.X, o.Min.Y+st+top, o.Max.X, o.Max.Y)
	}
	room := func(p paneID) float32 { return max(0, outer[p].Dy()-top) / 2 }
	fs, ls := w.fileSide(), w.listSide()
	lanes := ls // the lane strip at the top of the list's side, else of a side with no file role
	if lanes == noSide {
		lanes = paneLeft
		if w.twoSides() && fs == paneLeft {
			lanes = paneRight
		}
	}
	l.said = w.stripSays()
	if len(l.said) > 0 || len(w.laneSegs()) > 0 { // the lane strip, or the sentences in its place, from the pane's height (lanes.go)
		b := &l.body[lanes]
		s := min(float32(max(1, len(l.said)))*w.th.Space.LaneStrip, room(lanes))
		if len(l.said) == 0 && outer[lanes].Dy()-top-s < w.th.Space.Banner {
			s = 0 // to the tallest row: one that can't show whole can't be read
		}
		l.lanes, b.Min.Y = port.R(b.Min.X, b.Min.Y, b.Max.X, b.Min.Y+s), b.Min.Y+s
	}
	if fs != noSide {
		n := min(len(w.trayList()), trayMax)
		th := float32(0)
		if n > 0 {
			th = w.th.Space.TrayHeader + float32(n)*w.th.Space.TrayRow + w.th.Space.Unit
			th = min(th, room(fs))
		}
		b := &l.body[fs]
		l.tray, b.Max.Y = port.R(b.Min.X, b.Max.Y-th, b.Max.X, b.Max.Y), b.Max.Y-th
	}
	if in := w.inp; in != nil { // the input slot's row at the top of its side, under the header
		r := &l.body[w.slotSide(in.at, outer)]
		l.inputBox = port.R(r.Min.X, r.Min.Y, r.Max.X, r.Min.Y+min(w.inputHeight(), max(0, r.Dy())))
		r.Min.Y = l.inputBox.Max.Y
	}
	l.asking, _ = w.pendingQuestion() // first: a line of a later one never arms this one
	l.asks = w.agentQuestionLine()
	w.lay = l
	for p := range stripR {
		w.layTabs(paneID(p), stripR[p])
	}
}

// relayout lays the sides out again between frames, after a change of
// sides or roles (a press on the side with no role, a move, a split): what
// a press is aimed at follows at once. What the last frame painted of the
// roles' headers and the tray is dropped till the next (it was another
// view's); the rest is kept.
func (w *Workspace) relayout() {
	keep := w.lay
	w.doLayout()
	l := &w.lay
	l.asking, l.asks = keep.asking, keep.asks
	l.quick, l.quickRows, l.inputText = keep.quick, keep.quickRows, keep.inputText
	if w.inp != nil && keep.inputBox.Dy() > 0 {
		l.inputBox = keep.inputBox
	}
	l.inputOther, l.inputAll = keep.inputOther, keep.inputAll
	l.sym, l.symRows = keep.sym, keep.symRows
	l.dropR, l.dropRows, l.carry = keep.dropR, keep.dropRows, keep.carry
	for p := range w.sides {
		if l.body[p] == keep.body[p] {
			l.tab[p] = keep.tab[p]
		}
		if l.head[p] == keep.head[p] {
			l.headTab[p], l.fileHeads[p], l.sideDirs[p], l.helpRects[p], l.orderBtn[p], l.layoutBtn[p] = keep.headTab[p], keep.fileHeads[p], keep.sideDirs[p], keep.helpRects[p], keep.orderBtn[p], keep.layoutBtn[p]
		}
	}
	if fs := w.fileSide(); fs != noSide && l.body[fs] == keep.body[fs] {
		if l.head[fs] == keep.head[fs] {
			l.rows = keep.rows
		}
		l.comp, l.compBox = keep.comp, keep.compBox
	}
	w.syncHeaderLay()
}

// syncHeaderLay refreshes the mirror header-hit fields (helps, fileHead, dirs)
// from the per-side arrays after roles() shifts/zeroes sides or relayout()
// preserves per-side header layouts between frames.
func (w *Workspace) syncHeaderLay() {
	w.lay.helps = w.lay.helps[:0]
	for p := range w.lay.helpRects {
		if r := w.lay.helpRects[p]; r.Dx() > 0 && r.Dy() > 0 {
			w.lay.helps = append(w.lay.helps, r)
		}
	}
	if fs := w.fileSide(); fs != noSide {
		w.lay.fileHead, w.lay.dirs = w.lay.fileHeads[fs], w.lay.sideDirs[fs]
	} else {
		w.lay.fileHead, w.lay.dirs = view.HeaderLayout{}, nil
	}
}

// Event implements port.Client.
func (w *Workspace) Event(h port.Host, e port.Event) {
	// as Frame: the host's UI thread waits, no file system call, one slice
	// of the review's build (R102)
	defer diskguard.UI("Event")()
	defer work.Call()()
	w.rv.code.spent = 0
	defer w.enterUI()() // this call's goroutine, for this call only (onUI): a Load from a key handler is refused
	if !w.gate.Enter() {
		return // R98: a close has decided; nothing changes from now (a focus change included: nothing to keep)
	}
	defer w.gate.Leave()
	defer w.guard("hover", func() { w.hoverEvent(e) }) // after every way out: the pointer as this event left it
	if !w.capturePinned {
		w.syncCapture()
		w.capturePinned = true
		defer func() { w.capturePinned = false }()
	}
	if p, ok := e.(port.PointerEvent); ok && w.secondary(h, p) {
		w.notePointer(e) // where it is and whether a button is down: a closing press's release too
		w.changed()      // the host's notice, as at the end of Event
		return           // the secondary button's, before anything else sees it (menu.go)
	}
	if _, focus := e.(port.FocusEvent); !w.HasFile() && !focus && !w.emptyTakes(e) {
		w.guard("event", func() { w.emptyDismiss(h, e) })
		return // no file yet (NewEmpty): no key, press or scroll reaches the placeholder
	}
	w.notePointer(e)
	behind := w.modal == nil && !w.modalRepeat(e) // an input the close prompt takes changes nothing behind it (R95 over R72)
	if p, ok := e.(port.PointerEvent); ok && p.Kind == port.PointerPress && behind {
		w.clearHere() // a press elsewhere ends the walk's highlight (agentorder.go) and any pending landing
		w.cancelLandWait()
	}
	after := func() {}
	if behind {
		w.gitHeard(e)         // a press in the review pane holds git's list one frame (gitSwap)
		after = w.undo.Act(e) // a person's event ends a pending undo, in any view (view.UndoSlot)
	}
	w.guard("event", func() { w.event(h, e) })
	after()
	switch e := e.(type) {
	case port.PointerEvent, port.ScrollEvent, port.FocusEvent:
		w.guard("def hover", func() { w.updateDefHover(h) })
		w.guard("pointer shape", func() { w.setShape(h) }) // a still frame: from what the last one painted
	case port.Stroke:
		if e.Key == port.KeyNone || w.defHover.ed != nil || w.ptr.mods == port.ModCmd {
			w.guard("def hover", func() { w.updateDefHover(h) })
			w.guard("pointer shape", func() { w.setShape(h) })
		}
	}
	w.changed()
}

// heard counts the person's key events, every one, before the menu, a
// dropdown, an input slot or a pane takes it: a stroke or a paste is an
// input (touch), and one that is not a modifier alone moves on (w.keys:
// a pending lookup is dropped, lookLands). Typed text counts in
// ReplaceText. UI goroutine.
func (w *Workspace) heard(e port.Event) {
	if w.modal != nil || w.modalRepeat(e) {
		return // the close prompt's: no input behind it (Event)
	}
	switch e := e.(type) {
	case port.Stroke:
		w.touch()
		if e.Key != port.KeyNone { // not a modifier alone
			w.keys++
			w.movedOn()
		}
	case port.PasteEvent:
		w.touch()
		w.keys++
		w.movedOn()
	}
}

// movedOn drops a pending lookup the person moved on from now, once the
// key is handled (an esc or a newer lookup has its own say), not when its
// answer comes: its wait (up to wire.DefaultBudget) ends with the key.
func (w *Workspace) movedOn() {
	w.cancelLandWait()
	if w.defAt == nil {
		return
	}
	w.post(func(port.Host) {
		if at := w.defAt; at != nil && at.look != nil && !w.ended(at) && at.look.keys != w.keys {
			at.lands()
		}
	})
}

// heldKeyEvent is the one place the held key is recorded and kept out
// (find.go, "the key that closed a box"): every key passes it before any
// surface (the menu included) sees it. It reports whether e is taken.
func (w *Workspace) heldKeyEvent(e port.Event) bool {
	switch e := e.(type) {
	case port.Stroke:
		if e.Key == port.KeyNone {
			return false // a modifier alone: neither another key nor the held one
		}
		down := w.keyDown && samePhysical(e.Key, e.Rune, w.heldKey)
		if down && w.modalHeld {
			return true // down when the close modal opened or took an answer: never acts until let go or another key (modal.go)
		}
		w.modalHeld = false // another key
		w.keyDown = true
		same := w.enterHeld && samePhysical(e.Key, e.Rune, w.heldKey)
		if same && !w.keySurface() {
			return true // the key that closed or left a surface, not let go yet
		}
		if !same {
			// another key: the hold ends; a key pressed while a surface is
			// up is the one that may close or leave it, now or when it
			// closes itself later (search, as its results land)
			w.enterHeld, w.heldKey = w.keySurface(), e
		}
	case port.KeyRelease:
		if samePhysical(e.Key, e.Rune, w.heldKey) {
			w.enterHeld, w.keyDown, w.modalHeld = false, false, false // its key-up
		}
	}
	return false
}

// modalRepeat reads the held-key record: e repeats the key that answered the close prompt, not let go (heldKeyEvent takes it).
func (w *Workspace) modalRepeat(e port.Event) bool {
	s, ok := e.(port.Stroke)
	return ok && s.Key != port.KeyNone && w.keyDown && w.modalHeld && samePhysical(s.Key, s.Rune, w.heldKey)
}

// samePhysical reports whether key k (rune r) is the physical key of s:
// modifiers aside (one let go before the key repeats it plain), shifted
// symbols as their base key, letters in either case.
func samePhysical(k port.Key, r rune, s port.Stroke) bool {
	a, b := port.BaseKey(port.Stroke{Key: k, Rune: r}), port.BaseKey(port.Stroke{Key: s.Key, Rune: s.Rune})
	return a.Key == b.Key && a.Rune == b.Rune
}

// keySurface reports whether a surface that takes the keys is up: the
// comment box, the input slot (find, search, quick open, go to line and
// their results), the close prompt, the right-click menu or a breadcrumb
// dropdown, the Keys tab with the keys.
func (w *Workspace) keySurface() bool {
	return w.inp != nil || w.comp != nil || w.modal != nil || w.dropdown.open() || w.keysFocused() != nil
}

func (w *Workspace) event(h port.Host, e port.Event) {
	if w.closed {
		return
	}
	w.heard(e) // before any surface takes it: the right-click menu's closing key counts too
	if w.heldKeyEvent(e) {
		return
	}
	if w.modal != nil && w.modalEvent(h, e) {
		return // the close modal takes every input till answered (modal.go)
	}
	if w.menuEvent(h, e) {
		return
	}
	switch e := e.(type) {
	case port.FocusEvent:
		if e.Focused && !w.winFocused {
			// the keyboard is back: the window's return, or (embedded) a
			// click from the host's terminal into the editor (R61)
			w.lookAtTree()
			w.chgLook++ // and the file tabs' base: a commit, a sleep (changediff.go)
		}
		w.winFocused = e.Focused
		w.enterHeld, w.keyDown, w.modalHeld = false, false, false // its key-up may go elsewhere: it never sticks
		w.syncFocus(h)
	case port.Stroke:
		if e.Key == port.KeyNone {
			return // modifier-only change: def hover and cursor shape updated after event
		}
		if w.key(h, e) {
			h.Invalidate()
			return
		}
		if e.Key != port.KeyNone && w.dropping("typed") { // the file left, while a person's open is under way
			return
		}
		if e.Key != port.KeyNone && w.target() != paneInput {
			w.useScreen() // a key reaching a pane: a late file does not take it ("the order of opens")
		}
		kh := keysHost{paneHost{h}, w} // a paste asked is owed to what has the keys
		if l := w.focusedList(); l != nil && w.target() == paneRight {
			if !w.reviewArrow(h, e) {
				l.Event(kh, e)
			}
		} else if ed := w.targetEditor(); ed != nil {
			ed.Event(kh, e)
		}
		w.findSync(h) // typed into the box: the matches follow at once
	case port.PasteEvent:
		if asker := w.pasteAsk; asker != nil {
			w.pasteAsk = pasteDone // one request, one answer: a second is stale
			if asker == pasteDone {
				break // that request was answered already
			}
			if asker != w.keysOwner() { // the keys moved before the answer: not pasted in another text
				w.say("Paste cancelled: focus moved")
				break
			}
		}
		if w.dropping("pasted") {
			break
		}
		if w.target() != paneInput {
			w.useScreen()
		}
		if w.target() == paneComposer {
			w.revealComposer()
		}
		if in := w.inp; in != nil && w.target() == paneInput && (in.kind == inputOpen || in.kind == inputNewFile || in.kind == inputGoto || in.kind == inputSymbolFile || in.kind == inputSymbolWorkspace) {
			e.Text = firstLine(e.Text) // a path, symbol, or line number is one line
		}
		if k := w.keysFocused(); k != nil {
			w.keysPaste(k, e.Text)
		} else if t := w.target(); t != paneRight {
			if ed := w.targetEditor(); ed != nil {
				ed.Event(paneHost{h}, e)
			}
		} else if l := w.focusedList(); l != nil {
			l.Event(paneHost{h}, e)
		}
		w.findSync(h)
	case port.ScrollEvent:
		w.touch()
		w.useScreen()
		w.cancelLandWait()
		if w.dropdown.open() && in(w.lay.dropR, e.Pos) {
			w.scrollDrop(h, e.Delta.Y)
			break
		}
		if w.inp != nil && w.inp.open != nil && in(w.lay.quick, e.Pos) {
			w.scrollQuick(e.Delta.Y)
			h.Invalidate()
			break
		}
		if w.inp != nil && (w.inp.symFile != nil || w.inp.symWS != nil) && in(w.lay.sym, e.Pos) {
			w.scrollSymbol(e.Delta.Y)
			h.Invalidate()
			break
		}
		if w.capture != paneNone { // a wheel during a drag scrolls the pane being dragged in
			p, r := w.capture, w.captureRect(w.capture)
			e.Pos = port.Point{X: e.Pos.X - r.Min.X, Y: e.Pos.Y - r.Min.Y}
			if (p == paneLeft || p == paneRight) && w.sides[p].cur != nil && w.sides[p].cur.kind == kindKeys {
				w.sides[p].cur.keys.scroll += e.Delta.Y
				h.Invalidate()
			} else if ed, l := w.captureView(p); l != nil {
				l.Event(paneHost{h}, e)
			} else if ed != nil {
				ed.Event(paneHost{h}, e)
			}
			break
		}
		if w.comp != nil && in(w.lay.compBox, e.Pos) {
			e.Pos = port.Point{X: e.Pos.X - w.lay.comp.Min.X, Y: e.Pos.Y - w.lay.comp.Min.Y}
			w.comp.ed.Event(paneHost{h}, e)
			break
		}
		if w.inp != nil && in(w.lay.inputBox, e.Pos) {
			e.Pos = port.Point{X: e.Pos.X - w.lay.inputText.Min.X, Y: e.Pos.Y - w.lay.inputText.Min.Y}
			w.inp.ed.Event(paneHost{h}, e)
			break
		}
		if q, r := w.sideAt(e.Pos); q != noSide {
			v := w.sides[q].cur
			if v.kind == kindKeys {
				v.keys.scroll += e.Delta.Y
				h.Invalidate()
				break
			}
			e.Pos = port.Point{X: e.Pos.X - r.Min.X, Y: e.Pos.Y - r.Min.Y}
			if l := w.listOfTab(v); l != nil {
				l.Event(paneHost{h}, e)
			} else if v.ed != nil {
				v.ed.Event(paneHost{h}, e)
			}
		}
	case port.KeyRelease: // the held key's own key-up: heldKeyEvent
	case port.PointerEvent:
		if e.Kind == port.PointerPress {
			w.enterHeld, w.keyDown, w.modalHeld = false, false, false // a press ends it: it never sticks
			w.touch()
			if !(e.Clicks > 1 && w.jumped) && (e.Mods != port.ModCmd || e.Clicks > 1) {
				w.useScreen() // cmd-click starts a lookup (as isNoUseCmd(CmdDefinition)); a suppressed follow-up click of a jump is no use of the screen
			}
			w.hold, w.again = false, false // the person's press ends a hold (held)
		}
		w.pointer(h, e)
	}
	w.poll(h)
}

func (w *Workspace) rectOf(p paneID) port.Rect {
	switch p {
	case paneLeft:
		return w.bodyOf(w.fileSide())
	case paneRight:
		return w.bodyOf(w.listSide())
	case paneComposer:
		return w.lay.comp
	case paneInput:
		return w.lay.inputText
	}
	return port.Rect{}
}

func (w *Workspace) pointer(h port.Host, e port.PointerEvent) {
	if e.Kind == port.PointerPress || e.Kind == port.PointerRelease {
		was, y := w.comp, e.Pos.Y
		defer func() {
			if c := w.comp; c != nil && c != was {
				w.jumped, c.pressY = true, y // the rest of the click that opened a box does nothing
			}
		}()
	}
	ks := w.kside
	if e.Kind == port.PointerPress {
		defer func() {
			if w.kside != ks {
				w.keysMoved() // a press gave the keys to the other side: as its tab's click does (the order of opens)
			}
		}()
	}
	// movedNow counts the keys moved by this press at once, before what
	// the press goes on to ask (a row of git's list opening its file, a
	// definition): a request asked by the press that moved the keys is
	// not turned away by that move (toBackground).
	movedNow := func() {
		if e.Kind == port.PointerPress && w.kside != ks {
			w.keysMoved()
			ks = w.kside
		}
	}
	switch e.Kind {
	case port.PointerPress:
		w.cancelUndo()
		w.pressEndsAim(e.Pos)
		w.capture, w.captureTab, w.dragSplit, w.pressClosed = paneNone, nil, false, ""
		// the crumbs' list first, any button: a press that closes it does
		// nothing else (no menu, no caret, the find box stays: R87)
		if d := w.dropdown; d != nil && !d.isMenu() {
			if e.Clicks > 1 {
				return // the rest of the click that chose or closed, never what is under it
			}
			if d.open() {
				if in(w.lay.dropR, e.Pos) {
					w.pressDrop(h, e)
					return
				}
				if dir := w.crumbAt(e.Pos); dir == "" || (dir == d.dir && w.headAt(e.Pos) == d.side) || e.Button != port.ButtonPrimary {
					w.pressDrop(h, e)
					return
				}
			}
			w.dropdown = nil // closed, or another crumb's press, which drops that one's list
			if !d.open() && in(w.lay.dropR, e.Pos) {
				return // on the list as last painted, closed since: what is under it was not seen
			}
		}
		if w.menuPress(h, e) {
			return // the right-click menu's (menu.go)
		}
		if e.Clicks > 1 && w.jumped {
			return // the rest of the click that jumped, never what is under it now
		}
		w.jumped = false
		if w.inp != nil && w.inp.open != nil && in(w.lay.quick, e.Pos) {
			w.pressQuick(h, e)
			return
		}
		if w.inp != nil && (w.inp.symFile != nil || w.inp.symWS != nil) && in(w.lay.sym, e.Pos) {
			w.pressSymbol(h, e)
			return
		}
		// the scrollbar's zone is beneath what is painted over the panes
		// (quick open above, the dropdown below): it is asked after them
		_, _, lane := w.scrollZoneAt(e.Pos)
		if w.inp != nil && !in(w.lay.inputBox, e.Pos) && !lane {
			w.closeInput(h, false) // a press anywhere else: the box goes, the caret stays, the press does what it does
		} else if w.inp != nil && w.replacePress(h, e) {
			return // "replace all" (replace.go)
		}
		if !(w.comp != nil && in(w.lay.compBox, e.Pos)) && !(w.inp != nil && in(w.lay.inputBox, e.Pos)) {
			if q, _ := w.sideAt(e.Pos); q != noSide && w.sides[q].cur.kind == kindKeys {
				w.pressKeys(h, q) // the Keys tab: the keys, nothing more
				return
			}
		}
		if w.pressLane(h, e) {
			return // the scrollbar's: no box closes, no caret moves (view/scrollbar.go)
		}
		// OffText/Refused on any list side (ruling (b), closes D13 gap on unfocused review header)
		offMarked := false
		for sp := range w.sides {
			sq := paneID(sp)
			l := w.listOf(sq)
			if l == nil {
				continue
			}
			inLanes := sq == w.listSide() && in(w.lay.lanes, e.Pos)
			inEdge := in(w.lay.body[sp], e.Pos) && w.onDivider(e.Pos)
			if inLanes || in(w.lay.head[sp], e.Pos) || inEdge {
				l.OffText, l.Refused = true, w.sides[sp].cur.kind == kindReview
				offMarked = true
			}
		}
		if !offMarked && w.listView() == nil {
			ls := w.listSide()
			if s := w.sideOf(ls); s != nil && s.cur != nil && s.cur.kind == kindReview {
				if l := w.rv.code.list; l != nil && (in(w.lay.lanes, e.Pos) || in(w.headOf(ls), e.Pos) || in(w.bodyOf(ls), e.Pos)) {
					l.OffText, l.Refused = true, true
				}
			}
		}
		if w.onDivider(e.Pos) {
			w.dragSplit = true
			return
		}
		for _, row := range w.lay.rows {
			if in(row.kill, e.Pos) {
				w.deleteComment(row.id)
				h.Invalidate()
				return
			}
			if in(row.r, e.Pos) {
				w.parkComposer(h)
				w.traySel = row.id
				w.jumpToComment(h, row.id)
				if row.cut {
					w.openStray(h, row.id)
				}
				h.Invalidate()
				return
			}
		}
		isComp := w.comp != nil && in(w.lay.compBox, e.Pos)
		isInp := !isComp && w.inp != nil && in(w.lay.inputBox, e.Pos)
		q, r := noSide, port.Rect{}
		switch {
		case isComp:
			r = w.lay.comp
		case isInp:
			r = w.lay.inputText
		default:
			q, r = w.sideAt(e.Pos)
		}
		onBox, at := false, -1 // a press in a file side, as the last frame showed it
		if w.comp != nil && !isComp && !w.extendsBox(q, r, e) {
			w.pressClosed = w.editingDraft()
			if q != noSide && w.sides[q].cur.kind == kindFile && w.sides[q].cur.ed != nil {
				// what the press is on is judged before the box closes:
				// its rows leave the text, and the text under the pointer
				// moves
				ed := w.sides[q].cur.ed
				lp := port.Point{X: e.Pos.X - r.Min.X, Y: e.Pos.Y - r.Min.Y}
				_, _, onBox = ed.BoxAt(lp)
				_, onMark := ed.MarkAt(lp)
				_, inGutter := ed.GutterAt(lp)
				_, onNote := ed.NoteRowAt(lp)
				_, _, onBlock := ed.BlockRowAt(lp)
				if off, ok := ed.OffsetAt(lp); ok && !onBox && !onMark && !inGutter && !onNote && !onBlock && e.Mods == 0 && e.Clicks <= 1 {
					at = off
				}
			}
			// no modal comment box: a press anywhere else closes it, what
			// is typed kept as a draft (nothing typed: cancelled), and
			// does what it does there
			w.parkComposer(h)
		}
		if !isComp && !isInp && q == noSide {
			switch {
			case in(w.lay.lanes, e.Pos):
				w.pressLanes(h, e.Pos)
			case w.stripAt(e.Pos) != paneNone:
				w.pressTabs(h, w.stripAt(e.Pos), e)
			case w.headAt(e.Pos) != noSide:
				hp := w.headAt(e.Pos)
				help, rev, ord, lay := w.onHelp(e.Pos), w.onReviewButton(e.Pos), w.onOrderButton(e.Pos), w.onReviewCap(&w.lay.layoutBtn, e.Pos)
				w.focusSide(h, hp)
				movedNow()
				if rev {
					w.run(h, CmdReviewPane) // as its key
				} else if ord {
					w.run(h, CmdReviewOrder)
				} else if lay {
					_, cmd := w.layoutCap()
					w.run(h, cmd) // as the palette's command
				} else if help {
					w.openKeys(h)
				} else if w.sides[hp].cur != nil && w.sides[hp].cur.kind == kindFile {
					w.pressCrumbs(h, hp, e.Pos)
				}
			}
			return
		}
		if isComp {
			w.capture, w.captureTab = paneComposer, nil
			e.Pos = port.Point{X: e.Pos.X - r.Min.X, Y: e.Pos.Y - r.Min.Y}
			if w.comp != nil {
				w.comp.ed.Event(paneHost{h}, e)
			}
			return
		}
		if isInp {
			w.capture, w.captureTab = paneInput, nil
			e.Pos = port.Point{X: e.Pos.X - r.Min.X, Y: e.Pos.Y - r.Min.Y}
			if w.inp != nil {
				w.inp.ed.Event(paneHost{h}, e)
			}
			return
		}
		// Side q's body (paneLeft or paneRight): one unified path for both sides.
		w.focusSide(h, q)
		movedNow()
		v := w.sides[q].cur
		ed, l := w.viewOf(q)
		if v.kind == kindReview && l == nil && e.Button == port.ButtonPrimary && w.rv.baseGone != "" && in(w.lay.baseGoneBtn, e.Pos) {
			w.useHeadAsBase(h)
			return
		}
		aimEd, aimAt := ed, port.Point{X: e.Pos.X - r.Min.X, Y: e.Pos.Y - r.Min.Y}
		if l != nil {
			_, aimEd, aimAt, _ = l.TextAt(aimAt)
		}
		if aimEd != nil { // the press is on what the latest frame painted there (R84)
			to, ok := aimEd.Aim(aimAt)
			if !ok {
				w.noComment(h, "Line changed or off screen — try again")
				return
			}
			e.Pos.X, e.Pos.Y = e.Pos.X+to.X-aimAt.X, e.Pos.Y+to.Y-aimAt.Y // both: the row can break elsewhere since (view Aim)
		}
		w.capture, w.captureTab = q, v
		winPos := e.Pos
		e.Pos = port.Point{X: e.Pos.X - r.Min.X, Y: e.Pos.Y - r.Min.Y}
		if e.Mods == port.ModCmd && e.Clicks <= 1 {
			// cmd-click: the press puts the caret, then the definition
			// of the name there (definition.go)
			defer w.defPress(h, winPos)()
		}
		if l != nil {
			l.Event(paneHost{h}, e)
			if v.kind == kindReview && l.OffText {
				l.Refused = true // off code in the code view: no edit at the caret (R84)
			}
			if !w.jumped && w.onCopy() {
				w.say("%s", w.onCopyRefusal())
			}
			return
		}
		if v.kind == kindFile && ed != nil {
			// a press on a comment's gutter mark opens or closes its box
			// and selects the comment in the tray; the caret stays where
			// it is, and so does the line (boxes.go)
			if id, ok := ed.MarkAt(e.Pos); ok {
				w.capture, w.captureTab = paneNone, nil
				h.Invalidate()
				w.pressMark(h, ed, comments.ID(id), 0)
				return
			}
			if key, _, ok := ed.ChangeHitAt(e.Pos); ok && e.Button == port.ButtonPrimary && e.Mods == 0 {
				w.capture, w.captureTab = paneNone, nil
				w.toggleRemoved(h, v, key)
				return
			}
			if key, ok := ed.NoteRowAt(e.Pos); ok && e.Button == port.ButtonPrimary && e.Mods == 0 {
				w.capture, w.captureTab = paneNone, nil
				w.expandRemoved(h, v, key)
				return
			}
			if _, _, ok := ed.BlockRowAt(e.Pos); ok {
				w.capture, w.captureTab = paneNone, nil
				return
			}
			if at >= 0 {
				// the caret where the text was clicked
				w.capture, w.captureTab = paneNone, nil
				ed.SelectRange(paneHost{h}, at, at)
				h.Invalidate()
				return
			}
			if _, _, ok := ed.BoxAt(e.Pos); ok || onBox {
				w.capture, w.captureTab = paneNone, nil
				w.boxPress(h, q, 0, 0, e.Pos)
				h.Invalidate()
				return
			}
			ed.Event(paneHost{h}, e)
		}
	case port.PointerLeave: // as a move off every pane: nothing is hovered
		w.hover(h, port.PointerEvent{Kind: port.PointerMove, Pos: port.Point{X: -1, Y: -1}})
	case port.PointerDrag, port.PointerRelease, port.PointerMove:
		if w.menuRelease(h, e) {
			return
		}
		if w.dragSplit {
			if e.Kind == port.PointerRelease {
				w.dragSplit = false
			} else if w.bottom && w.lay.hint.Min.Y > 0 {
				w.split = max(0.15, min(0.85, e.Pos.Y/w.lay.hint.Min.Y))
			} else if !w.bottom && w.size.X > 0 {
				w.split = max(0.15, min(0.85, e.Pos.X/w.size.X))
			}
			h.Invalidate()
			return
		}
		p := w.capture
		if e.Kind == port.PointerRelease {
			w.capture, w.captureTab = paneNone, nil
		}
		if e.Kind == port.PointerMove {
			if w.dropdown.open() && in(w.lay.dropR, e.Pos) {
				e.Pos = port.Point{X: -1, Y: -1} // what is under the dropdown is not hovered
			}
			w.hover(h, e)
			return
		}
		if c := w.comp; c != nil && c.base != nil && w.jumped && (p == paneLeft || p == paneRight) && w.sides[p].cur != nil && w.sides[p].cur.kind == kindReview && e.Kind == port.PointerDrag {
			if dy := e.Pos.Y - c.pressY; max(dy, -dy) > w.th.RowHeight(w.th.Code)/2 {
				w.capture, w.captureTab = paneNone, nil
				w.parkComposer(h)
				w.noComment(h, "No drag on removed lines — click, then Shift-click")
			}
			return
		}
		r := w.captureRect(p)
		e.Pos = port.Point{X: e.Pos.X - r.Min.X, Y: e.Pos.Y - r.Min.Y}
		if ed, l := w.captureView(p); l != nil {
			l.Event(paneHost{h}, e)
		} else if ed != nil {
			ed.Event(paneHost{h}, e)
		}
	}
}

// pressLane gives a press in a side's scrollbar zone (view InLane) to
// that side's view and nothing else; the drag and release follow it there
// (capture). The divider's grip, where the two meet, stays the divider's.
// It reports whether the press was the lane's.
func (w *Workspace) pressLane(h port.Host, e port.PointerEvent) bool {
	q, lp, ok := w.scrollZoneAt(e.Pos)
	if !ok {
		return false
	}
	w.capture, w.captureTab, e.Pos = q, w.sides[q].cur, lp
	if ed, l := w.viewOf(q); l != nil {
		l.Event(paneHost{h}, e)
	} else if ed != nil {
		ed.Event(paneHost{h}, e)
	}
	return true
}

// scrollZoneAt says whether a press at p (window coordinates) is in a side's
// scrollbar zone (view InLane: a box in the pane is above it), and which
// side and where in it. It changes nothing.
func (w *Workspace) scrollZoneAt(p port.Point) (paneID, port.Point, bool) {
	if w.onDivider(p) || w.comp != nil && in(w.lay.compBox, p) || w.inp != nil && in(w.lay.inputBox, p) {
		return paneNone, port.Point{}, false
	}
	q, r := w.sideAt(p)
	if q == noSide {
		return paneNone, port.Point{}, false
	}
	lp := port.Point{X: p.X - r.Min.X, Y: p.Y - r.Min.Y}
	ed, l := w.viewOf(q)
	if l != nil {
		return q, lp, l.InLane(lp)
	}
	return q, lp, ed != nil && ed.InLane(lp)
}

// extendsBox: a shift-press on the run of removed rows the box is open on.
func (w *Workspace) extendsBox(q paneID, r port.Rect, e port.PointerEvent) bool {
	if q != noSide && w.sides[q].cur != nil && w.sides[q].cur.kind == kindReview && w.comp.base != nil && e.Mods&port.ModShift != 0 {
		if l := w.listOf(q); l != nil {
			if id, ed, at, ok := l.TextAt(port.Point{X: e.Pos.X - r.Min.X, Y: e.Pos.Y - r.Min.Y}); ok {
				key, _, ok := ed.BlockRowAt(at)
				return ok && id == w.comp.baseItem && key == w.comp.baseKey
			}
		}
	}
	return false
}

// refusal is what the key line paints of the strip's note, a refusal's why
// and what to do above all: the to-do first where the whole does not fit.
func (w *Workspace) refusal(room float32) string {
	said, _, _ := strings.Cut(w.msg, " · ")                  // every note, a refusal or not: none needs a list to be read
	if said == "" || strings.Contains(w.msg, notShownHead) { // R74 carries that one, beside its warnings
		return ""
	}
	if w.forms() != nil {
		return w.fitForm(room)
	}
	if w.width(said) > room {
		sep, i := ": ", strings.LastIndex(said, ": ")
		if j := strings.LastIndex(said, " — "); j > i {
			sep, i = " — ", j
		}
		if i >= 0 {
			return said[i+len(sep):] + " (" + said[:i] + ")" // what to do first: what is cut is why
		}
	}
	return said
}

// hover follows the pointer while no button is down: the comment whose
// gutter mark or tray row it is on has its range tinted. Nothing depends
// on it: a press on either shows the same.
func (w *Workspace) hover(h port.Host, e port.PointerEvent) {
	was := w.hoverComment
	w.hoverComment = ""
	for _, row := range w.lay.rows {
		if in(row.r, e.Pos) {
			w.hoverComment = row.id
		}
	}
	q, r := noSide, port.Rect{}
	if !(w.comp != nil && in(w.lay.compBox, e.Pos)) && !(w.inp != nil && in(w.lay.inputBox, e.Pos)) {
		q, r = w.sideAt(e.Pos)
	}
	// Tell every list not under the pointer that the pointer left it.
	hoveredList := (*view.List)(nil)
	if q != noSide {
		hoveredList = w.listOf(q)
	}
	if l := w.rv.code.list; l != nil && l != hoveredList {
		l.PointerGone(paneHost{h})
	}
	for _, res := range w.results() {
		if res.list != nil && res.list != hoveredList {
			res.list.PointerGone(paneHost{h})
		}
	}
	w.hoverButton(h, q, r, e) // the comment button follows the pointer on both file sides (commentbutton.go)
	if q != noSide {
		if ed, l := w.viewOf(q); ed != nil {
			if id, ok := ed.MarkAt(port.Point{X: e.Pos.X - r.Min.X, Y: e.Pos.Y - r.Min.Y}); ok {
				w.hoverComment = comments.ID(id)
			}
		} else if l != nil {
			ev := e
			ev.Pos = port.Point{X: e.Pos.X - r.Min.X, Y: e.Pos.Y - r.Min.Y}
			keep := w.hoverComment
			l.Event(paneHost{h}, ev) // reports through OnHover
			if w.hoverComment == "" {
				w.hoverComment = keep
			}
		}
	}
	if w.hoverComment != was || w.chgHoverAt(e.Pos) != w.hoverChg {
		h.Invalidate()
	}
}

// key handles the workspace's own keys: the live keymap's commands
// (keymap.go) and the fixed keys of the comment box and the plain review.
// It reports whether the stroke was one; every other stroke goes to the
// focused editor.
func (w *Workspace) key(h port.Host, s port.Stroke) bool {
	cmd := s.Mods&port.ModCmd != 0
	shift := s.Mods&port.ModShift != 0
	plain := s.Mods&(port.ModCmd|port.ModAlt|port.ModCtrl) == 0
	id := w.sharedCommand(w.keymap(), s)
	if w.cfg.Keys == nil { // a window of its own: the size is the person's (R78). In a host it is the host's.
		if size, ok := w.standalone.Zoom(s, w.codeSize, w.cfg.Font.Size); ok {
			w.cancelUndo()
			if size != w.codeSize {
				w.codeSize = size // painted from the next frame (frame)
				w.sizeChanged()
			}
			return true
		}
	}
	if w.dropdown.open() && plain && !shift && s.Key == port.KeyEscape {
		w.closeDrop(h) // and nothing else that esc does
		return true
	}
	if w.reservedKey(s) && w.keymap().startsSequence(s) {
		// a key the host keeps that reached the view all the same (its
		// HostKey let it by): it does not start the text view's sequence
		// (cmd-K of cmd-K cmd-S), which would hold the next key
		return true
	}
	if w.comp != nil {
		if w.comp.ed.Composing() && plain {
			w.revealComposer()
			return false // the input method's (R91)
		}
		switch {
		case s.Key == port.KeyEnter && s.Mods == 0:
			// enter adds the comment
			w.confirmComment(h)
			w.syncFocus(h)
			return true
		case id == CmdSend, s.Key == port.KeyEnter && s.Mods == port.ModCmd:
			// cmd-enter adds it and sends in every keymap (the front's
			// ruling 2026-11-24: VS Code's comment widget and commit box
			// and JetBrains' commit box all submit on it), and so does the
			// live send key, as it sends everywhere; outside the box
			// cmd-enter is the text's
			if w.confirmComment(h) {
				w.send()
			}
			w.syncFocus(h)
			return true
		case s.Key == port.KeyEscape:
			w.escComment(h)
			w.syncFocus(h)
			return true
		case id == "" && s.Key.FNumber() != 0, w.demoKeys() && s.Key == port.KeyF2 && s.Mods == 0:
			return true // an F-key no command binds (or demo F2): nothing (F2..F4 are the text view's demo keys)
		case slices.Contains(compKeeps, id):
			return w.run(h, id)
		case id == CmdSave || w.saveKey(s):
			// save saves the file whatever has the keys (the text view's
			// cmd-S, which the box's keymap leaves out, too); the box stays
			return w.run(h, CmdSave)
		case id == CmdComment:
			w.revealComposer() // already commenting: the box is where to type
			return true
		case id != "":
			// every keymap's other commands (standalone, a preset, a
			// host's, dt -keys: all match exactly): one leaves the box,
			// what is typed kept as a draft, and does what it does
			w.parkComposer(h)
			w.run(h, id)
			w.syncFocus(h)
			return true
		}
		w.revealComposer() // the key goes to the box: it is in view
		return false
	}
	if w.inp != nil {
		return w.inputKey(h, s, id)
	}
	if k := w.keysFocused(); k != nil && id == "" {
		return w.keysKey(h, k, s) // the Keys tab's filter and scroll; its commands run below
	}
	if w.demoKeys() && s.Key == port.KeyF2 && s.Mods == 0 {
		w.poke()
		return true
	}
	if id != "" && w.run(h, id) {
		return true
	}
	if plain && !shift && s.Key == port.KeyEscape {
		w.escConfirm() // whoever takes the key (the jump's selection does)
	}
	switch {
	case id != "":
		return false // nothing to act on: the editor's
	case w.keysRole() == paneRight && w.focusIs(kindReview) && plain && s.Key == port.KeyEscape && !w.escTaken(s):
		// esc leaves the review pane, once the excerpt with the caret has no
		// use for it: where the host keeps cmd-1 it is the way back to the file
		w.setFocus(h, paneLeft)
	case plain && !shift && s.Key == port.KeyEscape && !w.escTaken(s) && w.cancelPending():
		// esc cancels the pending request to show a file whose note is in
		// the strip (workspace.go, "the order of opens"), last: only when
		// nothing else takes esc (the comment box, above; the editor with the keys: a composition, a
		// selection, several cursors, a key sequence under way)
	case plain && !shift && s.Key == port.KeyEscape && !w.escTaken(s) && w.closeRemovedAtCaret(h):
		// esc hides an open removed-lines block when the caret is on a line beside it
	case plain && !shift && s.Key == port.KeyEscape && !w.escTaken(s) && w.keysRole() == paneRight && w.focusedResults() != nil && w.focusedResults().asked && w.twoSides() && w.readerSide(w.focusedResults()) != w.kside:
		// esc in a lookup's or search's results (job E): back to the side
		// asked from, its tab, caret and scroll as they were
		w.focusSide(h, w.readerSide(w.focusedResults()))
	case w.demoKeys() && (s.Key == port.KeyF2 || cmd && shift && s.Key == port.KeyRune && s.Rune == 'R'):
		// the demo keys poke the stand-in agent, only in the window that
		// has one under dt's own keys (they are real keys of both
		// presets: dt -keys has none); elsewhere F2 is an F-key nothing
		// binds (below) and cmd-shift-R the editor's
		w.poke()
	case w.textHolds(s):
		return false // a key of the live text table (a host's Bind among them): the editor's
	case s.Key.FNumber() != 0:
		// F3, F4: the text view's demo keys, not part of this window; the
		// other F-keys no command binds do nothing
	case w.standalone.Command(s) == CmdSave:
		// the text view's own save key, which the live keymap gave away
		// or unbound: it does not save behind the host's back
	default:
		return false
	}
	return true
}

// sharedCommand is the command s runs in k now: Command, except that a
// key reference.follow shares with definition.go (sharedKey) goes to the
// definition when no PATH:LINE is under the file pane's caret, or the
// keys are not there (follow is the file pane's). One press, one meaning:
// what is under the caret.
func (w *Workspace) sharedCommand(k Keymap, s port.Stroke) string {
	id := k.Command(s)
	if id == sharedKey[0] && k.Has(sharedKey[1], s) {
		if _, ok := w.refUnderCaret(); w.keysRole() != paneLeft || !ok {
			return sharedKey[1]
		}
	}
	return id
}

// demoKeys reports whether the demo's keys act (F2 and cmd-shift-R poke
// the stand-in agent, cmd-alt-Z wraps): only where the stand-in agent is
// (Config.Poke) and the keys are dt's own (no -keys: Config.Window), as
// each is a real key of both presets.
func (w *Workspace) demoKeys() bool { return w.cfg.Poke != nil && w.cfg.Window == nil }

// standaloneLive reports whether the standalone keymap is the live one
// (dt, or a host's capture).
func (w *Workspace) standaloneLive() bool { return w.cfg.Keys == nil || w.captured() }

// reservedKey reports whether the host keeps s now.
func (w *Workspace) reservedKey(s port.Stroke) bool {
	return slices.ContainsFunc(w.reserved(), func(r port.Stroke) bool { return SameKey(r, s) })
}

// freeKey is spec if no command has that key now, else "".
func (w *Workspace) freeKey(spec string) string {
	if s, ok := ParseKey(spec); ok && w.keymap().Command(s) == "" {
		return spec
	}
	return ""
}

// escTaken reports whether esc (s) is the keys' pane's own: the plain
// review pane's (back to the file pane), or the editor's with the keys (a
// composition, or a binding the keymap would run: select.collapse with a
// selection or several cursors, a key sequence under way). A pending
// request is cancelled by esc only when it is no one else's.
func (w *Workspace) escTaken(s port.Stroke) bool {
	var ed *view.Editor
	switch t := w.target(); {
	case t == paneRight:
		if l := w.focusedList(); l != nil {
			_, ed = l.Focused()
		}
	default:
		ed = w.targetEditor()
	}
	if ed == nil || w.dropping("") { // esc cancels a person's open under way, whatever the file left has
		return false
	}
	if ed.Composing() {
		return true
	}
	if ed.Input == nil {
		return false
	}
	// the context the editor's own bindings are conditioned on (readOnly
	// included: a `When: readOnly` esc binding is judged as the editor
	// would judge it); esc reaches the editor with the keys focused, and a
	// composition was answered above
	cx := ed.KeyContext()
	cx.SetBool("focus", true)
	cx.SetBool("composing", false)
	return ed.Input.Claims(s, cx) != view.ClaimNo
}

// ---------------------------------------------------------------- text input

// TextInput implements port.Client: the workspace's one input-method gate,
// whose editor is the one with the keys (imeLeaf). The router around it
// says where typed text cannot go.
func (w *Workspace) TextInput() port.TextInputClient { return (*textRouter)(w) }

type textRouter Workspace

// imeLeaf is the editor typed text goes to, and the List it is an item of:
// an editor, or the focused excerpt of the code view's list; none while the
// close modal is up, while the review pane shows no document, or while a
// file the person opens is still on its way (dropping).
func (w *Workspace) imeLeaf() (*view.Editor, *view.List) {
	if w.closed || w.modal != nil || w.imeNowhere || w.dropping("") || w.keysFocused() != nil {
		return nil, nil
	}
	t := w.target()
	if t == paneRight {
		if l := w.focusedList(); l != nil {
			_, ed := l.Focused()
			return ed, l
		}
		return nil, nil
	}
	return w.targetEditor(), nil
}

// imeOther is the text with the keys when it is not an editor: the Keys
// tab's filter (keystab.go), reached through the gate as an editor is.
func (w *Workspace) imeOther() port.TextInputClient {
	if w.closed || w.modal != nil || w.imeNowhere {
		return nil
	}
	if k := w.keysFocused(); k != nil {
		return keysIME{w, k}
	}
	return nil
}

func (r *textRouter) Len() (n int) {
	(*Workspace)(r).guard("text", func() { n = r.ime.Len() })
	return n
}

func (r *textRouter) TextForRange(a, b int) (s string) {
	(*Workspace)(r).guard("text", func() { s = r.ime.TextForRange(a, b) })
	return s
}

func (r *textRouter) Selection() (a, b int) {
	(*Workspace)(r).guard("text", func() { a, b = r.ime.Selection() })
	return a, b
}

func (r *textRouter) SetSelection(a, b int) {
	w := (*Workspace)(r)
	if w.onEmpty() && w.target() != paneInput {
		return // empty pane: the input method edits nothing but a box
	}
	if !r.gate.Enter() {
		return // R98
	}
	defer r.gate.Leave()
	w.touch()
	w.guard("text", func() { r.ime.SetSelection(a, b) })
}

func (r *textRouter) MarkedRange() (a, b int, ok bool) {
	(*Workspace)(r).guard("text", func() { a, b, ok = r.ime.MarkedRange() })
	return a, b, ok
}

func (r *textRouter) SetMarkedRange(a, b int) {
	w := (*Workspace)(r)
	if w.onEmpty() && w.target() != paneInput {
		return // empty pane: the input method edits nothing but a box
	}
	if !w.gate.Enter() {
		return // R98
	}
	defer w.gate.Leave()
	w.touch()
	w.guard("text", func() {
		// while the right-click menu is open, the input method's call
		// closes it and is that alone (menuText); the gate's picture
		// follows it all the same
		w.imeNowhere = w.menuText(a, b, "", true)
		defer func() { w.imeNowhere = false }()
		r.ime.SetMarkedRange(a, b)
	})
}

// DropsText reports whether typed text, or a paste, is dropped for want
// of a file: the keys are on an empty pane with no box or modal over it.
// UI goroutine.
func (w *Workspace) DropsText() bool {
	return w.onEmpty() && w.modal == nil && w.target() != paneInput
}

func (r *textRouter) ReplaceText(a, b int, text string) {
	w := (*Workspace)(r)
	if w.DropsText() {
		return // empty pane: the input method edits nothing but a box or modal
	}
	if !w.gate.Enter() {
		return // R98: typed after a close decided: dropped whole
	}
	defer w.gate.Leave()
	w.touch()
	w.guard("text", func() {
		if !r.ime.EndedComposition(a, b) { // the late commit of an ended composition types nothing: no key
			if w.modal == nil { // typed on the close prompt: nothing behind it moves on
				w.keys++ // typed or committed; SetMarkedRange and SetSelection also echo a click
				w.movedOn()
			}
			w.enterHeld, w.keyDown, w.modalHeld = false, false, false // another key; the commit of a composition that ended is none (the hold stays)
		}
		if w.modal != nil {
			w.imeNowhere = true
			r.ime.ReplaceText(a, b, text)
			w.imeNowhere = false
			w.wakeUp()
			return
		}
		taken := w.menuText(a, b, text, false) // the right-click menu's: it closes it, that alone
		if !w.closed && !taken && !w.dropping("typed") {
			if w.target() != paneInput {
				w.useScreen()
			}
			switch {
			case w.keysFocused() != nil: // the Keys tab's filter
			case w.target() == paneNone:
				w.say("Input ignored: %s", pressCodeFirst)
			case w.target() == paneRight && w.focusedList() == nil:
				w.say("Review is read-only") // a key never lands nowhere silently
			case w.target() == paneRight:
				if _, ed := w.focusedList().Focused(); ed == nil {
					// a key never lands nowhere silently
					w.say("Click in an excerpt to edit")
				}
			case w.target() == paneComposer:
				w.revealComposer() // typed text lands in view
			}
		}
		// The gate sees every edit the platform makes, typed anywhere or
		// nowhere: its picture is the platform's.
		w.imeNowhere = taken
		r.ime.ReplaceText(a, b, text)
		w.imeNowhere = false
		w.findSync(nopHost{}) // typed into the box: the matches follow at once
		w.wakeUp()
	})
}

func (r *textRouter) CaretGeom() (g port.CaretGeom, ok bool) {
	w := (*Workspace)(r)
	w.guard("text", func() {
		if g, ok = r.ime.CaretGeom(); ok {
			rect := w.rectOf(w.target())
			g.X += rect.Min.X
			g.Baseline += rect.Min.Y
		}
	})
	return g, ok
}

// ---------------------------------------------------------------- chrome

// label draws one line of UI text clipped to [x, x+maxW) and returns its
// width. The baseline is centred in [top, top+h).
func (w *Workspace) label(c port.Canvas, text string, x, top, h, maxW float32, col port.Color) float32 {
	return w.labelIn(c, text, w.uiFont, x, top, h, maxW, col)
}

// labelIn is label in the face f.
func (w *Workspace) labelIn(c port.Canvas, text string, f port.FontSpec, x, top, h, maxW float32, col port.Color) float32 {
	if text == "" || maxW <= 0 || w.shaper == nil {
		return 0
	}
	if len(text) > 400 {
		text = text[:cutAt(text, 400)]
	}
	if text = view.Fit(text, maxW, func(t string) float32 { return w.cache.Get(w.shaper, t, f).Width }); text == "" {
		return 0
	}
	sl := w.cache.Get(w.shaper, text, f)
	m := w.shaper.FontMetrics(f)
	base := top + (h-(m.Ascent+m.Descent))/2 + m.Ascent
	if w.scale > 0 {
		base = float32(int(base*w.scale+0.5)) / w.scale
	}
	c.PushClip(port.R(x, top, x+maxW, top+h))
	c.Glyphs(sl, 0, len(text), port.Point{X: x, Y: base}, col)
	c.Pop()
	return min(sl.Width, maxW)
}

func (w *Workspace) width(text string) float32 {
	if text == "" || w.shaper == nil {
		return 0
	}
	return w.cache.Get(w.shaper, text, w.uiFont).Width
}

// spinnerDirs are unit circle vectors for the 8-step loading spinner.
var spinnerDirs = [8][2]float32{
	{1, 0},
	{0.7071, 0.7071},
	{0, 1},
	{-0.7071, 0.7071},
	{-1, 0},
	{-0.7071, -0.7071},
	{0, -1},
	{0.7071, -0.7071},
}

// paintReviewNote paints the review tab in r while it shows no document:
// the words that stand in its place (being built, could not be built, no
// review here), one line each. While actively loading before the first
// document arrives, it draws a subtle animated spinner beside the note and
// schedules a 100ms tick; it stops calling InvalidateAt the instant loading
// finishes or a document/error/off state is shown.
func (w *Workspace) paintReviewNote(h port.Host, c port.Canvas, r port.Rect) {
	w.lay.baseGoneBtn = port.Rect{}
	if !visible(r) {
		return
	}
	c.Fill(r, w.th.Canvas)
	sp := &w.th.Space
	y := r.Min.Y + sp.Pad
	loading := w.rv.loading && w.rv.shown == nil && w.rv.err == "" && w.rv.off == "" || w.firstBuild()
	if loading {
		if y+sp.NoticeRow <= r.Max.Y {
			rad := max(sp.Unit, sp.NoticeRow*0.24)
			ds := max(sp.Unit/2, rad*0.36)
			cx := r.Min.X + sp.Pad + rad
			cy := y + sp.NoticeRow/2
			step := int((w.now.UnixMilli() / 100) % 8)
			if step < 0 {
				step += 8
			}
			for i := 0; i < 8; i++ {
				age := (step - i + 8) % 8 // 0 = brightest, 7 = faintest
				var col port.Color
				switch {
				case age == 0:
					col = w.th.Text
				case age <= 2:
					col = w.th.Secondary
				case age <= 5:
					col = w.th.Tertiary
				default:
					col = w.th.ControlBorder
				}
				dx, dy := spinnerDirs[i][0]*rad, spinnerDirs[i][1]*rad
				c.Fill(port.R(cx+dx-ds/2, cy+dy-ds/2, cx+dx+ds/2, cy+dy+ds/2), col)
			}
			textX := cx + rad + sp.Gap
			w.label(c, display.SafeLine(w.reviewNoteText()), textX, y, sp.NoticeRow, max(0, r.Max.X-sp.Pad-textX), w.th.Secondary)
		}
		h.InvalidateAt(w.now.Add(100 * time.Millisecond))
		return
	}
	for _, line := range strings.Split(strings.TrimRight(w.reviewNoteText(), "\n"), "\n") {
		if y+sp.NoticeRow > r.Max.Y {
			break
		}
		w.label(c, display.SafeLine(line), r.Min.X+sp.Pad, y, sp.NoticeRow, r.Dx()-2*sp.Pad, w.th.Secondary)
		y += sp.NoticeRow
	}
	if w.rv.sess == nil && w.rv.baseGone != "" && y+sp.Gap+sp.NoticeRow <= r.Max.Y {
		const btnText = "Use HEAD as base"
		y += sp.Gap
		bw := min(w.width(btnText)+2*sp.Pad, r.Dx()-2*sp.Pad)
		bh := sp.NoticeRow
		btn := port.R(r.Min.X+sp.Pad, y, r.Min.X+sp.Pad+bw, y+bh)
		w.lay.baseGoneBtn = btn
		line := max(float32(1), sp.Unit/4)
		c.Fill(btn, w.th.ControlBorder)
		c.Fill(port.R(btn.Min.X+line, btn.Min.Y+line, btn.Max.X-line, btn.Max.Y-line), w.th.Floating)
		lw := min(w.width(btnText), btn.Dx()-2*sp.Unit)
		w.label(c, btnText, btn.Min.X+(btn.Dx()-lw)/2, btn.Min.Y, btn.Dy(), lw, w.th.You)
	}
}

// cutAt returns the largest rune boundary of s at or before n.
func cutAt(s string, n int) int {
	n = min(n, len(s))
	for n > 0 && n < len(s) && s[n]&0xC0 == 0x80 {
		n--
	}
	return n
}

// paintHeaders paints each physical side's header (note 14 §4) by its shown
// tab's kind: its name or path on the left, then from the right the "?" key
// cap and the counters that were the status line's and the key strip's
// messages. Under ruling (b), a side repeating the other's kind gets the full
// header for its kind (minus focus colour).
func (w *Workspace) paintHeaders(c port.Canvas) {
	tgt := w.target()
	msg := view.Counter{}
	if w.noteUp() {
		msg = view.Counter{Text: w.msg, Dot: w.th.NeedsYou, Quiet: true} // passing: dropped, not a "+1"
	}
	// a refusal is seen (R74): the name gives way to it, the file's header has
	// it where the review's puts the coverage first, the key line with neither
	refused := strings.Contains(msg.Text, notShownHead)
	msg.Warn = refused
	if fs := w.forms(); fs != nil && msg.Text != "" {
		msg.Alts = fs[1:] // its own shorter forms (sayForms)
	} else if refused { // at any width the count and why, before the notes and the long words
		head, _, _ := strings.Cut(msg.Text, " · ")
		for _, s := range []string{head, strings.TrimSuffix(head, " the workspace")} {
			if s != msg.Text && !slices.Contains(msg.Alts, s) {
				msg.Alts = append(msg.Alts, s)
			}
		}
	}
	carryMsg := func(l view.HeaderLayout) { // a header with no words of it, or none at all
		short := func(p view.Placed) bool { // its own forms: a short one placed, the key line has room for more
			fs := w.forms()
			return p.Of == 0 && (fs == nil || p.Text == fs[0] || len(fs) > 1 && p.Text == fs[1])
		}
		if refused && !slices.ContainsFunc(l.Counters, short) {
			w.lay.carry = append(w.lay.carry, msg)
			if i := slices.IndexFunc(l.Counters, func(p view.Placed) bool { return p.Of == 0 }); i >= 0 {
				w.lay.carried = l.Counters[i].Text
			}
		}
	}
	fs := w.fileSide()
	// Choose the single side that carries msg (never duplicated across two sides).
	msgSide := noSide
	if refused {
		switch {
		case tgt == paneRight && (w.focusIs(kindResults) || w.focusIs(kindKeys)):
			msgSide = w.kside
		case fs != noSide:
			msgSide = fs
		}
	} else {
		switch {
		case tgt == paneRight:
			msgSide = w.kside
		case fs != noSide:
			msgSide = fs
		default:
			msgSide = w.kside
		}
	}

	fileNotes := func(ed *view.Editor) (view.Counter, bool) {
		if ed == nil {
			return view.Counter{}, false
		}
		notes, warn := ed.Notes()
		nc := w.th.Secondary
		if warn {
			nc = w.th.NeedsYou
		}
		nk := w.counter(notes, nc)
		nk.Yield = notes == "saved"
		if warn {
			nk.Alts, nk.Warn = ed.NotesAlts(), true // a conflict is named, never a bare "+N"
		}
		return nk, warn
	}
	agent := w.counter(w.AgentLine())
	agent.Warn = agent.Dot != 0 // a question, an UNCERTAIN batch
	var linkK view.Counter
	hasLink := false
	if ls := w.LinkStatus(); ls != "" {
		linkK = w.counter(ls, w.th.NeedsYou)
		linkK.Warn = true
		hasLink = true
	}

	carriedMsg, handledAgent, away := false, false, w.awayWarning()
	var awayAfter []view.Counter // a question goes before a file away (its keys act only while it fits), the agent's state after
	if away.Text != "" && strings.HasPrefix(agent.Text, asksHead) {
		away, awayAfter = view.Counter{}, []view.Counter{away}
	}
	carryFileCounters := func(fl view.HeaderLayout, r port.Rect, ni, linkIdx int, nk view.Counter, warn bool) {
		handledAgent = true
		// what the header has no room to say in words (or no header at all:
		// one pane at a time) the key line says (paintHint): a warning and the
		// agent's state are never hidden
		for i, k := range []view.Counter{nk, agent} {
			if away.Text != "" && (i == 0) == (nk.Name != "") { // a file away: before the agent and the link; before the file's own words only where they are named (off the screen), after a shown file's bare ones
				w.lay.carry = append(w.lay.carry, away)
			}
			shown := slices.ContainsFunc(fl.Counters, func(p view.Placed) bool { return p.Of == ni+i })
			if !shown && (i == 1 || warn) {
				w.lay.carry = append(w.lay.carry, k)
			} else if shown && i == 1 {
				w.sawQuestion(k.Text, w.width(k.Text), r.Dy())
			}
		}
		w.lay.carry = append(w.lay.carry, awayAfter...)
		if hasLink && !slices.ContainsFunc(fl.Counters, func(p view.Placed) bool { return p.Of == linkIdx }) {
			w.lay.carry = append(w.lay.carry, linkK)
		}
	}

	for p := paneLeft; p <= paneRight; p++ {
		s := w.sideOf(p)
		if s == nil {
			continue
		}
		v := s.cur
		if v == nil && p == paneLeft && !w.hasFileTabs() {
			v = w.emptyTab
		}
		if v == nil {
			continue
		}
		r := w.lay.head[p]
		if r.Dx() > 0 && r.Dy() > 0 {
			w.lay.headTab[p] = v
		}
		focused := p == w.kside && (tgt == paneLeft || tgt == paneRight)
		switch v.kind {
		case kindFile:
			if v == w.emptyTab {
				spec := w.emptyHeader()
				if p == msgSide {
					spec.Counters = []view.Counter{msg}
				}
				w.lay.fileHeads[p], w.lay.sideDirs[p] = w.paintHeader(c, p, r, focused, spec), []string{w.crumbRoot}
				if p == msgSide {
					carryMsg(w.lay.fileHeads[p])
					carriedMsg = true
				}
				continue
			}
			t, ed := v.file, v.ed
			if ed == nil {
				ed = t.ed
			}
			dirs, name := w.crumbDirsOf(t.path)
			spec := view.HeaderSpec{
				Help:       true,
				Button:     w.reviewButton(),
				KeepButton: w.capOnly(),
				Crumbs:     crumbNames(dirs),
				Back:       s.crumbBack,
				Decl:       w.declCrumbOf(ed), // the outline's crumb (outline.go)
				Name:       display.SafeLine(name),
			}
			if c := w.libCrumbs(t.path); c != nil {
				spec.Crumbs = c // where an outside file is from, in the path's place
			}
			if t.doc.CloseState().Unsaved() {
				spec.Name += view.UnsavedMark
			}
			if p == msgSide {
				spec.Counters = append(spec.Counters, msg)
			}
			nk, warn := fileNotes(ed)
			ni := len(spec.Counters)
			spec.Counters = append(spec.Counters, nk, agent)
			linkIdx := -1
			if hasLink {
				linkIdx = len(spec.Counters)
				spec.Counters = append(spec.Counters, linkK)
			}
			spec.Counters = append(spec.Counters, view.Counter{Text: ed.Position(), Quiet: true, Yield: true}) // dropped first
			fl := w.paintHeader(c, p, r, focused, spec)
			w.lay.fileHeads[p], w.lay.sideDirs[p] = fl, dirs
			if p == fs {
				w.lay.fileHead, w.lay.dirs = fl, dirs
			}
			if p == msgSide {
				carryMsg(fl)
				carriedMsg = true
			}
			if p == fs {
				if warn && !visible(w.lay.body[p]) {
					nk.Name = w.tabName(t) // not on the screen: named, as the away word
				}
				carryFileCounters(fl, r, ni, linkIdx, nk, warn)
			}
		case kindKeys:
			spec := view.HeaderSpec{Title: keysTitle, Help: true}
			if p == msgSide {
				spec.Counters = append(spec.Counters, msg)
			}
			if p == fs && w.cur != nil { // the Keys tab in a file side: its name, the file's counters
				nk, warn := fileNotes(w.cur.ed)
				ni := len(spec.Counters)
				spec.Counters = append(spec.Counters, nk, agent)
				linkIdx := -1
				if hasLink {
					linkIdx = len(spec.Counters)
					spec.Counters = append(spec.Counters, linkK)
				}
				fl := w.paintHeader(c, p, r, focused, spec)
				w.lay.fileHeads[p], w.lay.sideDirs[p] = fl, nil
				w.lay.fileHead, w.lay.dirs = fl, nil
				if p == msgSide {
					carryMsg(fl)
					carriedMsg = true
				}
				if warn {
					nk.Name = w.tabName(w.cur) // bare in the header; the key line names it (not on the screen)
				}
				carryFileCounters(fl, r, ni, linkIdx, nk, warn)
			} else {
				l := w.paintHeader(c, p, r, focused, spec)
				if p == msgSide {
					carryMsg(l)
					carriedMsg = true
				}
			}
		case kindResults:
			spec := view.HeaderSpec{Title: v.res.name(), Help: true}
			m := view.Counter{}
			if p == msgSide {
				m = msg
			}
			k := w.mbCounterOf(v.res)
			spec.Counters = append(spec.Counters, m, k)
			l := w.paintHeader(c, p, r, focused, spec)
			if k.Warn && visible(w.lay.body[p]) && !slices.ContainsFunc(l.Counters, func(q view.Placed) bool { return q.Of == 1 }) {
				w.lay.carry = append(w.lay.carry, k) // no room for its words: the key line says it, as a file's warning; never for a side not on the screen
			}
			if p == msgSide {
				carryMsg(l)
				carriedMsg = true
			}
		case kindReview:
			// the counts and the verdict, or what outranks the rest of them and how
			// many parts are folded (coverageForms): never a part as if it were all
			// the layout's cap always (the owner's: the host has no key for
			// it); beside the Order cap it goes first when room is short, and never
			// shows without Order
			spec := view.HeaderSpec{Title: "Review", Help: true, Button: w.orderButton(), KeepButton: true}
			spec.Button2, _ = w.layoutCap()
			cov, covCol := w.Coverage()
			k := w.counter(cov, covCol)
			counts, _ := w.coverageCounts()
			k.Alts, k.Warn = coverageForms(cov, counts)
			m := view.Counter{}
			if p == msgSide {
				m = msg
				m.Warn = false // the coverage never goes for it (R61)
			}
			spec.Counters = append(spec.Counters, k, m, view.Counter{Text: w.baseLabel(), Quiet: true}) // the coverage first (R61): it never goes silently; the base's name goes first
			rl := w.paintHeader(c, p, r, focused, spec)
			box := func(b view.Piece) port.Rect { return port.R(r.Min.X+b.X, r.Min.Y, r.Min.X+b.X+b.W, r.Max.Y) }
			switch {
			case spec.Button == "" && rl.Button.W > 0: // the layout's cap in Button's place
				w.lay.layoutBtn[p] = box(rl.Button)
			case rl.Button.W > 0:
				w.lay.orderBtn[p] = box(rl.Button)
				if rl.Button2.W > 0 {
					w.lay.layoutBtn[p] = box(rl.Button2)
				}
			}
		}
	}
	if !carriedMsg && refused {
		carryMsg(view.HeaderLayout{})
	}
	if !handledAgent {
		if away.Text != "" {
			w.lay.carry = append(w.lay.carry, away)
		}
		if w.cur != nil {
			if nk, warn := fileNotes(w.cur.ed); warn {
				nk.Name = w.tabName(w.cur) // not on the screen: named, as the away word
				w.lay.carry = append(w.lay.carry, nk)
			}
		}
		w.lay.carry = append(append(w.lay.carry, agent), awayAfter...)
		if hasLink {
			w.lay.carry = append(w.lay.carry, linkK)
		}
	}
}

// awayWarning is the key line's word for his text (unsaved edits, not discarded) in conflict or whose save failed, not on the
// screen (no visible side's current tab is a file tab of it; one only in results or the review is not):
// a hidden side's current tab first, then by path; named by tabName. Never the current file (w.cur): its own
// notes say it, as before the piece. Zero when there is none.
func (w *Workspace) awayWarning() view.Counter {
	var k view.Counter
	var atCur *vtab // a side's current tab of k's document
	for path, t := range w.tabs {
		cur, shown := (*vtab)(nil), false
		for q := range w.sides {
			if u := w.sides[q].cur; u != nil && u.kind == kindFile && u.file == t {
				cur, shown = u, shown || visible(w.lay.body[q])
			}
		}
		word := ""
		switch st, _ := t.doc.Status(); {
		case st == view.SaveFailed:
			word = "SAVE FAILED"
		case st == view.SaveDiskChanged && t.doc.DiskConflict():
			word = "CONFLICT"
		}
		if word == "" || shown || t == w.cur || !t.doc.CloseState().Unsaved() || k.Text != "" && (atCur != nil && cur == nil || (atCur == nil) == (cur == nil) && path > k.Name) {
			continue
		}
		k, atCur = view.Counter{Text: word, Name: path, Dot: w.th.NeedsYou, Warn: true}, cur
	}
	if k.Text != "" {
		k.Name = w.tabName(w.tabs[k.Name])
	}
	return k
}

// tabName is t's name in the whole strip (every side's file tabs, each once: a strip of one side
// tells apart only its own), else, in no file tab, its path as the headers say it.
func (w *Workspace) tabName(t *tab) string {
	if ts := w.strip(); slices.Contains(ts, t) {
		return tabNames(ts)[slices.Index(ts, t)]
	}
	return display.SafeLine(w.pathText(t.path))
}

// counter is a header's counter for words said in a colour: a dot of it
// when it asks for him (needs you, failed), else quiet words.
func (w *Workspace) counter(text string, col port.Color) view.Counter {
	k := view.Counter{Text: text}
	if col == w.th.NeedsYou || col == w.th.Removed {
		k.Dot = col
	}
	return k
}

// paintHeader paints one header in r by view.LayoutHeader: the pane's name
// or path strong (primary when its pane has the keys), the directory and
// the crumbs tertiary, an arrow secondary while it has a step, a counter's
// words secondary after its dot or tertiary alone.
// layoutHeader is header h laid out W wide, in the faces paintHeader paints.
func (w *Workspace) layoutHeader(W float32, h view.HeaderSpec) view.HeaderLayout {
	th := &w.th
	strong, plain := th.UI(view.StepUI, 600), th.UI(view.StepUI, 400)
	face := func(isStrong, counter bool) port.FontSpec {
		switch {
		case counter:
			return w.uiFont
		case isStrong:
			return strong
		}
		return plain
	}
	return view.LayoutHeader(th, W, h, func(t string, isStrong, counter bool) float32 {
		return w.cache.Get(w.shaper, t, face(isStrong, counter)).Width
	})
}

func (w *Workspace) paintHeader(c port.Canvas, side paneID, r port.Rect, focused bool, h view.HeaderSpec) view.HeaderLayout {
	if r.Dx() <= 0 || r.Dy() <= 0 || w.shaper == nil {
		return view.HeaderLayout{}
	}
	th := &w.th
	strong, plain := th.UI(view.StepUI, 600), th.UI(view.StepUI, 400)
	l := w.layoutHeader(r.Dx(), h)
	c.Fill(r, th.Panel)
	c.Fill(port.R(r.Min.X, r.Max.Y-th.Space.Divider, r.Max.X, r.Max.Y), th.Hairline)
	y, hh := r.Min.Y, r.Dy()-th.Space.Divider
	at := func(p view.Piece, f port.FontSpec, col port.Color) {
		w.labelIn(c, p.Text, f, r.Min.X+p.X, y, hh, p.W, col)
	}
	col := th.Secondary
	if focused {
		col = th.Text
	}
	at(l.Title, strong, col)
	at(l.Dir, plain, th.Tertiary)
	at(l.Name, strong, col)
	for _, p := range l.Crumbs {
		at(p.Piece, plain, th.Tertiary)
	}
	at(l.Decl, plain, th.Tertiary)
	mid := func(x float32) port.Point { return port.Point{X: r.Min.X + x, Y: y + hh/2} }
	for _, x := range l.Seps {
		view.Chevron(c, th, mid(x), false, th.Tertiary)
	}
	if l.Prev.W > 0 {
		step := func(a view.Arrow) port.Color {
			if a.On {
				return th.Secondary
			}
			return th.ControlBorder
		}
		view.ChevronBack(c, th, mid(l.Prev.X+l.Prev.W/2), step(l.Prev))
		view.Chevron(c, th, mid(l.Next.X+l.Next.W/2), false, step(l.Next))
	}
	for _, p := range l.Counters {
		k, col := view.Counter{}, th.Tertiary
		if p.Of >= 0 {
			k = h.Counters[p.Of]
		}
		if k.Dot != 0 {
			view.Dot(c, th, port.Point{X: r.Min.X + p.DotX, Y: y + hh/2}, k.Dot)
			col = th.Secondary
		}
		at(p.Piece, w.uiFont, col)
	}
	for _, p := range []view.Piece{l.Button, l.Button2} {
		if p.W <= 0 {
			continue
		}
		top := y + (hh-th.Space.KeyCap)/2
		view.KeyCap(c, th, port.R(r.Min.X+p.X, top, r.Min.X+p.X+p.W, top+th.Space.KeyCap))
		tw := w.cache.Get(w.shaper, p.Text, w.uiFont).Width
		w.labelIn(c, p.Text, w.uiFont, r.Min.X+p.X+(p.W-tw)/2, y, hh, tw, th.Secondary)
	}
	if p := l.Help; p.W > 0 {
		top := y + (hh-th.Space.KeyCap)/2
		view.KeyCap(c, th, port.R(r.Min.X+p.X, top, r.Min.X+p.X+p.W, top+th.Space.KeyCap))
		hr := port.R(r.Min.X+p.X, r.Min.Y, r.Min.X+p.X+p.W, r.Max.Y)
		w.lay.helpRects[side] = hr
		w.lay.helps = append(w.lay.helps, hr) // the header's height: a press opens the Keys tab
		micro := th.UI(view.StepMicro, 400)
		tw := w.cache.Get(w.shaper, p.Text, micro).Width
		w.labelIn(c, p.Text, micro, r.Min.X+p.X+(p.W-tw)/2, y, hh, tw, th.Secondary) // centred in the header, as the cap is
	}
	return l
}

// hint is one entry of the key strip. key may name other keys that do the
// same after " | " ("cmd-1 | esc"): the first the host does not keep is
// shown (hints).
type hint struct{ key, what string }

// Hints returns what the key strip says now.
func (w *Workspace) Hints() []string {
	var out []string
	for _, h := range w.hints() {
		out = append(out, h.key+" "+h.what)
	}
	return out
}

// hints is what the key strip offers: only keys that reach the workspace.
// A key the host keeps (Config.HostKeys: an embedding harness's own
// shortcuts, which the view hands to the host before the editor sees them)
// is left out, or replaced by the hint's next key that is free.
func (w *Workspace) hints() []hint {
	hs := w.allHints()
	out := hs[:0:0]
	for _, h := range hs {
		keys := strings.Split(h.key, " | ")
		h.key = ""
		for _, k := range keys {
			if len(w.reserved()) == 0 || !w.hostTakes(k) {
				h.key = k
				break
			}
		}
		if h.key != "" {
			out = append(out, h)
		}
	}
	return out
}

// hostTakes reports whether the host keeps a key the hint spec names
// ("cmd-shift-K"; "n / p" names two, and either taken counts).
func (w *Workspace) hostTakes(spec string) bool {
	for _, one := range strings.Split(spec, " / ") {
		s, ok := ParseKey(one)
		if !ok {
			continue
		}
		for _, k := range w.reserved() {
			if SameKey(k, s) {
				return true
			}
		}
	}
	return false
}

// ParseKey reads a key as the key strip spells it: modifiers ("cmd",
// "shift", "alt", "ctrl") and a key joined by "-", the key a character
// ("K", "2", "n", "/") or a name: enter, esc, tab, backspace, delete,
// left, right, up, down, home, end, pageup, pagedown, space, minus (or
// "-" itself: "cmd--"), F2, F3, F4. Case does not matter.
func ParseKey(spec string) (port.Stroke, bool) {
	spec = strings.TrimSpace(spec)
	parts := strings.Split(spec, "-")
	if spec == "-" || strings.HasSuffix(spec, "--") { // the minus key itself
		parts = append(parts[:len(parts)-2], "-")
	}
	var s port.Stroke
	for _, m := range parts[:len(parts)-1] {
		switch strings.ToLower(m) {
		case "cmd":
			s.Mods |= port.ModCmd
		case "shift":
			s.Mods |= port.ModShift
		case "alt", "option":
			s.Mods |= port.ModAlt
		case "ctrl":
			s.Mods |= port.ModCtrl
		default:
			return port.Stroke{}, false
		}
	}
	key := parts[len(parts)-1]
	if k, ok := keyNames[strings.ToLower(key)]; ok {
		s.Key = k
		return s, true
	}
	switch strings.ToLower(key) {
	case "space":
		s.Key, s.Rune = port.KeyRune, ' '
		return s, true
	case "minus":
		s.Key, s.Rune = port.KeyRune, '-'
		return s, true
	}
	r := []rune(key)
	if len(r) != 1 || unicode.IsSpace(r[0]) {
		return port.Stroke{}, false
	}
	s.Key, s.Rune = port.KeyRune, unicode.ToUpper(r[0])
	return port.BaseKey(s), true // "ctrl-+" is ctrl-shift-=: the one form (port.BaseKey)
}

// keyNames is the keys ParseKey reads by name (KeyString writes the first
// spelling of each: keyString).
var keyNames = map[string]port.Key{
	"enter": port.KeyEnter, "return": port.KeyEnter, "esc": port.KeyEscape, "escape": port.KeyEscape,
	"tab": port.KeyTab, "backspace": port.KeyBackspace, "delete": port.KeyDelete,
	"left": port.KeyLeft, "right": port.KeyRight, "up": port.KeyUp, "down": port.KeyDown,
	"home": port.KeyHome, "end": port.KeyEnd, "pageup": port.KeyPageUp, "pagedown": port.KeyPageDown,
	"f1": port.KeyF1, "f2": port.KeyF2, "f3": port.KeyF3, "f4": port.KeyF4, "f5": port.KeyF5, "f6": port.KeyF6,
	"f7": port.KeyF7, "f8": port.KeyF8, "f9": port.KeyF9, "f10": port.KeyF10, "f11": port.KeyF11, "f12": port.KeyF12,
}

// SameKey reports whether a and b are the same key press: key, base
// character (case aside) and the four modifiers.
func SameKey(a, b port.Stroke) bool {
	if a.Key == port.KeyRune && b.Key == port.KeyRune {
		a, b = port.BaseKey(a), port.BaseKey(b) // a shifted symbol is its key with Shift
	}
	const mods = port.ModShift | port.ModCtrl | port.ModAlt | port.ModCmd
	return a.Key == b.Key && a.Mods&mods == b.Mods&mods &&
		(a.Key != port.KeyRune || unicode.ToUpper(a.Rune) == unicode.ToUpper(b.Rune))
}

func (w *Workspace) allHints() []hint {
	// an agent's question first: it holds the agent up until answered;
	// then the comment button's command while the pointer is on it
	return append(w.agentQuestionHints(), w.buttonHint(w.paneHints())...)
}

// buttonHint is hs with the command of the gutter button under the
// pointer first, its title and key (the menu's words), while the pointer
// is on one the last frame painted: the comment button (R47.7) or an
// excerpt's expand control; the pane's own hint for that key gives way to
// it.
func (w *Workspace) buttonHint(hs []hint) []hint {
	hot, cmd, more := false, CmdComment, ""
	for p := range w.sides {
		if !visible(w.bodyOf(paneID(p))) {
			continue
		}
		ed, l := w.viewOf(paneID(p))
		hot = hot || ed != nil && ed.CommentButtonHot() || l != nil && l.CommentButtonHot()
		if l == nil || hot {
			continue
		}
		if above, n, ok := l.ExpandHotCount(); ok {
			// what the excerpt's edge row said ("↓ 12 more lines", piece 9)
			hot, cmd, more = true, expandCmd(above), fmt.Sprintf(" · %d more", n)
		}
	}
	k := w.keyHint(cmd)
	if !hot || k == "" || w.inp != nil || w.modal != nil || w.comp != nil || w.onEmpty() {
		return hs // a box or the placeholder has the strip: its own keys (paneHints)
	}
	out := []hint{{k, commandTitle(cmd) + more}}
	for _, h := range hs {
		if h.key != k {
			out = append(out, h)
		}
	}
	return out
}

func (w *Workspace) paneHints() []hint {
	if w.inp != nil && w.inp.kind == inputOpen {
		return []hint{{"enter", "open"}, {"up/down", "choose"}, {"esc", "close"}}
	}
	if w.inp != nil && (w.inp.kind == inputSymbolFile || w.inp.kind == inputSymbolWorkspace) {
		return []hint{{"enter", "go"}, {"up/down", "choose"}, {"esc", "close"}}
	}
	if w.inp != nil && w.inp.kind == inputGoto {
		return []hint{{"enter", "go"}, {"esc", "close"}}
	}
	if w.inp != nil && w.inp.kind == inputNewFile {
		return []hint{{"enter", "open"}, {"esc", "close"}}
	}
	if w.inp != nil && w.inp.kind == inputTourComment {
		return []hint{{"enter", "copy for the agent"}, {"esc", "close"}}
	}
	if w.modal != nil {
		return nil // the modal says its own keys (modal.go)
	}
	if w.onEmpty() { // the empty state: what runs there
		k := w.keyHint
		return []hint{{k(CmdQuickOpen), "open file"}, {k(CmdSearch), "search"}, {k(CmdReviewPane), "review"}}
	}
	if w.comp != nil {
		send := "cmd-enter"
		if w.reservedKey(port.Stroke{Key: port.KeyEnter, Mods: port.ModCmd}) {
			send = w.keyHint(CmdSend) // the host keeps cmd-enter: the send key that works
		}
		return []hint{{"enter", "add comment"}, {send, "add and send"}, {"shift-enter", "new line"}, {"esc", "keep as draft"}}
	}
	drafts, uncertain, total := 0, false, 0
	for _, v := range w.commentList() {
		total++
		if v.State == comments.Open {
			drafts++
		}
		if v.State == comments.Sent && v.Delivery == comments.Uncertain {
			uncertain = true
		}
	}
	k := w.keyHint
	var hs []hint
	if w.captured() && w.cfg.Keys != nil {
		hs = append(hs, hint{"keys", "editor captures all keys"})
	}
	if w.keysFocused() != nil {
		return w.keysHints(hs)
	}
	if p := w.focusedResults(); w.keysRole() == paneRight && p != nil {
		if p.old != nil { // an old version: no file to save, comment on or open
			if w.navListBack() {
				hs = append(hs, hint{k(CmdNavBack), "back"})
			}
			return append(hs, hint{k(CmdOtherSide), "other side"})
		}
		// a multibuffer in the review's place: its excerpts are the files'
		_, ed := p.list.Focused()
		if ed == nil {
			return append(hs, hint{"click", "an excerpt to edit"}, hint{k(CmdOtherSide), "other side"})
		}
		// where the caret is first (R66): enter the file, back (from the
		// file entered, or a step of the back history), grow the excerpt;
		// then comment and the definition
		entered := p.m.Entered() != ""
		if !entered {
			hs = append(hs, hint{k(CmdMbEnter), "open full file"})
		}
		if w.navListBack() {
			hs = append(hs, hint{k(CmdNavBack), "back"})
		}
		if !entered {
			hs = append(hs, hint{k(CmdExcerptAbove) + " / " + k(CmdExcerptBelow), "more lines"})
		}
		// unsaved edits in the excerpt's file: its save key before the
		// rest, so that longer keys never push it out (R66: the key for
		// the person's unsaved work is a key for where the caret is)
		save := []hint{{k(CmdSave), "save"}}
		if ed.Doc.CloseState().Unsaved() {
			hs, save = append(hs, save...), nil
		}
		hs = append(append(hs, w.commentHint(ed)), w.defHints()...)
		return append(hs, append(append(w.boxHint(), save...), hint{k(CmdOtherSide), "other side"})...)
	}
	if w.keysRole() == paneRight && w.focusedCode() != nil {
		// pointer targets do everything here; these are their shortcuts
		hs = append(append(append(hs, hint{k(CmdMarkReviewed), "mark"}), w.foldHints()...), w.itemHints()...)
		hs = append(append(hs, w.boxHint()...), hint{k(CmdSave), "save"}, hint{either(k(CmdOtherSide), "esc"), "file"})
		return append(hs, w.pokeHint()...)
	}
	if w.keysRole() == paneRight {
		return append(append(hs, hint{either(k(CmdOtherSide), "esc"), "file"}), w.pokeHint()...)
	}
	if w.cur.doc.DiskConflict() {
		switch _, why := w.cur.doc.Status(); {
		case w.cur.doc.ClashOverwriteOffered():
			hs = append(hs, hint{k(CmdSave), "Overwrite"}, hint{w.textKeyName("file.reload"), "Reload"})
		case strings.Contains(why, "came back in a new folder"):
			hs = append(hs, hint{w.textKeyName("file.reload"), "Reload"})
		default:
			hs = append(hs, hint{w.textKeyName("file.reload"), "load from disk"})
			if w.cur.doc.CleanRefusal() == "" { // a clean tab's cmd-S refuses here: not offered (R39 as amended)
				hs = append(hs, hint{k(CmdSave), "keep mine"})
			}
		}
	}
	// where the caret is first (R66): back while there is a step back
	// (FASTLANE 3), comment, the definition under the caret, then the
	// review pane
	if w.navLive(false) {
		hs = append(hs, hint{k(CmdNavBack), "back"})
	}
	hs = append(append(hs, w.commentHint(w.cur.ed)), w.defHints()...)
	if _, ok := w.refUnderCaret(); ok {
		hs = append(hs, hint{k(CmdFollow), "open reference"})
	}
	hs = append(hs, hint{k(CmdReviewPane), "review"})
	hs = append(hs, w.boxHint()...)
	if drafts > 0 {
		hs = append(hs, hint{k(CmdSend), fmt.Sprintf("send %d to agent", drafts)})
	}
	if uncertain {
		hs = append(hs, hint{k(CmdRetry), "resend uncertain batch"})
	}
	if total > 0 {
		hs = append(hs, hint{k(CmdCommentNext), "next comment"})
	}
	if w.cur.doc.DiskConflict() {
		return hs // cmd-S is "keep yours" above
	}
	return append(hs, hint{k(CmdSave), "save"})
}

// pokeHint is the demo's key for the agent's next edit, while there is one:
// F2 unless a command has it (JetBrains' next comment).
func (w *Workspace) pokeHint() []hint {
	if !w.demoKeys() {
		return nil
	}
	return []hint{{"F2", "agent edits again (demo)"}}
}

// commentHint is the comment key, for the caret's line or the selection
// of ed.
func (w *Workspace) commentHint(ed *view.Editor) hint {
	if at, _ := w.caretEditor(); at == nil {
		return hint{} // the key would refuse
	}
	if !ed.TextView().Selections.Main().Empty() {
		return hint{w.keyHint(CmdComment), "comment on selection"}
	}
	return hint{w.keyHint(CmdComment), "comment on this line"}
}

// either is a hint's keys: the first of keys that is bound, then the next
// ("cmd-1 | esc"; hints shows the first the host does not keep).
func either(keys ...string) string {
	var out []string
	for _, k := range keys {
		if k != "" {
			out = append(out, k)
		}
	}
	return strings.Join(out, " | ")
}

// boxHint is the key of the gutter mark, while the caret is in a commented
// range.
func (w *Workspace) boxHint() []hint {
	g, _ := w.caretGroup()
	if g == nil {
		return nil
	}
	if w.groupOpen(g) {
		return []hint{{w.keyHint(CmdCommentBox), "close comment"}}
	}
	return []hint{{w.keyHint(CmdCommentBox), "open comment"}}
}

func (w *Workspace) paintHint(c port.Canvas) {
	r := w.lay.hint
	if r.Dy() <= 0 {
		return
	}
	// one quiet row (R66): the keys for where the caret is, in the order
	// paneHints gives; those that do not fit are dropped from the right
	c.Fill(r, w.th.Panel)
	c.Fill(port.R(r.Min.X, r.Min.Y, r.Max.X, r.Min.Y+w.th.Space.Divider), w.th.Hairline)
	sp := &w.th.Space
	x, limit := r.Min.X+sp.Side, r.Max.X-sp.Side
	// a warning and the agent's state are in every layout: what the file
	// header cannot say in words (too narrow, or gone with one pane at a
	// time) the key line's right says, as before the header (note 14 step
	// 3); the keys give way first
	if said := w.refusal(limit - x); said != "" && w.noteUp() && r.Dy() > sp.KeyStrip {
		cut := len(said) // as many words as the first row holds, the rest on the second
		for cut > 0 && w.width(said[:cut]) > limit-x {
			cut = max(0, strings.LastIndexByte(said[:cut], ' '))
		}
		h := r.Dy() / 2
		w.label(c, said[:cut], x, r.Min.Y+1, h, limit-x, w.th.NeedsYou)
		w.label(c, strings.TrimSpace(said[cut:]), x, r.Min.Y+h, h, limit-x, w.th.NeedsYou)
		return
	} else if said != "" && w.noteUp() { // under the pane pressed, before all else
		limit -= w.label(c, said, max(x, limit-w.width(said)), r.Min.Y+1, r.Dy()-1, limit-x, w.th.NeedsYou) + sp.HeaderGap
	}
	room := (limit - x) * 0.55
	var dotted, later []view.Counter // later: the agent's state when it does not need him: after the keys
	need, refusal := float32(0), false
	for _, k := range w.lay.carry {
		if k.Dot == 0 {
			later = append(later, k)
			continue
		}
		switch {
		case k.Quiet && w.forms() != nil && k.Text == w.msg:
			k.Text = w.fitForm(0) // its shortest, to count the room it needs; the longest the room holds below
		case k.Alts != nil:
			k.Text = k.Alts[len(k.Alts)-1] // the short form: the key line has the keys
		}
		need += w.width(k.Text) + sp.HeaderGap + sp.Gap + sp.Mark
		refusal = refusal || k.Quiet // the passing one that is carried (carryMsg)
		dotted = append(dotted, k)
	}
	if refusal && need-sp.HeaderGap <= limit-x { // n words, n dots, n-1 gaps
		room = limit - x // all whole: the keys give way
	}
	unnamed := false // one word's name dropped: every later one's too, never a bare word beside a named one
	for _, k := range dotted {
		// one accounting: own, k's words' room: the cap's (words, gaps), held to the margins less the dots drawn and its own; need, the words after k with theirs
		need -= w.width(k.Text) + sp.HeaderGap + sp.Gap + sp.Mark
		own := min(room, limit-x-sp.Gap-sp.Mark)
		if k.Quiet && w.forms() != nil && slices.Contains(w.forms(), k.Text) {
			if k.Text = w.fitForm(max(own-need, 0)); k.Text == w.lay.carried { // the words after it keep their room
				continue // the header says it already
			}
		} else if i := strings.LastIndex(k.Text, ", "); i >= 0 && k.Quiet && w.width(k.Text) > own {
			k.Text = k.Text[i+2:] // no room for both: the count outside, before it is clipped
		} else if named := k.Name + ": " + k.Text; k.Name != "" && !unnamed && need+w.width(named) <= own && len(named) <= 400 {
			k.Text = named // whose it is: the first to go, only whole and never costing a word its room or labelIn's 400-byte cut
		} else {
			unnamed = unnamed || k.Name != ""
		}
		tw := min(w.width(k.Text), own)
		if tw <= 0 {
			break
		}
		room -= tw + sp.HeaderGap
		ax, col := limit-tw, w.th.Tertiary
		limit = ax - sp.HeaderGap
		if k.Dot != 0 { // a dot when it asks for him, as in the header
			view.Dot(c, &w.th, port.Point{X: ax - sp.Gap - sp.Mark/2, Y: r.Min.Y + r.Dy()/2}, k.Dot)
			col, limit = w.th.Secondary, limit-sp.Gap-sp.Mark
		}
		w.label(c, k.Text, ax, r.Min.Y+1, r.Dy()-1, tw, col)
		w.sawQuestion(k.Text, tw, r.Dy()-1)
	}
	for _, h := range w.hints() {
		need := w.width(h.key) + sp.Gap + w.width(h.what)
		if x+need > limit {
			break
		}
		x += w.label(c, h.key, x, r.Min.Y+1, r.Dy()-1, limit-x, w.th.Secondary) + sp.Gap
		x += w.label(c, h.what, x, r.Min.Y+1, r.Dy()-1, limit-x, w.th.Tertiary) + sp.HeaderGap
	}
	for _, k := range later {
		if tw := w.width(k.Text); x+tw <= limit {
			w.label(c, k.Text, limit-tw, r.Min.Y+1, r.Dy()-1, tw, w.th.Tertiary)
			limit -= tw + sp.HeaderGap
		}
	}
}

// depthCanvas counts open clips and transforms, so that a frame cut short
// by a panic can be closed properly.
type depthCanvas struct {
	port.Canvas
	depth int
}

func (d *depthCanvas) PushClip(r port.Rect)        { d.depth++; d.Canvas.PushClip(r) }
func (d *depthCanvas) PushTransform(a port.Affine) { d.depth++; d.Canvas.PushTransform(a) }

// BeginControl and EndControl pass a control's name on to a canvas that
// shows frames in words (port.ControlNamer); the wrapper must not hide it.
func (d *depthCanvas) BeginControl(name string, c port.Color) {
	if n, ok := d.Canvas.(port.ControlNamer); ok {
		n.BeginControl(name, c)
	}
}

func (d *depthCanvas) EndControl() {
	if n, ok := d.Canvas.(port.ControlNamer); ok {
		n.EndControl()
	}
}

func (d *depthCanvas) Pop() {
	if d.depth > 0 {
		d.depth--
		d.Canvas.Pop()
	}
}
