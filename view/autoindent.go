package view

import (
	"slices"
	"sort"

	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/text/history"
	"github.com/somefunprojects/kaagaz/text/selection"
)

// Auto indentation (DECISIONS E5a, tf-autoindent).
//
// Enter types the line's indentation on the new line. When that line has
// nothing else on it, the indentation is the editor's, not the person's:
// it is an autoLine, and it is taken out again when no caret is on that
// line any more, so a lone tab never stays behind (VS Code's
// trimAutoWhitespace):
//
//   - begins: enter leaves a caret at the end of a line that holds only the
//     blanks enter typed (one per cursor);
//   - removed: no caret is on the line at the end of a command, an event or
//     at the start of a frame. The removal joins the undo group of the enter
//     that made the blanks while that group is still the newest one (enter
//     and arrow-away are one undo step); otherwise it is a step of its own.
//     Enter on such a line moves its blanks to the new line in its own edit;
//   - his: any edit that touches the line (typing, even typed and deleted
//     back; paste; another writer; a reload): the marker is dropped, nothing
//     removed.
//
// A save and focus do nothing to them: a save with the caret on such a line
// writes its blanks, and leaving it afterwards takes them out (the file is
// then modified). Markers ride every edit in advance (autoFollow) and are
// kept with each undo record, so an undo that brings such a line back
// brings its marker. Every pass is a merge of sorted lists: linear in
// markers, carets and edits.
type autoLine struct {
	at int    // the line's start
	ws string // the blanks (or prose list/quote prefix) enter typed
	// group is the undo group of the enter that made the blanks; 0 when
	// unknown (brought back by an undo): the removal is then its own step.
	group history.GroupID
	prose bool // true for an auto-inserted prose list/quote prefix
}

func (a autoLine) end() int { return a.at + len(a.ws) }

// autoFollow carries the markers over one entry: one whose edits touch a
// marker's line (from its start to its end, both included) drops it;
// otherwise it moves with the text. Both lists are ascending.
func (e *Editor) autoFollow(cs change.Set) {
	if len(e.auto) == 0 {
		return
	}
	eds := cs.Edits()
	out := e.auto[:0]
	i, delta := 0, 0
	for _, a := range e.auto {
		for i < len(eds) && eds[i].End < a.at { // wholly before the line
			delta += len(eds[i].Text) - (eds[i].End - eds[i].Start)
			i++
		}
		if i < len(eds) && eds[i].Start <= a.end() {
			continue // touches it
		}
		a.at += delta
		out = append(out, a)
	}
	clear(e.auto[len(out):])
	e.auto = out
}

// autoTouched drops (removes nothing) every marker whose line edits that
// changed nothing touch: the person typed there all the same.
func (e *Editor) autoTouched(cs change.Set) {
	if len(e.auto) == 0 {
		return
	}
	eds := cs.Edits()
	i := 0
	e.auto = slices.DeleteFunc(e.auto, func(a autoLine) bool {
		for i < len(eds) && eds[i].End < a.at {
			i++
		}
		return i < len(eds) && eds[i].Start <= a.end()
	})
}

// careted reports, for each marker, whether a selection head is on its
// line: one merge of the ascending markers with the heads.
func (e *Editor) careted() []bool {
	heads := make([]int, len(e.rs))
	for i, r := range e.rs {
		heads[i] = r.Head
	}
	if !slices.IsSorted(heads) { // a backward range can put a head before the one ahead of it
		slices.Sort(heads)
	}
	on := make([]bool, len(e.auto))
	j := 0
	for k, a := range e.auto {
		for j < len(heads) && heads[j] < a.at {
			j++
		}
		on[k] = j < len(heads) && heads[j] <= a.end()
	}
	return on
}

// autoHolds reports whether the text still holds a as recorded: the line
// starting at a.at is exactly a.ws.
func (e *Editor) autoHolds(a autoLine) bool {
	if a.at < 0 || a.end() > e.text.Len() {
		return false
	}
	p := e.pt(a.at)
	if p.Col != 0 || e.text.LineEnd(p.Line) != a.end() {
		return false
	}
	return e.text.Slice(a.at, a.end()).String() == a.ws
}

// autoMark makes a marker of every line an empty selection ends that holds
// only blanks, the caret at their end (after an enter: every caret is on a
// line it made). group is that enter's undo group.
func (e *Editor) autoMark(group history.GroupID) {
	e.autoMarkProse(group, nil)
}

// autoMarkProse is autoMark that also marks untouched auto-inserted Markdown
// prose prefixes (each matched by its exact post-edit caret offset in marks)
// so Backspace removes them in one press and leaving the line strips them
// cleanly (R87), without mis-marking other carets whose lines happen to have
// the same prefix text (e.g. an outdented empty list item).
func (e *Editor) autoMarkProse(group history.GroupID, marks map[int]string) {
	e.autoReloaded()
	for _, r := range e.rs {
		if !r.Empty() {
			continue
		}
		p := e.pt(r.Head)
		ls := r.Head - p.Col
		if p.Col == 0 || e.text.LineEnd(p.Line) != r.Head {
			continue
		}
		ws := e.text.Slice(ls, r.Head).String()
		if pre := marks[r.Head]; pre != "" && ws == pre {
			e.auto = append(e.auto, autoLine{at: ls, ws: ws, group: group, prose: true})
			continue
		}
		blank := true
		for k := 0; k < len(ws) && blank; k++ {
			blank = ws[k] == ' ' || ws[k] == '\t'
		}
		if blank {
			e.auto = append(e.auto, autoLine{at: ls, ws: ws, group: group})
		}
	}
	e.autoSort()
}

// autoSort keeps the markers ascending, one per line.
func (e *Editor) autoSort() {
	if !slices.IsSortedFunc(e.auto, func(a, b autoLine) int { return a.at - b.at }) {
		slices.SortStableFunc(e.auto, func(a, b autoLine) int { return a.at - b.at })
	}
	e.auto = slices.CompactFunc(e.auto, func(a, b autoLine) bool { return a.at == b.at })
}

// autoAt returns the marker whose line holds off.
func (e *Editor) autoAt(off int) (autoLine, bool) {
	k := sort.Search(len(e.auto), func(i int) bool { return e.auto[i].end() >= off })
	if k < len(e.auto) && e.auto[k].at <= off {
		return e.auto[k], true
	}
	return autoLine{}, false
}

// topGroup is the person's newest undo group of this file, 0 if none.
func (e *Editor) topGroup() history.GroupID {
	undo, _ := e.Doc.Hist.Groups(Human)
	if len(undo) == 0 {
		return 0
	}
	return undo[len(undo)-1].ID
}

// autoReloaded lets go of every marker (removes nothing) once the
// document was reloaded since they were made.
func (e *Editor) autoReloaded() {
	if n := e.Doc.reloads.Load(); n != e.autoReloads {
		e.autoReloads = n
		e.auto = e.auto[:0]
	}
}

// autoLeave takes out the blanks of every marker no caret is on: one edit
// of the person's, joined to the enter's group if that is still the newest
// (and so the open) group, else a step of its own. Nothing is done while a
// composition is open or inside a frame.
func (e *Editor) autoLeave() {
	e.autoReloaded()
	if len(e.auto) == 0 || e.inFrame || e.markS != e.markE {
		return
	}
	on := e.careted()
	var del []change.Replace
	join, top, topOK := true, history.GroupID(0), false
	keep := e.auto[:0]
	for k, a := range e.auto {
		switch {
		case on[k]:
			keep = append(keep, a)
		case e.autoHolds(a):
			// kept until the removal's own entry drops it (autoFollow), so
			// that the removal's undo record has it: undone, the blanks
			// come back as enter's, not as a stray tab
			keep = append(keep, a)
			del = append(del, change.Replace{Start: a.at, End: a.end()})
			if !topOK {
				top, topOK = e.topGroup(), true
			}
			join = join && a.group != 0 && a.group == top
		}
	}
	clear(e.auto[len(keep):])
	e.auto = keep
	if len(del) == 0 {
		return
	}
	group := buffer.GroupNew
	if join {
		group = buffer.GroupJoin
	}
	msg := e.msg
	e.commit(del, group, ownEdit{mapSel: func(cs change.Set, sel selection.Set) selection.Set { return sel.Map(cs) }})
	e.msg = msg // a refusal is not news to the person: the line keeps its blanks
	on = e.careted()
	k := 0
	e.auto = slices.DeleteFunc(e.auto, func(autoLine) bool { k++; return !on[k-1] })
}

// autoKeepCareted drops (removes nothing) every marker no caret is on and
// every one the text no longer holds: after an undo or redo, which set the
// selection as recorded, markers go only when a caret really leaves.
func (e *Editor) autoKeepCareted() {
	on := e.careted()
	k := 0
	e.auto = slices.DeleteFunc(e.auto, func(a autoLine) bool { k++; return !on[k-1] || !e.autoHolds(a) })
}

// autoSaved is an autoLine kept in an undo record, at the record's revision.
type autoSaved autoLine

func autoSave(as []autoLine) []autoSaved {
	if len(as) == 0 {
		return nil
	}
	out := make([]autoSaved, len(as))
	for i, a := range as {
		out[i] = autoSaved(a)
	}
	return out
}

// autoRestore installs the markers of an undo record, mapped through net
// (the record's revision to now), keeping those the text holds as recorded.
// Their enter's group is not the open one any more: a removal of them is
// a step of its own.
func (e *Editor) autoRestore(rec []autoSaved, net change.Set) {
	eds := net.Edits()
	i, delta := 0, 0
	for _, s := range rec {
		a := autoLine(s)
		if a.end() > net.LenBefore() {
			continue
		}
		for i < len(eds) && eds[i].End < a.at {
			delta += len(eds[i].Text) - (eds[i].End - eds[i].Start)
			i++
		}
		if i < len(eds) && eds[i].Start <= a.end() {
			continue
		}
		a.at += delta
		a.group = 0
		if e.autoHolds(a) {
			e.auto = append(e.auto, a)
		}
	}
	e.autoSort()
}
