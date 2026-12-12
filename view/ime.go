package view

import (
	"slices"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/text/rope"
	"github.com/somefunprojects/kaagaz/text/selection"
)

// The editor's side of the input method (notes/design/18-ime-sync.md).
//
// The platform's picture of the text (the text, its selection, its
// composing range) is not kept here: the platform keeps one per window and
// the keys move between editors, so it is the window's gate's (imegate.go).
// The gate reaches an editor only through what the editor holds itself,
// all of it positions (state.go) moved by advance like any other: its
// selection (plain typing), its marked range (a composition), and its slots
// (what the platform's last edit put in at each cursor).
//
// An Editor's own port.TextInputClient methods are a gate of its own that
// takes offsets, for code (cmd/dt's shots, tests). A platform is never
// handed it: every window's client is a window's gate (a workspace's, a
// List's, or cmd/dt -bare's), which takes no offsets.

func (e *Editor) TextInput() port.TextInputClient { return e.gate() }

func (e *Editor) gate() *IMEGate {
	if e.ownIME == nil {
		e.ownIME = NewIMEGate(func() (*Editor, *List) { return e, nil })
		e.ownIME.offsetsOK = true // its callers are code reading this text, not a platform with a memory
	}
	return e.ownIME
}

func (e *Editor) Len() int                          { return e.gate().Len() }
func (e *Editor) TextForRange(s, t int) string      { return e.gate().TextForRange(s, t) }
func (e *Editor) Selection() (int, int)             { return e.gate().Selection() }
func (e *Editor) SetSelection(s, t int)             { e.gate().SetSelection(s, t) }
func (e *Editor) MarkedRange() (int, int, bool)     { return e.gate().MarkedRange() }
func (e *Editor) SetMarkedRange(s, t int)           { e.gate().SetMarkedRange(s, t) }
func (e *Editor) ReplaceText(s, t int, text string) { e.gate().ReplaceText(s, t, text) }

// Composing reports whether an input-method composition is open here.
func (e *Editor) Composing() bool {
	e.sync()
	return e.markS != e.markE
}

// A composition with several cursors (ruling R7).
//
// There is one marked range, at the main cursor, and it is the only place
// the input method types into. The platform begins a composition by typing
// its first text as plain typing, which goes to every cursor, and then
// marking what it typed at the main one. From that moment the other cursors
// are suspended: each becomes a range over the text that keystroke typed at
// it, and nothing is typed there while the marked range exists. What the
// keystroke typed is noted when it is typed (typedBy, the slots), as
// positions that move with the text like any other, so there is nothing to
// find out at the mark and nothing that can fail there: a cursor at which
// the keystroke typed nothing (a modal layer took the key) waits as it is.
// They are ordinary ranges of the selection, so another writer's edit moves
// or collapses them like any range, and what they cover is always known.
//
// When the platform closes the composition, the text it leaves at the main
// cursor replaces every suspended range in one transaction that joins the
// composition's undo group: the committed text at every cursor, or, if the
// composition was cancelled (it leaves nothing), nothing anywhere.
//
// How else a composition ends (design 18 (b), R87):
//
//   - another writer's edit touches the marked text, or the window stops
//     showing it: cancelled (cancelComposition), with one line; where the
//     editor may not edit, it stays as typed;
//   - the editor refuses the input method's update or commit (the length
//     limit, a window, a refused box): cancelled the same way;
//   - the person moves (a press, a command, Escape, the keys going to
//     another editor): it stays as typed, at every cursor (endComposition);
//   - another writer's edit elsewhere: nothing; it goes on.
//
// Whatever the platform sends for an ended composition lands nowhere (the
// gate drops it).

// takeComposition makes e, an editor made again over from's document (a
// List's at a new scale), hold from's whole composition: its marked range
// and name, the slots, what another writer left of it, and the selection
// they are drawn in. False: from composes nothing, or the two are not at
// one revision (the caller then cancels from's composition, with a line).
func (e *Editor) takeComposition(from *Editor) bool {
	from.sync()
	e.sync()
	if from.markS == from.markE && from.markLeft == nil || from.Doc != e.Doc || from.rev != e.rev {
		return false
	}
	e.sel, e.rs = from.sel, from.sel.Ranges()
	e.gesture.idx = e.sel.MainIndex()
	e.markS, e.markE, e.markID, e.markHit = from.markS, from.markE, from.markID, from.markHit
	e.markLeft = slices.Clone(from.markLeft)
	e.slots, e.slotMain = slices.Clone(from.slots), from.slotMain
	from.markS, from.markE, from.markID, from.markHit, from.markLeft, from.slots = 0, 0, 0, "", nil, nil
	return true
}

// composing reports whether a composition is open or being cancelled here.
func (e *Editor) composing() bool { return e.markS != e.markE || e.markLeft != nil || e.markHit != "" }

// imeComps names compositions: each one that begins takes the next number
// (positions.markID), so that the gate tells a composition from another
// over the same text.
var imeComps atomic.Uint64

// imeSlot is one cursor's slot: the bytes the platform's last edit put in
// at that cursor (typed: it did), or, while a composition is open, what the
// cursor holds (the main one: what the last update put in). orig is what
// was there before the keystroke that began it.
type imeSlot struct {
	s, e  int
	orig  rope.Rope
	typed bool // the platform's last plain keystroke put s..e in here
	hit   bool // another writer's edit touched it while composing: it gets nothing back
}

// byteAt is the byte offset of rune r of the editor's text.
func (e *Editor) byteAt(r int) int { return e.text.RuneToOffset(max(0, r)) }

// mainSlot is the main cursor's slot, when the slots are of this selection.
func (e *Editor) mainSlot() (imeSlot, bool) {
	if len(e.slots) != len(e.rs) || e.slotMain != e.sel.MainIndex() || e.slotMain >= len(e.slots) {
		return imeSlot{}, false
	}
	return e.slots[e.slotMain], true
}

// forgetSlots: the keystroke the platform typed last is history.
func (e *Editor) forgetSlots() {
	if e.markS == e.markE && e.markHit == "" {
		e.slots = nil
	}
}

// imeType is plain typing over the selection: the input layer decides what
// the text means (the default inserts it at every cursor). What it typed at
// each cursor is noted (typedBy).
func (e *Editor) imeType(text string) {
	pre, main, rev := slices.Clone(e.rs), e.sel.MainIndex(), e.rev
	orig := make([]rope.Rope, len(pre))
	for i, r := range pre {
		orig[i] = e.text.Slice(r.From(), r.To())
	}
	e.Input.Text(text, layerHost{e, e.hostOr()})
	e.typedBy(pre, orig, main, rev, text)
	e.needReveal, e.revealMargin = true, e.keyMargin()
	e.restartBlink()
}

// typedBy notes what a plain keystroke of the platform did, right after
// the input layer handled it: pre and orig are the selection and its text
// from before, main its main index, rev the revision before, text what the
// platform typed. At a cursor that is now a caret right after that text,
// the text is what it typed there; else what the input layer put at the
// place the cursor was (a caret stops after a whole cluster, and a key
// typed before a combining mark joins it).
func (e *Editor) typedBy(pre []selection.Range, orig []rope.Rope, main int, rev buffer.Rev, text string) {
	e.slots = nil
	if len(e.rs) != len(pre) || e.sel.MainIndex() != main {
		// The input layer changed the set of cursors: which is which is not
		// known, and nothing is noted.
		return
	}
	cs, err := e.snap.ChangesSince(rev)
	changed := err == nil && !cs.IsEmpty()
	slots := make([]imeSlot, len(e.rs))
	for i, r := range e.rs {
		sl := imeSlot{s: r.From(), e: r.To(), orig: orig[i]}
		switch {
		case text == "" || !changed && slices.Equal(e.rs, pre):
		case r.Empty() && e.endsWith(r.Head, text):
			// a caret right after the text: it typed it there (also a key
			// typed over the same letter, which changes nothing)
			sl.s, sl.e, sl.typed = r.Head-len(text), r.Head, true
		case changed && editedAt(cs, pre[i].From()):
			// the caret stopped after the cluster the text joined (a key
			// typed before a combining mark): where the layer put it
			at, _ := cs.MapPos(pre[i].From(), rope.Left, change.Simple)
			if end := at + len(text); end <= e.text.Len() && e.text.ClipOffset(end, rope.Left) == end && e.text.Slice(at, end).String() == text {
				sl.s, sl.e, sl.typed = at, end, true
			}
		}
		slots[i] = sl
	}
	e.slots, e.slotMain = slots, main
}

// editedAt reports whether cs changes the text at off (an edit there, or
// one that starts or ends at it).
func editedAt(cs change.Set, off int) bool {
	for _, ed := range cs.Edits() {
		if ed.Start <= off && off <= ed.End {
			return true
		}
	}
	return false
}

// endsWith reports whether the text before off is s.
func (e *Editor) endsWith(off int, s string) bool {
	from := e.text.RuneToOffset(max(0, e.text.OffsetToRune(off)-utf8.RuneCountInString(s)))
	return off-from == len(s) && e.text.Slice(from, off).String() == s
}

// imeMarkLast marks what the platform's last edit put in at the main
// cursor: the text its first keystroke typed (a composition begins), or
// what its last update put into the marked range. False: that edit put
// nothing there (refused, or a layer took the key).
func (e *Editor) imeMarkLast() bool {
	if e.markS != e.markE {
		if e.slotMain >= len(e.slots) {
			return false
		}
		sl := e.slots[e.slotMain]
		if sl.s >= sl.e {
			return false
		}
		e.markS, e.markE = sl.s, sl.e
		return true
	}
	sl, ok := e.mainSlot()
	if !ok || !sl.typed || sl.s >= sl.e {
		return false
	}
	e.markS, e.markE = sl.s, sl.e
	e.suspend()
	return true
}

// imeMarkIn marks runes a..b of the marked text: the input method narrowed
// its composition.
func (e *Editor) imeMarkIn(a, b int) {
	base, end := e.text.OffsetToRune(e.markS), e.text.OffsetToRune(e.markE)
	s, t := e.text.RuneToOffset(min(base+a, end)), e.text.RuneToOffset(min(base+b, end))
	if s < t {
		e.markS, e.markE = s, t
		if e.slotMain < len(e.slots) {
			e.slots[e.slotMain].s, e.slots[e.slotMain].e = s, t
		}
	}
}

// imeMark marks bytes s..t, which code calling an Editor's own gate named
// while its picture was this text (offsetsOK).
func (e *Editor) imeMark(s, t int) {
	was := e.markS != e.markE
	e.markS, e.markE = s, t
	if !was {
		e.suspend()
	} else if e.slotMain < len(e.slots) {
		e.slots[e.slotMain].s, e.slots[e.slotMain].e = s, t
	}
}

// imeSelect is a selection named by offset (an Editor's own gate): it
// becomes the only one.
func (e *Editor) imeSelect(a, h int) {
	e.endComposition()
	e.slots = nil
	e.setSel(0, selection.Range{Anchor: a, Head: h})
	e.goalsOK = false
	e.needReveal, e.revealMargin, e.revealClick = true, 0, false
}

// imeCollapse puts a caret at every selection's anchor (head: its head):
// the platform put its caret at that end of its own selection.
func (e *Editor) imeCollapse(head bool) {
	e.endComposition()
	e.slots = nil
	rs := slices.Clone(e.rs)
	for i, r := range rs {
		at := r.Anchor
		if head {
			at = r.Head
		}
		rs[i] = selection.Range{Anchor: at, Head: at}
	}
	e.setSel(e.sel.MainIndex(), rs...)
	e.goalsOK = false
	e.needReveal, e.revealMargin, e.revealClick = true, 0, false
}

// imeCaretInMark moves the main caret to runes a..b of the marked text (the
// input method's own caret in its composition); the suspended cursors stay.
func (e *Editor) imeCaretInMark(a, b int) {
	base, end := e.text.OffsetToRune(e.markS), e.text.OffsetToRune(e.markE)
	an, hd := e.text.RuneToOffset(min(base+a, end)), e.text.RuneToOffset(min(base+b, end))
	rs := slices.Clone(e.rs)
	rs[e.sel.MainIndex()] = selection.Range{Anchor: an, Head: hd}
	e.setSel(e.sel.MainIndex(), rs...)
	e.goalsOK = false
	e.needReveal, e.revealMargin, e.revealClick = true, 0, false
}

// imeComposeEdit replaces runes a..b of the marked text: the input method's
// update, commit text or cancel of its composition.
func (e *Editor) imeComposeEdit(a, b int, text string) {
	base, end := e.text.OffsetToRune(e.markS), e.text.OffsetToRune(e.markE)
	from, to := e.text.RuneToOffset(min(base+a, end)), e.text.RuneToOffset(min(base+b, end))
	e.imeEdit(from, to, text)
}

// imeCorrect is the last keystroke corrected (a press-and-hold accent): its
// text replaced at every cursor it typed at. False: there is no keystroke
// to correct.
func (e *Editor) imeCorrect(text string) bool {
	if e.markS != e.markE {
		return false
	}
	sl, ok := e.mainSlot()
	if !ok || !sl.typed || sl.s >= sl.e {
		return false
	}
	var edits []change.Replace
	for _, d := range e.slots {
		if d.typed && d.s < d.e {
			edits = append(edits, change.Replace{Start: d.s, End: d.e, Text: text})
		}
	}
	slices.SortFunc(edits, func(a, b change.Replace) int { return a.Start - b.Start })
	slots, main := slices.Clone(e.slots), e.slotMain
	e.msg = ""
	e.goalsOK = false
	if e.commit(edits, buffer.GroupAuto, ownEdit{ime: true,
		mapSel: func(cs change.Set, sel selection.Set) selection.Set {
			// a caret behind the corrected text, at every cursor
			rs := sel.Ranges()
			for i, r := range rs {
				at, _ := cs.MapPos(r.To(), rope.Right, change.Simple)
				rs[i] = selection.Caret(at)
			}
			if out, err := keepFirst(sel, sel.MainIndex(), rs...); err == nil {
				return out
			}
			return sel.Map(cs)
		}}) && len(e.rs) == len(slots) {
		// what the keystroke typed is now the corrected text, which the
		// platform may mark next (the accent menu)
		for i, r := range e.rs {
			if slots[i].typed && r.Empty() && e.endsWith(r.Head, text) {
				slots[i].s, slots[i].e = r.Head-len(text), r.Head
			}
		}
		e.slots, e.slotMain = slots, main
	}
	e.needReveal, e.revealMargin = true, e.keyMargin()
	e.restartBlink()
	return true
}

// imeEdit is an edit of bytes from..to done as asked, there only: the
// platform's update of the marked range (one undo step with the
// composition), or a range code named by offset through an Editor's own
// gate. A refused update or commit cancels the composition (R87).
func (e *Editor) imeEdit(from, to int, text string) {
	if e.markS != e.markE && (from < e.markS || to > e.markE) {
		e.endComposition() // a range named by offset outside the composition (an Editor's own gate)
	}
	e.msg = ""
	e.goalsOK = false
	composing := e.markS != e.markE
	group := buffer.GroupAuto
	if composing { // one composition is one undo step
		group = buffer.GroupJoin
	} else {
		e.forgetSlots()
	}
	rev := e.rev
	ok := e.commit([]change.Replace{{Start: from, End: to, Text: text}}, group, ownEdit{ime: true, mapSel: imeMapSel})
	if ok && !composing && e.rev != rev {
		// A range named by offset (an Editor's own gate): the buffer keeps
		// only what changes, so the main caret goes after the whole text,
		// the end of the range carried through what the buffer applied.
		if all, err := e.snap.ChangesSince(rev); err == nil {
			end, _ := all.MapPos(to, rope.Right, change.Simple)
			if end = min(end, e.text.Len()); e.sel.Main().Head != end {
				rs := slices.Clone(e.rs)
				rs[e.sel.MainIndex()] = selection.Caret(end)
				if sel, err := keepFirst(e.sel, e.sel.MainIndex(), rs...); err == nil {
					e.sel, e.rs = sel, sel.Ranges()
				}
			}
		}
	}
	switch {
	case composing && !ok:
		// Refused (the limit, a window, a refused box): the input method
		// believes its text is there; nothing of the composition lands.
		e.cancelComposition(e.msg + ": the composition is cancelled")
	case composing && e.markS == e.markE:
		// The input method emptied its marked text: the composition was
		// cancelled, and nothing changed anywhere (R7).
		e.closeWith(true)
	case composing && e.slotMain < len(e.slots):
		// What this update put in, which the platform marks next: the end
		// of the range it named, carried through what the buffer applied
		// (it keeps only what changes: かな made 仮な is stored as か made
		// 仮), back by the text's length.
		end := from + len(text)
		if e.rev != rev {
			if all, err := e.snap.ChangesSince(rev); err == nil {
				end, _ = all.MapPos(to, rope.Right, change.Simple)
			}
		}
		if s := end - len(text); e.markS <= s && end <= e.markE {
			e.slots[e.slotMain].s, e.slots[e.slotMain].e = s, end
		}
	}
	e.needReveal, e.revealMargin = true, e.keyMargin()
	e.restartBlink()
}

// imeMapSel is where the cursors go after one edit of the input method's:
// the main cursor after the text as the buffer placed it, the others as for
// anyone's edit, except that a range touching the replaced text does not
// take it in (Set.Map would: a suspended range right beside the marked text
// would swallow the composition and the main cursor with it).
func imeMapSel(cs change.Set, sel selection.Set) selection.Set {
	out := sel.Map(cs)
	if eds := cs.Edits(); len(eds) == 1 {
		rs := sel.Ranges()
		for i, r := range rs {
			switch {
			case i == sel.MainIndex():
				rs[i] = selection.Caret(eds[0].Start + len(eds[0].Text))
			case r.Empty():
				at, _ := cs.MapPos(r.Head, rope.Left, change.Simple)
				rs[i] = selection.Caret(at)
			default:
				from, to, gone := cs.MapRange(r.From(), r.To(), rope.Right, rope.Left)
				if gone || from > to {
					to = from
				}
				if r.Head < r.Anchor {
					from, to = to, from
				}
				rs[i] = selection.Range{Anchor: from, Head: to}
			}
		}
		if s2, err := keepFirst(sel, sel.MainIndex(), rs...); err == nil {
			out = s2
		}
	}
	return out
}

// What every cursor receives when the platform closes a composition (R7).
//
// One rule, of slots. When the composition begins (suspend), every cursor
// gets a slot: the bytes the keystroke that began it typed there (or, where
// it typed nothing, the cursor's own range), and orig, the text that was
// there before that keystroke. The main cursor's slot is the marked range,
// and its orig is what the keystroke replaced at the main cursor. Slots are
// positions, moved by advance through every entry, the editor's and anyone
// else's, and they never grow (slotsFollow): text another writer puts beside
// a slot is never taken into it. When the platform closes the composition
// the main cursor has gone from its orig to the marked text, and every
// other slot is replaced as a whole:
//
//	committed (marked text left)    every slot := the marked text
//	cancelled (marked text emptied) every slot := its orig; with several
//	                                cursors the main one's orig is put
//	                                back where its marked text was
//
// With one cursor the editor is the platform's own text field, and a
// cancel over a selection leaves it deleted, as the platform did and as
// macOS text views do (TestReview1RandomEditing's model holds that). With
// several, R7: on cancel nothing changed anywhere, the main cursor included.
//
// Nothing else decides what a cursor receives. Slots are byte ranges, not
// caret stops: what the keystroke typed may join the cluster before it (a
// jamo, a combining mark, a regional indicator) and so be no cluster of its
// own, and a selection range over it is snapped away by the selection's
// rule (snapSelection). The selection's suspended ranges are only what is
// drawn.

// suspend gives every cursor its slot and turns every cursor but the main
// one into a range over what the keystroke that began the composition
// typed at it. It cannot fail: a cursor the keystroke typed nothing at gets
// its own range as slot and waits like the others.
func (e *Editor) suspend() {
	rs := e.sel.Ranges()
	main := e.sel.MainIndex()
	old := e.slots
	known := len(old) == len(rs) && e.slotMain == main
	slots := make([]imeSlot, len(rs))
	for i, r := range rs {
		sl := imeSlot{s: r.From(), e: r.To()}
		if i == main {
			sl.s, sl.e = e.markS, e.markE
			if known && old[i].typed && old[i].s == e.markS && old[i].e == e.markE {
				sl.orig = old[i].orig // the keystroke's text is marked
			} else {
				sl.orig = e.text.Slice(e.markS, e.markE) // the platform marked text that was there
			}
			slots[i] = sl
			continue
		}
		if known && old[i].typed && r.Empty() && old[i].e == r.Head && old[i].s < old[i].e {
			sl = imeSlot{s: old[i].s, e: old[i].e, orig: old[i].orig}
		} else {
			sl.orig = e.text.Slice(sl.s, sl.e)
		}
		rs[i] = selection.Range{Anchor: sl.s, Head: sl.e}
		slots[i] = sl
	}
	e.slots, e.slotMain = slots, main
	e.markID = imeComps.Add(1) // a composition begins: its name, carried with it (takeComposition)
	if len(rs) < 2 {
		return
	}
	sel, err := keepFirst(e.sel, main, rs...)
	if err != nil {
		// Not reachable with ranges taken from the selection itself. If it
		// ever is: say so; the slots still decide what the cursors receive.
		e.msg = "input method: " + err.Error()
		return
	}
	e.sel, e.rs = sel, sel.Ranges()
	e.gesture.idx = e.sel.MainIndex()
}

// slotsFollow carries the slots through one log entry. A slot never grows:
// a non-empty one keeps its start after and its end before text inserted
// there; an empty one stays on its side of the main cursor.
func (e *Editor) slotsFollow(cs change.Set) {
	for i := range e.slots {
		sl := &e.slots[i]
		if sl.s == sl.e {
			b := rope.Right
			if i < e.slotMain {
				b = rope.Left
			}
			sl.s, _ = cs.MapPos(sl.s, b, change.Simple)
			sl.e = sl.s
			continue
		}
		from, to, gone := cs.MapRange(sl.s, sl.e, rope.Right, rope.Left)
		if gone || from > to {
			to = from
		}
		sl.s, sl.e = from, to
	}
}

// touches reports whether an entry's edits reach into s..t: they overlap
// it, or insert strictly inside it. Text put beside it does not.
func touches(cs change.Set, s, t int) bool {
	if s >= t {
		return false
	}
	for _, ed := range cs.Edits() {
		if ed.Start < t && ed.End > s || ed.Start == ed.End && s < ed.Start && ed.Start < t {
			return true
		}
	}
	return false
}

// foreignHit carries the composition through another writer's entry. One
// that touches what any composing cursor holds (the marked text, or what a
// suspended cursor holds) cancels the composition at the next sync. From
// then on markLeft is what is left of the composing cursors' own text, the
// other writer's text cut out of it, so that the cancel takes back only
// that; a cursor whose text was touched (hit) gets nothing back, not even
// what was there before the composition: another writer's text is there.
func (e *Editor) foreignHit(cs change.Set) {
	if e.markHit == "" {
		hit := touches(cs, e.markS, e.markE)
		for i, sl := range e.slots {
			hit = hit || i != e.slotMain && touches(cs, sl.s, sl.e)
		}
		if !hit {
			return
		}
		e.markHit = "another writer changed the text being composed"
		e.markLeft = nil
		if e.markS < e.markE {
			e.markLeft = [][2]int{{e.markS, e.markE}}
		}
	}
	for i := range e.slots {
		sl := &e.slots[i]
		switch {
		case sl.hit:
		case i == e.slotMain:
			sl.hit = touches(cs, e.markS, e.markE)
		case touches(cs, sl.s, sl.e):
			sl.hit = true
			e.markLeft = append(e.markLeft, [2]int{sl.s, sl.e})
		}
	}
	slices.SortFunc(e.markLeft, func(a, b [2]int) int { return a[0] - b[0] })
	var left [][2]int
	for _, p := range e.markLeft {
		for _, ed := range cs.Edits() { // in order: cut each out of what is left
			if ed.End <= p[0] || ed.Start >= p[1] && !(ed.Start == ed.End && ed.Start < p[1]) {
				continue
			}
			if p[0] < ed.Start {
				left = append(left, [2]int{p[0], ed.Start})
			}
			p[0] = max(p[0], ed.End)
		}
		if p[0] < p[1] {
			left = append(left, p)
		}
	}
	for i, p := range left { // they never grow
		from, to, gone := cs.MapRange(p[0], p[1], rope.Right, rope.Left)
		if gone || from > to {
			to = from
		}
		left[i] = [2]int{from, to}
	}
	e.markLeft = left
}

// unsuspend makes the suspended cursors carets again, after what they hold:
// the composition ended without the platform closing it, and the text
// stays as typed everywhere.
func (e *Editor) unsuspend() {
	e.slots, e.markHit, e.markLeft, e.markID = nil, "", nil, 0
	rs := e.sel.Ranges()
	main := e.sel.MainIndex()
	changed := false
	for i, r := range rs {
		if i != main && !r.Empty() {
			rs[i], changed = selection.Caret(r.To()), true
		}
	}
	if changed {
		if sel, err := keepFirst(e.sel, main, rs...); err == nil {
			e.sel = sel
		}
	}
	e.rs = e.sel.Ranges()
	e.gesture.idx = e.sel.MainIndex()
}

// cancelComposition takes the marked text back and gives every cursor what
// was there before (R7), as the input method's own cancel does. Where the
// editor may not edit (locked, read-only, a refused box), the text stays as
// typed. why, if set, is the line.
func (e *Editor) cancelComposition(why string) {
	if e.markS == e.markE && len(e.slots) == 0 && e.markLeft == nil {
		return
	}
	e.unshowing = true // it puts back what was there before, shown or not
	defer func() { e.unshowing = false }()
	var take []change.Replace
	switch {
	case e.markLeft != nil: // another writer cut into it: only what is left of its own text
		for _, p := range e.markLeft {
			if p[0] < p[1] {
				take = append(take, change.Replace{Start: p[0], End: p[1]})
			}
		}
	case e.markS != e.markE:
		take = []change.Replace{{Start: e.markS, End: e.markE}}
	}
	e.markLeft = nil
	if len(take) > 0 && !e.commit(take, buffer.GroupJoin, ownEdit{ime: true, mapSel: imeMapSel}) {
		e.endComposition()
		if why != "" {
			e.msg = why + " (kept as typed: it cannot be taken back here)"
			e.imeLine = e.msg
		}
		return
	}
	e.closeWith(true)
	if why != "" {
		e.msg, e.imeLine = why, why
	}
}

// takeIMELine is the line a cancelled composition left for a host that
// says lines (a List's strip), once.
func (e *Editor) takeIMELine() string {
	s := e.imeLine
	e.imeLine = ""
	return s
}

// closeWith applies the rule of the slots (above) as one transaction in the
// composition's undo group and ends the composition. cancel: the input
// method emptied its marked text.
func (e *Editor) closeWith(cancel bool) {
	// settlePut is one slot's replacement, within this call.
	type settlePut struct {
		r    change.Replace
		cur  int  // the slot's index
		keep bool // the cursor becomes a range over the text, not a caret after it
	}
	final := e.text.Slice(e.markS, e.markE).String()
	endC := e.markE // the committed text's end
	at := e.markS
	main, slots := e.slotMain, e.slots
	e.markS, e.markE, e.markHit, e.markLeft, e.markID = 0, 0, "", nil, 0
	if main >= len(slots) {
		// Not reachable: a mark always comes with slots (suspend). Say so,
		// and the text stays as it is.
		e.msg = "input method: a composition closed without its cursors noted"
		e.unsuspend()
		return
	}
	{
		// The one place the main caret after a close is decided, whatever
		// the input method selected in its marked text (a clause) and
		// whatever the buffer kept of the edit: after a commit, after the
		// whole committed text (endC); after a cancel, where the composition
		// was (at), unless several cursors put its original back (below).
		rs := slices.Clone(e.rs)
		rs[e.sel.MainIndex()] = selection.Caret(endC)
		if cancel {
			rs[e.sel.MainIndex()] = selection.Caret(at)
		}
		if sel, err := keepFirst(e.sel, e.sel.MainIndex(), rs...); err == nil {
			e.sel, e.rs = sel, sel.Ranges()
		}
	}
	mainR := e.sel.Main()
	var puts []settlePut
	for i, sl := range slots {
		switch {
		case i == main && cancel && len(slots) > 1 && !sl.hit:
			puts = append(puts, settlePut{r: change.Replace{Start: at, End: at, Text: sl.orig.String()}, cur: i, keep: true})
		case i == main:
		case sl.hit: // another writer's text is where it was: a caret, nothing put back
			puts = append(puts, settlePut{r: change.Replace{Start: sl.e, End: sl.e}, cur: i})
		case cancel:
			puts = append(puts, settlePut{r: change.Replace{Start: sl.s, End: sl.e, Text: sl.orig.String()}, cur: i, keep: true})
		default:
			puts = append(puts, settlePut{r: change.Replace{Start: sl.s, End: sl.e, Text: final}, cur: i})
		}
	}
	// the order change.New applies them in: by start, then end, else as given
	slices.SortStableFunc(puts, func(a, b settlePut) int {
		if a.r.Start != b.r.Start {
			return a.r.Start - b.r.Start
		}
		return a.r.End - b.r.End
	})
	// A slot that overlaps the one before it (another writer's edit put two
	// cursors' text in one place) receives nothing: its cursor merges.
	kept := puts[:0]
	end := -1
	for _, p := range puts {
		if p.r.Start >= end {
			kept = append(kept, p)
			end = p.r.End
		}
	}
	puts = kept
	var edits []change.Replace
	for _, p := range puts {
		if p.r.Start != p.r.End || p.r.Text != "" {
			edits = append(edits, p.r)
		}
	}
	// Where every cursor is afterwards, exact when no other entry came
	// between (own.after); otherwise a caret after each replacement.
	after := func() (int, []selection.Range) {
		var rs []selection.Range
		mi, d := -1, 0
		shift := func(p int) int { // a place of the main cursor's, before text inserted at it
			n := p
			for _, q := range puts {
				if q.r.End < p || q.r.End == p && q.r.Start < q.r.End {
					n += len(q.r.Text) - (q.r.End - q.r.Start)
				}
			}
			return n
		}
		at := map[int]selection.Range{} // by slot: range i of the list is what cursor i became (keepFirst)
		for _, q := range puts {
			s := q.r.Start + d
			d += len(q.r.Text) - (q.r.End - q.r.Start)
			at[q.cur] = selection.Caret(s + len(q.r.Text))
			if q.keep {
				at[q.cur] = selection.Range{Anchor: s, Head: s + len(q.r.Text)}
			}
		}
		if _, ok := at[main]; !ok { // after a commit, mainR is the caret after the committed text (above)
			at[main] = selection.Range{Anchor: shift(mainR.Anchor), Head: shift(mainR.Head)}
		}
		for i := range slots {
			if r, ok := at[i]; ok {
				if i == main {
					mi = len(rs)
				}
				rs = append(rs, r)
			}
		}
		return mi, rs
	}
	e.slots = nil
	if len(edits) > 0 {
		e.commit(edits, buffer.GroupJoin, ownEdit{after: after, rebased: func(cs change.Set, sel selection.Set) selection.Set {
			// another writer's entry came between: every cursor a caret
			// after what it holds now, the main one's place carried as well
			rs := sel.Ranges()
			for i, r := range rs {
				at, _ := cs.MapPos(r.To(), rope.Right, change.Simple)
				rs[i] = selection.Caret(at)
			}
			if out, err := keepFirst(sel, sel.MainIndex(), rs...); err == nil {
				return out
			}
			return sel.Map(cs)
		}})
	} else if mi, rs := after(); len(rs) > 0 {
		e.setSel(mi, rs...)
	}
	e.slots = nil
	e.rs = e.sel.Ranges()
	e.gesture.idx = e.sel.MainIndex()
}

// endComposition forgets the marked range without the platform having
// closed it. The text stays as typed, at every cursor. It is the way out
// when the person moves (a click, losing focus, Escape, a command); the
// platform, told the truth at the next report, ends its own, and what it
// sends for it meanwhile lands nowhere (the gate). Without a composition it
// still ends the keystroke: what the platform typed last can no longer be
// marked or rewritten.
func (e *Editor) endComposition() {
	if e.markS == e.markE && e.markHit == "" {
		e.slots = nil
		return
	}
	if e.markS != e.markE {
		// As typed is as if committed as it is: the main caret after it,
		// decided here, not by the input method (a clause it selected in
		// its marked text does not outlive the composition).
		rs := slices.Clone(e.rs)
		rs[e.sel.MainIndex()] = selection.Caret(e.markE)
		if sel, err := keepFirst(e.sel, e.sel.MainIndex(), rs...); err == nil {
			e.sel, e.rs = sel, sel.Ranges()
		}
	}
	e.markS, e.markE = 0, 0
	e.unsuspend()
}

func (e *Editor) CaretGeom() (port.CaretGeom, bool) {
	if e.shaper == nil {
		return port.CaretGeom{}, false
	}
	e.sync()
	line, row, x := e.caretPos(e.sel.Main().Head)
	lm := e.lineMetrics(line)
	g := port.CaretGeom{
		X: e.viewXLine(line, x), Baseline: e.rowTop(line, row) + lm.baseOff,
		Ascent: lm.ascent, Descent: lm.descent,
	}
	vis := g.Baseline+g.Descent > 0 && g.Baseline-g.Ascent < e.viewH()
	return g, vis
}

// hostOr is the host of the latest event or frame: the text-input path
// carries none.
func (e *Editor) hostOr() port.Host {
	if e.host != nil {
		return e.host
	}
	return noHost{}
}

// noHost stands in before the first frame.
type noHost struct{}

func (noHost) Invalidate()            {}
func (noHost) InvalidateAt(time.Time) {}
func (noHost) WriteClipboard(string)  {}
func (noHost) RequestPaste()          {}
func (noHost) SetCursor(port.Cursor)  {}
func (noHost) RequestFocus()          {}
