package ui

import (
	"fmt"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/somefunprojects/kaagaz/agentport"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/ui/reviewcomp"
	"github.com/somefunprojects/kaagaz/view"
	"github.com/somefunprojects/kaagaz/view/decor"
)

// ---------------------------------------------------------------- the input slot
//
// The workspace has one one-line input at a time (DECISIONS, "the input
// slot"): find now; quick open and search across files reuse it. It sits
// at the top of the pane it is for and has the keys while it is open.
// It ends at esc, at a press anywhere else, when its pane stops showing
// what it was opened on (another tab, the tab closed, the multibuffer
// closed or replaced), when the comment box opens, or when another kind
// opens.

type inputKind uint8

const inputFind inputKind = 1

type input struct {
	kind    inputKind
	pane    paneID  // the ROLE it is for: paneLeft the file, paneRight the list (esc gives that role the keys)
	at      paneID  // the SIDE it is at the top of (openInput: the role's; a prompt: the closing tab's); slotSide has the last word
	from    paneID  // the side with the keys when it opened: esc gives them back there
	tab     *tab    // paneLeft: the tab it was opened over
	mb      *mbPane // paneRight: the multibuffer it was opened over; nil: the review's list (review)
	doc     *view.Document
	ed      *view.Editor
	find    *finding    // kind find
	search  *searching  // kind search
	open    *quick      // kind open (quickopen.go)
	symFile *symbolFile // kind inputSymbolFile (symbol.go)
	symWS   *symbolWS   // kind inputSymbolWorkspace (symbol.go)
	rename  *renaming   // kind inputRename (rename.go)
	// kind inputNewFile (newfile.go): its refusal, said while the text is whyFor
	why, whyFor string
	// tour (kind inputTourComment): what the comment is on, as it was when
	// the box opened, and the tour's entries then (mbPane.sets)
	tour     *agentport.TourNote
	tourSets int
	// replace (replace.go): find with a second line, the replacement. ed
	// and doc are always the line with the keys; other the one without.
	repl     bool
	onRepl   bool // the keys are in the replace line
	other    *view.Editor
	otherDoc *view.Document
	openedAt uint64 // w.order when the slot opened: protects against earlier in-flight opens only
}

// openInput opens the slot as kind over pane, holding text, all of it
// selected; whatever was in the slot closes first (nothing kept).
func (w *Workspace) openInput(h port.Host, kind inputKind, pane paneID, text string) *input {
	w.closeInput(h, false)
	doc, ed := w.boxEditor(text)
	at := noSide
	if pane == paneLeft || pane == paneRight {
		at = w.sideShowing(pane == paneLeft)
	}
	w.inp = &input{kind: kind, pane: pane, at: w.slotSide(at, [2]port.Rect{}), from: w.kside, tab: w.cur, mb: w.listResults(), doc: doc, ed: ed, openedAt: w.askedOrder()}
	return w.inp
}

// boxEditor is a line of the slot holding text, all of it selected.
func (w *Workspace) boxEditor(text string) (*view.Document, *view.Editor) {
	doc := view.NewDocument(text, buffer.Options{})
	ed := view.NewEditor(doc, w.th.Code) // no undo session: nothing typed here is the person's edit of a file
	ed.SetTheme(w.th)
	ed.ShareUndo(&w.undo)
	ed.NoStatus, ed.NoGutter, ed.Wrap = true, true, false
	ed.Input = w.keyLayer(keysInput) // the live table's, cut (keys.go)
	if fn := w.wake.Load(); fn != nil {
		ed.SetWake(*fn)
	}
	w.prime(ed)
	ed.SelectRange(nopHost{}, 0, len(text))
	return doc, ed
}

// closeInput closes the slot. keep (esc, or a command from the box): the
// caret selects find's current match and the keys go back to the pane.
func (w *Workspace) closeInput(h port.Host, keep bool) {
	in := w.inp
	if in == nil {
		return
	}
	if keep && in.find != nil {
		w.findSync(h)
		if in.find.cur >= 0 {
			w.selectMatch(h, in, in.find, in.find.cur)
		}
	} else if in.find != nil {
		// closed without keeping (a press, another box, its tab gone): the
		// view stays where the person had it, so a match's reveal not yet
		// painted is taken back as a scroll of his would take it
		if in.pane == paneLeft {
			in.tab.ed.ScrolledVertically()
		} else if l := w.findList(in); l != nil {
			l.ScrolledVertically()
		}
	}
	if in.open != nil {
		w.lastOpen = in.ed.Text()
	}
	if in.repl {
		w.lastRepl = in.replText()
	}
	if s := in.search; s != nil {
		w.lastSearch = in.query()
		if s.cancel != nil {
			s.cancel() // its answer opens nothing
			s.cancel = nil
		}
	}
	if sw := in.symWS; sw != nil {
		w.lastSymWS = in.ed.Text()
		if sw.cancel != nil {
			sw.cancel()
			sw.cancel = nil
		}
	}
	if rn := in.rename; rn != nil && rn.cancel != nil {
		rn.cancel()
		rn.cancel = nil
	}
	w.inp = nil
	in.ed.Close()
	in.doc.Close()
	in.closeOther()
	if keep {
		switch {
		case w.sideOf(in.from) != nil && len(w.sides[in.from].tabs) > 0:
			w.moveFocus(h, in.from) // the side the keys came from, whatever role it shows now
		case in.pane == paneLeft && w.fileSide() != noSide:
			w.moveFocus(h, w.fileSide())
		case in.pane == paneRight && w.listSide() != noSide:
			w.moveFocus(h, w.listSide())
		default:
			w.moveFocus(h, w.kside)
		}
	} else {
		w.syncFocus(h) // what the input method still sends for the box's composition lands nowhere (view/imegate.go)
	}
}

// ---------------------------------------------------------------- the key that closed a box
//
// A key that closes a box (quick open's or go to line's enter: it opens or
// goes; search's, whose box closes when the results land; the comment
// box's enter, cmd-enter, the send key, esc, any command's key that parks
// it) is held by the person a moment longer than it takes: its repeats
// would reach the file behind (new lines, a binding of the text's; macOS
// sends no key-up for a cmd chord). So every key pressed while a surface
// that takes the keys is up (keySurface: the comment box, the input slot,
// the close prompt, the menu or a dropdown, the Keys tab) is recorded as a
// physical key (heldKeyEvent: key and rune, modifiers aside, since one let
// go first leaves the key repeating plain); once no such surface is up,
// that physical key does nothing until a different key goes down, its own
// key-up, typed text, a press or focus changing. One record, one place,
// before the menu: no time window (R85b), no list of closing keys. Any other key, typed text, a
// pointer press or the window's focus changing ends it, so it never
// sticks (X11's pairs of release and press for a held key are no key-up:
// giosurface). What the input method still sends for a closed box's
// composition lands nowhere and ends no hold (view/imegate.go).

// hostInput closes the slot when its pane no longer shows what it was
// opened over, or the comment box opened (one of the two at a time). It
// runs whenever focus is settled and at every frame, as hostComposer does.
func (w *Workspace) hostInput(h port.Host) {
	in := w.inp
	if in == nil {
		return
	}
	gone := w.comp != nil
	if in.pane == paneLeft {
		placeholder := in.tab.path == "" // a box over the empty state (empty.go)
		gone = gone || in.tab != w.cur || !placeholder && (w.fileTab(in.tab) == nil || w.tabs[in.tab.path] != in.tab)
	} else {
		gone = gone || in.mb != w.listResults() || in.tour != nil && in.mb.sets != in.tourSets // a tour asked again
		gone = gone || in.find != nil && in.review() && !w.listReview()
	}
	if gone {
		w.closeInput(h, false)
	}
}

// inputKey handles a stroke while the slot is open: true if it was the
// slot's (or a command it let run), false if it goes to the box's text.
func (w *Workspace) inputKey(h port.Host, s port.Stroke, id string) bool {
	if w.inp.ed.Composing() {
		plain := s.Mods&(port.ModCmd|port.ModAlt|port.ModCtrl) == 0
		ctlNP := s.Mods == port.ModCtrl && s.Key == port.KeyRune && (s.Rune == 'N' || s.Rune == 'P' || s.Rune == 'n' || s.Rune == 'p')
		if plain || ctlNP {
			return false // the input method's (R91)
		}
	}
	if w.inp.kind == inputOpen {
		return w.openKey(h, s, id)
	}
	if w.inp.kind == inputSymbolFile || w.inp.kind == inputSymbolWorkspace {
		return w.symbolKey(h, s, id)
	}
	if w.inp.repl && w.replaceKey(h, s) {
		return true
	}
	switch {
	case s.Key == port.KeyEnter && s.Mods&^port.ModShift == 0 && w.inp.kind == inputRename:
		w.renameRun(h)
	case s.Key == port.KeyEnter && s.Mods&^port.ModShift == 0 && w.inp.kind == inputTourComment:
		w.tourCommentSend(h)
	case id == CmdComment && w.inp.kind == inputTourComment: // the box is where to type
	case s.Key == port.KeyEnter && s.Mods&^port.ModShift == 0 && w.inp.kind == inputNewFile:
		w.newFileGo(h)
	case s.Key == port.KeyEnter && s.Mods&^port.ModShift == 0 && w.inp.kind == inputGoto: // one rule for every slot: enter with a command's modifiers is that command
		w.gotoGo(h)
	case s.Key == port.KeyEnter && s.Mods&^port.ModShift == 0 && w.inp.kind == inputSearch:
		if w.inp.repl {
			w.replaceFilesPreview(h)
		} else {
			w.searchRun(h)
		}
	case s.Key == port.KeyEnter && s.Mods&^port.ModShift == 0:
		w.findStep(h, s.Mods&port.ModShift != 0)
	case s.Key == port.KeyEscape && s.Mods == 0:
		w.closeInput(h, true)
	case id != "" && w.slotKeeps(id):
		w.run(h, id) // the box stays (cmd-F selects its text; next and previous step)
	case id != "":
		w.closeInput(h, true) // as esc, then the command: cmd-K comments on the match
		w.run(h, id)
	case s.Key == port.KeyTab, s.Key.FNumber() != 0:
	default:
		return false
	}
	return true
}

// prime lays a box's editor out once, painting nothing, when the window has
// been painted: a view.Editor takes no key before its first frame, and the
// keys typed into a box before the next one (backspace over the seed, an
// arrow) must not be dropped. The comment box is primed the same way.
func (w *Workspace) prime(ed *view.Editor) {
	if w.shaper != nil {
		ed.Frame(nopHost{}, port.FrameInfo{Now: w.now, Size: port.Point{X: max(w.bodyOf(w.fileSide()).Dx(), 6*w.th.Space.Side), Y: 4 * w.th.RowHeight(w.th.Code)}, Scale: w.scale}, nopCanvas{}, w.shaper)
	}
}

// nopCanvas paints nothing (prime).
type nopCanvas struct{}

func (nopCanvas) Fill(port.Rect, port.Color)                                {}
func (nopCanvas) FillPath([]port.Point, port.Color)                         {}
func (nopCanvas) Glyphs(*port.ShapedLine, int, int, port.Point, port.Color) {}
func (nopCanvas) PushClip(port.Rect)                                        {}
func (nopCanvas) PushTransform(port.Affine)                                 {}
func (nopCanvas) Pop()                                                      {}

// inputHeight is the slot's row: one row of the code and its padding.
func (w *Workspace) inputHeight() float32 {
	row := w.th.RowHeight(w.th.Code) + 2*w.th.Space.Unit
	if w.inp != nil && w.inp.repl {
		return 2*row + w.th.Space.Divider // and the replace line under it (replace.go)
	}
	return row + w.th.Space.Divider
}

// paintInput paints the slot in its row: the query's field on the left,
// find's count on the right. The count is never cut while the field can
// shrink: the field gives way down to 2 sides (40 px at 13), then
// "wrapped to top ·" goes, then the count is cut.
func (w *Workspace) paintInput(c port.Canvas, s port.Shaper) {
	w.lay.inputText = port.Rect{}
	in, r := w.inp, w.lay.inputBox
	if in == nil || r.Dx() <= 0 || r.Dy() <= 0 {
		return
	}
	sp := &w.th.Space
	c.Fill(r, w.th.Panel)
	c.Fill(port.R(r.Min.X, r.Max.Y-sp.Divider, r.Max.X, r.Max.Y), w.th.Hairline)
	room := r.Dx() - 2*sp.Pad
	say, col := w.findSay()
	if in.open != nil {
		say, col = w.openSay()
	} else if in.symFile != nil || in.symWS != nil {
		say, col = w.symbolSay()
	} else if in.rename != nil {
		say, col = w.renameSay()
	} else if in.kind == inputNewFile {
		say, col = w.newFileSay()
	}
	if in.kind == inputGoto && w.width(say) > room-w.width(in.ed.Text()+"0000")-2*sp.Pad {
		say = "" // go to line's hint gives way to what is typed (and room for a few more)
	}
	least := min(room, 2*sp.Side) // as paintLine's
	if f := in.find; f != nil && f.wrapped != "" && w.width(say) > room-least-sp.Gap {
		say = strings.TrimPrefix(say, f.wrapped+" · ")
	}
	if f := in.find; f != nil && w.width(say) > room-least-sp.Gap {
		say = w.missesFit(f, say, room-least-sp.Gap) // the review's misses are the last to go
	}
	row := r // find's line; replace's under it (replace.go)
	if in.repl {
		row.Max.Y = min(r.Max.Y, r.Min.Y+w.th.RowHeight(w.th.Code)+2*sp.Unit+sp.Divider)
	}
	w.lay.inputOther, w.lay.inputAll = port.Rect{}, port.Rect{}
	inner := w.paintLine(c, s, in.findLine(), row, say, col)
	if !in.repl {
		w.lay.inputText = inner
		return
	}
	row2 := port.R(r.Min.X, row.Max.Y-sp.Divider, r.Max.X, r.Max.Y)
	say = replaceAllWords
	if w.width(say) > room-least-sp.Gap {
		say = "all"
	}
	inner2 := w.paintLine(c, s, in.replLine(), row2, say, w.th.You)
	if tw := min(w.width(say), max(0, room-least-sp.Gap)); tw > 0 && row2.Dy() > sp.Divider {
		w.lay.inputAll = port.R(row2.Max.X-sp.Pad-tw, row2.Min.Y, row2.Max.X-sp.Pad, row2.Max.Y-sp.Divider)
	}
	w.lay.inputText, w.lay.inputOther = inner, inner2
	if in.onRepl {
		w.lay.inputText, w.lay.inputOther = inner2, inner
	}
}

// paintLine paints one line of the slot in row (its last Divider pixels
// are the row's hairline): ed's field on the left, say on the right in
// col, the field giving way down to 2 sides first. It returns the field's
// text rectangle (empty: no room).
func (w *Workspace) paintLine(c port.Canvas, s port.Shaper, ed *view.Editor, row port.Rect, say string, col port.Color) port.Rect {
	sp := &w.th.Space
	room := row.Dx() - 2*sp.Pad
	least := min(room, 2*sp.Side) // the field gives way to the count down to this
	tw := min(w.width(say), max(0, room-least-sp.Gap))
	right := row.Max.X - sp.Pad
	if tw > 0 {
		w.label(c, say, right-tw, row.Min.Y, row.Dy()-sp.Divider, tw, col)
		right -= tw + sp.Gap
	}
	field := port.R(row.Min.X+sp.Pad, row.Min.Y+sp.Unit, right, row.Max.Y-sp.Unit-sp.Divider)
	if field.Dx() <= 2*sp.Unit || field.Dy() <= 0 {
		return port.Rect{}
	}
	c.Fill(port.R(field.Min.X-1, field.Min.Y-1, field.Max.X+1, field.Max.Y+1), w.th.ControlBorder)
	c.Fill(field, w.th.Canvas)
	inner := port.R(field.Min.X+sp.Unit, field.Min.Y, field.Max.X-sp.Unit, field.Max.Y)
	c.PushTransform(port.Translate(inner.Min.X, inner.Min.Y))
	c.PushClip(port.R(0, 0, inner.Dx(), inner.Dy()))
	ed.Frame(paneHost{w.host}, port.FrameInfo{Now: w.now, Size: port.Point{X: inner.Dx(), Y: inner.Dy()}, Scale: w.scale}, c, s)
	c.Pop()
	c.Pop()
	return inner
}

// ---------------------------------------------------------------- find in file

// findNotHere is cmd-F's answer in the review pane with no review to find in.
const findNotHere = "No review to find in"

// findCap is the most matches the count names; past it, "10,000+".
const findCap = 10000

// finding is one find over a pane's text: its matches for the query, at the
// texts' revisions, and the current one.
type finding struct {
	query   string
	parts   []findPart
	texts   []string
	ms      []findMatch // by part, then offset
	cur     int         // index in ms; -1: none
	wrapped string      // "wrapped to top" or "to bottom" since the last move; "" else
	// was: the current match went (an edit took it) and cur is the first
	// after where it was, so the next step goes from there (findStep);
	// wasOn false: the current is the one shown
	was   findMatch
	wasOn bool
	note  string // "replaced 12" since the last replace all; "" else (replace.go)
	// the review (reviewfind.go): the composite and document the parts are
	// of, and how many files they leave out
	rv         *reviewcomp.Snapshot
	rvDoc      *reviewdoc.Doc
	unsearched int
}

// findPart is one text searched: the file pane's file whole, or an
// excerpt of the multibuffer, [a, b) of its document at snap.
type findPart struct {
	id   view.ItemID // 0: the file pane's
	ti   *view.TextItem
	doc  *view.Document
	snap *buffer.Snapshot
	a, b int
}

func (p findPart) same(q findPart) bool {
	return p.id == q.id && p.ti == q.ti && p.doc == q.doc && p.snap.Rev() == q.snap.Rev() && p.a == q.a && p.b == q.b
}

type findMatch struct{ part, a, b int } // offsets of the part's document

// openFind is cmd-F: the box at the top of the pane with the keys, seeded
// from a selection on one line (again: from the last query), else the last
// query; a review pane with no review says why not. Again while open: its text selected.
// It reports whether the box is open.
func (w *Workspace) openFind(h port.Host, again bool) bool {
	if w.inp != nil && w.inp.kind == inputFind {
		if w.inp.onRepl {
			w.replaceSwap(h) // the keys to the find line
		}
		w.inp.ed.SelectRange(paneHost{h}, 0, len(w.inp.ed.Text()))
		return true
	}
	pane, ed := w.findPane()
	if pane == paneNone {
		w.say("%s", findNotHere)
		return false
	}
	seed := w.lastFind
	if t, ok := oneLine(ed); ok && !again {
		seed = t
	}
	in := w.openInput(h, inputFind, pane, seed)
	in.find = &finding{cur: -1}
	w.findSync(h)
	w.syncFocus(h)
	return true
}

// findPane is the pane find works in, the slot's while it is open: the file
// pane, or the list side's list (a multibuffer, or the review's: paneNone
// with no review); and the editor with the caret there (nil: no excerpt
// has it).
func (w *Workspace) findPane() (paneID, *view.Editor) {
	p := w.target()
	if p == paneInput {
		p = w.inp.pane
	}
	if p != paneRight {
		if !w.HasFile() {
			return paneNone, nil
		}
		return paneLeft, w.cur.ed
	}
	l := w.reviewCode()
	if mb := w.listResults(); mb != nil {
		l = mb.list
	}
	if l == nil {
		return paneNone, nil
	}
	_, ed := l.Focused()
	return paneRight, ed
}

// review reports whether the slot is over the review's list.
func (in *input) review() bool { return in.pane == paneRight && in.mb == nil }

// findList is the list the slot is over (nil: the file pane, or the review
// gone).
func (w *Workspace) findList(in *input) *view.List {
	switch {
	case in.pane != paneRight:
		return nil
	case in.mb != nil:
		return in.mb.list
	case w.listReview():
		return w.rv.code.list
	}
	return nil
}

// listReview reports whether the list side shows the review's list (its
// document may be between builds).
func (w *Workspace) listReview() bool {
	s := w.sideOf(w.listSide())
	return s != nil && s.cur != nil && s.cur.kind == kindReview && w.rv.code.list != nil && !w.gitUp()
}

// findParts is the texts find searches in pane: the file whole, or each
// excerpt of the multibuffer in its order, folded ones too (a match in one
// opens its fold when it is shown: mbReveal), not those "shown above".
func (w *Workspace) findParts(pane paneID) []findPart {
	if pane == paneLeft {
		snap := w.cur.doc.Buf.Snapshot()
		return []findPart{{doc: w.cur.doc, snap: snap, b: snap.Text().Len()}}
	}
	var out []findPart
	ms := w.listResults().m.Snapshot()
	for i := 0; i < ms.Len(); i++ {
		it := ms.Item(i)
		if it.Kind != view.TextWindow || it.Text == nil || it.Text.Doc == nil {
			continue
		}
		snap := it.Text.Doc.Buf.Snapshot()
		text := snap.Text()
		a, b := 0, text.Len()
		if it.Text.Window != nil {
			win, ok := it.Text.Window(snap)
			if !ok || win.Hide {
				continue
			}
			a, b = text.LineStart(win.First), text.LineEnd(win.Last)
		}
		out = append(out, findPart{id: it.ID, ti: it.Text, doc: it.Text.Doc, snap: snap, a: a, b: b})
	}
	return out
}

// findSync brings the open find to the box's text and the pane's texts as
// they are now; a new query makes the current match the first at or after
// the caret and brings it into view (the caret stays).
func (w *Workspace) findSync(h port.Host) {
	in := w.inp
	if in == nil || in.find == nil {
		return
	}
	q := in.query()
	if q != "" {
		w.lastFind = q
	}
	var parts []findPart
	if in.review() {
		var ok bool
		if parts, ok = w.reviewParts(in.find, q); !ok {
			return // nothing changed: no find work this frame
		}
	} else {
		parts = w.findParts(in.pane)
	}
	if w.refind(in.find, parts, q) && in.find.cur >= 0 {
		m := in.find.ms[in.find.cur]
		if in.pane == paneLeft {
			in.tab.ed.RevealOffset(paneHost{h}, m.a)
		} else if l := w.findList(in); l != nil {
			if in.mb != nil { // the review's parts are all shown: none to open
				w.mbReveal(in.mb, in.find.parts[m.part].id)
			}
			l.RevealOffset(in.find.parts[m.part].id, m.a)
		}
	}
}

// refind recomputes f's matches if the query or a text changed. A new
// query: the current match is the first at or after the caret (fresh is
// true). Only the texts: it is the one the old current became, or the
// first after where it was.
func (w *Workspace) refind(f *finding, parts []findPart, q string) (fresh bool) {
	same := len(parts) == len(f.parts)
	for i := 0; same && i < len(parts); i++ {
		same = parts[i].same(f.parts[i])
	}
	if same && q == f.query {
		return false
	}
	at, off := -1, 0 // where the old current is now
	f.wasOn = false
	if !same {
		if f.cur >= 0 {
			m := f.ms[f.cur]
			old := f.parts[m.part]
			at, off = min(m.part, len(parts)), 0
			for i, p := range parts {
				if p.id == old.id && p.doc == old.doc {
					st := stamp{rev: old.snap.Rev(), a: m.a, b: m.a}
					if a, _, ok := st.at(p.snap); ok {
						at, off = i, a
					}
					break
				}
			}
		}
		f.texts = f.texts[:0]
		for _, p := range parts {
			f.texts = append(f.texts, p.snap.Text().Slice(p.a, p.b).String())
		}
	}
	f.ms = f.ms[:0]
	for i, p := range parts {
		f.ms = matchesIn(f.ms, i, f.texts[i], p.a, q)
	}
	f.parts = parts
	if q != f.query || at < 0 { // a new query, or no current to carry: from the caret
		fresh = q != f.query
		if fresh {
			f.note = ""
		}
		f.query, f.wrapped = q, ""
		at, off, _ = w.findCaret(f)
	}
	f.cur = f.after(at, off)
	if !fresh && at >= 0 && (f.cur < 0 || f.ms[f.cur].part != at || f.ms[f.cur].a != off) {
		f.was, f.wasOn = findMatch{part: at, a: off}, true // it went: steps go from where it was
	}
	return fresh
}

// after is the first match at or after offset off of part at, else the
// first of all (-1: none).
func (f *finding) after(at, off int) int {
	for i, m := range f.ms {
		if m.part > at || m.part == at && m.a >= off {
			return i
		}
	}
	if len(f.ms) > 0 {
		return 0
	}
	return -1
}

// findCaret is the caret of find's pane: its part and the selection's
// start and end in that part's document.
func (w *Workspace) findCaret(f *finding) (part, from, to int) {
	pane, ed := w.findPane()
	if ed == nil {
		return 0, 0, 0
	}
	if l := w.findList(w.inp); pane == paneRight && l != nil {
		id, _ := l.Focused()
		for i, p := range f.parts {
			if p.id == id {
				part = i
			}
		}
	}
	r := ed.Selections().Main()
	return part, r.From(), r.To()
}

// findStep is next (back: previous) with the box open: the caret selects
// that match. Past the last it goes to the first, and the box says so.
func (w *Workspace) findStep(h port.Host, back bool) {
	f := w.inp.find
	w.findSync(h)
	if len(f.ms) == 0 {
		return
	}
	i, n := f.cur, len(f.ms)
	f.wrapped, f.note = "", ""
	if f.wasOn { // the current went: next is the first after where it was, previous the last before
		f.wasOn = false
		w0 := f.was
		before := func(x findMatch) bool { return x.part < w0.part || x.part == w0.part && x.a < w0.a }
		if back {
			for i = n - 1; i >= 0 && !before(f.ms[i]); i-- {
			}
			if i < 0 {
				i, f.wrapped = n-1, "wrapped to bottom"
			}
		} else if before(f.ms[i]) {
			f.wrapped = "wrapped to top" // none after: after() gave the first
		}
		f.cur = i
		w.selectMatch(h, w.inp, f, i)
		return
	}
	switch {
	case back && i <= 0:
		i, f.wrapped = n-1, "wrapped to bottom"
	case back:
		i--
	case i+1 >= n:
		i, f.wrapped = 0, "wrapped to top"
	default:
		i++
	}
	f.cur = i
	w.selectMatch(h, w.inp, f, i)
}

// selectMatch makes match i the selection of the pane in is over. It is
// the person's caret move: a hold after a refusal or a press off code ends
// (R84: any caret-moving key ends it).
func (w *Workspace) selectMatch(h port.Host, in *input, f *finding, i int) {
	m := f.ms[i]
	w.hold, w.again = false, false
	if in.pane == paneLeft {
		w.jumpTo(h, in.tab.ed, m.a, m.b)
		return
	}
	l := w.findList(in)
	if l == nil {
		return // the review went: hostInput closes the box
	}
	l.OffText, l.Refused = false, false
	id := f.parts[m.part].id
	w.leave() // before the caret moves to another excerpt
	w.nav.quiet++
	defer func() { w.nav.quiet-- }()
	if in.mb != nil {
		w.mbReveal(in.mb, id)
		in.mb.target = 0 // a caret put somewhere stays there
	}
	l.FocusItem(paneHost{h}, id)
	if ed := l.EditorOf(id); ed != nil {
		w.jumpTo(h, ed, m.a, m.b)
	} else {
		l.RevealOffset(id, m.a)
	}
}

// findAgain is cmd-G (back: cmd-shift-G). With the box closed it opens
// it on the last query and steps: from a selection that is the current
// match, to the next (previous) one; else (a caret) to the first at or
// after the caret (back: the last before it), and the box says "wrapped
// to top" ("to bottom") only if that passed the end (the start).
func (w *Workspace) findAgain(h port.Host, back bool) {
	if w.inp == nil {
		if w.lastFind == "" {
			w.say("Nothing to find — press %s first", w.keyName(CmdFind))
			return
		}
		if !w.openFind(h, true) {
			return
		}
		f := w.inp.find
		part, from, to := w.findCaret(f)
		if m := f.cur; m >= 0 && (f.ms[m].part != part || f.ms[m].a != from || f.ms[m].b != to) {
			before := func(x findMatch) bool { return x.part < part || x.part == part && x.a < from }
			if back {
				m = -1
				for i, x := range f.ms {
					if before(x) {
						m = i
					}
				}
				if m < 0 {
					m, f.wrapped = len(f.ms)-1, "wrapped to bottom"
				}
			} else if before(f.ms[m]) {
				f.wrapped = "wrapped to top"
			}
			f.cur = m
			w.selectMatch(h, w.inp, f, m)
			return
		}
	}
	w.findStep(h, back)
}

// findSay is what the box says ("3 of 17", "no matches", "" for an empty
// query) and its colour.
func (w *Workspace) findSay() (string, port.Color) {
	w.inp.syncSearchQuery()
	f := w.inp.find
	switch s := w.inp.search; {
	case s != nil && s.needs:
		return s.say, w.th.NeedsYou
	case s != nil:
		return s.say, w.th.Secondary
	case f == nil && w.inp.kind == inputGoto:
		return "line, or line:column", w.th.Tertiary
	case f == nil && w.inp.kind == inputTourComment:
		return "Tour comment · Enter copies", w.th.Tertiary
	case f == nil || f.query == "": // another kind of input says nothing here
		return "", 0
	case len(f.ms) == 0 && f.note != "":
		return f.note, w.th.Secondary
	case len(f.ms) == 0:
		return "no matches" + w.reviewMisses(f, false), w.th.NeedsYou
	}
	total := fmt.Sprint(len(f.ms))
	if len(f.ms) > findCap {
		total = "10,000+"
	}
	s := fmt.Sprintf("%d of %s", f.cur+1, total)
	if f.wrapped != "" {
		s = f.wrapped + " · " + s
	}
	if f.note != "" {
		s = f.note + " · " + s
	}
	return s + w.reviewMisses(f, false), w.th.Secondary
}

// FindCount is what the find box says now ("" with none open), its
// matches brought up to date first (for tests and scripts).
func (w *Workspace) FindCount() string {
	if w.findSync(nopHost{}); w.inp == nil { // find's count, or the search's line
		return ""
	}
	if w.inp.rename != nil {
		s, _ := w.renameSay()
		return s
	}
	s, _ := w.findSay()
	return s
}

// findSpans tints the matches of the open find in [from, to) of snap, the
// text of part id of pane (0: the file pane's tab t): every match, the
// current one stronger. They come after the comment ranges (painted over
// them); the selection is painted over both.
func (w *Workspace) findSpans(pane paneID, t *tab, id view.ItemID, snap *buffer.Snapshot, from, to int) []decor.Span {
	in := w.inp
	if in == nil || in.find == nil || in.pane != pane || pane == paneLeft && in.tab != t {
		return nil
	}
	f := in.find
	pi := -1
	for i, p := range f.parts {
		if p.id == id {
			pi = i
		}
	}
	if pi >= 0 && f.parts[pi].snap.Rev() != snap.Rev() {
		w.findSync(nopHost{}) // a text changed since: the count and the tints follow it
		pi = -1
		for i, p := range f.parts {
			if p.id == id && p.snap.Rev() == snap.Rev() {
				pi = i
			}
		}
	}
	if pi < 0 {
		return nil
	}
	lo, hi := 0, len(f.ms) // the first match of the part that ends after from
	for lo < hi {
		m := (lo + hi) / 2
		if f.ms[m].part < pi || f.ms[m].part == pi && f.ms[m].b <= from {
			lo = m + 1
		} else {
			hi = m
		}
	}
	var out []decor.Span
	for i := lo; i < len(f.ms) && f.ms[i].part == pi && f.ms[i].a < to; i++ {
		bg := w.th.Tints.Find
		if i == f.cur {
			bg = w.th.Tints.FindCurrent
		}
		out = append(out, decor.Span{From: f.ms[i].a, To: f.ms[i].b, Bg: bg, Tick: decor.TickFind})
	}
	return out
}

// ---------------------------------------------------------------- matching

// matchesIn appends to ms the matches of q in s, a part's text that starts
// at base of its document: literal, left to right, never overlapping ("aa"
// in "aaaa" is two). Case is ignored (Unicode simple folding, rune for
// rune: "ß" is not "ss") unless q has an upper-case letter.
func matchesIn(ms []findMatch, part int, s string, base int, q string) []findMatch {
	if q == "" {
		return ms
	}
	if strings.IndexFunc(q, unicode.IsUpper) >= 0 {
		for i := 0; ; {
			j := strings.Index(s[i:], q)
			if j < 0 {
				return ms
			}
			ms = append(ms, findMatch{part, base + i + j, base + i + j + len(q)})
			i += j + len(q)
		}
	}
	var qf []rune
	for _, r := range q {
		qf = append(qf, fold(r))
	}
	// The first bytes of every rune the first one folds with ("s": s, S
	// and ſ's lead byte) are looked for with strings.IndexByte (a fast
	// scan); each is kept at its next place, so the text is scanned once
	// per byte value. Only those places are tried rune by rune.
	var firsts []byte
	for r := qf[0]; ; {
		var b [utf8.UTFMax]byte
		utf8.EncodeRune(b[:], r)
		if strings.IndexByte(string(firsts), b[0]) < 0 {
			firsts = append(firsts, b[0])
		}
		if r = unicode.SimpleFold(r); r == qf[0] {
			break
		}
	}
	next := make([]int, len(firsts))
	for i := range next {
		next[i] = -1
	}
	for i := 0; i < len(s); {
		at := len(s)
		for k, c := range firsts {
			if next[k] < i {
				if next[k] = strings.IndexByte(s[i:], c); next[k] < 0 {
					next[k] = len(s)
				} else {
					next[k] += i
				}
			}
			at = min(at, next[k])
		}
		if i = at; i >= len(s) {
			break
		}
		if end, ok := foldMatch(s, i, qf); ok {
			ms = append(ms, findMatch{part, base + i, base + end})
			i = end
			continue
		}
		i++
	}
	return ms
}

// foldMatch reports where qf (folded runes) ends if it matches s at i.
func foldMatch(s string, i int, qf []rune) (int, bool) {
	for _, r := range qf {
		if i >= len(s) {
			return 0, false
		}
		if c := s[i]; c < utf8.RuneSelf {
			if 'A' <= c && c <= 'Z' {
				c += 'a' - 'A'
			}
			if rune(c) != r {
				return 0, false
			}
			i++
			continue
		}
		t, n := utf8.DecodeRuneInString(s[i:])
		if fold(t) != r {
			return 0, false
		}
		i += n
	}
	return i, true
}

// fold is r's case-free form: one rune for every rune of its simple-folding
// orbit (ASCII lower case where the orbit has ASCII: the Kelvin sign is k).
func fold(r rune) rune {
	if r < utf8.RuneSelf {
		return unicode.ToLower(r)
	}
	m := r
	for f := unicode.SimpleFold(r); f != r; f = unicode.SimpleFold(f) {
		m = min(m, f)
	}
	if m < utf8.RuneSelf {
		return unicode.ToLower(m)
	}
	return m
}

// findItem is the item of the open find's parts that shows it in list l
// (0: none).
func (w *Workspace) findItem(l *view.List, it *view.TextItem) view.ItemID {
	if in := w.inp; in != nil && in.find != nil && l != nil && w.findList(in) == l {
		for _, q := range in.find.parts {
			if q.ti == it {
				return q.id
			}
		}
	}
	return 0
}

// findTicks appends the file pane's find matches in t's snap as spans that
// only tick the scrollbar's lane (view.Editor.LaneSpans), in order: the
// matches as find keeps them, nothing merged.
func (w *Workspace) findTicks(out []decor.Span, t *tab, snap *buffer.Snapshot) []decor.Span {
	if w.findSpans(paneLeft, t, 0, snap, 0, 0) == nil && (w.inp == nil || w.inp.find == nil) {
		return out // (findSpans first: a text changed since is searched again)
	}
	in := w.inp
	if in.pane != paneLeft || in.tab != t {
		return out
	}
	f := in.find
	pi := -1
	for i, p := range f.parts {
		if p.id == 0 && p.snap.Rev() == snap.Rev() {
			pi = i
		}
	}
	if pi < 0 {
		return out
	}
	for _, m := range f.ms {
		if m.part == pi {
			out = append(out, decor.Span{From: m.a, To: m.b, Tick: decor.TickFind})
		}
	}
	return out
}

// withFind adds find's spans to a pane's own (the comments'). They are
// painted after them; where a match lies on a range they tint, that part
// is the find tint at 60 % over the range's tint, so the comment still
// shows and a match on it looks unlike a match elsewhere. The selection is
// painted over all.
func (w *Workspace) withFind(out, find []decor.Span) []decor.Span {
	own := out[:len(out):len(out)]
	for _, f := range find {
		cuts := []int{f.From, f.To}
		for _, d := range own {
			for _, x := range []int{d.From, d.To} {
				if d.Bg != 0 && x > f.From && x < f.To {
					cuts = append(cuts, x)
				}
			}
		}
		slices.Sort(cuts)
		cuts = slices.Compact(cuts)
		for k := 0; k+1 < len(cuts); k++ {
			g := decor.Span{From: cuts[k], To: cuts[k+1], Bg: f.Bg, Tick: f.Tick}
			for _, d := range own { // the last painted under it
				if d.Bg != 0 && d.From <= g.From && g.To <= d.To {
					g.Bg = view.Over(view.WithAlpha(f.Bg, 0.6), d.Bg)
				}
			}
			out = append(out, g)
		}
	}
	return out
}
