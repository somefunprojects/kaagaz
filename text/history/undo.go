package history

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
	"sync/atomic"
	"unicode"
	"unicode/utf8"

	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/text/internal/grapheme"
	"github.com/somefunprojects/kaagaz/text/marker"
	"github.com/somefunprojects/kaagaz/text/rope"
)

// pending is a conflict found while carrying an inverse over the log:
// hunk, a replacement of the inverse, and [lo, hi], the region it shares
// with the entries after base, both in the coordinates of revision base.
type pending struct {
	base   buffer.Rev
	hunk   change.Replace
	lo, hi int
}

// Undo undoes actor's latest group on its undo stack. If any part of it
// conflicts, nothing is undone and the conflicts are reported; the group
// stays on the stack, and Undo stops at it until the conflict is gone (for
// example, the other actor's text is removed) rather than skip past it.
// It returns ErrNothing if the actor's undo stack is empty.
func (h *History) Undo(actor buffer.ActorID) (buffer.Result, error) {
	return h.top(actor, func(st *stacks) []*group { return st.undo })
}

// Redo reverts actor's latest undo that is not redone yet. A new edit by
// the actor clears its redo stack, as usual.
func (h *History) Redo(actor buffer.ActorID) (buffer.Result, error) {
	return h.top(actor, func(st *stacks) []*group { return st.redo })
}

// A group whose undo changes nothing (a turn that deleted text and wrote it
// back) leaves the stack, and Undo goes on to the next one, so it always
// either changes the text, reports conflicts, or returns ErrNothing.
func (h *History) top(actor buffer.ActorID, stack func(*stacks) []*group) (buffer.Result, error) {
	if h.b.Delivering() {
		return buffer.Result{Rev: h.b.Snapshot().Rev()}, ErrInSubscriber
	}
	h.opMu.Lock()
	defer h.opMu.Unlock()
	for {
		h.mu.Lock()
		if h.closed {
			h.mu.Unlock()
			return buffer.Result{Rev: h.b.Snapshot().Rev()}, ErrClosed
		}
		gs := stack(h.stacksOf(actor))
		if len(gs) == 0 {
			h.mu.Unlock()
			return buffer.Result{Rev: h.b.Snapshot().Rev()}, ErrNothing
		}
		g := gs[len(gs)-1]
		h.mu.Unlock()
		res, err := h.revert(g)
		if err != nil || !res.Applied.IsEmpty() || len(res.Conflicts) > 0 {
			return res, err
		}
	}
}

// UndoGroup undoes group id, wherever it is on its actor's undo stack.
func (h *History) UndoGroup(id GroupID) (buffer.Result, error) {
	if h.b.Delivering() {
		return buffer.Result{Rev: h.b.Snapshot().Rev()}, ErrInSubscriber
	}
	h.opMu.Lock()
	defer h.opMu.Unlock()
	h.mu.Lock()
	g, err := h.undoable(id)
	h.mu.Unlock()
	if err != nil {
		return buffer.Result{Rev: h.b.Snapshot().Rev()}, err
	}
	return h.revert(g)
}

// UndoTurn undoes the group of turn t: everything the agent did in it.
func (h *History) UndoTurn(t buffer.TurnID) (buffer.Result, error) {
	h.mu.Lock()
	g := h.turns[t]
	h.mu.Unlock()
	if g == nil {
		return buffer.Result{Rev: h.b.Snapshot().Rev()}, fmt.Errorf("%w: turn %d has no edits to undo", ErrNothing, t)
	}
	return h.UndoGroup(g.ID)
}

// PreviewTop reports which group Undo(actor, …) (redo false) or
// Redo(actor, …) (redo true) would revert next, and what it would do now,
// without doing it. Like Undo and Redo, it passes over groups whose revert
// would change nothing (Undo retires them on the way), so the group
// returned is the one whose revert changes the text or reports conflicts.
// It returns ErrNothing if no such group is on that stack. The answer is
// of the moment: an edit, undo or redo after it may change it, so a caller
// that acts on it should check the result of Undo or Redo too (a conflict
// found then still changes nothing). Like
// Undo, it returns ErrInSubscriber when called from a buffer subscriber.
func (h *History) PreviewTop(actor buffer.ActorID, redo bool) (GroupID, Preview, error) {
	if h.b.Delivering() {
		return 0, Preview{}, ErrInSubscriber
	}
	h.mu.Lock()
	if h.closed {
		h.mu.Unlock()
		return 0, Preview{}, ErrClosed
	}
	st := h.stacksOf(actor)
	gs := slices.Clone(st.undo)
	if redo {
		gs = slices.Clone(st.redo)
	}
	h.mu.Unlock()
	for i := len(gs) - 1; i >= 0; i-- {
		w := h.inverse(gs[i])
		p := Preview{Base: w.rev, Changes: w.inv, Conflicts: report(w.entries, w.pend, w.snap)}
		if len(p.Conflicts) > 0 || changesText(w.snap, w.rev, w.inv) {
			return gs[i].ID, p, nil
		}
	}
	return 0, Preview{}, ErrNothing
}

// changesText reports whether applying cs to the text at rev changes it:
// a replacement that rewrites text with itself does not.
func changesText(snap *buffer.Snapshot, rev buffer.Rev, cs change.Set) bool {
	if cs.IsEmpty() {
		return false
	}
	at, err := snap.At(rev)
	if err != nil {
		return true
	}
	t := at.Text()
	for _, r := range cs.Edits() {
		if r.Text != textOf(t, r.Start, r.End) {
			return true
		}
	}
	return false
}

func (h *History) undoable(id GroupID) (*group, error) {
	if h.closed {
		return nil, ErrClosed
	}
	g := h.groups[id]
	if g == nil || g.Kind == KindUndo {
		return nil, fmt.Errorf("%w: group %d", ErrNothing, id)
	}
	return g, nil
}

// revert submits g's inverse, or reports its conflicts and submits
// nothing. Called with h.opMu held.
//
// The inverse carries where it puts back, byte for byte, text the group's
// entries deleted (buffer.Tx.Restores), so the comments on that text come
// back with it. Those positions hold only at the revision the inverse was
// computed for: while the claims are there the Tx is HeadOnly, and an
// edit that slips in first means computing it again (a few times, then
// without the claims; the comments then stay detached).
func (h *History) revert(g *group) (buffer.Result, error) {
	for attempt := 0; ; attempt++ {
		w := h.inverse(g)
		if conflicts := report(w.entries, w.pend, w.snap); len(conflicts) > 0 {
			return buffer.Result{Rev: w.snap.Rev(), Conflicts: conflicts}, nil
		}
		n := &note{h: h, g: g}
		h.mu.Lock()
		n.live = true
		h.mu.Unlock()
		tx := buffer.Tx{
			Actor: g.Actor, Base: w.rev, Changes: w.inv,
			Group: buffer.GroupNew, Note: n,
		}
		if attempt < 3 && len(w.spans) > 0 {
			tx.Restores, tx.HeadOnly = w.restores(), true
		}
		res, err := h.b.Apply(tx)
		if err != nil {
			return res, err
		}
		if res.Stale {
			h.waitFor(res.Rev) // the inverse is computed at the history's revision
			continue
		}
		if !res.Applied.IsEmpty() {
			h.waitFor(res.Rev) // so the next call sees this undo recorded
		}
		if len(res.Conflicts) == 0 {
			// All of it is undone, or there was nothing left to undo (a turn
			// whose net effect is nothing, or parts already undone): either way
			// the group is done with.
			h.mu.Lock()
			h.retire(g)
			h.mu.Unlock()
		}
		return res, nil
	}
}

// work is an inverse computed for a group.
type work struct {
	snap    *buffer.Snapshot
	rev     buffer.Rev   // the revision inv applies to
	entries []buffer.Rev // the group's entries
	inv     change.Set   // what is left to undo, without conflicting parts
	pend    []pending
	spans   []restored // where inv puts back text the group deleted
	copies  []restored // text the group's entries put back, now (see copiesOf)
}

// restored is text an entry of a group deleted, [from, to) in the text
// before entry x, that the group's inverse puts back verbatim at at, in
// the text the inverse produces.
type restored struct {
	x        buffer.Rev
	from, to int
	at       int
}

func (w work) restores() []marker.Restore {
	out := make([]marker.Restore, len(w.spans))
	for i, s := range w.spans {
		out[i] = marker.Restore{Entry: uint64(s.x), From: s.from, To: s.to, At: s.at}
	}
	// Text the group put back itself (a moved line, an undo's restored
	// text) that the inverse takes out where it is and puts back where it
	// was: the inverse moves it (Entry 0, its own entry).
	if len(w.copies) == 0 {
		return out
	}
	iedits := w.inv.Edits()
	byX := map[buffer.Rev][]restored{} // spans per entry, by from: binary search
	for _, s := range w.spans {
		byX[s.x] = append(byX[s.x], s)
	}
	for _, ss := range byX {
		slices.SortFunc(ss, func(a, b restored) int { return cmp.Compare(a.from, b.from) })
	}
	for _, c := range w.copies {
		n := c.to - c.from
		i, _ := slices.BinarySearchFunc(iedits, c.at, func(r change.Replace, at int) int { return cmp.Compare(r.End, at+n) })
		if i == len(iedits) || iedits[i].Start > c.at {
			continue // not taken out by the inverse
		}
		ss := byX[c.x]
		k, _ := slices.BinarySearchFunc(ss, c.from, func(s restored, from int) int { return cmp.Compare(s.from, from+1) })
		if k > 0 && ss[k-1].from <= c.from && c.to <= ss[k-1].to {
			s := ss[k-1]
			out = append(out, marker.Restore{From: c.at, To: c.at + n, At: s.at + c.from - s.from})
		}
	}
	return out
}

// copiesOf returns the text e put back (its Restores: bytes another entry,
// or e itself, deleted), where it is in the text after e.
func copiesOf(e buffer.Entry) []restored {
	out := make([]restored, len(e.Restores))
	for i, r := range e.Restores {
		out[i] = restored{x: buffer.Rev(r.Entry), from: r.From, to: r.To, at: r.At}
	}
	return out
}

// deletedBy returns where inv, a change from the text before e to the
// text the inverse produces, keeps the text e deleted: the pieces of each
// replacement's deleted bytes that no replacement of inv deletes, split
// where inv inserts text between them.
func deletedBy(e buffer.Entry, inv change.Set) []restored {
	var out []restored
	ix := indexEdits(inv)
	for _, d := range e.Changes.Edits() {
		if d.End > d.Start {
			out = ix.survive(out, restored{x: e.Rev, from: d.Start, to: d.End, at: d.Start})
		}
	}
	return out
}

// editIndex is a change's replacements with the growth before each, so a
// span finds the replacements it meets by binary search: an undo of a
// replace-all has hundreds of thousands of them.
type editIndex struct {
	edits []change.Replace
	delta []int // net growth of edits[:i]
}

func indexEdits(cs change.Set) editIndex {
	ix := editIndex{edits: cs.Edits()}
	ix.delta = make([]int, len(ix.edits)+1)
	for i, r := range ix.edits {
		ix.delta[i+1] = ix.delta[i] + len(r.Text) - (r.End - r.Start)
	}
	return ix
}

// first is the index of the first replacement that ends at or after a.
func (ix editIndex) first(a int) int {
	i, _ := slices.BinarySearchFunc(ix.edits, a, func(r change.Replace, a int) int { return cmp.Compare(r.End, a) })
	return i
}

// after is where byte a (one no replacement deletes) is after the change.
func (ix editIndex) after(a int) int {
	i := ix.first(a)
	for i < len(ix.edits) && ix.edits[i].End <= a && !(ix.edits[i].Start == a && ix.edits[i].End == a) {
		i++
	}
	if i < len(ix.edits) && ix.edits[i].Start <= a {
		return ix.edits[i].Start + ix.delta[i] + len(ix.edits[i].Text)
	}
	return a + ix.delta[i]
}

// survive appends to out the pieces of s (bytes at s.at in the text the
// change changes) that it keeps, where they are after it: split where it
// deletes some of them or inserts text between them.
func (ix editIndex) survive(out []restored, s restored) []restored {
	a, end := s.at, s.at+s.to-s.from
	flush := func(b int) {
		if a < b {
			out = append(out, restored{x: s.x, from: s.from + a - s.at, to: s.from + b - s.at, at: ix.after(a)})
		}
	}
	for i := ix.first(a); i < len(ix.edits); i++ {
		r := ix.edits[i]
		if r.Start >= end {
			break
		}
		if r.End < a || r.End == a && r.Start < r.End {
			continue
		}
		if r.Start > a {
			flush(r.Start)
		}
		a = max(a, r.End)
	}
	flush(end)
	return out
}

// cutSpans returns the pieces of spans that cs keeps, moved through it.
func cutSpans(spans []restored, cs change.Set) []restored {
	if len(spans) == 0 || cs.IsEmpty() {
		return spans
	}
	ix := indexEdits(cs)
	var out []restored
	for _, s := range spans {
		out = ix.survive(out, s)
	}
	return out
}

// moveSpans returns spans, positions in the text a change produces, moved
// through cs, a change to that text: a span cs touches inside is dropped.
func moveSpans(spans []restored, cs change.Set) []restored {
	if len(spans) == 0 || cs.IsEmpty() {
		return spans
	}
	ix := indexEdits(cs)
	out := spans[:0:0]
	for _, s := range spans {
		end := s.at + s.to - s.from
		i := ix.first(s.at)
		ok := true
		for ; i < len(ix.edits); i++ {
			r := ix.edits[i]
			if r.End <= s.at && (r.Start < s.at || r.Start == r.End) {
				continue // before it (an insertion at its start goes before)
			}
			ok = r.Start >= end
			break
		}
		if ok {
			s.at += ix.delta[i]
			out = append(out, s)
		}
	}
	return out
}

// inverse computes what is left of g's inverse at the last revision the
// history has recorded, without its conflicting parts, and the conflicts.
// The work is done on a snapshot without the history's lock (an Apply
// delivering events would wait for it); only the copy of g's state and the
// cache update take the lock.
//
// The log after g's first entry alternates between g's own entries and
// runs of other entries. Walking it, the inverse is kept in the
// coordinates of the current revision: an own entry is composed in front
// of it (undo the newest first); a run is mapped over it as one net change
// (buffer.Snapshot.Net), its insertions going first where they meet the
// inverse's at one point, as CodeMirror maps foreign changes into its
// history. Net matters: an edit and its own undo inside one run cancel out
// instead of reporting a conflict.
// See carry for what conflicts.
//
// The walk up to g's last entry is cached in g; the run after it, which
// grows with every edit, is recomputed.
func (h *History) inverse(g *group) work {
	h.mu.Lock()
	entries := slices.Clone(g.Entries)
	inv, at, pend, spans, copies := g.inv, g.invRev, g.conflicts, g.spans, g.copies
	rev := h.rev
	h.mu.Unlock()

	snap := h.b.Snapshot() // published before its event, so at least rev
	if at == 0 {
		first, _ := snap.Entry(entries[0])
		inv, _ = change.New(first.Changes.LenBefore())
		at, spans, copies = entries[0]-1, nil, nil
	}
	k, _ := slices.BinarySearch(entries, at+1)
	for _, r := range entries[k:] {
		inv, pend, spans, copies = carry(inv, pend, spans, copies, snap, at, r-1)
		e, _ := snap.Entry(r)
		spans = append(spans, deletedBy(e, inv)...)
		copies = append(cutSpans(copies, e.Changes), copiesOf(e)...)
		inv, at = e.Inverse.Compose(inv), r
	}
	pend = slices.Clip(pend)
	spans, copies = slices.Clip(spans), slices.Clip(copies)

	h.mu.Lock()
	if len(g.Entries) == len(entries) && g.invRev < at {
		g.inv, g.invRev, g.conflicts, g.spans, g.copies = inv, at, pend, spans, copies
	}
	h.mu.Unlock()

	inv, pend, spans, copies = carry(inv, pend, spans, copies, snap, at, rev)
	return work{snap: snap, rev: rev, entries: entries, inv: inv, pend: pend, spans: spans, copies: copies}
}

// carry maps inv, a change to the text at revision from, over the net
// change of the entries (from, to], dropping and recording the
// replacements that conflict with it. A replacement of inv
//
//   - is dropped silently if it deletes text and the run made exactly the
//     same replacement: that part is already undone. (Pure insertions are
//     never taken as done: someone inserting the same text at the same
//     point is not an undo.)
//   - conflicts if it overlaps the run (change.Set.Overlaps: the run
//     touched text the group wrote, or deleted around where the group
//     deleted text);
//   - conflicts if the run inserted text glued to it: right next to text
//     the undo would remove, or at the very point the undo would restore
//     text, with word characters (letters, digits, '_') meeting on both
//     sides of the seam. An agent that renamed `foo` to `fooBar` has
//     extended the human's word, and undoing the human's `foo` must not
//     silently leave `Bar`. Text separated by a space, punctuation or a
//     line break is independent and stays.
//
// carryHook, when set (by tests only), is called at every carry with the
// number of entries it maps over, on the goroutine doing it. Tests use it
// to check where the walk runs (with or without the history's lock)
// instead of timing it.
var carryHook atomic.Pointer[func(entries int)]

func carry(inv change.Set, pend []pending, spans, copies []restored, snap *buffer.Snapshot, from, to buffer.Rev) (change.Set, []pending, []restored, []restored) {
	if f := carryHook.Load(); f != nil {
		(*f)(int(max(to, from) - from))
	}
	if to <= from {
		return inv, pend, spans, copies
	}
	run, _ := snap.Net(from, to) // from <= to <= snap.Rev()
	iedits, redits := inv.Edits(), run.Edits()
	drop := make([]bool, len(iedits))
	bad := make([]bool, len(iedits))
	conflict := func(i, j int) {
		r, f := iedits[i], redits[j]
		lo, hi := min(r.Start, f.Start), max(r.End, f.End)
		if bad[i] { // pairs come in order: extend the last one
			p := pend[len(pend)-1]
			lo, hi = min(lo, p.lo), max(hi, p.hi)
			pend = pend[:len(pend)-1]
		}
		bad[i] = true
		pend = append(pend, pending{base: from, hunk: r, lo: lo, hi: hi})
	}
	var doc *rope.Rope // the text at from, rebuilt only if a seam needs reading
	for i, j := 0, 0; i < len(iedits) && j < len(redits); {
		r, f := iedits[i], redits[j]
		switch {
		case r == f && r.End > r.Start:
			drop[i] = true
		case overlaps(r, f):
			conflict(i, j)
		case f.Start <= r.End && f.End >= r.Start && f.Text != "":
			if doc == nil {
				s, _ := snap.At(from)
				t := s.Text()
				doc = &t
			}
			if glued(r, f, *doc) {
				conflict(i, j)
			}
		}
		switch {
		case r.End < f.End:
			i++
		case f.End < r.End:
			j++
		default:
			i, j = i+1, j+1
		}
	}
	if slices.Contains(bad, true) {
		spans = nil // refused anyway
	} else if slices.Contains(drop, true) {
		// The parts already undone are not put back by the inverse: what it
		// produces loses their text, and the spans after them move.
		var back []change.Replace
		delta := 0
		for i, r := range iedits {
			if drop[i] {
				o := r.Start + delta
				back = append(back, change.Replace{Start: o, End: o + len(r.Text), Text: strings.Repeat("x", r.End-r.Start)})
			}
			delta += len(r.Text) - (r.End - r.Start)
		}
		if d, err := change.New(inv.LenAfter(), back...); err == nil {
			spans = moveSpans(spans, d)
		} else {
			spans = nil
		}
	}
	if slices.Contains(drop, true) || slices.Contains(bad, true) {
		kept := iedits[:0]
		for i, r := range iedits {
			if !drop[i] && !bad[i] {
				kept = append(kept, r)
			}
		}
		inv, _ = change.New(inv.LenBefore(), kept...) // a subset of a canonical set
	}
	// spans are in the text inv produces; the run reaches it as
	// run.Map(inv, true), the other side of inv.Map(run, false).
	spans = moveSpans(spans, run.Map(inv, true))
	return inv.Map(run, false), pend, spans, cutSpans(copies, run) // copies: in the text at from
}

// overlaps is change.Set.Overlaps's rule for one pair.
func overlaps(e, f change.Replace) bool {
	switch {
	case e.Start == e.End:
		return f.Start < e.Start && e.Start < f.End
	case f.Start == f.End:
		return e.Start < f.Start && f.Start < e.End
	}
	return e.Start < f.End && f.Start < e.End
}

// glued reports whether f's inserted text meets r's text at a seam with
// word characters on both sides. If r deletes text (the group's), the
// seam is between that text and f's on either side. If r only restores
// text at a point, the seam is between the restored text and f's, on the
// side where change.Map puts f (before r if f's range ends there, after
// if it starts there and deletes, either if f is an insertion at the same
// point, whose order is a guess).
func glued(r, f change.Replace, doc rope.Rope) bool {
	if r.End > r.Start {
		switch {
		case f.Start == r.End:
			return wordSeam(textOf(doc, r.Start, r.End), f.Text)
		case f.End == r.Start:
			return wordSeam(f.Text, textOf(doc, r.Start, r.End))
		}
		return false
	}
	switch {
	case f.Start == f.End: // both insert at r.Start
		return wordSeam(f.Text, r.Text) || wordSeam(r.Text, f.Text)
	case f.End == r.Start:
		return wordSeam(f.Text, r.Text)
	case f.Start == r.Start:
		return wordSeam(r.Text, f.Text)
	}
	return false
}

// wordSeam reports whether a followed by b is glued: the runes at the seam
// are both word characters, or the seam falls inside a grapheme cluster
// (joined).
func wordSeam(a, b string) bool {
	if grapheme.Joined(a, b) {
		return true
	}
	x, _ := utf8.DecodeLastRuneInString(a)
	y, _ := utf8.DecodeRuneInString(b)
	return a != "" && b != "" && isWord(x) && isWord(y)
}

func isWord(c rune) bool { return c == '_' || unicode.IsLetter(c) || unicode.IsDigit(c) }

func textOf(r rope.Rope, start, end int) string {
	var b strings.Builder
	for c := range r.Chunks(start, end) {
		b.WriteString(c)
	}
	return b.String()
}

// report turns pending conflicts into conflicts located in snap: each
// region is carried, growing, through the entries since it was found, and
// the actors of the entries that meet it, other than the group's own, are
// recorded.
func report(own []buffer.Rev, pend []pending, snap *buffer.Snapshot) []buffer.Conflict {
	if len(pend) == 0 {
		return nil
	}
	out := make([]buffer.Conflict, len(pend))
	for i, p := range pend {
		var by []buffer.ActorID
		lo, hi := p.lo, p.hi
		for e := range snap.Entries(p.base) {
			if !slices.Contains(own, e.Rev) && meets(e.Changes, lo, hi) && !slices.Contains(by, e.Actor) {
				by = append(by, e.Actor)
			}
			lo, hi, _ = e.Changes.MapRange(lo, hi, rope.Left, rope.Right)
		}
		slices.Sort(by)
		out[i] = buffer.Conflict{
			Hunk: buffer.Hunk{Base: p.base, Replace: p.hunk}, Head: snap.Rev(),
			Start: lo, End: hi, Current: textOf(snap.Text(), lo, hi), By: by,
		}
	}
	return out
}

// meets reports whether a replacement of cs meets the closed range [lo,
// hi].
func meets(cs change.Set, lo, hi int) bool {
	for _, r := range cs.Edits() {
		if r.Start > hi {
			return false
		}
		if r.End >= lo {
			return true
		}
	}
	return false
}
