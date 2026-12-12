// Package history gives each actor of a buffer its own undo and redo
// stacks, and undoes selectively: undoing a group reverts only that
// group's changes, carried over everything that happened after it, so the
// human's Ctrl-Z never touches an agent's text and "undo agent turn"
// keeps the human's edits.
//
// A History watches a buffer's log (buffer.Subscribe) and groups each
// actor's entries: an agent turn is one group; a human's typing joins
// while it stays adjacent, of one kind (insertions or deletions) and
// quick (Options.GroupDelay); a Tx's GroupHint can force either way.
//
// Undoing group g computes g's inverse at the head by walking the log
// from g's first entry (the scheme of CodeMirror's history, which maps
// its events through foreign changes, generalised to many owners): g's
// own entries are composed into the inverse, every other entry is mapped
// over. Where another entry overlaps what the inverse would touch (text g
// wrote, or places where g deleted text), that part is a conflict: it is
// reported, never merged, and left out of the inverse. The inverse is
// then submitted as an ordinary buffer.Tx of kind Undo, based on the
// revision it was computed at, so a concurrent edit is rebased like any
// other. The undo's own entry forms a group on the actor's redo stack;
// redo is the selective undo of that group.
package history

import (
	"errors"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/text/rope"
)

// GroupID identifies an undo group.
type GroupID uint64

// Kind says how a group came about.
type Kind uint8

const (
	KindEdit Kind = iota // the actor's edits
	KindUndo             // an undo of a group, on the redo stack
	KindRedo             // a redo, back on the undo stack
)

// Options configures a History.
type Options struct {
	// GroupDelay is the longest pause between two entries that still join
	// one group. Default 500 ms, CodeMirror's newGroupDelay.
	GroupDelay time.Duration
	// MaxGroups bounds each actor's undo stack and redo stack; the oldest
	// groups fall off. Default 1000 (§4.17).
	MaxGroups int
	// Session is the set of histories the person's undo order runs across
	// (Session); nil is the process's default.
	Session *Session
}

var (
	// ErrNothing reports an undo or redo with nothing to revert.
	ErrNothing = errors.New("history: nothing to undo or redo")
	// ErrClosed reports a call after Close.
	ErrClosed = errors.New("history: closed")
	// ErrInSubscriber reports an undo or redo called from a buffer
	// subscriber, which would wait for its own entry to be delivered after
	// the event the subscriber is handling.
	ErrInSubscriber = errors.New("history: called from a buffer subscriber")
)

// GroupInfo describes an undo group.
type GroupInfo struct {
	ID      GroupID
	Actor   buffer.ActorID
	Turn    buffer.TurnID
	Kind    Kind
	Entries []buffer.Rev // ascending
	// Seq orders groups across every History of the process (R52(1)): it
	// is taken from one shared counter when the group is made and again
	// each time an entry joins it, so of two groups, of any buffers, the
	// one with the higher Seq was added to last. Read only.
	Seq uint64
}

// seqs is the counter GroupInfo.Seq is taken from, shared by every History.
var seqs atomic.Uint64

// Preview is what undoing a group would do now.
type Preview struct {
	Base      buffer.Rev // the revision Changes applies to
	Changes   change.Set // the part of the inverse that does not conflict
	Conflicts []buffer.Conflict
}

// History is the undo history of one buffer. Its methods are safe for
// concurrent use, but must not be called from a buffer subscriber: an undo
// waits until the history has recorded its own entry, which a subscriber
// would be blocking.
type History struct {
	b         *buffer.Buffer
	delay     time.Duration
	maxGroups int
	stop      func()

	opMu sync.Mutex // serialises Undo, Redo, UndoGroup and UndoTurn

	mu     sync.Mutex // guards the fields below
	synced sync.Cond  // signalled when rev advances or the history closes
	closed bool
	rev    buffer.Rev // the last entry recorded
	last   GroupID
	groups map[GroupID]*group // the groups on some stack
	turns  map[buffer.TurnID]*group
	actors map[buffer.ActorID]*stacks
	sess   *Session
}

// note marks the entries a History submits: an undo of g (or a redo, if g
// is an undo's group). Its type is unexported, so no other caller can
// submit an entry that this History takes for an undo.
type note struct {
	h *History
	g *group
	// live is true from the moment revert submits the note until onApply
	// records the entry carrying it. A note copied from the log and
	// submitted again is dead: its entry is an ordinary edit.
	live bool
}

type group struct {
	GroupInfo
	lastAt time.Time
	class  class
	after  []span // where the latest entry's text is, at rev atRev
	atRev  buffer.Rev

	// The inverse up to the group's last entry, at revision invRev, with
	// the conflicts found so far; invRev == 0 if not computed yet.
	inv       change.Set
	invRev    buffer.Rev
	conflicts []pending
	spans     []restored // what inv puts back verbatim (undo.go)
	copies    []restored // what the entries put back, at invRev (undo.go)
}

// span is a closed range of text.
type span struct{ lo, hi int }

type stacks struct {
	undo, redo []*group // top is last
	open       *group   // the group the actor's next entry may join
}

// New returns a History of b's entries from now on.
func New(b *buffer.Buffer, opts Options) *History {
	if opts.GroupDelay == 0 {
		opts.GroupDelay = 500 * time.Millisecond
	}
	if opts.MaxGroups == 0 {
		opts.MaxGroups = 1000
	}
	h := &History{
		b: b, delay: opts.GroupDelay, maxGroups: opts.MaxGroups,
		groups: map[GroupID]*group{},
		turns:  map[buffer.TurnID]*group{},
		actors: map[buffer.ActorID]*stacks{},
		sess:   opts.Session,
	}
	if h.sess == nil {
		h.sess = defaultSession
	}
	h.synced.L = &h.mu
	// Entries applied between these two lines are not recorded; they count
	// as other actors' edits.
	h.rev = b.Snapshot().Rev()
	h.stop = b.Subscribe(h.onApply)
	return h
}

// Close stops recording. Later calls return ErrClosed.
func (h *History) Close() {
	h.stop()
	h.mu.Lock()
	h.closed = true
	h.synced.Broadcast()
	h.mu.Unlock()
}

// waitFor waits until the entry at rev is recorded (or the history closes).
func (h *History) waitFor(rev buffer.Rev) {
	h.mu.Lock()
	for h.rev < rev && !h.closed {
		h.synced.Wait()
	}
	h.mu.Unlock()
}

func (h *History) stacksOf(a buffer.ActorID) *stacks {
	st := h.actors[a]
	if st == nil {
		st = &stacks{}
		h.actors[a] = st
	}
	// a newer edit of a, in any history of the session, drops a's older
	// redo groups (Session)
	if f := h.sess.floorOf(a); len(st.redo) > 0 && st.redo[0].Seq < f {
		st.redo = slices.DeleteFunc(st.redo, func(g *group) bool {
			if g.Seq < f {
				h.forget(g)
				return true
			}
			return false
		})
	}
	return st
}

// Groups returns actor's undo and redo stacks, bottom first.
func (h *History) Groups(actor buffer.ActorID) (undo, redo []GroupInfo) {
	h.mu.Lock()
	defer h.mu.Unlock()
	st := h.stacksOf(actor)
	info := func(gs []*group) []GroupInfo {
		out := make([]GroupInfo, len(gs))
		for i, g := range gs {
			out[i] = g.GroupInfo
			out[i].Entries = slices.Clone(g.Entries)
		}
		return out
	}
	return info(st.undo), info(st.redo)
}

// onApply records an entry. It is a buffer subscriber.
func (h *History) onApply(ev buffer.Event) {
	h.mu.Lock()
	defer h.mu.Unlock()
	defer h.synced.Broadcast()
	e := ev.Entry
	if e.Rev <= h.rev {
		return // applied before New subscribed
	}
	h.rev = e.Rev
	st := h.stacksOf(e.Actor)
	if n, ok := e.Note.(*note); ok && n.h == h && n.live && n.g.Actor == e.Actor {
		n.live = false
		// An undo or redo this history submitted. Whether the group it
		// reverts is done with is decided by revert, which knows about
		// conflicts; here the entry becomes a group of its own.
		ng := h.newGroup(e)
		if n.g.Kind == KindUndo {
			ng.Kind = KindRedo
			st.undo = h.push(st.undo, ng)
		} else {
			ng.Kind = KindUndo
			st.redo = h.push(st.redo, ng)
		}
		st.open = nil
		return
	}
	for _, g := range st.redo {
		h.forget(g)
	}
	st.redo = nil
	if g := h.joinable(st, e, ev.After); g != nil {
		g.Entries = append(g.Entries, e.Rev)
		g.Seq = h.sess.take(e.Actor)
		h.sess.edited(e.Actor, g.Seq)
		g.lastAt, g.class, g.after, g.atRev = e.Time, classOf(e.Changes), afterSpans(e.Changes), e.Rev
		return
	}
	g := h.newGroup(e)
	h.sess.edited(e.Actor, g.Seq)
	st.undo = h.push(st.undo, g)
	st.open = g
	if e.Turn != 0 {
		h.turns[e.Turn] = g
	}
}

// push appends g to a stack, dropping the oldest groups beyond MaxGroups.
func (h *History) push(stack []*group, g *group) []*group {
	stack = append(stack, g)
	for len(stack) > h.maxGroups {
		h.forget(stack[0])
		stack = stack[1:]
	}
	return stack
}

// retire removes a group that is done with (undone, or redone) from its
// stacks.
func (h *History) retire(g *group) {
	st := h.stacksOf(g.Actor)
	st.undo = slices.DeleteFunc(st.undo, func(x *group) bool { return x == g })
	st.redo = slices.DeleteFunc(st.redo, func(x *group) bool { return x == g })
	if st.open == g {
		st.open = nil
	}
	h.forget(g)
}

// forget drops a group no stack holds from the indexes. Groups live only
// while on a stack, so the history's memory is bounded by MaxGroups per
// actor.
func (h *History) forget(g *group) {
	delete(h.groups, g.ID)
	if g.Turn != 0 && h.turns[g.Turn] == g {
		delete(h.turns, g.Turn)
	}
}

func (h *History) newGroup(e buffer.Entry) *group {
	h.last++
	g := &group{
		GroupInfo: GroupInfo{ID: h.last, Actor: e.Actor, Turn: e.Turn, Kind: KindEdit, Entries: []buffer.Rev{e.Rev}, Seq: h.sess.take(e.Actor)},
		lastAt:    e.Time, class: classOf(e.Changes), after: afterSpans(e.Changes), atRev: e.Rev,
	}
	h.groups[g.ID] = g
	return g
}

// joinable returns the group entry e joins, or nil for a new group.
func (h *History) joinable(st *stacks, e buffer.Entry, after *buffer.Snapshot) *group {
	if e.Turn != 0 {
		if g := h.turns[e.Turn]; g != nil && g.Actor == e.Actor && g.Kind == KindEdit {
			return g
		}
		return nil
	}
	g := st.open
	switch {
	case g == nil || g.Turn != 0 || g.Kind != KindEdit || e.Group == buffer.GroupNew:
		return nil
	case e.Group == buffer.GroupJoin:
		return g
	case g.Seq != h.sess.lastOf(e.Actor):
		// the actor made a group since, in another history of the session
		// (an explicit GroupJoin still joins)
		return nil
	case e.Time.Sub(g.lastAt) > h.delay || e.Time.Before(g.lastAt):
		return nil
	case g.class == mixed || classOf(e.Changes) != g.class:
		return nil
	}
	// Adjacent: every replacement of e meets the text of g's latest entry,
	// carried over the entries of others since.
	spans := slices.Clone(g.after)
	for x := range after.Entries(g.atRev) {
		if x.Rev == e.Rev {
			break
		}
		for i, s := range spans {
			spans[i].lo, spans[i].hi, _ = x.Changes.MapRange(s.lo, s.hi, rope.Left, rope.Right)
		}
	}
	for _, r := range e.Changes.Edits() {
		if !slices.ContainsFunc(spans, func(s span) bool { return r.Start <= s.hi && r.End >= s.lo }) {
			return nil
		}
	}
	return g
}

// class is the kind of an entry, for grouping: typing joins typing,
// deleting joins deleting, and anything else stands alone.
type class uint8

const (
	inserting class = iota
	deleting
	mixed
)

func classOf(cs change.Set) class {
	ins, del := true, true
	for _, r := range cs.Edits() {
		ins = ins && r.Start == r.End
		del = del && r.Text == ""
	}
	switch {
	case ins:
		return inserting
	case del:
		return deleting
	}
	return mixed
}

// afterSpans returns where each replacement's text is after cs.
func afterSpans(cs change.Set) []span {
	edits := cs.Edits()
	out := make([]span, len(edits))
	delta := 0
	for i, r := range edits {
		s := r.Start + delta
		out[i] = span{s, s + len(r.Text)}
		delta += len(r.Text) - (r.End - r.Start)
	}
	return out
}
