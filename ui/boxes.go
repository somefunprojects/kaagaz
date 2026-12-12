package ui

import (
	"fmt"
	"slices"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/somefunprojects/kaagaz/comments"
	"github.com/somefunprojects/kaagaz/internal/display"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/view"
)

// Comment boxes (ruling R33). A commented range shows a quiet highlight and
// a gutter mark; what the comments say is in a box under the range's last
// line, a block between the lines (view.Box), closed until the reader opens
// it: a press on the gutter mark, or cmd-shift-K with the caret in the
// range. All comments on one range share one box. Nothing but the reader
// opens a box: an agent's answer changes the mark and the tray's counts.
//
// A box is below its range, and the views keep their place by content, so
// opening or closing one never moves the line pointed at, nor any line
// above the box; what is below makes room. Which boxes are open is the
// workspace's, not a pane's: the review pane's excerpt of a file shows the
// same boxes as the file's tab. Nothing is painted right of the code.
//
// What a box shows is untrusted (a comment may quote anything, an agent's
// note is the agent's): every body and note goes through display.Safe, and
// is laid out by the text view itself (view.Flow), so right-to-left and
// wide text are placed as they are in a file. Who wrote a part and its
// state are the workspace's own words, drawn in the interface's face: text
// in a body, which is all in its author's colour (R77), cannot pass for them.
//
// A draft is edited in its box by the comment box itself (composer): one
// way of typing a comment, whether it is new or not.

// The lengths of a box are roles of the theme (view.Space: BoxInset,
// BoxPad, BoxHeader, BoxGap, Bar, ComposeHead, ComposePad). These are not
// looks: a bound on what is shown, a name, and two layout limits.
const (
	boxEdge    = 1                // free space under the box
	boxMaxText = comments.MaxText // a box shows every text a Book takes whole
	// composeKey names the comment box among a file's boxes.
	composeKey   = "compose"
	compMaxSides = 28 // the comment box's widest, in Space.Side (560 at 13)
)

// flowKey names one text of one box in one pane (a pane has its own width).
type flowKey struct {
	pane paneID
	id   comments.ID
	note int  // -1: the body
	cut  bool // the editor's note that the text is cut
}

type flowUse struct {
	f    *view.Flow
	by   comments.Author // whose words: Human, Agent, or "" the editor's
	used uint64
}

// boxHit is a part of a box as a pane painted it (pane, and item: the
// excerpt, 0 for the file's tab), in the coordinates of the editor that
// painted it: a press there is about that comment, and on a draft's text,
// about the byte of it pressed (flow, painted at text).
type boxHit struct {
	pane  paneID
	item  view.ItemID
	r     port.Rect
	text  port.Rect
	flow  *view.Flow
	body  string
	id    comments.ID
	draft bool
}

type boxState struct {
	open     map[comments.ID]bool
	flows    map[flowKey]*flowUse
	frame    uint64
	hits     []boxHit
	painting paneID            // physical side currently being painted in paintSide (noSide outside)
	width    [paneNone]float32 // the width each side's boxes were last asked for
	// opened is the box the reader just opened in the file pane's file: if
	// the next frame cannot show it (its line is at the bottom of the
	// view), the strip says where it is. The view is not scrolled to it:
	// that would move the line the reader pointed at.
	opened string
}

// boxGroup is the comments whose ranges begin on one line of a file (the
// line of their one gutter mark), in the order they were made.
type boxGroup struct {
	a, b        int // the ranges together, in the snapshot asked for
	first, last int // their lines; the box is under last
	at          int // a byte of line last
	members     []*comments.View
	spans       [][2]int // each member's range
}

// boxGroups groups the comments of a file by the line their range begins
// on: a line has one mark, and a press on it opens all of its comments in
// one box, under the last line any of them has (Piyush, 2026-11-21: a
// range and a comment on its first line drew two marks over each other).
// A comment whose text is gone is on the line its mark is on. With keep,
// only the ranges it accepts are grouped: a frame asks about the caret's
// line every time, and that must cost a look at each comment and no more.
func (w *Workspace) boxGroups(path string, snap *buffer.Snapshot, keep func(a, b int) bool) []boxGroup {
	var out []boxGroup
	var index map[int]int
	list := w.commentList()
	text := snap.Text()
	for i := range list {
		v := &list[i]
		if v.Path != path || v.State == comments.Resolved {
			continue
		}
		a, b, ok := w.place(v, snap)
		if !ok {
			line := max(v.Now.First, v.Anchor.Lines.First)
			a = text.LineStart(max(0, min(line-1, text.LineCount()-1)))
			b = a
		}
		if keep != nil && !keep(a, b) {
			continue
		}
		// a range that ends with a line break: the box is under the line it ends
		first, last := rangeLines(text, a, b)
		j, ok := index[first]
		if !ok {
			if index == nil {
				index = map[int]int{}
			}
			index[first] = len(out)
			out = append(out, boxGroup{a: a, b: b, first: first, last: last, at: text.LineStart(last)})
			j = len(out) - 1
		}
		g := &out[j]
		g.a, g.b = min(g.a, a), max(g.b, b)
		if last > g.last {
			g.last, g.at = last, text.LineStart(last)
		}
		g.members = append(g.members, v)
		g.spans = append(g.spans, [2]int{a, b})
	}
	return out
}

func (g *boxGroup) has(id comments.ID) bool {
	return slices.ContainsFunc(g.members, func(v *comments.View) bool { return v.ID == id })
}

// hasRange reports whether a member's range is [a, b).
func (g *boxGroup) hasRange(a, b int) bool {
	return slices.Contains(g.spans, [2]int{a, b})
}

func (w *Workspace) groupOpen(g *boxGroup) bool {
	return slices.ContainsFunc(g.members, func(v *comments.View) bool { return w.box.open[v.ID] })
}

// toggleGroup opens the box of a range, or closes it.
func (w *Workspace) toggleGroup(g *boxGroup) {
	if w.box.open == nil {
		w.box.open = map[comments.ID]bool{}
	}
	open := !w.groupOpen(g)
	for _, v := range g.members {
		if open {
			w.box.open[v.ID] = true
		} else {
			delete(w.box.open, v.ID)
		}
	}
	w.box.opened = ""
	if f := w.focusedFile(); open && len(g.members) > 0 && f != nil && g.members[0].Path == f.path && w.target() == paneLeft {
		w.box.opened = boxKey(g)
	}
}

// boxKey names the box of a range among its file's boxes.
func boxKey(g *boxGroup) string { return "c:" + string(g.members[0].ID) }

// noteOpened runs after both sides are painted: a box just opened that
// is not in view is said to be open.
func (w *Workspace) noteOpened() {
	key := w.box.opened
	if key == "" {
		return
	}
	w.box.opened = ""
	if r, ok := w.cur.ed.BoxRect(key); !ok || r.Min.Y+w.th.Space.BoxHeader > w.bodyOf(w.fileSide()).Dy() {
		w.say("Comment opened below — scroll down")
	}
}

// toggleMarkOf is a press on the gutter mark that ed drew for comment id:
// it opens the boxes of every comment the mark stands for (the comments
// beginning on its line; in an excerpt, also those whose range begins
// above it), or closes them if one is open.
func (w *Workspace) toggleMarkOf(ed *view.Editor, id comments.ID) bool {
	ids := []string{string(id)}
	if ed != nil {
		ids = ed.MarkGroup(string(id))
	}
	if len(ids) == 1 {
		return w.toggleBoxOf(id)
	}
	var gs []boxGroup
	seen := map[string]bool{}
	for _, v := range w.commentList() {
		if !slices.Contains(ids, string(v.ID)) {
			continue
		}
		t := w.tabs[v.Path]
		if t == nil {
			continue
		}
		for _, g := range w.boxGroups(v.Path, t.doc.Buf.Snapshot(), nil) {
			if g.has(v.ID) && !seen[boxKey(&g)] {
				seen[boxKey(&g)] = true
				gs = append(gs, g)
			}
		}
	}
	if len(gs) == 0 {
		return false
	}
	open := false
	for i := range gs {
		open = open || w.groupOpen(&gs[i])
	}
	for i := range gs {
		if w.groupOpen(&gs[i]) == open {
			w.toggleGroup(&gs[i])
		}
	}
	return true
}

// toggleBoxOf opens or closes the box that holds comment id (a press on
// its gutter mark). It reports whether there is one.
func (w *Workspace) toggleBoxOf(id comments.ID) bool {
	for _, v := range w.commentList() {
		if v.ID != id {
			continue
		}
		t := w.tabs[v.Path]
		if t == nil {
			return false
		}
		gs := w.boxGroups(v.Path, t.doc.Buf.Snapshot(), nil)
		for i := range gs {
			if gs[i].has(id) {
				w.toggleGroup(&gs[i])
				return true
			}
		}
	}
	return false
}

// caretEditor is the editor with the caret in the pane that has the keys,
// and its file's tab; nil in a pane that shows no file.
func (w *Workspace) caretEditor() (*view.Editor, *tab) {
	switch w.target() {
	case paneLeft:
		return w.focusedEditor(), w.focusedFile()
	case paneRight:
		if l := w.focusedList(); l != nil && l.OffText {
			break // the last press was not on code (R80.1)
		}
		if w.focusIs(kindResults) {
			return w.mbCaret()
		}
		if l := w.focusedCode(); l != nil {
			id, fe := l.Focused()
			if p := w.rv.code.src.Current().PathOf(id); fe != nil && p != "" {
				// an excerpt of the file itself: a read-only copy of the
				// review's text has a caret, but in no file
				if t := w.tabs[p]; t != nil && fe.Doc == t.doc {
					return fe, t
				}
			}
		}
	}
	return nil, nil
}

// caretGroup is the commented range the caret is in. Of several ranges on
// the caret's line (a comment on the line, and one on a selection in it),
// it is the smallest that holds the caret; if none holds it, the one made
// first of those that have the line among their lines. So every range on a
// line can be reached by the key: put the caret in it.
func (w *Workspace) caretGroup() (*boxGroup, *tab) {
	ed, t := w.caretEditor()
	if ed == nil || t == nil {
		return nil, nil
	}
	tv := ed.TextView()
	snap := t.doc.Buf.Snapshot()
	if snap.Rev() != tv.Rev {
		return nil, nil
	}
	head := tv.Selections.Main().Head
	line := tv.Text.OffsetToPoint(head).Line
	ls, le := tv.Text.LineStart(line), tv.Text.LineEnd(line)
	// A range has the line among its lines if it holds one of the line's
	// bytes; one that ends at the line's start ends with the line break
	// above and is not on this line, unless it is empty.
	gs := w.boxGroups(t.path, snap, func(a, b int) bool { return a <= le && (b > ls || (a == b && a >= ls)) })
	if len(gs) == 0 {
		return nil, nil
	}
	best := -1
	for i := range gs {
		if g := &gs[i]; g.a <= head && head <= g.b && (best < 0 || g.b-g.a < gs[best].b-gs[best].a) {
			best = i
		}
	}
	return &gs[max(best, 0)], t
}

// caretLineCodeMoved checks codeMoved (SeenAsIs, R84/R93) on the caret's line
// of ed before a caret-line comment gesture acts on it.
func (w *Workspace) caretLineCodeMoved(h port.Host, ed *view.Editor) bool {
	tv := ed.TextView()
	line := tv.Text.OffsetToPoint(tv.Selections.Main().Head).Line
	return w.codeMoved(h, ed, tv.Text.LineStart(line), tv.Text.LineEnd(line))
}

// toggleBoxAtCaret is the key for the gutter mark: it opens or closes the
// box of the range the caret is in (read-only view toggle, even when scrolled
// off screen: testdata/scenarios/comment-box.txt).
func (w *Workspace) toggleBoxAtCaret() {
	g, _ := w.caretGroup()
	if g == nil {
		w.say("no comment on this line")
		return
	}
	if p := w.focusedResults(); p != nil && w.target() == paneRight {
		p.list.Hold() // the box may be in another excerpt: the reader's row stays
	}
	w.toggleGroup(g)
}

// editAtCaret opens the comment box on the draft of the range the caret is
// in, in the pane with the keys (the key for a press on the draft's text
// in its box).
func (w *Workspace) editAtCaret(h port.Host) {
	ed, t := w.caretEditor()
	if ed != nil && t != nil && w.caretLineCodeMoved(h, ed) {
		return
	}
	g, _ := w.caretGroup()
	if g == nil {
		w.noComment(h, "No draft comment on this line")
		return
	}
	for _, v := range g.members {
		if v.State == comments.Open && v.Author == comments.Human {
			w.openDraft(h, v.ID, w.hostItem(), -1)
			return
		}
	}
	w.noComment(h, "No unsent draft on this line")
}

// pressMark is a press on the gutter mark ed drew for comment id, in any
// pane: the mark of a draft left unfinished (a click out of its box, esc)
// opens it in the comment box to go on typing, the caret at the end, in
// excerpt host of the multibuffer (0: its file's tab); pressed again (the
// press took it out of the box: pressClosed), it closes. Any other mark
// opens or closes its box. It selects the comment in the tray.
func (w *Workspace) pressMark(h port.Host, ed *view.Editor, id comments.ID, host view.ItemID) {
	w.traySel = id
	if w.parked[id] && w.isDraft(id) {
		if id != w.pressClosed {
			w.openDraft(h, id, host, -1)
		}
		w.syncFocus(h)
		return
	}
	w.toggleMarkOf(ed, id)
}

// ---------------------------------------------------------------- what a box holds

// boxPart is one part of a box: a line of the workspace's own words (who,
// and the state), then text.
type boxPart struct {
	who   string // who wrote it, in their colour, after the square if an agent
	by    comments.Author
	head  string     // the rest of its line
	cut   *view.Flow // under flow, in the editor's style
	bodyH float32
	col   port.Color
	bar   port.Color
	flow  *view.Flow
	h     float32
	id    comments.ID
	draft bool
	body  string // a draft's text as it is, of which flow shows boxText
}

// byVia is the words of a comment that came from outside the editor
// (Comment.Via): in neither the person's colour nor the agent's.
const byVia comments.Author = "via"

// who names an author: only the person is "you", any other is an agent.
func who(a comments.Author) (string, comments.Author) {
	if a == comments.Human {
		return "you", a
	}
	return "agent", comments.Agent
}

// whoOf is who of a comment: one from outside the editor is "via" its
// program, escaped (it is untrusted), whoever typed it.
func whoOf(v *comments.View) (string, comments.Author) {
	if v.Via != "" {
		return viaLabel(v.Via), byVia
	}
	return who(v.Author)
}

func viaLabel(via string) string { return "via " + clip(display.SafeLine(via), 40) }

// flowTheme is the theme of by's words on a box, by's colour their Text.
func (w *Workspace) flowTheme(by comments.Author) view.Theme {
	th := w.th
	th.Text = map[comments.Author]port.Color{comments.Human: th.You, comments.Agent: th.Agent, byVia: th.Text, "": th.Secondary}[by]
	return th.Prose(th.Floating)
}

func dumpParts(parts []boxPart) (dump []string) {
	for _, p := range parts {
		dump = append(dump, p.who+p.head)
		rows := p.flow.Rows()
		if p.cut != nil {
			rows = append(rows, p.cut.Rows()...)
		}
		for _, row := range rows {
			dump = append(dump, "  "+row)
		}
	}
	return dump
}

// boxText is what a box shows of an untrusted text.
func boxText(s string) string {
	body, cut := boxCut(s)
	if cut != "" {
		body += "\n" + cut
	}
	return body
}

// boxCut is boxText as the text's own and the editor's note of a cut.
func boxCut(s string) (body, note string) {
	body = display.Safe(strings.TrimRight(s, "\n"))
	if len(body) > boxMaxText {
		at := cutAt(body, boxMaxText)
		body, note = body[:at], fmt.Sprintf("… cut here: %d more bytes", len(body)-at)
	}
	return body, note
}

func (w *Workspace) flow(k flowKey, text string, by comments.Author) *view.Flow {
	if w.box.flows == nil {
		w.box.flows = map[flowKey]*flowUse{}
	}
	u := w.box.flows[k]
	if u == nil {
		u = &flowUse{f: view.NewFlow(w.th.Code, w.flowTheme(by)), by: by}
		w.box.flows[k] = u
	}
	u.used = w.box.frame
	u.f.SetText(text)
	return u.f
}

// sweepFlows lets go of the texts of boxes no pane showed lately.
func (w *Workspace) sweepFlows() {
	for k, u := range w.box.flows {
		if u.used+2 < w.box.frame {
			u.f.Close()
			delete(w.box.flows, k)
		}
	}
	w.box.frame++
}

func (w *Workspace) closeFlows() {
	for k, u := range w.box.flows {
		u.f.Close()
		delete(w.box.flows, k)
	}
}

// boxParts is the parts of the box of comments ms, laid out for a box
// width wide in pane.
func (w *Workspace) boxParts(pane paneID, ms []*comments.View, width float32) (parts []boxPart, height float32) {
	fw := max(2*w.th.Space.Side, width-2*w.th.Space.BoxInset-2*w.th.Space.BoxPad)
	height = boxEdge - w.th.Space.BoxGap
	add := func(p boxPart, k flowKey, text string) {
		body, cut := boxCut(text)
		p.flow = w.flow(k, body, p.by)
		p.bodyH = p.flow.Height(w.shaper, w.scale, fw)
		p.h = p.bodyH
		if cut != "" {
			k.cut = true
			p.cut = w.flow(k, cut, "")
			p.h += p.cut.Height(w.shaper, w.scale, fw)
		}
		parts = append(parts, p)
		height += w.th.Space.BoxHeader + p.h + w.th.Space.BoxGap
	}
	for _, v := range ms {
		state, col := w.stateLabel(*v)
		_, status := w.nowOf(v)
		switch status {
		case comments.Orphaned, comments.Unchecked:
			state += " · text deleted"
		case comments.Changed:
			state += " · text changed"
		}
		_, bar := markLook(&w.th, v, status)
		name, by := whoOf(v)
		own := bar
		if by == byVia && bar == w.th.You {
			own = w.th.Text
		}
		if by == comments.Agent {
			own = w.th.Agent // whose it is; what its bar said, the state's words say
			if status == comments.Orphaned || status == comments.Unchecked || status == comments.Changed {
				col = bar
			}
		}
		add(boxPart{who: name, by: by, head: " · " + state + w.routeOf(*v), col: col, bar: own, id: v.ID,
			draft: v.State == comments.Open && v.Author == comments.Human, body: v.Body}, flowKey{pane: pane, id: v.ID, note: -1}, v.Body)
		for i, n := range v.Notes {
			name, by := who(n.Author)
			head, nbar := " answered", w.th.Agent
			if by == comments.Human {
				head, nbar = " added", w.th.You
			}
			add(boxPart{who: name, by: by, head: head, col: w.th.Secondary, bar: nbar, id: v.ID}, flowKey{pane: pane, id: v.ID, note: i}, n.Text)
		}
	}
	return parts, w.wholeRows(height)
}

// wholeRows rounds a box's height up to whole rows of the code, so that
// the lines under a box stay on the rhythm of the lines above it.
func (w *Workspace) wholeRows(h float32) float32 {
	lh := w.th.RowHeight(w.th.Code)
	if lh <= 0 {
		return h
	}
	return float32(int((h+lh-1)/lh)) * lh
}

func offset(r port.Rect, by port.Point) port.Rect {
	return port.R(r.Min.X+by.X, r.Min.Y+by.Y, r.Max.X+by.X, r.Max.Y+by.Y)
}

func intersect(a, b port.Rect) port.Rect {
	r := port.R(max(a.Min.X, b.Min.X), max(a.Min.Y, b.Min.Y), min(a.Max.X, b.Max.X), min(a.Max.Y, b.Max.Y))
	if r.Dx() <= 0 || r.Dy() <= 0 {
		return port.Rect{}
	}
	return r
}

// fileBoxes is the open boxes of a file in its tab.
func (w *Workspace) fileBoxes(t *tab, pane paneID) func(snap *buffer.Snapshot, width float32) []view.Box {
	return w.boxesOf(t, pane, nil, 0)
}

// boxesOf is the open boxes of a file, asked every frame by each view of
// it for the snapshot it paints: the file's tab (paneLeft, in nil) and its
// excerpts in the review pane or a multibuffer (in: which excerpt asks).
//
// A box is of one range, and in a pane it is in one place. In the file's
// tab that is under the range's last line. In an excerpt it is in the one
// excerpt in says it is in (the review: the one with the comment's mark; a
// multibuffer: the first that shows the range), under the last line of the
// range that this excerpt shows: a range that goes on below the excerpt has
// its box under the excerpt's last line, where the reader who pressed the
// mark is, and not out of view in the file.
// boxSide returns the physical side currently painting, or fallback when called
// outside paintSide (e.g. BoxText).
func (w *Workspace) boxSide(fallback paneID) paneID {
	if w.box.painting == paneLeft || w.box.painting == paneRight {
		return w.box.painting
	}
	return fallback
}

func (w *Workspace) boxesOf(t *tab, pane paneID, in excerptIn, item view.ItemID) func(snap *buffer.Snapshot, width float32) []view.Box {
	return func(snap *buffer.Snapshot, width float32) []view.Box {
		if w.shaper == nil {
			return nil
		}
		side := w.boxSide(pane)
		w.box.width[side] = width
		composing := in == nil && w.comp != nil && w.comp.tab == t && w.comp.mbItem == 0
		if len(w.box.open) == 0 && !composing {
			return nil // nothing is open: no comment is looked at
		}
		var out []view.Box
		editing := w.editingDraft() // in the comment box, wherever it is: not here too
		var ca, cb int
		var cok bool
		if composing {
			ca, cb, cok = w.comp.where.at(snap)
		}
		gs := w.boxGroups(t.path, snap, nil)
		for i := range gs {
			g := &gs[i]
			// A comment being typed on a range that already has comments
			// is typed under them: the thread shows, open or not.
			thread := cok && g.hasRange(ca, cb)
			if !w.groupOpen(g) && !thread {
				continue
			}
			ms := slices.DeleteFunc(slices.Clone(g.members), func(v *comments.View) bool { return v.ID == editing })
			if len(ms) == 0 {
				continue // its one comment is in the comment box
			}
			at := g.at
			if in != nil {
				_, wl, mine := in(snap, g.a, g.b)
				if !mine {
					continue
				}
				if wl < g.last {
					at = snap.Text().LineStart(wl)
				}
			}
			parts, h := w.boxParts(side, ms, width)
			out = append(out, view.Box{Key: boxKey(g), At: at, Height: h,
				Dump:  func() []string { return dumpParts(parts) },
				Paint: func(c port.Canvas, s port.Shaper, r, vis port.Rect) { w.paintBox(side, item, parts, c, s, r, vis) }})
		}
		if composing {
			if b, ok := w.composeBox(snap, nil); ok {
				out = append(out, b)
			}
		}
		return out
	}
}

// editingDraft is the one answer to "which draft is in the comment box":
// "" for none, or a new comment. The box is in one pane (the file's tab or
// one excerpt), and every view leaves that draft's own box out, so the
// draft is never shown twice, once with the text as it was.
func (w *Workspace) editingDraft() comments.ID {
	if w.comp == nil {
		return ""
	}
	return w.comp.edit
}

// composeBox is the comment box as a box of snap: under the last line of
// its range, or, in an excerpt (in), under the last line of the range the
// excerpt shows.
func (w *Workspace) composeBox(snap *buffer.Snapshot, in excerptIn) (view.Box, bool) {
	c := w.comp
	a, b, ok := c.where.at(snap)
	if !ok {
		return view.Box{}, false
	}
	text := snap.Text()
	lp := text.OffsetToPoint(b)
	if lp.Col == 0 && b > a && lp.Line > 0 {
		lp.Line--
	}
	line := lp.Line
	if in != nil {
		_, wl, ok := in(snap, a, b)
		if !ok {
			return view.Box{}, false
		}
		line = min(line, wl)
	}
	return view.Box{Key: composeKey, At: text.LineStart(line), Height: w.composerHeight(), Dump: func() []string { return []string{"(comment box)"} },
		Paint: func(cv port.Canvas, s port.Shaper, r, vis port.Rect) { w.paintComposer(cv, s, r, vis) }}, true
}

// paintBox draws the box of parts into r (view.Box.Paint) for item of pane.
func (w *Workspace) paintBox(pane paneID, item view.ItemID, parts []boxPart, c port.Canvas, s port.Shaper, r, vis port.Rect) {
	box := port.R(r.Min.X+w.th.Space.BoxInset, r.Min.Y, r.Max.X-w.th.Space.BoxInset, r.Max.Y-boxEdge)
	if box.Dx() <= 2*w.th.Space.BoxPad || box.Dy() <= 0 {
		return
	}
	c.Fill(box, w.th.Floating)
	y := box.Min.Y
	for _, p := range parts {
		part := port.R(box.Min.X, y, box.Max.X, y+w.th.Space.BoxHeader+p.h)
		c.Fill(port.R(part.Min.X, part.Min.Y, part.Min.X+w.th.Space.Bar, part.Max.Y), p.bar)
		sp := &w.th.Space
		x, end := box.Min.X+sp.BoxPad, box.Max.X-sp.BoxPad
		if p.by == comments.Agent {
			view.AgentMark(c, &w.th, port.Point{X: x + sp.Mark/2, Y: y + sp.BoxHeader/2})
			x += sp.Mark + sp.Gap
		}
		x += w.label(c, p.who, x, y, sp.BoxHeader, end-x, w.flowTheme(p.by).Text)
		w.label(c, p.head, x, y, sp.BoxHeader, end-x, p.col)
		fr := port.R(box.Min.X+w.th.Space.BoxPad, y+w.th.Space.BoxHeader, box.Max.X-w.th.Space.BoxPad, y+w.th.Space.BoxHeader+p.h)
		br := fr
		br.Max.Y = fr.Min.Y + p.bodyH
		p.flow.Paint(paneHost{w.host}, w.now, c, s, br, vis.Min.Y, vis.Max.Y)
		if p.cut != nil {
			p.cut.Paint(paneHost{w.host}, w.now, c, s, port.R(fr.Min.X, br.Max.Y, fr.Max.X, fr.Max.Y), vis.Min.Y, vis.Max.Y)
		}
		if hr := intersect(part, vis); hr.Dy() > 0 {
			w.box.hits = append(w.box.hits, boxHit{pane: pane, item: item, r: hr, text: fr, flow: p.flow, body: p.body, id: p.id, draft: p.draft})
		}
		y = part.Max.Y + w.th.Space.BoxGap
	}
}

// boxPress handles a press in a box that pane painted for item (0: the
// file's tab), at p (that editor's coordinates), as the last frame showed
// it: a draft's text opens the comment box on it with the caret where it
// was pressed (in excerpt host of the multibuffer, or 0, the file's tab);
// any other part selects its comment in the tray. It reports whether p was
// on a box's part.
func (w *Workspace) boxPress(h port.Host, pane paneID, item, host view.ItemID, p port.Point) bool {
	for _, hit := range w.box.hits {
		if hit.pane != pane || hit.item != item || !in(hit.r, p) {
			continue
		}
		w.traySel = hit.id
		if hit.draft {
			at := -1
			if in(hit.text, p) {
				at = bodyOffset(hit.body, hit.flow.OffsetAt(port.Point{X: p.X - hit.text.Min.X, Y: p.Y - hit.text.Min.Y}))
			}
			w.openDraft(h, hit.id, host, at)
		}
		return true
	}
	return false
}

// bodyOffset is the byte of body that is byte shown of its text as a box
// shows it (boxText: escaped, cut); -1 for none.
func bodyOffset(body string, shown int) int {
	if shown < 0 {
		return -1
	}
	if boxText(body) == body {
		return min(shown, len(body))
	}
	// the longest start of body whose text, as shown, ends at or before shown
	i := sort.Search(len(body)+1, func(i int) bool { return len(boxText(body[:i])) > shown }) - 1
	for i > 0 && !utf8.RuneStart(body[i]) {
		i--
	}
	return max(i, 0)
}

// ---------------------------------------------------------------- for scripts and scenarios

// BoxOpen reports whether the box of comment id is open.
func (w *Workspace) BoxOpen(id comments.ID) bool {
	if _, ok := w.baseView(id); ok {
		return w.box.open[id]
	}
	for _, v := range w.commentList() {
		if v.ID != id {
			continue
		}
		t := w.tabs[v.Path]
		if t == nil {
			return w.box.open[id]
		}
		gs := w.boxGroups(v.Path, t.doc.Buf.Snapshot(), nil)
		for i := range gs {
			if gs[i].has(id) {
				return w.groupOpen(&gs[i])
			}
		}
	}
	return false
}

// BoxText is what the open box of comment id shows in the file pane, a
// part's head line and then its text row by row as it is wrapped; "" if
// the box is closed or the file is not the file pane's.
func (w *Workspace) BoxText(id comments.ID) string {
	fs := w.fileSide()
	if fs == noSide {
		return ""
	}
	snap := w.cur.doc.Buf.Snapshot()
	gs := w.boxGroups(w.cur.path, snap, nil)
	for i := range gs {
		if gs[i].has(id) && w.groupOpen(&gs[i]) {
			for _, b := range w.fileBoxes(w.cur, fs)(snap, w.box.width[fs]) {
				if b.Key == boxKey(&gs[i]) {
					return strings.Join(b.Dump(), "\n")
				}
			}
		}
	}
	return ""
}

// BoxPoint is a point in the text of comment id's part of its open box,
// as the file pane painted it last (window coordinates): right of the
// last row of it in view, so that a press there on a draft opens it with
// the caret at the end of what it shows (boxPress).
func (w *Workspace) BoxPoint(id comments.ID) (port.Point, bool) {
	fs := w.fileSide()
	if fs == noSide {
		return port.Point{}, false
	}
	for _, hit := range w.box.hits {
		t := intersect(hit.text, hit.r)
		if hit.pane != fs || hit.id != id || t.Dy() < 2 {
			continue
		}
		// at the text's right end, short of the scrollbar's zone (which is the lane's)
		fr := w.bodyOf(fs)
		x := min(t.Max.X, fr.Dx()-w.th.Space.Lane-w.th.Space.Unit) - 1
		return port.Point{X: x + fr.Min.X, Y: t.Max.Y - min(4, t.Dy()/2) + fr.Min.Y}, true
	}
	return port.Point{}, false
}

// CodeMarkOf is a point on the gutter mark of comment id in the review
// pane's code view, as it was painted last (window coordinates).
func (w *Workspace) CodeMarkOf(id comments.ID) (port.Point, bool) {
	l := w.reviewCode()
	if l == nil {
		return port.Point{}, false
	}
	p, ok := l.MarkPoint(string(id))
	rev := w.bodyOf(w.listSide())
	return port.Point{X: p.X + rev.Min.X, Y: p.Y + rev.Min.Y}, ok
}
