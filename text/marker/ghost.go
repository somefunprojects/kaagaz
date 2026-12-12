package marker

import (
	"slices"
	"sort"

	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/text/rope"
)

// Step is one log entry as markers see it: its change, the revision it
// made (0 if it is not a log entry, which keeps no ghosts), and the text
// it is known to put back verbatim (an undo, a redo, a moved line).
type Step struct {
	Rev      uint64
	Changes  change.Set
	Restores []Restore
	Moves    bool // a move line: what it takes out it puts back elsewhere
}

// Restore says that the bytes [From, To) of the text before entry Entry,
// which that entry deleted, are, byte for byte, the bytes [At, At+To-From)
// of the text after the entry carrying the Restore, which inserted them.
// Entry 0 names the carrying entry itself (a moved line: deleted and put
// back by one change). The owner of the log checks a Restore before it
// keeps it (text/buffer: the bytes are compared).
type Restore struct {
	Entry    uint64
	From, To int
	At       int
}

// name is a deleted byte: the entry that deleted it and its offset in
// the text before that entry. Entry 0 is no name.
type name struct {
	entry uint64
	pos   int
}

// names are a byte's names, newest first: each time it was deleted and
// came back (an undo, a moved line) it got one more. An undo of any of
// those entries knows it by that entry's.
type names [4]name

// with returns ns with n first (the oldest goes past four).
func (ns names) with(n name) names {
	copy(ns[1:], ns[:3])
	ns[0] = n
	return ns
}

// A ghost remembers, for one end of a Collapse marker, the byte it sat on
// in text an entry deleted, by name: the deleting entry's, and, if the
// byte had come back by a restore before (an undo, a moved line), the
// name it had then, which an undo of that older entry still knows it by.
// A start sits on the byte after it, an end on the byte before it, and an
// end of an empty marker between two bytes, both deleted.
//
// A live ghost is one whose byte is back but out of order with the other
// end (a line moved past the line it ends on): at is where the byte is
// now, followed step by step. It takes the end back when the order is
// right again, and is a ghost again if its byte is deleted.
type ghost struct {
	names names
	kind  uint8
	live  bool
	at    int
	was   bool // the marker's Deleted just before the entry: what coming back restores
}

const (
	onAfter  uint8 = iota // a start: byte pos
	onBefore              // an end: byte pos-1
	between               // an empty marker: bytes pos-1 and pos
)

// maxGhosts bounds each end's ghosts (see push): more than a run of
// keystrokes deletes off one end before its undo (holding backspace through
// a 1 000-byte comment). A push copies the stack (they are shared by every
// snapshot), so the bound also bounds that cost. Ghosts live only as long
// as the marker, which lives no longer than the file's open log whose
// entries they name (closing the file drops them).
const maxGhosts = 1024

// ghosts are a marker's, per end, oldest first, and the name of the byte
// each end is on if it came back by a restore. Never changed once a Mark
// holds them: Through copies before it changes one.
type ghosts struct {
	start, end []ghost
	origin     [2]names
}

// in reports whether r, a Restore of the step st, brings back the byte
// named n of an end of kind.
func in(n name, kind uint8, r Restore, st Step) bool {
	e := r.Entry
	if e == 0 {
		e = st.Rev
	}
	if e == 0 || e != n.entry {
		return false
	}
	switch kind {
	case onAfter:
		return r.From <= n.pos && n.pos < r.To
	case onBefore:
		return r.From < n.pos && n.pos <= r.To
	}
	return r.From < n.pos && n.pos < r.To
}

// gone reports whether cs deletes the byte(s) an end at pos of kind sits on.
func gone(cs change.Set, pos int, kind uint8) bool {
	mode := [...]change.MapMode{onAfter: change.TrackAfter, onBefore: change.TrackBefore, between: change.TrackDel}[kind]
	_, ok := cs.MapPos(pos, rope.Left, mode)
	return !ok
}

// Through returns m moved through st, as Map moves it through st.Changes,
// with one more rule for Collapse markers (comments). An end whose byte
// st deletes keeps a ghost naming it (st.Rev, its offset); a later step
// that restores exactly that byte (a Restore naming the entry and covering
// the offset) puts the end back on it, in the restored text, and forgets
// the ghosts taken after that one (if it restores several, the oldest
// wins). Ends that would come back out of order wait, live, for the order
// to come right. A marker whose end comes back is as it was just before
// that entry (Deleted or not), all back when no ghost is left, and
// detached if the other end lost its byte in the same step. Where nothing restores the byte the end stays where Map puts
// it: a comment stays detached, and is never moved onto other text.
func (m Mark) Through(st Step) Mark {
	if m.OnDelete != Collapse {
		return m.Map(st.Changes)
	}
	cs := st.Changes
	var g ghosts
	if m.gh != nil {
		g = *m.gh
	}
	var add [2]bool
	torn := false // an empty marker whose following byte this step (a move, an undo) takes out
	if st.Rev != 0 && !cs.IsEmpty() {
		if m.Start == m.End {
			add[0] = gone(cs, m.Start, between)
			if !add[0] && (st.Moves || len(st.Restores) > 0) && gone(cs, m.Start, onAfter) {
				add[0], torn = true, true
			}
			add[1] = add[0]
		} else {
			add[0], add[1] = gone(cs, m.Start, onAfter), gone(cs, m.End, onBefore)
		}
	}
	ends, was := [2]int{m.Start, m.End}, m.Deleted
	m = m.Map(cs)
	if !add[0] && !add[1] && (m.gh == nil || len(st.Restores) == 0 && !m.live()) {
		return m
	}
	stacks := [2]*[]ghost{&g.start, &g.end}
	for e := range 2 {
		*stacks[e] = follow(*stacks[e], st)
		if add[e] {
			kind := [2]uint8{onAfter, onBefore}[e]
			switch {
			case torn:
				kind = onAfter // it sits before that byte, and goes where it goes
			case ends[0] == ends[1]:
				kind = between
			}
			*stacks[e] = push(*stacks[e], ghost{names: g.origin[e].with(name{st.Rev, ends[e]}), kind: kind, was: was})
			g.origin[e] = names{}
		}
	}
	var at, keep [2]int
	var back [2]bool
	var by [2]names
	piece := [2]int{-1, -1}
	for e := range 2 {
		at[e], keep[e], by[e], piece[e], back[e] = reviveFrom(*stacks[e], st)
	}
	// An end that comes back with a piece this step moves (its own
	// Restore) while the other end is not in that piece (a comment over
	// moved lines and lines that stay) would stretch or squeeze the range
	// over other text.
	self := func(e int) bool {
		return back[e] && (st.Restores[piece[e]].Entry == 0 || st.Restores[piece[e]].Entry == st.Rev)
	}
	split := (self(0) || self(1)) && (back[0] != back[1] || piece[0] != piece[1])
	if back[0] != back[1] { // the other end may be waiting, live, for this
		o := 0
		if back[0] {
			o = 1
		}
		if l := lastLive(*stacks[o]); l >= 0 && sound((*stacks[o])[:l]) {
			lv := (*stacks[o])[l]
			at[o], keep[o], by[o], back[o] = lv.at, l, lv.names, true
		}
	}
	pos := [2]int{m.Start, m.End}
	for e := range 2 {
		if back[e] {
			pos[e] = at[e]
		}
	}
	if split {
		// It stays on deleted text, detached; the move's undo, putting the
		// moved text back where it was, brings it back.
		back, m.Deleted = [2]bool{}, true
	}
	if (back[0] || back[1]) && pos[0] > pos[1] {
		// The ends came back apart (a line moved past the line one of them
		// is on): not the text it was on. Each end that came back waits,
		// live, where its byte is; the order may come right again.
		for e := range 2 {
			if k := keep[e]; back[e] && !(*stacks[e])[k].live {
				lv := (*stacks[e])[k]
				lv.live, lv.at = true, at[e]
				*stacks[e] = append((*stacks[e])[:k:k], lv)
			}
		}
		back = [2]bool{}
		m.Deleted = true
	}
	if back[0] || back[1] {
		// As it was just before the entry it came back from; detached if
		// the other end lost its byte in this very step (the range between
		// would not be its text). With no ghost left, it is all back.
		m.Start, m.End = pos[0], pos[1]
		del := false
		var from [2]uint64 // the entry each end comes back from
		for e := range 2 {
			if back[e] {
				from[e] = (*stacks[e])[keep[e]].names[0].entry
			}
		}
		for e := range 2 {
			if back[e] {
				del = del || (*stacks[e])[keep[e]].was
				*stacks[e] = (*stacks[e])[:keep[e]:keep[e]]
				g.origin[e] = by[e]
			} else if add[e] || missed(*stacks[e], st) || newer(*stacks[e], from[1-e]) {
				// its own byte went now, or this step put back that entry's
				// text without it, or it lost its byte after the other did
				del = true
			}
		}
		m.Deleted = del && len(g.start)+len(g.end) > 0 || lost(g.start) || lost(g.end)
	} else if torn {
		// A move or undo took the byte after it, and nothing brought it
		// along (an empty line's break, moved to be another line's at the
		// text's end): it is not where it was any more.
		m.Deleted = true
	}
	m = wake(m, &g)
	m.gh = nil
	if len(g.start)+len(g.end) > 0 || g.origin != [2]names{} {
		m.gh = &g
	}
	return m
}

// follow moves the live ghosts of stack through st: as positions that
// stay with their byte, or, if st deletes it, as a ghost of st that
// keeps the byte's older name (none outside the log). It returns stack
// itself if it has none.
func follow(stack []ghost, st Step) []ghost {
	if !slices.ContainsFunc(stack, func(g ghost) bool { return g.live }) {
		return stack
	}
	out := make([]ghost, 0, len(stack))
	for _, g := range stack {
		if g.live {
			if gone(st.Changes, g.at, g.kind) {
				if st.Rev == 0 {
					continue
				}
				g = ghost{names: g.names.with(name{st.Rev, g.at}), kind: g.kind, was: g.was}
			} else {
				b := rope.Left
				if g.kind == onAfter {
					b = rope.Right
				}
				g.at, _ = st.Changes.MapPos(g.at, b, change.Simple)
			}
		}
		out = append(out, g)
	}
	return out
}

// wake puts the ends back on their live ghosts' bytes when those are in
// order with each other or with the other end's own byte.
func wake(m Mark, g *ghosts) Mark {
	ls, le := lastLive(g.start), lastLive(g.end)
	if ls < 0 && le < 0 {
		return m
	}
	// An end that is not waking must be on its own byte, and one that is
	// must have nothing older still deleted under it.
	if ls < 0 && !sound(g.start) || ls >= 0 && !sound(g.start[:ls]) ||
		le < 0 && !sound(g.end) || le >= 0 && !sound(g.end[:le]) {
		return m
	}
	start, end := m.Start, m.End
	if ls >= 0 {
		start = g.start[ls].at
	}
	if le >= 0 {
		end = g.end[le].at
	}
	if start > end {
		return m
	}
	del := false
	if ls >= 0 {
		del = g.start[ls].was
		m.Start, g.origin[0], g.start = start, g.start[ls].names, g.start[:ls:ls]
	}
	if le >= 0 {
		del = del || g.end[le].was
		m.End, g.origin[1], g.end = end, g.end[le].names, g.end[:le:le]
	}
	m.Deleted = del && len(g.start)+len(g.end) > 0 || lost(g.start) || lost(g.end)
	return m
}

// sound reports whether stack has no ghost of deleted text: the end is on
// its own byte (or waiting, live, for it).
func sound(stack []ghost) bool {
	for _, g := range stack {
		if !g.live {
			return false
		}
	}
	return true
}

func lastLive(stack []ghost) int {
	for i := len(stack) - 1; i >= 0; i-- {
		if stack[i].live {
			return i
		}
	}
	return -1
}

// push returns stack with x on top, in a new array. Past maxGhosts the
// oldest give way to one that nothing brings back (no name), kept at the
// bottom: that end has lost what would take it back to its first byte, so
// any end it comes back to leaves the marker detached (lost).
func push(stack []ghost, x ghost) []ghost {
	out := append(append(make([]ghost, 0, len(stack)+1), stack...), x)
	if n := len(out) - maxGhosts; n > 0 {
		out = out[n:]
		out[0] = ghost{kind: out[0].kind}
	}
	return out
}

// revive finds the oldest ghost of stack that a Restore of st brings back
// (one undo may put back the text of several entries: the oldest is where
// the end first was), and returns where, how many ghosts stay below it,
// and the byte's names.
func revive(stack []ghost, st Step) (pos, keep int, by names, ok bool) {
	pos, keep, by, _, ok = reviveFrom(stack, st)
	return
}

// reviveFrom is revive, and which Restore of st brings it back.
func reviveFrom(stack []ghost, st Step) (pos, keep int, by names, piece int, ok bool) {
	for i, g := range stack {
		if g.live {
			continue
		}
		for _, n := range g.names {
			if n.entry == 0 {
				continue
			}
			if k := restoring(st, n, g.kind); k >= 0 {
				r := st.Restores[k]
				return r.At + n.pos - r.From, i, g.names, k, true
			}
		}
	}
	return 0, 0, names{}, -1, false
}

// restoring returns the index of the Restore of st that brings back the
// byte named n (an end of kind), or -1. Many restores (an undo of a
// replace-all) are sorted by entry and From (text/buffer sorts them) and
// searched; a few are scanned.
func restoring(st Step, n name, kind uint8) int {
	rs := st.Restores
	if len(rs) <= 16 {
		for k, r := range rs {
			if in(n, kind, r, st) {
				return k
			}
		}
		return -1
	}
	k := sort.Search(len(rs), func(i int) bool {
		e := rs[i].Entry
		if e == 0 {
			e = st.Rev
		}
		return e > n.entry || e == n.entry && rs[i].From > n.pos
	})
	for _, i := range [2]int{k - 1, k - 2} {
		if i >= 0 && in(n, kind, rs[i], st) {
			return i
		}
	}
	return -1
}

// lost reports whether stack has lost its oldest ghosts (push).
func lost(stack []ghost) bool {
	return len(stack) > 0 && !stack[0].live && stack[0].names[0].entry == 0
}

// newer reports whether stack has a ghost of an entry after entry e: the
// end lost its byte after the other end lost its own.
func newer(stack []ghost, e uint64) bool {
	for _, g := range stack {
		if !g.live && g.names[0].entry > e {
			return true
		}
	}
	return false
}

// missed reports whether stack has a ghost of an entry st puts text back
// for, that st did not bring back: its byte did not come back with the rest.
func missed(stack []ghost, st Step) bool {
	for _, g := range stack {
		if g.live {
			continue
		}
		for _, n := range g.names {
			if n.entry != 0 && restores(st, n.entry) {
				return true
			}
		}
	}
	return false
}

// restores reports whether st puts back text entry e deleted.
func restores(st Step, e uint64) bool {
	rs := st.Restores
	if len(rs) <= 16 {
		for _, r := range rs {
			if r.Entry == e || r.Entry == 0 && st.Rev == e {
				return true
			}
		}
		return false
	}
	k := sort.Search(len(rs), func(i int) bool {
		x := rs[i].Entry
		if x == 0 {
			x = st.Rev
		}
		return x >= e
	})
	return k < len(rs) && (rs[k].Entry == e || rs[k].Entry == 0 && st.Rev == e)
}

// live reports whether m has a live ghost: an end waiting on a byte that
// is in the text, which every step may move.
func (m Mark) live() bool {
	return m.gh != nil && (lastLive(m.gh.start) >= 0 || lastLive(m.gh.end) >= 0)
}

// Plain returns m without its ghosts: the marker as its owner sees it
// (Snapshot.Marker). Ghosts live on in the stamps, where Through keeps
// moving them.
func (m Mark) Plain() Mark {
	m.gh = nil
	return m
}
