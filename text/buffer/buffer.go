// Package buffer is the single-writer authority over one text: a linear
// log of revisions, immutable snapshots for concurrent readers, rebasing
// of edits made against old revisions, and live markers.
//
// Every edit is a Tx: an actor's change set, computed against a base
// revision. Apply rebases it to the head through the log (one-sided
// operational transformation: only the buffer transforms, against one
// total order), refuses it if it overlaps what changed since its base,
// applies it, appends a log Entry, moves the markers and publishes a new
// Snapshot. Readers load the current snapshot without locking and keep it
// as long as they like; nothing they hold ever changes.
//
// Undo and redo live in package history, which watches the log through
// Subscribe and submits its inverses as ordinary transactions.
package buffer

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/somefunprojects/kaagaz/internal/safego"
	"github.com/somefunprojects/kaagaz/internal/yield"
	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/text/marker"
	"github.com/somefunprojects/kaagaz/text/rope"
)

// Rev numbers the revisions of a buffer: 0 is the text as opened, and
// each applied Tx adds one.
type Rev uint64

// ActorID identifies who made an edit. The buffer only compares them; by
// convention 0 is the disk, 1 the human and 2 and up agent sessions.
type ActorID uint32

// TurnID identifies an agent turn, opened by BeginTurn.
type TurnID uint64

// GroupHint tells the history how to group an edit with the actor's
// previous one.
type GroupHint uint8

const (
	GroupAuto GroupHint = iota // by the history's rules (time, adjacency, turn)
	GroupJoin                  // join the actor's latest group
	GroupNew                   // start a new group
)

// Tx is an edit submitted to a buffer.
type Tx struct {
	Actor   ActorID
	Base    Rev        // the revision Changes was computed against
	Changes change.Set // in the coordinates of Base; untrusted, checked by Apply
	Turn    TurnID     // the actor's open turn, or 0
	Group   GroupHint
	// HeadOnly: apply only if the head is still Base. A Tx computed from
	// the whole text (a merge, a reload) means something only against that
	// text; rebasing it would join it with edits it never saw. If the head
	// has moved, nothing is applied (no revision, no event) and the Result
	// has Stale set: compute again from the new head.
	HeadOnly bool
	// Note is carried unread to the entry, for the submitter's own
	// bookkeeping. Package history marks its undo and redo entries with a
	// value of an unexported type, so no other caller can pass an edit off
	// as an undo.
	Note any
	// Restores claims that text this Tx inserts is, byte for byte, text an
	// earlier entry deleted (Entry > 0), or that this Tx deleted itself
	// (Entry 0: a moved line), so the comments on it come back
	// (marker.Mark.Through). From and To are in the text before that
	// entry, At in the text after this Tx. Apply keeps a claim only if the
	// Tx applies at Base unrebased (head == Base), the bytes compare equal
	// and this Tx inserted them; any other claim is dropped (the comments
	// then stay detached).
	Restores []marker.Restore
	// Moves marks a move line (marker.Step.Moves); so does a claim of its
	// own deleted text (Restores, Entry 0), held or not.
	Moves bool
}

// Entry is one revision in the log.
type Entry struct {
	Rev     Rev
	Actor   ActorID
	Turn    TurnID
	Group   GroupHint
	Note    any
	Changes change.Set // from Rev-1 to Rev
	Inverse change.Set // from Rev to Rev-1; carries the deleted text
	Time    time.Time
	// Restores are the Tx's claims that held (Tx.Restores), with Entry 0
	// replaced by Rev.
	Restores []marker.Restore
	Moves    bool // Tx.Moves
}

// Step is the entry as markers see it.
func (e *Entry) Step() marker.Step {
	return marker.Step{Rev: uint64(e.Rev), Changes: e.Changes, Restores: e.Restores, Moves: e.Moves}
}

// Result reports what Apply did.
type Result struct {
	Rev       Rev        // the head after the call
	Applied   change.Set // the change made at the head, from Rev-1 to Rev; empty if none
	Conflicts []Conflict // replacements not applied because the text changed
	// Coalesced lists replacements not applied because the same deletion
	// (same bytes deleted, same text inserted) had already been made since
	// the base: the Tx's intent there is already in the text.
	Coalesced []Hunk
	// Stale: the Tx was HeadOnly and the head was no longer its base.
	// Nothing was applied; Rev is the head.
	Stale bool
}

// Hunk is a replacement of a Tx, in the coordinates of revision Base.
// Replacements are reported as Apply saw them: refined into line hunks and
// trimmed (see Apply), so they can be smaller than what was submitted.
type Hunk struct {
	Base Rev
	change.Replace
}

// Conflict describes a replacement of a Tx that was not applied because
// the text it was computed against has changed. It carries what an agent
// needs to retry: the contested region as it is now, and its text.
type Conflict struct {
	Hunk                 // the replacement not applied
	Head       Rev       // the revision Start, End and Current refer to
	Start, End int       // the contested region at Head
	Current    string    // the text of [Start, End) at Head
	By         []ActorID // who changed the region since Hunk.Base, sorted
}

// Event is delivered to subscribers for each new log entry, in log order.
type Event struct {
	Before, After *Snapshot
	Entry         Entry
}

var (
	// ErrReadOnly reports an edit to a buffer opened read-only.
	ErrReadOnly = errors.New("buffer: read-only")
	// ErrRev reports a revision that the buffer does not have (in the
	// future, or no longer retained).
	ErrRev = errors.New("buffer: unknown revision")
	// ErrTurn reports a Tx naming a turn that is not open for its actor.
	ErrTurn = errors.New("buffer: turn not open for actor")
	// ErrTx reports a malformed Tx (unknown group hint).
	ErrTx = errors.New("buffer: malformed transaction")
	// ErrOffset reports an offset outside the text or inside a UTF-8
	// sequence.
	ErrOffset = errors.New("buffer: offset out of range")
)

// Options configures a Buffer.
type Options struct {
	// Now stamps log entries (for undo grouping). Default time.Now.
	Now func() time.Time
	// Encoding decodes a file without a byte order mark (Open only). A BOM
	// always decides. Default UTF8.
	Encoding Encoding
}

// Buffer is the authority over one text. Its methods are safe for
// concurrent use. Writes are serialised by a lock held only to validate
// and commit; the expensive parts of an edit (rebuilding an old revision,
// composing the log since it, rebasing) run before taking it, on immutable
// snapshots. Reads (Snapshot) never block.
type Buffer struct {
	mu       sync.Mutex // guards commits and the fields below
	cur      atomic.Pointer[Snapshot]
	now      func() time.Time
	pins     map[Rev]*pin
	recent   *Snapshot // the last snapshot rebuilt by SnapshotAt
	turns    map[TurnID]ActorID
	lastTurn TurnID

	events dispatcher

	saveMu    sync.Mutex
	saved     Rev
	unpinSave func()

	restamping  atomic.Bool // a marker re-stamp is running
	lastRestamp Rev         // guarded by mu

	// onPanic is the owner's report of a panic on a goroutine the buffer
	// starts (SetOnPanic); nil: safego.Unowned.
	onPanic atomic.Pointer[func(what string, r any, stack []byte)]
}

// SetOnPanic gives the buffer its owner's report of a panic on a goroutine
// it starts (a marker re-stamp, deliveries resumed after a subscriber's
// Goexit): R100, an embedded editor's host is told.
func (b *Buffer) SetOnPanic(fn func(what string, r any, stack []byte)) { b.onPanic.Store(&fn) }

// panicked reports a panic on one of the buffer's goroutines.
func (b *Buffer) panicked(what string, r any, stack []byte) {
	if fn := b.onPanic.Load(); fn != nil && *fn != nil {
		(*fn)(what, r, stack)
		return
	}
	safego.Unowned(what, r, stack)
}

type pin struct {
	snap  *Snapshot
	count int
}

// New returns a buffer holding text, as UTF-8 with LF line endings unless
// the text says otherwise.
func New(text rope.Rope, opts Options) *Buffer {
	return newBuffer(&Snapshot{text: text, format: detectFormat(text, UTF8, false)}, opts)
}

func newBuffer(s *Snapshot, opts Options) *Buffer {
	b := &Buffer{now: opts.Now, pins: map[Rev]*pin{}, turns: map[TurnID]ActorID{}}
	if b.now == nil {
		b.now = time.Now
	}
	s.log.cache = newComposeCache()
	b.cur.Store(s)
	b.events.init(s.rev)
	b.events.report = b.panicked
	b.unpinSave = b.pinLocked(s)
	return b
}

// Snapshot returns the current snapshot. It never blocks. Cost: O(1).
func (b *Buffer) Snapshot() *Snapshot { return b.head() }

// head reads the current snapshot without b.mu: another actor's commit
// may land between the read and what is decided on it, so it yields after
// the load. Reads under b.mu stay b.cur.Load(): every store is made under
// b.mu, so none can land.
func (b *Buffer) head() *Snapshot {
	s := b.cur.Load()
	yield.Point("buffer.head")
	return s
}

// BeginTurn opens a turn for actor. All of a turn's entries form one undo
// group.
func (b *Buffer) BeginTurn(actor ActorID) TurnID {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.lastTurn++
	b.turns[b.lastTurn] = actor
	return b.lastTurn
}

// EndTurn closes a turn. Later transactions naming it are refused.
func (b *Buffer) EndTurn(t TurnID) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if _, ok := b.turns[t]; !ok {
		return fmt.Errorf("%w: turn %d", ErrTurn, t)
	}
	delete(b.turns, t)
	return nil
}

// maxTailUnderLock bounds the entries Apply rebases over while holding the
// lock: those that arrived while it rebased without it. A longer tail is
// rebased without the lock again.
const maxTailUnderLock = 32

// Apply rebases tx to the head, applies it and publishes the result.
//
// Untrusted parts of tx (its base, its offsets, its text) are checked and
// reported as errors; Apply never panics on them. Before anything else,
// tx.Changes is refined against the base text: multi-line replacements
// are split into the line hunks a line diff finds, and every replacement
// is trimmed (change.Set.Trim). So a whole-file rewrite only touches the
// lines it changes, and text rewritten with itself neither conflicts nor
// disturbs positions inside it.
//
// If tx.Base is older than the head, tx is rebased through the changes
// made since, by the rules documented on rebaseOnto (rebase.go).
// Conflicting replacements are reported in Result.Conflicts, and nothing
// is then applied: no revision, no marker or subscriber sees anything. An empty change applies nothing either.
//
// The rebase runs without the buffer's lock, so a keystroke is never
// stuck behind an agent's patch from long ago. Entries committed meanwhile
// are carried over under the lock when that cannot change the outcome;
// otherwise the rebase is redone from the base, so the result is always
// that of one rebase against everything since the base (rebaseOnto).
//
// A HeadOnly tx is never rebased: it commits as revision Base+1 or not at
// all (Result.Stale). The check is made under the commit lock, so the head
// cannot move between the check and the commit.
//
// Apply returns once its entry's event has reached every subscriber
// (Subscribe).
func (b *Buffer) Apply(tx Tx) (Result, error) {
	res, ev, err := b.apply(tx)
	if ev != nil {
		b.events.publish(*ev)
	}
	return res, err
}

func (b *Buffer) apply(tx Tx) (Result, *Event, error) {
	cur := b.head()
	res := Result{Rev: cur.rev}
	switch {
	case cur.readOnly != roNone:
		return res, nil, ErrReadOnly
	case tx.Base > cur.rev:
		return res, nil, fmt.Errorf("%w: base %d, head %d", ErrRev, tx.Base, cur.rev)
	case tx.Group > GroupNew:
		return res, nil, fmt.Errorf("%w: group hint %d", ErrTx, tx.Group)
	}
	if err := b.checkTurn(tx); err != nil {
		return res, nil, err
	}
	if tx.HeadOnly && tx.Base != cur.rev {
		// Behind the head on entry: revisions never go back, so it cannot
		// apply. Refuse before rebuilding the base or reading the change
		// (DECISIONS 10a); only its length is checked, from the log entry
		// that left revision Base, so a set that fits no revision of this
		// buffer is still an error and not a reason to retry.
		if n := cur.log.at(int(tx.Base)).Changes.LenBefore(); tx.Changes.LenBefore() != n {
			return res, nil, fmt.Errorf("buffer: changes do not fit revision %d: %w: set for %d bytes, revision of %d",
				tx.Base, change.ErrMismatch, tx.Changes.LenBefore(), n)
		}
		return Result{Rev: cur.rev, Stale: true}, nil, nil
	}
	base, err := b.SnapshotAt(tx.Base)
	if err != nil {
		return res, nil, err
	}
	if err := tx.Changes.Check(base.text); err != nil {
		return res, nil, fmt.Errorf("buffer: changes do not fit revision %d: %w", tx.Base, err)
	}
	refined := refine(tx.Changes, base.text)
	if (tx.Moves || len(tx.Restores) > 0) && !refined.IsEmpty() {
		// A Tx that says which bytes it takes out and puts back (a move, an
		// undo or redo): refining it (diffing it into line hunks, trimming
		// what it rewrites with itself) would change which bytes those are,
		// and a comment on them would stay on the other line's text. Only
		// replacements that change nothing go.
		refined = withoutNoops(tx.Changes, base.text, tx.Restores)
	}
	p := prepared{base: base, orig: refined, stated: tx.Changes.Edits(), at: base, cs: refined}
	refusedAt := func(head *Snapshot) (Result, *Event, error) {
		res.Rev, res.Conflicts, res.Coalesced = head.rev, p.conflicts, p.coalesced
		return res, nil, nil
	}
	staleAt := func(head *Snapshot) (Result, *Event, error) {
		return Result{Rev: head.rev, Stale: true}, nil, nil
	}
	for attempt := 0; ; attempt++ {
		head := b.head()
		if head.readOnly != roNone {
			return Result{Rev: head.rev}, nil, ErrReadOnly
		}
		if tx.HeadOnly && head.rev != tx.Base {
			return staleAt(head)
		}
		// Rebase without the lock while that may be long: from the base the
		// first time, or over a long tail.
		if head.rev != p.at.rev && attempt < 4 && (p.at == p.base || head.rev-p.at.rev > maxTailUnderLock) {
			if p.rebaseOnto(head) {
				return refusedAt(head)
			}
			continue
		}
		b.mu.Lock()
		head = b.cur.Load()
		if head.readOnly != roNone {
			b.mu.Unlock()
			return Result{Rev: head.rev}, nil, ErrReadOnly
		}
		if tx.HeadOnly && head.rev != tx.Base {
			b.mu.Unlock()
			return staleAt(head)
		}
		if head.rev != p.at.rev {
			tail, ok := p.carryable(head)
			switch {
			case ok:
				p.carry(tail, head)
			case attempt < 4:
				b.mu.Unlock() // the tail touches the transaction: in one shot, without the lock
				if p.oneShot(head) {
					return refusedAt(head)
				}
				continue
			default:
				if p.oneShot(head) {
					b.mu.Unlock()
					return refusedAt(head)
				}
			}
		}
		if p.cs.IsEmpty() {
			b.mu.Unlock()
			return refusedAt(head)
		}
		if err := b.checkTurnLocked(tx); err != nil {
			b.mu.Unlock()
			return res, nil, err
		}
		if head.rev != tx.Base {
			tx.Restores = nil // rebased: the claims were about other positions
		}
		next, ev := b.commit(head, tx, p.cs)
		b.mu.Unlock()
		res.Rev, res.Applied, res.Coalesced = next.rev, p.cs, p.coalesced
		return res, &ev, nil
	}
}

func (b *Buffer) checkTurn(tx Tx) error {
	if tx.Turn == 0 {
		return nil
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.checkTurnLocked(tx)
}

func (b *Buffer) checkTurnLocked(tx Tx) error {
	if tx.Turn == 0 {
		return nil
	}
	if owner, ok := b.turns[tx.Turn]; !ok || owner != tx.Actor {
		return fmt.Errorf("%w: turn %d, actor %d", ErrTurn, tx.Turn, tx.Actor)
	}
	return nil
}

// commit applies cs, which fits the head, as the next revision, and returns
// its event for the caller to publish once it has released b.mu. Called
// with b.mu held.
func (b *Buffer) commit(cur *Snapshot, tx Tx, cs change.Set) (*Snapshot, Event) {
	text, inv := cs.Apply(cur.text)
	e := Entry{
		Rev: cur.rev + 1, Actor: tx.Actor, Turn: tx.Turn, Group: tx.Group,
		Note: tx.Note, Changes: cs, Inverse: inv, Time: b.now(),
	}
	e.Restores, e.Moves = restores(cur.log, &e, text, tx.Restores), tx.Moves || selfRestore(tx.Restores)
	next := &Snapshot{
		text:     text,
		rev:      e.Rev,
		format:   cur.format,
		markers:  cur.markers, // stamps: Snapshot.Marker maps them through the log
		queries:  new(markerQueries),
		log:      cur.log.appended(e), // only the head's log is ever appended to
		readOnly: cur.readOnly,
		raw:      cur.raw,
	}
	b.cur.Store(next)
	b.maybeRestamp(next)
	return next, Event{Before: cur, After: next, Entry: e}
}

// restampEvery is how many entries a marker's stamp may fall behind before
// the markers are re-stamped, which bounds Snapshot.Marker's walk.
const restampEvery = 1024

// maybeRestamp starts a re-stamp of s's markers if they are due. It runs
// on its own goroutine: the markers are swept through the entries since
// their stamps without the lock (marker.Set.Restamp), then merged into the
// head's markers by ID (marker.Set.WithStamps), which keeps markers added
// or removed meanwhile as they are; only the install takes the lock.
// Called with b.mu held.
func (b *Buffer) maybeRestamp(s *Snapshot) {
	if s.markers.Len() == 0 || s.rev-b.lastRestamp < restampEvery || !b.restamping.CompareAndSwap(false, true) {
		return
	}
	b.lastRestamp = s.rev
	safego.Go("buffer: re-stamping markers", b.panicked, func() {
		defer b.restamping.Store(false)
		fresh := s.markers.RestampSteps(uint64(s.rev), func(i uint64) marker.Step { return s.log.at(int(i)).Step() })
		// Merge into the head's markers off the lock; if a marker was added
		// or removed meanwhile, merge again (under the lock the last time).
		for try := 0; ; try++ {
			cur := b.head()
			merged := cur.markers.WithStamps(fresh)
			done := func() bool { // unlocked by defer: a panic here leaves no edit waiting on b.mu
				b.mu.Lock()
				defer b.mu.Unlock()
				now := b.cur.Load()
				if now.markers == cur.markers || try >= 2 {
					if now.markers != cur.markers {
						merged = now.markers.WithStamps(fresh)
					}
					b.publishMarkers(now, merged)
					return true
				}
				return false
			}()
			if done {
				return
			}
		}
	})
}

// SnapshotAt returns the text at revision rev. A pinned revision costs
// O(1); any other is rebuilt from the nearest pinned or current snapshot
// by replaying the log, O(E log n) for E entries in between, without the
// buffer's lock. A rebuilt snapshot has no markers.
func (b *Buffer) SnapshotAt(rev Rev) (*Snapshot, error) {
	cur := b.head()
	switch {
	case rev == cur.rev:
		return cur, nil
	case rev > cur.rev:
		return nil, fmt.Errorf("%w: %d, head %d", ErrRev, rev, cur.rev)
	}
	b.mu.Lock()
	if p, ok := b.pins[rev]; ok {
		b.mu.Unlock()
		return p.snap, nil
	}
	if b.recent != nil && b.recent.rev == rev {
		s := b.recent
		b.mu.Unlock()
		return s, nil
	}
	// Start from the closest snapshot we hold, on either side.
	from := cur
	if b.recent != nil && dist(b.recent.rev, rev) < dist(from.rev, rev) {
		from = b.recent
	}
	for _, p := range b.pins {
		if p.snap.rev <= cur.rev && dist(p.snap.rev, rev) < dist(from.rev, rev) {
			from = p.snap
		}
	}
	b.mu.Unlock()
	s := replay(from, cur.log, rev)
	b.mu.Lock()
	b.recent = s
	b.mu.Unlock()
	return s, nil
}

func dist(a, b Rev) Rev {
	if a > b {
		return a - b
	}
	return b - a
}

// replay returns the text at rev, starting from snapshot from and using
// log (which holds every entry up to the head).
func replay(from *Snapshot, log entryLog, rev Rev) *Snapshot {
	logRead(int(dist(from.rev, rev)))
	ed := rope.NewEditor(from.text)
	apply := func(cs change.Set) {
		edits := cs.Edits()
		for _, r := range slices.Backward(edits) {
			ed.Replace(r.Start, r.End, r.Text)
		}
	}
	if rev < from.rev {
		for i := int(from.rev) - 1; i >= int(rev); i-- {
			apply(log.at(i).Inverse)
		}
	} else {
		for i := int(from.rev); i < int(rev); i++ {
			apply(log.at(i).Changes)
		}
	}
	return &Snapshot{text: ed.Rope(), rev: rev, format: from.format, log: log.prefix(int(rev))}
}

// Pin keeps revision rev cheap to reach (SnapshotAt, and rebasing a Tx
// based on it) until unpin is called. Pins are counted. unpin is
// idempotent.
func (b *Buffer) Pin(rev Rev) (unpin func(), err error) {
	s, err := b.SnapshotAt(rev)
	if err != nil {
		return nil, err
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.pinLocked(s), nil
}

func (b *Buffer) pinLocked(s *Snapshot) func() {
	p, ok := b.pins[s.rev]
	if !ok {
		p = &pin{snap: s}
		b.pins[s.rev] = p
	}
	p.count++
	var once sync.Once
	return func() {
		once.Do(func() {
			b.mu.Lock()
			defer b.mu.Unlock()
			if p.count--; p.count == 0 {
				delete(b.pins, s.rev)
			}
		})
	}
}

// ChangesSince returns the change from revision rev to the head, composed.
// Use it to catch up a consumer; positions must be mapped entry by entry
// instead (Snapshot.Resolve), because composition loses where positions
// inside rewritten text went.
func (b *Buffer) ChangesSince(rev Rev) (change.Set, error) {
	return b.Snapshot().ChangesSince(rev)
}

// AddMarker adds a marker at the head and returns it. The range must lie
// within the text, on rune boundaries.
func (b *Buffer) AddMarker(spec marker.Spec) (marker.Mark, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	cur := b.cur.Load()
	if err := checkOffsets(cur.text, spec.Start, spec.End); err != nil {
		return marker.Mark{}, err
	}
	set, mk, err := cur.markers.Add(spec, uint64(cur.rev))
	if err != nil {
		return marker.Mark{}, err
	}
	b.publishMarkers(cur, set)
	return mk, nil
}

// RemoveMarker removes a marker and reports whether it was there.
func (b *Buffer) RemoveMarker(id marker.ID) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	cur := b.cur.Load()
	set, ok := cur.markers.Remove(id)
	if ok {
		b.publishMarkers(cur, set)
	}
	return ok
}

// publishMarkers publishes cur with new markers: same revision and text.
func (b *Buffer) publishMarkers(cur *Snapshot, set marker.Set) {
	next := *cur
	next.markers, next.queries = set, new(markerQueries)
	b.cur.Store(&next)
}

func checkOffsets(text rope.Rope, offs ...int) error {
	prev := 0
	for _, off := range offs {
		if off < prev || off > text.Len() {
			return fmt.Errorf("%w: %v in text of %d bytes", ErrOffset, offs, text.Len())
		}
		if c, ok := text.Cursor(off).NextByte(); ok && !utf8.RuneStart(c) {
			return fmt.Errorf("%w: %d is inside a UTF-8 sequence", ErrOffset, off)
		}
		prev = off
	}
	return nil
}

// Fix makes the buffer read-only from now on, whatever its text: every
// edit is refused (ErrReadOnly), and Encode keeps writing the original
// bytes (for a valid buffer, the text it has now; for an undecodable
// buffer, its raw file bytes). For a file the editor never changes (an
// outside file a lookup opened). The current snapshot is replaced by a
// copy at the same revision that says so (Snapshot.Fixed).
func (b *Buffer) Fix() {
	b.mu.Lock()
	defer b.mu.Unlock()
	cur := b.cur.Load()
	if cur.readOnly&roFixed != 0 {
		return
	}
	ns := *cur
	if cur.readOnly == roNone {
		var raw strings.Builder
		_ = cur.Encode(&raw) // a string builder does not fail
		ns.raw = raw.String()
	}
	ns.readOnly |= roFixed
	b.cur.Store(&ns)
}

// ReloadReadOnly replaces a read-only buffer's content with src (from
// Open). A roBytes buffer takes src's read-only state (becoming editable
// when src is valid text); a Fixed buffer stays Fixed with src's encoded
// bytes. It records an entry by actor 0 (disk) so History does not put
// the replacement on Human's or Agent's undo stack.
func (b *Buffer) ReloadReadOnly(src *Snapshot) (Rev, error) {
	b.mu.Lock()
	cur := b.cur.Load()
	if cur.readOnly == roNone {
		b.mu.Unlock()
		return 0, fmt.Errorf("buffer: not read-only")
	}
	cs, err := change.New(cur.text.Len(), change.Replace{Start: 0, End: cur.text.Len(), Text: src.text.String()})
	if err != nil {
		b.mu.Unlock()
		return 0, err
	}
	refined := refine(cs, cur.text)
	text, inv := refined.Apply(cur.text)
	e := Entry{
		Rev: cur.rev + 1, Actor: 0, Group: GroupNew,
		Changes: refined, Inverse: inv, Time: b.now(),
	}
	ro, raw := src.readOnly, src.raw
	if cur.readOnly&roFixed != 0 {
		ro |= roFixed
		if src.readOnly == roNone {
			var sb strings.Builder
			_ = src.Encode(&sb)
			raw = sb.String()
		}
	}
	next := &Snapshot{
		text:     text,
		rev:      e.Rev,
		format:   src.format,
		markers:  cur.markers,
		queries:  new(markerQueries),
		log:      cur.log.appended(e),
		readOnly: ro,
		raw:      raw,
	}
	b.cur.Store(next)
	b.maybeRestamp(next)
	b.mu.Unlock()
	b.events.publish(Event{Before: cur, After: next, Entry: e})
	return next.rev, nil
}
