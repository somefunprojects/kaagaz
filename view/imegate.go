package view

import (
	"strings"
	"unicode/utf8"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/rope"
)

// IMEGate is a window's input-method client (port.TextInputClient), one per
// window for the window's life: the platform keeps one picture of the text
// it types into, whichever editor has the keys (notes/design/18-ime-sync.md).
//
// The rule. The platform is told the truth at the end of every frame in
// which the editor with the keys has no composition open (Selection, which
// the backend's report calls first), and at no other time. While one is
// open, the report repeats the platform's own picture, so the platform
// never discards a composition because of the editor. Between two reports
// every call is read against the platform's picture (pic), which the gate
// keeps as the platform does (Gio's editorState: what it was told, then its
// own edits, its composing range, and the selection it moves to after an
// edit). A call reaches the editor:
//
//   - by identity: an edit of the platform's selection is plain typing at
//     the editor's selection; an edit of its composing range, or of runes
//     inside it, is the same runes of the editor's marked range; a mark of
//     what its last edit put in marks what that edit put in at the main
//     cursor; an edit of exactly its last insertion is that keystroke
//     corrected at every cursor it typed at (press-and-hold);
//   - by offset, only while the picture is the editor's text: the same
//     editor, at the revision it was told, changed since only by the
//     platform's own edits, made exactly as asked;
//   - not at all otherwise: an edit is refused with one line, a selection
//     is ignored. An edit that names a composition the editor does not hold
//     (it ended, or the keys moved to another editor) lands nowhere.
//
// Nothing here converts the platform's offsets across a change it was not
// told of: that is what let a composition land on the person's text.
type IMEGate struct {
	// target is the editor the keys go to now, and the List it is an item
	// of (nil: none); nil editor: typed text goes nowhere.
	target func() (*Editor, *List)
	// Say, if set, says a line of the gate's for the window; unset, the
	// line is the editor's (and its List says it).
	Say func(string)
	// Other, if set, names a text of the window that is not an editor and
	// has the keys (the Keys tab's filter); nil: an editor has them, or
	// none. Its offsets are runes of its own text; it must be comparable
	// (the gate tells it from another by ==). It is reached as an editor
	// is: by identity, never by the platform's offsets.
	Other func() port.TextInputClient
	// offsetsOK: an Editor's own gate, whose callers are code reading the
	// editor's present text (tests, tools), not a platform with a memory:
	// a range that is no identity is used by offset while the picture is
	// the editor's text (inStep). A window's gate (the one the platform
	// talks to) never uses an offset of the platform's.
	offsetsOK bool
	pic       imePicture
}

// imePicture is the platform's picture of the text. Its offsets are runes
// of its own text (text), never of a buffer: they are not positions.
type imePicture struct {
	told bool      // the platform has been told something (a report)
	text rope.Rope // the text it believes
	// selA, selH is the selection it believes, as it sent or was told it
	// (anchor, head).
	selA, selH int
	// cs, ce is its composing range; cs < 0: none. A report does not clear
	// it: the platform clears it itself (Gio's updateState keeps it).
	cs, ce int
	// ls, le is what its last edit put in; ls >= le: nothing.
	ls, le int
	ed     *Editor    // the editor it was last told of
	rev    buffer.Rev // the revision of ed it was told
	exact  bool       // its text is ed's text at rev (offsetsOK only)
	// staleOffsets: it ended a composition no text held; until its next
	// call that is an identity, its offsets may be of a text that is gone
	// (offsetsOK only).
	staleOffsets bool
	// comp names the composition its composing range is (the editor's
	// markID when it began there); 0: none of the editor's. Its composing
	// range is the editor's marked range only while the editor holds that
	// composition (owns): offsets that match say nothing.
	comp uint64
	// toldEnd: the truth was reported while it composed what no text with
	// the keys holds, and did not contradict it (Gio, not contradicted,
	// keeps composing); goneOn: it went on with that composition after
	// (sent something for it), so the reports repeat its picture until it
	// ends the composition itself, as long as the text with the keys is
	// still as told (same editor, revision and selection endSel).
	toldEnd, goneOn bool
	endSel          [2]int
	// discarding: a report contradicted its composition, which no text
	// holds; Gio discards it and says so ("none") right after, but an input
	// method may still commit it first, naming its old range (Gio calls
	// discardMarkedText before it clears the range). Until the "none",
	// only an edit of exactly the selection told is typing.
	discarding bool
	// other is the text that is not an editor (Other) it was last told of;
	// otherComp the one its composing range is the composition of, and
	// otherLast: its last edit was typed at that text's caret.
	other, otherComp port.TextInputClient
	otherLast        bool
}

// owns reports whether ed holds the composition the platform's composing
// range is.
func (p *imePicture) owns(ed *Editor) bool {
	return ed != nil && p.comp != 0 && ed.markS != ed.markE && ed.markID == p.comp
}

// NewIMEGate returns a window's gate; target names the editor with the keys.
func NewIMEGate(target func() (*Editor, *List)) *IMEGate {
	return &IMEGate{target: target, pic: imePicture{cs: -1, ce: -1}}
}

// leaf is the editor with the keys, brought to the head of its buffer. A
// platform that was never told anything believes nothing: it is told now.
func (g *IMEGate) leaf() (*Editor, *List) {
	ed, l := g.target()
	if ed == nil {
		return nil, l
	}
	ed.sync()
	if l != nil {
		l.sayIME(ed) // a composition another writer's edit cancelled says so once
	}
	if !g.pic.told {
		g.report(ed)
	}
	return ed, l
}

// report tells the platform the truth: ed's text and main selection, and
// what the last keystroke typed at the main cursor. The composing range
// stays: the platform ends it itself when the truth contradicts it.
func (g *IMEGate) report(ed *Editor) {
	p := &g.pic
	oldA, oldH := p.selA, p.selH
	p.told, p.text, p.ed, p.rev, p.exact, p.other = true, ed.text, ed, ed.rev, true, nil
	m := ed.sel.Main()
	p.selA, p.selH = ed.text.OffsetToRune(m.Anchor), ed.text.OffsetToRune(m.Head)
	p.ls, p.le = 0, 0
	if sl, ok := ed.mainSlot(); ok && sl.typed && sl.s < sl.e {
		p.ls, p.le = ed.text.OffsetToRune(sl.s), ed.text.OffsetToRune(sl.e)
	}
	p.toldTruth(oldA, oldH, !p.owns(ed))
}

// inStep reports whether an offset of the caller's is ed's rune: only for
// an Editor's own gate (offsetsOK), while the picture is ed's text, and
// never while or right after the platform composes what no text holds.
func (g *IMEGate) inStep(ed *Editor) bool {
	p := &g.pic
	return g.offsetsOK && !p.staleOffsets && (p.cs < 0 || p.owns(ed)) && p.exact && p.ed == ed && ed.rev == p.rev
}

// echoes reports whether the report repeats the platform's picture: while
// the text with the keys holds its composition, and while it goes on with
// one no text holds after it was told the truth, the text with the keys
// still as told then (here: ed's revision and main selection).
func (g *IMEGate) echoes(ed *Editor) bool {
	p := &g.pic
	if p.owns(ed) {
		return true
	}
	if !p.goneOn || p.cs < 0 || ed != p.ed || ed.rev != p.rev {
		return false
	}
	m := ed.sel.Main()
	return [2]int{ed.text.OffsetToRune(m.Anchor), ed.text.OffsetToRune(m.Head)} == p.endSel
}

// The rule for every call of the platform's (stale or not). It is read
// against the platform's own picture, on its raw offsets, before anything
// is clamped, and touches only what it names there:
//
//   - its composing range, or runes inside it: the marked text of the text
//     with the keys, only while that text holds the composition by name
//     (owned); a composition no text holds (ended, cancelled, or begun in
//     another text) is touched by nothing it sends;
//   - exactly its selection, outside any composing range: typing at the
//     caret of the text with the keys;
//   - exactly its last insertion (no composing range): that keystroke;
//   - anything else: nothing (one line). No offset of the platform's is
//     ever used as an offset of the editor's: even a picture that equals
//     the editor's text can be newer than the range an input method
//     remembered (AppKit's range for a press-and-hold accent, taken
//     before an agent's edit above it). (An Editor's own gate, called by
//     code with the editor's present offsets, uses them while in step:
//     offsetsOK.)
//
// Where a close leaves the carets is never the platform's: closeWith
// decides it.
type imeCall uint8

const (
	callOther imeCall = iota
	callOwnComp
	callEndedComp
	callSel
	callLast
)

func (p *imePicture) classify(s, t int, owned bool) imeCall {
	inComp := p.cs >= 0 && min(s, t) >= p.cs && max(s, t) <= p.ce
	switch {
	case inComp && owned:
		return callOwnComp
	case p.discarding && min(s, t) == min(p.selA, p.selH) && max(s, t) == max(p.selA, p.selH) && (s != p.cs || t != p.ce):
		return callSel // a key typed at the caret told, its composition being discarded
	case inComp && p.toldEnd && !p.goneOn && s == t && s == min(p.endSel[0], p.endSel[1]) && s == max(p.endSel[0], p.endSel[1]):
		return callSel // typed at the caret the platform was told after the composition ended: a key, not the composition
	case inComp:
		return callEndedComp
	case min(s, t) == min(p.selA, p.selH) && max(s, t) == max(p.selA, p.selH) && (p.cs < 0 || !owned):
		return callSel
	case p.cs < 0 && p.ls < p.le && min(s, t) == p.ls && max(s, t) == p.le:
		return callLast
	}
	return callOther
}

// endedComp notes a call for a composition no text holds: after a report
// told it the truth, it went on with it.
func (p *imePicture) endedComp() {
	if p.toldEnd {
		p.goneOn = true
	}
}

// toldTruth notes a report of the truth (ended: the platform's composing
// range is held by no text). Gio discards a composition whose reported
// selection differs from its own (shouldCancelComposition): it is being
// discarded (its "none" follows); otherwise it keeps composing.
func (p *imePicture) toldTruth(oldA, oldH int, ended bool) {
	if !ended || p.cs < 0 {
		return
	}
	if p.selA != oldA || p.selH != oldH {
		p.discarding, p.toldEnd, p.goneOn = true, false, false
		return
	}
	p.toldEnd, p.endSel = true, [2]int{p.selA, p.selH}
}

// ---------------------------------------------------------------- a text that is not an editor

// other is the text with the keys when it is not an editor (Other); told
// of if the platform was never told anything.
func (g *IMEGate) other() port.TextInputClient {
	if g.Other == nil {
		return nil
	}
	c := g.Other()
	if c != nil && !g.pic.told {
		g.reportOther(c)
	}
	return c
}

// reportOther tells the platform the truth of c.
func (g *IMEGate) reportOther(c port.TextInputClient) {
	p := &g.pic
	oldA, oldH := p.selA, p.selH
	n := c.Len()
	p.told, p.text, p.ed, p.exact, p.other = true, rope.FromString(c.TextForRange(0, n)), nil, false, c
	p.selA, p.selH = c.Selection()
	p.ls, p.le, p.otherLast = 0, 0, false
	p.toldTruth(oldA, oldH, !p.ownsOther(c))
}

// ownsOther reports whether c holds the composition the platform's
// composing range is.
func (p *imePicture) ownsOther(c port.TextInputClient) bool {
	if c == nil || p.cs < 0 || p.otherComp != c {
		return false
	}
	_, _, ok := c.MarkedRange()
	return ok
}

// echoesOther is echoes for c.
func (g *IMEGate) echoesOther(c port.TextInputClient) bool {
	p := &g.pic
	if p.ownsOther(c) {
		return true
	}
	if !p.goneOn || p.cs < 0 || p.other != c {
		return false
	}
	a, b := c.Selection()
	return [2]int{a, b} == p.endSel
}

func (g *IMEGate) setSelectionOther(c port.TextInputClient, s, t int) {
	p := &g.pic
	if p.cs >= 0 && min(s, t) >= p.cs && max(s, t) <= p.ce {
		if p.ownsOther(c) {
			ms, _, _ := c.MarkedRange()
			c.SetSelection(ms+min(s, t)-p.cs, ms+max(s, t)-p.cs)
		} else {
			p.endedComp()
		}
	}
	p.selA, p.selH = s, t
}

func (g *IMEGate) setMarkedRangeOther(c port.TextInputClient, s, t int) {
	p := &g.pic
	if s < 0 || t < 0 || s == t {
		if p.ownsOther(c) {
			c.SetMarkedRange(0, 0)
		}
		p.clearComp()
		return
	}
	s, t = min(s, t), max(s, t)
	if p.cs >= 0 && !p.ownsOther(c) {
		p.cs, p.ce = s, t // it goes on with a composition c does not hold
		p.endedComp()
		return
	}
	last := p.ls < p.le && s == p.ls && t == p.le
	inOld := p.cs >= 0 && s >= p.cs && t <= p.ce
	ocs := p.cs
	p.cs, p.ce = s, t
	switch {
	case last && p.otherLast: // it marks what its last key typed at c's caret
		a, _ := c.Selection()
		c.SetMarkedRange(a-(p.le-p.ls), a)
		p.otherComp, p.comp = c, 0
	case inOld && p.ownsOther(c):
		ms, _, _ := c.MarkedRange()
		c.SetMarkedRange(ms+s-ocs, ms+t-ocs)
	}
}

func (g *IMEGate) replaceTextOther(c port.TextInputClient, s, t int, text string) {
	p := &g.pic
	s, t = min(s, t), max(s, t)
	kind, cs := p.classify(s, t, p.ownsOther(c)), p.cs
	p.replace(s, t, text)
	p.otherLast = false
	switch kind {
	case callOwnComp:
		ms, _, _ := c.MarkedRange()
		c.ReplaceText(ms+s-cs, ms+t-cs, text)
	case callEndedComp:
		p.endedComp()
		if text != "" && g.Say != nil {
			g.Say("IME input dropped: composition already ended")
		}
	case callSel:
		a, b := c.Selection()
		c.ReplaceText(min(a, b), max(a, b), text)
		p.otherLast = text != ""
	default:
		if g.Say != nil {
			g.Say("IME input dropped: text changed")
		}
	}
}

// clearComp: the platform has no composition any more.
func (p *imePicture) clearComp() {
	p.cs, p.ce, p.comp, p.otherComp, p.toldEnd, p.goneOn, p.discarding = -1, -1, 0, nil, false, false, false
}

func (p *imePicture) runes() int { return p.text.Summary().Runes }

func (p *imePicture) clamp(r int) int { return max(0, min(r, p.runes())) }

// replace is the platform's own edit of its picture (Gio's EditorReplace,
// followed by the selection it sets after it): runes s..t become text. An
// edit inside its composing range leaves the range over what it put there,
// as the composing range Gio sets right after it is.
func (p *imePicture) replace(s, t int, text string) {
	n := utf8.RuneCountInString(text)
	// its offsets may lie past the text told it (a composing range kept
	// over a shorter truth): the text is clamped, the ranges are not
	p.text = p.text.Replace(p.text.RuneToOffset(p.clamp(s)), p.text.RuneToOffset(p.clamp(t)), text)
	end := s + n
	adjust := func(q int) int {
		switch {
		case end < q && q <= t:
			return end
		case t < q:
			return q + end - t
		}
		return q
	}
	switch {
	case p.cs < 0:
	case s >= p.cs && t <= p.ce:
		p.ce += end - t // an edit of its composition: the range holds what it put in
	default:
		p.cs, p.ce = adjust(p.cs), adjust(p.ce)
	}
	p.selA, p.selH = end, end
	p.ls, p.le = s, end
}

func (g *IMEGate) Len() int {
	if g.other() == nil {
		g.leaf()
	}
	return g.pic.runes()
}

func (g *IMEGate) TextForRange(s, t int) string {
	if g.other() == nil {
		g.leaf()
	}
	p := &g.pic
	s, t = p.clamp(min(s, t)), p.clamp(max(s, t))
	return p.text.Slice(p.text.RuneToOffset(s), p.text.RuneToOffset(t)).String()
}

// Selection is the report: the truth, except while the text with the keys
// holds the platform's composition, or the platform goes on with one no
// text holds after it was told (echoes): then its own picture.
func (g *IMEGate) Selection() (int, int) {
	if c := g.other(); c != nil {
		if !g.echoesOther(c) {
			g.reportOther(c)
		}
		return g.pic.selA, g.pic.selH
	}
	ed, _ := g.target()
	if ed != nil {
		ed.sync()
		if !g.pic.told || !g.echoes(ed) {
			g.report(ed)
		}
	}
	return g.pic.selA, g.pic.selH
}

// MarkedRange is the editor's composition, in the platform's offsets; if
// another gate gave the editor its composition (an Editor asked directly
// while a window's gate hosts it), in the editor's own runes.
func (g *IMEGate) MarkedRange() (int, int, bool) {
	if c := g.other(); c != nil {
		if g.pic.ownsOther(c) {
			return g.pic.cs, g.pic.ce, true
		}
		return 0, 0, false
	}
	ed, _ := g.leaf()
	switch {
	case ed == nil || ed.markS == ed.markE:
		return 0, 0, false
	case g.pic.cs < 0:
		return ed.text.OffsetToRune(ed.markS), ed.text.OffsetToRune(ed.markE), true
	}
	return g.pic.cs, g.pic.ce, true
}

func (g *IMEGate) CaretGeom() (port.CaretGeom, bool) {
	if c := g.other(); c != nil {
		return c.CaretGeom()
	}
	ed, l := g.target()
	if ed == nil {
		return port.CaretGeom{}, false
	}
	if l != nil {
		return l.caretGeom(ed)
	}
	return ed.CaretGeom()
}

// SetSelection, by the rule (classify): inside its composing range it is
// the input method's caret in the marked text, the editor's main caret,
// always, if the editor holds that composition, and nothing if not.
// Elsewhere it is an echo of the selection its last edit left, or a
// selection it chose by offset: nothing.
func (g *IMEGate) SetSelection(s, t int) {
	if c := g.other(); c != nil {
		g.setSelectionOther(c, s, t)
		return
	}
	ed, _ := g.leaf()
	p := &g.pic
	if p.cs >= 0 && min(s, t) >= p.cs && max(s, t) <= p.ce {
		if p.owns(ed) {
			// the edit before it may have left the editor's caret elsewhere
			// (the buffer keeps only what changes)
			ed.imeCaretInMark(s-p.cs, t-p.cs)
		} else {
			p.endedComp()
		}
		p.selA, p.selH = s, t
		return
	}
	if s == p.selA && t == p.selH {
		return // an echo
	}
	step := ed != nil && g.inStep(ed) && min(s, t) >= 0 && max(s, t) <= p.runes()
	if !step && ed != nil && s == t && p.selA != p.selH && (s == p.selA || s == p.selH) {
		// a caret at one end of its own selection: that end of every one of
		// the editor's selections (its selection stands for the editor's)
		ed.imeCollapse(s == p.selH)
		p.selA, p.selH = s, t
		return
	}
	p.selA, p.selH = s, t // a selection it chose by offset: nothing, unless in step
	if step {
		ed.imeSelect(ed.text.RuneToOffset(s), ed.text.RuneToOffset(t))
	}
}

// SetMarkedRange: a range marks, an empty one or one before the text (Gio's
// -1, -1) says there is no composition: the platform closed it, leaving
// what it last put there.
func (g *IMEGate) SetMarkedRange(s, t int) {
	if c := g.other(); c != nil {
		g.setMarkedRangeOther(c, s, t)
		return
	}
	ed, _ := g.leaf()
	p := &g.pic
	if s < 0 || t < 0 || s == t {
		if p.owns(ed) {
			ed.closeWith(false)
		} else if p.cs >= 0 {
			p.staleOffsets = true // it ended a composition no text held
		}
		p.clearComp()
		return
	}
	s, t = min(s, t), max(s, t)
	if p.cs >= 0 && !p.owns(ed) {
		// it goes on with a composition no text with the keys holds (it
		// ended, or the keys moved): not a new one, whatever the offsets say
		p.cs, p.ce = s, t
		p.endedComp()
		return
	}
	if ed != nil {
		ed.slot.dirtyBy(ed) // a composition is the person's typing (R94)
	}
	last := p.ls < p.le && s == p.ls && t == p.le
	inOld := p.cs >= 0 && s >= p.cs && t <= p.ce
	step := ed != nil && g.inStep(ed) && t <= p.runes()
	ocs := p.cs
	p.cs, p.ce = s, t
	switch {
	case ed == nil:
	case last && ed.imeMarkLast():
		p.staleOffsets = false
	case inOld && ed.markS != ed.markE:
		ed.imeMarkIn(s-ocs, t-ocs)
	case step:
		ed.imeMark(ed.text.RuneToOffset(s), ed.text.RuneToOffset(t))
	}
	if ed != nil && ed.markS != ed.markE {
		p.comp, p.otherComp = ed.markID, nil
	}
}

// EndedComposition reports whether typed text replacing s..t (the
// platform's offsets) is for a composition no text holds any more: the gate
// drops it (classify), and it is no key of the person's, so a held key
// stays held (ui's heldKeyEvent). It changes nothing.
func (g *IMEGate) EndedComposition(s, t int) bool {
	p := &g.pic
	if p.cs < 0 {
		return false
	}
	s, t = min(s, t), max(s, t)
	if g.Other != nil {
		if c := g.Other(); c != nil {
			return p.classify(s, t, p.ownsOther(c)) == callEndedComp
		}
	}
	ed, l := g.target()
	if l != nil && ed != nil {
		ed = l.focusEd()
	}
	return p.classify(s, t, p.owns(ed)) == callEndedComp
}

// ReplaceText is typed text arriving: committed keys, a composition's
// text, dead keys, dictation, a picker's character. It touches what the
// rule (classify) lets it touch.
func (g *IMEGate) ReplaceText(s, t int, text string) {
	if c := g.other(); c != nil {
		g.replaceTextOther(c, s, t, strings.ToValidUTF8(text, "\uFFFD"))
		return
	}
	ed, l := g.target()
	if l != nil && ed != nil {
		l.beforeText() // typed text never lands on a line the item does not show
		ed = l.focusEd()
	}
	if ed != nil {
		ed.sync()
		if l != nil {
			l.sayIME(ed)
		}
		if !g.pic.told {
			g.report(ed)
		}
	}
	text = strings.ToValidUTF8(text, "\uFFFD")
	p := &g.pic
	s, t = min(s, t), max(s, t)
	kind := p.classify(s, t, p.owns(ed))
	step := ed != nil && g.inStep(ed) && s >= 0 && t <= p.runes()
	if kind != callOther && kind != callEndedComp {
		p.staleOffsets = false
	}
	cs := p.cs
	old := p.text
	bs, bt := old.RuneToOffset(p.clamp(s)), old.RuneToOffset(p.clamp(t))
	same := old.Slice(bs, bt).String() == text
	p.replace(s, t, text)
	if ed == nil {
		p.exact = p.exact && same
		return
	}
	if kind != callEndedComp {
		ed.slot.dirtyBy(ed) // typing is the person's: a pending undo is no longer as shown (R94)
	}
	if l != nil {
		ed.msg = ""
		l.OffText = l.OffText && (text == "" || l.Refused) // typed, not a composition taken back
	}
	rev := ed.rev
	switch {
	case kind == callEndedComp:
		p.endedComp()
		if text != "" {
			g.say(ed, "IME input dropped: composition already ended")
		}
	case kind == callOwnComp:
		ed.imeComposeEdit(s-cs, t-cs, text)
	case kind == callSel:
		ed.imeType(text)
	case kind == callLast && ed.imeCorrect(text):
	case kind != callEndedComp && step:
		ed.imeEdit(bs, bt, text)
	default:
		g.say(ed, "IME input dropped: target text changed")
	}
	// The picture stays the editor's text only if the editor made exactly
	// the platform's edit.
	switch {
	case !step:
		p.exact = false
	case ed.rev == rev:
		p.exact = same
	default:
		p.exact = sameText(ed, rev, old, p.text, bs, bt)
		p.rev = ed.rev
	}
	if l != nil {
		l.say(ed.msg) // a refused edit says why
	}
}

// sameText reports whether ed's text is now want: it was old at rev, and
// want is old with bytes bs..bt replaced. Only the stretch that either
// change touched is compared.
func sameText(ed *Editor, rev buffer.Rev, old, want rope.Rope, bs, bt int) bool {
	if ed.text.Len() != want.Len() {
		return false
	}
	cs, err := ed.snap.ChangesSince(rev)
	if err != nil {
		return false
	}
	lo, hi := bs, bt
	if eds := cs.Edits(); len(eds) > 0 {
		lo, hi = min(lo, eds[0].Start), max(hi, eds[len(eds)-1].End)
	}
	hiNew := hi + want.Len() - old.Len()
	return ed.text.Slice(lo, hiNew).String() == want.Slice(lo, hiNew).String()
}

func (g *IMEGate) say(ed *Editor, line string) {
	if g.Say != nil {
		g.Say(line)
		return
	}
	ed.msg = line
}
