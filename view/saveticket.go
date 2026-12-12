package view

import (
	"bytes"
	"context"
	"crypto/sha256"
	"fmt"
	"reflect"
	"sync"

	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/view/filestore"
)

// ---------------------------------------------------------------- the one identity of a save (R106)
//
// A save is known by its ticket and nothing else (the save identity map,
// notes/experiments/save-identity-map-2026-11-26.md). Every save takes a
// ticket when it is asked (queued or started); its record is the only
// memory of it: what it writes, whether its store call was entered (the
// bytes may be on disk whatever the store said), what became of it, and
// whether it was retired. Discard, Undiscard, a dropping close, a reload and
// a newer save starting retire every older ticket. A retired save never
// writes (replaceFile), never holds the flight (it gives up the slot when
// retired), and is never "saved": if its bytes reach the disk anyway (the
// store was already inside its call), they are a ghost: the disk holding
// exactly the buffer's text is clean, as after any change (H8 ruling);
// anything else the merge asks about rather than bring in quietly (R39,
// the front's ruling (ii)). Ghosts outlive the document: a dropping close
// is one of the retiring acts.

// SaveOutcome is what became of one save, by its ticket.
type SaveOutcome uint8

const (
	SaveQueued  SaveOutcome = iota + 1 // asked while something runs; starts when it ends
	SaveRunning                        // its write is under way
	SaveLanded                         // written: the file held its text when the store answered
	SaveRefused                        // not written: why says why
	SaveUnknown                        // the store could not say (in doubt, h8)
	SaveRetired                        // discarded, undiscarded, superseded or let go before it was known: never the person's save
)

func (o SaveOutcome) String() string {
	return [...]string{"", "queued", "running", "landed", "refused", "unknown", "retired"}[o]
}

// saveRec is one save's record. Guarded by the document's mu.
type saveRec struct {
	ticket   uint64
	by       string         // what asked for it: "cmd-S", "save all" (SaveDocs: a close, the host), "overwrite in place"
	hash     filestore.Hash // of the bytes its write sends (zero until it starts)
	snap     *buffer.Snapshot
	format   buffer.Format
	entry    filestore.Entry // the file it writes: the document's directory entry when it started (replaceFile)
	from     wbase           // the document's base when it started: it writes only while that stands (enterStore)
	moved    rebound         // it writes another file than from's: an answer, or a ghost (placeForSave)
	outcome  SaveOutcome
	why      string
	left     bool          // its store call was entered: the bytes may be on disk, whatever was answered
	detached bool          // retired while running: it gave up the flight slot; its goroutine still runs
	flight   chan struct{} // the flight it held while running
	known    chan struct{} // closed once its outcome is known (unknown included) or it is retired
	isKnown  bool          // known is closed
}

// final reports whether r's outcome can no longer change (unknown can:
// it lands, or is retired).
func (r *saveRec) final() bool {
	return r.outcome == SaveLanded || r.outcome == SaveRefused || r.outcome == SaveRetired
}

// settle records r's outcome; it is told (WaitTicket returns) by tell,
// once what it ran in has ended.
func (r *saveRec) settle(o SaveOutcome, why string) {
	if r.final() {
		return
	}
	r.outcome, r.why = o, why
}

// tell lets WaitTicket return for r: its outcome is known and nothing of
// it runs on the document any more (its flight ended, or it was retired
// or refused before it ran). d.mu held.
func (r *saveRec) tell() {
	if !r.isKnown {
		r.isKnown = true
		close(r.known)
	}
}

// newTicketLocked takes a new ticket and makes its record. d.mu held.
func (d *Document) newTicketLocked(o SaveOutcome) *saveRec {
	if d.recs == nil {
		d.recs = map[uint64]*saveRec{}
	}
	d.nextTicket++
	r := &saveRec{ticket: d.nextTicket, outcome: o, known: make(chan struct{})}
	d.recs[r.ticket] = r
	return r
}

// liveLocked reports whether ticket t may still write: its save is queued
// or running and not retired. d.mu held.
func (d *Document) liveLocked(t uint64) bool {
	r := d.recs[t]
	return r != nil && (r.outcome == SaveQueued || r.outcome == SaveRunning)
}

// retireLocked retires every ticket given so far (Discard, Undiscard, a
// dropping close): none of their saves writes from now; a save under way
// gives up the flight slot (a new cmd-S need not wait for a store that
// hangs); a save in doubt, or under way with its store call entered, leaves
// its bytes as a ghost of the file. d.mu held.
func (d *Document) retireLocked() {
	for _, r := range d.recs {
		d.retireRecLocked(r)
	}
}

// retire is retireLocked under d.mu.
func (d *Document) retire() {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.retireLocked()
}

// inDoubtLocked reports whether a live save's outcome is unknown (h8):
// what "a save in doubt" is, read from the records. d.mu held.
func (d *Document) inDoubtLocked() bool {
	for _, r := range d.recs {
		if r.outcome == SaveUnknown {
			return true
		}
	}
	return false
}

// savingLocked reports whether a live save of revision rev is running:
// what "a save of the text as it is now is under way" is. d.mu held.
func (d *Document) savingLocked(rev buffer.Rev) bool {
	for _, r := range d.recs {
		if r.outcome == SaveRunning && !r.detached && r.snap != nil && r.snap.Rev() == rev {
			return true
		}
	}
	return false
}

// resolveDoubtsLocked: the file holds bytes h, which a live save in doubt
// wrote: that save is owed nothing (landed or not, those bytes are there,
// and they are its revision's). d.mu held.
func (d *Document) resolveDoubtsLocked(h filestore.Hash) {
	for _, r := range d.recs {
		if r.outcome == SaveUnknown && r.hash == h {
			r.settle(SaveLanded, "")
			d.tellLocked(r)
			delete(d.recs, r.ticket)
		}
	}
}

// retireOlderLocked retires the tickets before t (a newer save starting:
// a save in doubt from before it is superseded). d.mu held.
func (d *Document) retireOlderLocked(t uint64) {
	for _, r := range d.recs {
		if r.ticket < t {
			d.retireRecLocked(r)
		}
	}
}

func (d *Document) retireRecLocked(r *saveRec) {
	switch r.outcome {
	case SaveQueued:
		r.settle(SaveRetired, "")
		r.tell()
	case SaveRunning:
		if d.inFlight != nil && d.inFlight == r.flight {
			// give up the slot: the write goroutine, when the store answers,
			// finds itself detached and records nothing as the person's
			d.inFlight, d.flight = nil, FlightNone
			d.lookSeq++
			if d.state == SaveSaving {
				d.state, d.reason = SaveIdle, ""
			}
			r.detached = true
			close(r.flight)
		}
		r.settle(SaveRetired, "")
		if r.left {
			r.snap = nil // a ghost keeps no text: what it wrote is r.hash
			ghostAdd(d.Store, d.Path, r, false)
		}
		r.tell()
	case SaveUnknown:
		r.outcome = SaveRetired
		d.lookSeq++
		r.snap = nil
		ghostAdd(d.Store, d.Path, r, true) // its call answered (unknown): it cannot arrive again from it (review N4 a)
		r.tell()
	}
	if r.outcome == SaveLanded || r.outcome == SaveRefused || r.outcome == SaveRetired {
		d.tellLocked(r)
		delete(d.recs, r.ticket) // its outcome is told; nothing more is remembered of it here (ghosts are kept apart)
	}
}

// SaveTicket is Save(false) that returns the save's ticket (0 when no save
// was asked). noConflict is SaveNoConflict's. Any goroutine.
func (d *Document) SaveTicket(noConflict bool) (uint64, bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	snap := d.Buf.Snapshot()
	return d.saveTicketLocked(snap, false, filestore.Options{}, noConflict, nil)
}

// Outcome is what became of the save with ticket t, and why when it was
// refused. A ticket the document does not know (told and forgotten, or
// never given) is SaveRetired. Any goroutine.
func (d *Document) Outcome(t uint64) (SaveOutcome, string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	r := d.recs[t]
	if r == nil {
		if t != 0 && d.told[t] != 0 {
			return d.told[t], d.toldWhy[t]
		}
		return SaveRetired, ""
	}
	return r.outcome, r.why
}

// WaitTicket waits until the outcome of ticket t is known or ctx ends, and
// returns it (SaveQueued or SaveRunning if ctx ended first). Any goroutine.
func (d *Document) WaitTicket(ctx context.Context, t uint64) (SaveOutcome, string) {
	d.mu.Lock()
	r := d.recs[t]
	d.mu.Unlock()
	if r != nil {
		select {
		case <-r.known:
		case <-ctx.Done():
		}
	}
	return d.Outcome(t)
}

// tellRec tells r's outcome under d.mu; a final one's record goes (Outcome
// answers from told).
func (d *Document) tellRec(r *saveRec) {
	d.mu.Lock()
	defer d.mu.Unlock()
	r.tell()
	if r.final() {
		delete(d.recs, r.ticket)
	}
}

// tellLocked keeps the final outcome of r after its record is dropped, so
// Outcome still answers for it (bounded: the newest few). d.mu held.
func (d *Document) tellLocked(r *saveRec) {
	if d.told == nil {
		d.told, d.toldWhy = map[uint64]SaveOutcome{}, map[uint64]string{}
	}
	d.told[r.ticket], d.toldWhy[r.ticket] = r.outcome, r.why
	for k := range d.told {
		if k+64 < r.ticket {
			delete(d.told, k)
			delete(d.toldWhy, k)
		}
	}
}

// holdsLocked reports whether bytes with hash h are snap's text in the
// file's format. Whoever acts on a true answer commits snap, the very
// snapshot decided on, in the same d.mu section (typing takes no d.mu: a
// keystroke after snap stays unsaved). d.mu held.
func (d *Document) holdsLocked(snap *buffer.Snapshot, h filestore.Hash) bool {
	var buf bytes.Buffer
	return encodeAs(&buf, snap, d.format) == nil && sha256.Sum256(buf.Bytes()) == h
}

// bufferIsAskedLocked reports whether the person is asked about a file
// content that is exactly s's text: then nothing differs (an undo back to
// it, typing it): the document is clean and the question has nothing to
// ask (R106's general rule, from the buffer's side). d.mu held.
func (d *Document) bufferIsAskedLocked(s *buffer.Snapshot) bool {
	if d.state != SaveDiskChanged || !d.diskRead || !d.disk.Exists || !d.disk.Hashed {
		return false
	}
	if d.askOK && d.askRev == s.Rev() && d.askFor == d.disk.Hash {
		return d.askVal
	}
	var buf bytes.Buffer
	v := encodeAs(&buf, s, d.format) == nil && sha256.Sum256(buf.Bytes()) == d.disk.Hash
	d.askRev, d.askFor, d.askVal, d.askOK = s.Rev(), d.disk.Hash, v, true
	return v
}

// cleanAsFileLocked: the file id holds exactly snap's text (holdsLocked,
// in this d.mu section): the document is clean as of snap, the file's text
// is snap's, and nothing is asked or claimed (not "saved": no save of ours
// is said to have written it). The general rule of every outside change
// (R106). d.mu held.
func (d *Document) cleanAsFileLocked(id filestore.Identity, snap *buffer.Snapshot) {
	d.newEpisode()
	d.awayFile = overQ{}
	d.seeLocked(id, formatOf(snap, d.format)) // the file holds snap's text in d.format (holdsLocked)
	d.disk, d.diskRead, d.ext.pending = filestore.Identity{}, false, false
	d.ext.haveBase, d.ext.merged = false, false
	d.state, d.reason, d.note = SaveIdle, "", ""
	d.savedAt(snap)
	if !d.inDoubtLocked() {
		d.failed, d.saveFailed = "", ""
	}
	d.lookSeq++
}

// ---------------------------------------------------------------- ghosts

// A ghost is a retired save whose store call was entered: its bytes may be
// on disk, or arrive later, whatever the store answered. The book holds the
// retired records themselves (R106, the front's ruling (ii)): a ghost is
// recognised by its record, which says what it wrote (r.hash, set when its
// call was entered, never changed after), never by a hash kept loose.
// One check reads the book, in the merge (the one place a change on disk is
// brought in without the person; a look leaves to it any change it cannot
// call clean). It runs after the general rule (the disk holding exactly
// the buffer's text is clean, nothing asked or claimed) and can only turn
// a silent merge into a question: discarded or superseded text is never
// merged back silently.
//
// A record stands for one landing, so it leaves the book once that landing
// is accounted for: its store call refused (ghostReturned), a live save of
// the file landed (ghostForgive), or its call answered and its bytes were
// asked about once, in either order (ghostReturned, ghostAsked). Until then identical bytes written by
// someone else cannot be told from it (content is all the disk shows):
// they are asked about rather than merged, a question, never lost text.
// Kept per store and file, for the process: a dropping close is one of the
// retiring acts, and the file reopened is a new document.

// ghostKey is a store and a file, process-wide: any document of the file
// on that store finds the ghost, a next Editor's included (ghostKeyOf).
// The store is the key itself when its value is comparable (a pointer:
// that store, held by the book while it has ghosts, so a store's address
// is never taken for another's); one that is not is named by its type
// (filestore.Local, whose OnPanic is a func: its paths name files on the
// one disk).
type ghostKey struct {
	store any
	file  string
}

// ghostKeyOf is the book's key for the file name of store s, whose
// directory entry is e (zero from a store that gives none). The store is
// unwrapped to the host's own (Unwrap: embed's wrapper is per Editor, the
// host's store is not), and the file is its directory entry when known
// (the same file under any spelling, a link's included), else its name.
func ghostKeyOf(s filestore.Store, name string, e filestore.Entry) ghostKey {
	for {
		u, ok := s.(interface{ Unwrap() filestore.Store })
		if !ok || u.Unwrap() == nil {
			break
		}
		s = u.Unwrap()
	}
	file := "name:" + name
	if !e.IsZero() {
		file = fmt.Sprintf("entry:%d:%d:%s", e.Dev, e.Ino, e.Name)
	}
	return ghostKey{storeKey(s), file}
}

// ghost is a retired record in the book. rec is never written once in it
// (retired is final; its hash was set before).
type ghost struct {
	rec      *saveRec
	returned bool // its store call has answered: these bytes cannot arrive again
	asked    bool // the person was asked about these bytes on disk
}

var ghosts = struct {
	sync.Mutex
	m map[ghostKey][]ghost
}{m: map[ghostKey][]ghost{}}

// storeKey is a store's part of a ghost's key.
func storeKey(s filestore.Store) any {
	if s == nil {
		return nil
	}
	// The value's own comparability, not its type's: a wrapper struct
	// (embed's hostStore) is of a comparable type and may hold, in an
	// interface field, a store that is not (a Local with OnPanic set);
	// hashing it would panic.
	if reflect.ValueOf(s).Comparable() {
		return s
	}
	return fmt.Sprintf("%T", s)
}

// ghostAdd puts r in the book: retired (final) and its store call entered
// (r.left, r.hash set), by both callers in retireRecLocked. Its document's
// d.mu held.
// returned: its store call has already answered (a save in doubt).
func ghostAdd(s filestore.Store, path string, r *saveRec, returned bool) {
	ghosts.Lock()
	defer ghosts.Unlock()
	k := ghostKeyOf(s, path, r.entry)
	for _, g := range ghosts.m[k] {
		if g.rec == r {
			return
		}
	}
	ghosts.m[k] = append(ghosts.m[k], ghost{rec: r, returned: returned})
}

// ghostReturned records that a retired save's store call answered: refused
// (its bytes are not on disk: no ghost) or not (they may be: kept, but they
// cannot arrive again).
func ghostReturned(s filestore.Store, path string, r *saveRec, wrote bool) {
	ghosts.Lock()
	defer ghosts.Unlock()
	k := ghostKeyOf(s, path, r.entry)
	gs := ghosts.m[k][:0]
	for _, g := range ghosts.m[k] {
		if g.rec == r {
			if !wrote || g.asked {
				continue // not on disk, or its one landing was asked about
			}
			g.returned = true
		}
		gs = append(gs, g)
	}
	if len(gs) == 0 {
		delete(ghosts.m, k) // the store is no longer held
		return
	}
	ghosts.m[k] = gs
}

// ghostOf is the retired save whose bytes the file holds (its hash h; e,
// its directory entry as read), or nil: the record that wrote them.
//
// A save that started with no entry (rule W, no base: an exclusive
// create) is in the book by the path's name, and the file it made is read
// with an entry: found under either.
func ghostOf(s filestore.Store, path string, e filestore.Entry, h filestore.Hash) *saveRec {
	ghosts.Lock()
	defer ghosts.Unlock()
	for _, k := range ghostKeysOf(s, path, e) {
		for _, g := range ghosts.m[k] {
			if g.rec.hash == h {
				return g.rec
			}
		}
	}
	return nil
}

// ghostKeysOf is the book's keys a file read with entry e may be under:
// its entry's, and its name's (ghostOf).
func ghostKeysOf(s filestore.Store, path string, e filestore.Entry) []ghostKey {
	k := ghostKeyOf(s, path, e)
	if e.IsZero() {
		return []ghostKey{k}
	}
	return []ghostKey{k, ghostKeyOf(s, path, filestore.Entry{})}
}

// ghostAsked: the person was asked about r's bytes on disk. Once r's store
// call has also answered (before or after), its one landing is accounted
// for and r leaves the book: the same bytes written later are someone
// else's, merged as any change. Asked before the answer, r's own bytes
// may land after: they are the very bytes the person was asked about.
func ghostAsked(s filestore.Store, path string, r *saveRec) {
	ghosts.Lock()
	defer ghosts.Unlock()
	k := ghostKeyOf(s, path, r.entry)
	gs := ghosts.m[k][:0]
	for _, g := range ghosts.m[k] {
		if g.rec == r {
			if g.returned {
				continue
			}
			g.asked = true
		}
		gs = append(gs, g)
	}
	if len(gs) == 0 {
		delete(ghosts.m, k)
		return
	}
	ghosts.m[k] = gs
}

// ghostForgive is a live save of the file that landed bytes h: a ghost of
// the same bytes is the person's again, and ghosts whose call has answered
// cannot arrive any more.
func ghostForgive(s filestore.Store, path string, e filestore.Entry, h filestore.Hash) {
	ghosts.Lock()
	defer ghosts.Unlock()
	for _, k := range ghostKeysOf(s, path, e) {
		gs := ghosts.m[k][:0]
		for _, g := range ghosts.m[k] {
			if g.rec.hash != h && !g.returned {
				gs = append(gs, g)
			}
		}
		if len(gs) == 0 {
			delete(ghosts.m, k)
			continue
		}
		ghosts.m[k] = gs
	}
}

// sayGhostLocked: the document takes the file's text whole (an open, a
// reload, a discard's reload). If those bytes are a retired save's (a
// ghost: text the person discarded or replaced, landed late), nothing is
// there to choose between (the buffer is the file), so it is said plainly
// (GhostNote) rather than kept silently (R106, map path 4); the record's
// landing counts as asked about. d.mu held, or d not yet shared.
func (d *Document) sayGhostLocked(id filestore.Identity) {
	d.ghostSaid = filestore.Hash{}
	if !id.Exists || !id.Hashed {
		return
	}
	if r := ghostOf(d.Store, d.Path, id.Entry, id.Hash); r != nil {
		d.ghostSaid = id.Hash
		ghostAsked(d.Store, d.Path, r)
	}
}

// GhostNote is said while the file holds the bytes of a save the person
// discarded or replaced, as the document took them in (sayGhostLocked):
// "" otherwise, and once a save of the person's lands or the file changes.
func (d *Document) GhostNote() string {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.ghostSaid == (filestore.Hash{}) || !d.seen.Hashed || d.seen.Hash != d.ghostSaid {
		return ""
	}
	return ghostSaidWhy
}

const ghostSaidWhy = "this file was last written by a save you discarded or replaced"

// ghostWhy is the question's reason for a ghost found on disk.
const ghostWhy = "holds the text of a save that was discarded or superseded, which reached the disk late"
