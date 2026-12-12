package view

import (
	"fmt"
	"slices"
	"strings"

	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/text/marker"
	"github.com/somefunprojects/kaagaz/text/rope"
	"github.com/somefunprojects/kaagaz/text/selection"
)

// The position model.
//
// Every place in the text that the editor remembers between two calls is in
// positions: offsets that are all valid at one revision, positions.rev, of
// which positions.snap is the snapshot. Nothing else in the editor holds an
// offset across a call that can change the text. The scroll anchor is, in
// addition, a marker in the buffer (see scroll.go); its offset here is read
// from the snapshot, never kept from an older one.
//
// advance is the one function that moves positions to a later revision. It
// walks the log entry by entry (a composed change would move positions
// inside rewritten text differently) and maps each kind of position by its
// own rule, which depends on whose entry it is:
//
//	                    someone else's entry         the editor's own entry
//	selections          selection.Set.Map: carets    the selection the command
//	                    stay before inserted text,   asked for (ownEdit)
//	                    ranges never grow
//	IME marked range    never grows; touched: the    grows with what the input
//	                    composition is cancelled     method typed into it; any
//	                    at the next sync             other own edit ends it
//	drag origin         as a position, left bias     the same
//	scroll anchor       the marker moves in the buffer (right bias); without a
//	                    marker the offset is mapped here with right bias
//
// The platform's input method hands in offsets of its own (runes of the
// text it believes). They are not positions: the window's gate reads them
// against its picture of that text and reaches the editor only through
// what the editor holds (imegate.go).
//
// Entry points (events, commands, frames, the text-input methods) call sync,
// which is advance to the head, before they look at anything. A command that
// edits calls commit, which submits its transaction based on positions.rev
// and then advances through whatever the log now holds: usually its own
// entry alone, but equally an agent's entries that landed in between and
// the editor's entry rebased over them.
type positions struct {
	rev  buffer.Rev
	snap *buffer.Snapshot
	text rope.Rope
	vis  [][2]int // a row's blanks drawn visibly (tabs.go), reused each row

	sel selection.Set
	rs  []selection.Range // sel.Ranges(), cached; set wherever sel is
	// The one marked range: the input method's composition [markS, markE);
	// equal: none. It is at the main cursor. While it exists every other
	// range of sel is suspended: it holds the text the keystroke that began
	// the composition typed there, and nothing is typed into it until the
	// composition ends (ime.go).
	markS int
	markE int
	// markHit, when set, says why another writer's edit touched the
	// composition: it is cancelled at the next sync, and markLeft is what
	// is left of its own text meanwhile (ime.go, foreignHit).
	markHit  string
	markLeft [][2]int
	// markID names the composition (imeComps): the gate holds the platform's
	// composition to be the editor's only while it is this one. Zero: none.
	markID uint64
	// slots is every cursor's slot, by its index in sel: what the
	// platform's last plain keystroke typed there, and, while a composition
	// is open, what each cursor holds; slotMain is the main one's (ime.go,
	// "What every cursor receives"). Empty: none known.
	slots    []imeSlot
	slotMain int
	// big are clusters of thousands of bytes in long lines whose ends were
	// found (lines.go, lineText.known), so that a caret next to one does
	// not segment it again for every question (bigFollow).
	big  []knownCluster
	drag selection.Range // where the selection gesture in progress began
	// gesture is the selection gesture in progress. The range it extends is
	// the main range of sel, and gesture.idx is its index there: advance and
	// setSel keep it equal to sel.MainIndex(), so a merge of ranges by
	// anyone's edit renumbers it with the selection.
	gesture dragState
	// btnAt are the places the comment button's gestures keep
	// (commentbutton.go), moved with the text by btnFollowEdits.
	btnAt btnPlaces
	// up lists the offsets of selection heads that are shown at the end of
	// a soft-wrapped row and not, as the same offset otherwise is, at the
	// start of the next. It holds for revision upRev and until the next
	// change of the selection (wrap.go).
	up    []int
	upRev buffer.Rev
	// anchorOff is the offset of the first visible line's start: the scroll
	// anchor marker's position in snap, or, when the marker could not be
	// placed, a plain offset mapped like the others.
	anchorOff int
	// win is the lines a windowed editor shows of snap, and its row blocks
	// (window.go): asked for anew by advance at every revision (syncWindow).
	win   Window
	winOK bool
	// winMoved says why keepShown moved a selection end onto a shown line
	// ("" for not); the List that hosts the editor says it and clears it.
	winMoved string
	// goals is the sticky x of each range for vertical moves: one entry
	// per index of rs, so it is of this selection and no other. It holds
	// while goalsOK; advance drops it with every entry that changes the
	// text, and whatever sets the selection another way drops it too
	// (a vertical move takes it again from the carets).
	goals   []float64
	goalsOK bool
	// auto is the lines whose blanks enter typed and nobody has touched
	// since, ascending (autoindent.go): taken out when the caret leaves.
	auto []autoLine
}

// ownEdit tells advance which entry is the editor's own and what the
// selection is to be after it.
type ownEdit struct {
	rev  buffer.Rev // the entry's revision
	base buffer.Rev // the revision the edit was computed on
	// after returns the selection, in the coordinates of rev, when the entry
	// directly follows base: the command's arithmetic on its own edits is
	// then exact.
	after func() (main int, rs []selection.Range)
	// rebased maps the selection (already carried to rev-1) through the
	// entry as the buffer applied it, for when other entries came between
	// base and rev and the arithmetic no longer holds. nil: a caret after
	// each replacement the entry made.
	rebased func(cs change.Set, sel selection.Set) selection.Set
	// mapSel, when set, replaces both: it maps the selection (carried to
	// rev-1) through the entry as the buffer applied it, rebased or not.
	mapSel func(cs change.Set, sel selection.Set) selection.Set
	// ime: the edit is the input method's own, typed into its composition.
	ime bool
	// restores: text the edit takes out and puts back (a moved line), for
	// the markers on it (buffer.Tx.Restores).
	restores []marker.Restore
	// moves: a move line, which may take the break at a window's edge out
	// and put it back (the bytes past the window stay as they are).
	moves bool
}

// caretsAfterRanges is the default rule for an own edit that was rebased:
// a caret after each replacement the entry made, as the buffer applied it.
// The caret follows the text: where two writers inserted at one point, the
// buffer decides the order, and the caret must be after what the human
// typed, wherever that is. An entry that replaced nothing leaves every
// range a caret at its end.
func caretsAfterRanges(cs change.Set, sel selection.Set) selection.Set {
	if eds := cs.Edits(); len(eds) > 0 {
		rs := caretsAfter(eds)
		if out, err := keepFirst(sel, min(sel.MainIndex(), len(rs)-1), rs...); err == nil {
			return out
		}
	}
	rs := sel.Ranges()
	for i, r := range rs {
		rs[i] = selection.Caret(r.To())
	}
	out, _ := keepFirst(sel, sel.MainIndex(), rs...)
	return out
}

// sync brings the editor to the buffer's head. A frame does it once, at its
// start, and nothing does it again until the frame has ended: what a frame
// paints is one revision.
func (e *Editor) sync() {
	if e.inFrame {
		return
	}
	e.advance(e.Src.Snapshot().Item(0).Buffer, nil)
	if why := e.markHit; why != "" {
		// markHit stays set until the composition is closed: the cancel's
		// own entry carries the place it was (advance), even emptied
		e.cancelComposition("input method: composition cancelled: " + why)
	}
}

// advance moves every position to snapshot s (see positions).
func (e *Editor) advance(s *buffer.Snapshot, own *ownEdit) {
	if s == e.snap || s.Rev() < e.rev || (e.inFrame && s.Rev() != e.rev) {
		// nothing new; a snapshot older than what we have (positions never
		// go back); or a later revision in the middle of a frame
		return
	}
	var oldY Units
	pix := e.pixelMode && e.snap != nil && e.lineH > 0 && s.Rev() != e.rev
	if pix {
		oldY = e.scrollYU()
	}
	steps := int(s.Rev() - e.rev)
	foreign, ours := false, false
	ownSteps, ownDelta := 0, 0
	hadMark := e.markS != e.markE
	var todo []longPatch
	if steps > 1 && e.snap != nil {
		// Several entries: each is in the coordinates of a text the editor
		// does not hold, so the line caches and the row tree follow the
		// composed change, which is in the coordinates of the text it has.
		if all, err := s.ChangesSince(e.rev); err == nil {
			todo = e.patchLines(all)
			e.spliceTree(all, s.Text())
		} else {
			e.dropAllLines()
			e.resetTree(s.Text())
		}
	}
	// ownAt: in an advance of several entries, the text the reader's own
	// entry put in, carried through the entries after it (ownInWindow)
	var ownAt [][2]int
	for en := range s.Entries(e.rev) {
		cs := en.Changes
		if steps > 1 && e.Window != nil {
			for i, r := range ownAt {
				a, _ := cs.MapPos(r[0], rope.Right, change.Simple)
				b, _ := cs.MapPos(r[1], rope.Left, change.Simple)
				ownAt[i] = [2]int{a, max(a, b)}
			}
			if own != nil && en.Rev == own.rev {
				eds := cs.Edits()
				for i, c := range caretsAfter(eds) {
					ownAt = append(ownAt, [2]int{c.Head - len(eds[i].Text), c.Head})
				}
			}
		}
		if steps == 1 {
			todo = e.patchLines(cs)
			if e.snap != nil {
				e.spliceTree(cs, s.Text())
			}
		}
		if own != nil && en.Rev == own.rev {
			ours = true
			ownSteps++
			if steps == 1 && e.Window != nil {
				ownDelta = e.lineDelta(cs)
			}
			switch {
			case own.mapSel != nil:
				e.sel = own.mapSel(cs, e.sel)
			case en.Rev == own.base+1:
				main, rs := own.after()
				if sel, err := keepFirst(e.sel, main, rs...); err == nil {
					e.sel = sel
				}
			case own.rebased != nil:
				e.sel = own.rebased(cs, e.sel)
			default:
				e.sel = caretsAfterRanges(cs, e.sel)
			}
			if e.markS != e.markE || e.markHit != "" {
				if own.ime || e.markHit != "" {
					e.markS, e.markE, _ = cs.MapRange(e.markS, e.markE, rope.Left, rope.Right)
				} else {
					e.markS, e.markE = 0, 0
				}
			}
			e.slotsFollow(cs)
		} else {
			foreign = true
			e.sel = e.sel.Map(cs)
			// The composition is carried through every entry while it is
			// open or its cancel is pending (markHit): an entry after the one
			// that emptied it still marks the cursors it touches, and moves
			// the place it was.
			composing := e.markS != e.markE || e.markHit != ""
			if composing {
				// Another writer's edit that touches the composition cancels
				// it (at the next sync); one elsewhere leaves it be: the
				// platform is not told of it while it composes (imegate.go).
				e.foreignHit(cs)
			}
			e.slotsFollow(cs)
			if composing {
				var gone bool
				if e.markS, e.markE, gone = cs.MapRange(e.markS, e.markE, rope.Right, rope.Left); gone || e.markS >= e.markE {
					e.markE = e.markS // the text being composed was replaced: the composition is over
				}
			}
		}
		e.bigFollow(cs)
		e.drag.Anchor, _ = cs.MapPos(e.drag.Anchor, rope.Left, change.Simple)
		e.drag.Head, _ = cs.MapPos(e.drag.Head, rope.Left, change.Simple)
		e.btnFollowEdits(cs)
		e.autoFollow(cs)
		e.anchorOff, _ = cs.MapPos(e.anchorOff, rope.Right, change.Simple)
		e.lastActor = en.Actor
	}
	if e.snap == nil {
		e.resetTree(s.Text())
	}
	e.rev, e.snap, e.text = s.Rev(), s, s.Text()
	e.syncWindow(ownSteps == 1 && steps == 1, ownDelta)
	if steps > 1 && len(ownAt) > 0 {
		e.ownInWindow(ownAt)
	}
	e.applyLong(todo)
	if hadMark && e.markS == e.markE && e.markHit == "" && !(own != nil && own.ime) {
		// The composition ended under the suspended cursors (its text was
		// replaced by someone, or the editor edited by another road): what
		// they hold stays as typed, and they are carets again.
		e.unsuspend()
	}
	if foreign || ours {
		e.goalsOK = false
		e.snapSelection(ours && !foreign)
	}
	if foreign && e.proseOn() && e.focused && !e.embedded && e.caretPin.ok {
		e.caretPin.armed = true
	}
	e.rs = e.sel.Ranges()
	e.gesture.idx = e.sel.MainIndex()
	if e.anchor.ok {
		if mk, ok := s.Marker(e.anchor.id); ok {
			e.anchorOff = mk.Start
		} else {
			e.anchor.ok = false // removed with its text, or not in this snapshot yet
		}
	}
	e.anchorOff = min(e.anchorOff, e.text.Len())
	if pix {
		e.setScrollU(oldY)
	}
}

// commit submits edits (in the coordinates of positions.rev) as one human
// transaction and advances through it. It reports whether the text is now
// as the edits wanted.
func (e *Editor) commit(edits []change.Replace, group buffer.GroupHint, own ownEdit) bool {
	if e.snap.ReadOnly() {
		e.msg = "not edited"
		return false
	}
	cs, err := change.New(e.text.Len(), edits...)
	if err != nil {
		e.msg = "edit refused: " + err.Error()
		return false
	}
	if e.Locked != "" {
		e.msg = e.Locked
		return false
	}
	if n := cs.LenAfter(); e.MaxLen > 0 && n > e.MaxLen && n > e.text.Len() {
		e.msg = fmt.Sprintf("Input too long (%d bytes over %d limit)", n-e.MaxLen, e.MaxLen)
		if e.TooLong != nil {
			e.TooLong(n - e.MaxLen)
		}
		return false
	}
	if e.refused != nil && e.refused() { // the words meant for a refused comment's box
		e.msg = "Click a code line first"
		return false
	}
	if e.Window != nil && !e.unshowing && !e.replacing.shown && !e.inWindow(cs.Edits(), own.moves) {
		e.msg = "Cannot edit lines outside this excerpt"
		return false
	}
	if e.session > 0 { // an edit session is one undo group
		group = buffer.GroupJoin
		if e.sessionEdits == 0 {
			group = buffer.GroupNew
		}
	}
	before := e.selRec()
	own.base = e.rev
	e.inOwn.Store(true)
	res, err := e.Doc.Buf.Apply(buffer.Tx{Actor: Human, Base: e.rev, Changes: cs, Group: group, Restores: own.restores, Moves: own.moves, HeadOnly: e.replacing.headOnly})
	// R39: the person's edit wins a race. Where it meets a change committed
	// since e.rev (a merge of a change on disk, between sync and here), the
	// buffer's rebase reports a conflict; the edit is then carried over that
	// change (change.Set.Map: both keep their text) and made at the head,
	// as if typed a moment later. Never dropped for a race.
	for try := 0; err == nil && len(res.Conflicts) > 0 && !e.replacing.on && try < 8; try++ { // a replace is found again instead (Replace)
		head := e.Doc.Buf.Snapshot()
		since, serr := head.ChangesSince(e.rev)
		if serr != nil {
			break
		}
		res, err = e.Doc.Buf.Apply(buffer.Tx{Actor: Human, Base: head.Rev(), Changes: cs.Map(since, false), Group: group})
	}
	e.inOwn.Store(false)
	head := e.Doc.Buf.Snapshot()
	switch {
	case err != nil:
		e.msg = "edit refused: " + err.Error()
	case len(res.Conflicts) > 0 || res.Stale: // Stale: HeadOnly, and the head moved on
		e.msg = "Edit conflicted with a concurrent change — try again"
		e.replacing.met = true
	case res.Applied.IsEmpty():
		// The edit changes nothing (typing a letter over the same letter):
		// there is no entry, but the selection still goes where it would.
		moved := head.Rev() != e.rev
		e.autoTouched(cs) // typed over with the same text: still typed (autoindent.go)
		e.advance(head, nil)
		e.setUp()
		empty, eerr := change.New(e.text.Len())
		switch {
		case own.mapSel != nil:
			if eerr == nil {
				e.sel = own.mapSel(empty, e.sel)
			}
		case !moved:
			main, rs := own.after()
			if sel, err := keepFirst(e.sel, main, rs...); err == nil {
				e.sel = sel
			}
		case eerr == nil:
			rule := own.rebased
			if rule == nil {
				rule = caretsAfterRanges
			}
			e.sel = rule(empty, e.sel)
		}
		e.snapSelection(true)
		return true
	default:
		own.rev = res.Rev
		e.remember(res.Rev, before)
		e.sessionEdits++
		e.advance(head, &own)
		return true
	}
	e.advance(head, nil)
	return false
}

// ---------------------------------------------------------------- line caches

// patchLines keeps the per-line caches in step with one change (in the
// coordinates of the current text, before it is applied): the text of lines
// the change rewrites is forgotten and lines after a change in the number
// of lines are renumbered, so nothing else is read from the rope again. For
// the piece-wise layout of a very long line it returns the edits to follow
// once the editor's text has moved on: all the edits of the change to that
// line, however many cursors made them.
func (e *Editor) patchLines(cs change.Set) (todo []longPatch) {
	if len(e.lines) == 0 && len(e.long) == 0 {
		return nil
	}
	eds := cs.Edits()
	pts := editPoints(e.text, eds)
	var at map[*longLayout]int           // index into todo
	for i := len(eds) - 1; i >= 0; i-- { // from the end: earlier line numbers stay valid
		ed := eds[i]
		p0 := pts[i][0]
		l0, l1 := p0.Line, pts[i][1].Line
		delta := strings.Count(ed.Text, "\n") - (l1 - l0)
		if delta == 0 && l0 == l1 {
			delete(e.lines, l0)
			if l := e.long[l0]; l != nil {
				k, ok := at[l]
				if !ok {
					if at == nil {
						at = map[*longLayout]int{}
					}
					k = len(todo)
					at[l] = k
					todo = append(todo, longPatch{l: l})
				}
				if todo[k].drop = todo[k].drop || len(todo[k].eds) >= longFollow; todo[k].drop {
					todo[k].eds = nil
				} else {
					todo[k].eds = append(todo[k].eds, longEdit{p0.Col, ed.End - ed.Start, len(ed.Text), e.textStatsWith(todo[k].l.t, ed.Start, ed.End)})
				}
			}
			continue
		}
		e.lines = renumber(e.lines, l0, l1, delta)
		e.long = renumber(e.long, l0, l1, delta)
	}
	for _, p := range todo {
		slices.Reverse(p.eds) // ascending
	}
	return todo
}

// renumber drops the entries of lines l0..l1 and moves those after by delta.
func renumber[V any](m map[int]V, l0, l1, delta int) map[int]V {
	if len(m) == 0 {
		return m
	}
	out := make(map[int]V, len(m))
	for k, v := range m {
		switch {
		case k < l0:
			out[k] = v
		case k > l1:
			out[k+delta] = v
		}
	}
	return out
}

// applyLong follows the edits patchLines collected, on the new text. A
// layout whose line was renumbered away, or is no longer long, is dropped.
func (e *Editor) applyLong(todo []longPatch) {
	for _, p := range todo {
		for line, l := range e.long {
			if l != p.l {
				continue
			}
			ok := e.shaper != nil && line < e.text.LineCount()
			if ok {
				ls := e.text.LineStart(line)
				n := e.text.LineEnd(line) - ls
				// thousands of edits on the line (a replace all): laying it
				// out again reads it once; following each edit reads ~5 KB
				// around each, with a seek
				ok = n > longLineBytes && !p.drop && e.spliceLong(l, ls, n, p.eds)
			}
			if !ok {
				delete(e.long, line)
			}
			break
		}
	}
}

func (e *Editor) dropAllLines() {
	clear(e.lines)
	clear(e.long)
}
