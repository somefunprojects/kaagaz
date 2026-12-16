package view

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/somefunprojects/kaagaz/internal/closegate"
	"github.com/somefunprojects/kaagaz/internal/fileid"
	"github.com/somefunprojects/kaagaz/internal/godecl"
	"github.com/somefunprojects/kaagaz/internal/safego"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/text/history"
	"github.com/somefunprojects/kaagaz/text/rope"
	"github.com/somefunprojects/kaagaz/view/filestore"
	"github.com/somefunprojects/kaagaz/view/mdstyle"
)

// The actors of a file tab. The buffer only compares them.
const (
	Human buffer.ActorID = 1
	Agent buffer.ActorID = 2
)

// SaveState is what the status strip says about the file.
type SaveState uint8

const (
	SaveIdle        SaveState = iota // nothing to report
	SaveSaving                       // a save is in flight
	SaveSaved                        // the last save succeeded
	SaveFailed                       // the last save was refused or failed; Reason says why
	SaveDiskChanged                  // the file is not what was seen: a change being brought in, or (DiskConflict) one the person is asked about
)

// Document is one file open in the editor: its buffer, its undo history and
// its link to a file in a Store. All file access is asynchronous from the
// view's side: Save returns at once and the outcome appears in Status.
//
// The save rule is R39 (DECISIONS, "the save rule"): the person's buffer
// wins every race. Cmd-S writes the text the person saw, atomically; a
// change on disk is brought into the buffer by itself (external.go), beside
// unsaved text and under it where they meet, with a quiet note; the person
// is asked only when nothing can be brought in (the file is gone, or is
// not text any more).
//
// What it knows about the file is a few values and nothing edge-triggered:
// seen, the content loaded, last saved or brought in; disk, a content that
// could not be brought in and is shown to the person; and whether a save,
// reload or merge is in flight (one at a time).
type Document struct {
	// onPanic is the owner's report of a panic on a goroutine the document
	// started (SetOnPanic); nil: safego.Unowned.
	onPanic atomic.Pointer[func(what string, r any, stack []byte)]
	Buf     *buffer.Buffer
	Hist    *history.History
	Path    string // "" for a scratch document
	// md is the markdown structure of the buffer, for editors that style
	// it (markdown.go): made by the first such frame, brought up to date
	// by the edits since, gone with the Document.
	md mdstyle.Doc
	// decls are the top-level declarations of a Go file at one revision,
	// for the sticky header (sticky.go): parsed by the first frame that
	// needs them at that revision, dropped at Close.
	decls godecl.Memo
	Store filestore.Store

	opts buffer.Options

	mu        sync.Mutex
	wake      func()
	fileEntry fileid.Entry // where its file is, for a save to find it again (fileentry.go)
	// at is the write identity (R109, saveidentity.go): the directory the
	// opening read held, and the name in it; one reference, released at
	// Close. away: the path names another file now (asked, awayWhy);
	// awayArmed: the question (below) a save was refused under; the
	// person's next cmd-S while it is still the question writes to the
	// path as it is now.
	at        filestore.At
	away      filestore.Place
	awayWhy   string
	awayArmed uint64
	awayFile  overQ              // clash Overwrite question record: folder entry and content hash as read, cleared with the question
	linked    bool               // the folder held was reached through a link at the name: no read through it is a base, no create goes through it
	reopened  bool               // the folder held was reopened in place of a removed one (reopenRemoved): base moves to its file when a merge commits that file's text
	seen      filestore.Identity // the file as loaded, written or brought in, with its hash
	disk      filestore.Identity // the file as last read, when it could not be brought in: what the person is asked about
	diskRead  bool               // disk is set
	goneSure  bool               // the last look committed found no entry at all: its read none, and a stat of the name (no link followed) through the held folder none (Gone)
	// question names the question the person is asked (DiskConflict): it
	// changes whenever a question is raised that is not the one standing,
	// and when a reload ends one. An answer (cmd-S) holds only for the
	// question it was given to, never for a later one about the same
	// content. answered is the question the last save answered (0: none):
	// after that save failed for another reason, the next one still writes
	// over the content asked about.
	question, answered uint64
	savedRev           buffer.Rev
	writtenRev         buffer.Rev // highest revision actually written to disk by a save (never Reload/Discard/Merge)
	writeSeq           uint64     // incremented only when a real save lands
	state              SaveState
	reason             string
	// failed: why the person's last cmd-S (or reload) was not done, until
	// one is done, whatever happens on disk meanwhile. Status shows it only
	// while the text is not the file's: an undo back to it ends it there.
	failed string
	// saveFailed: failed, of saves alone (a reload or a merge that was not
	// done owes the file nothing): what SaveFailure reads.
	saveFailed string
	note       string // a qualifier of the last successful save
	// overwriteWhy is set when the last save was refused because the file
	// cannot be replaced: the overwrite in place is then on offer.
	overwriteWhy string
	// entry is the file the document is: the directory entry its name
	// resolved to when it was opened or reloaded (filestore.Entry). Every
	// save writes only there (saveRec.entry, Local.Replace refuses
	// otherwise); a look or a merge never moves it.
	entry filestore.Entry
	// base is Rule W's record (R109 amendment, 2026-12-03): the directory
	// entry the buffer's text was last read from or written to. It is set
	// only by an open, a reload's commit, a landed save, the person's
	// answer to the away question and the ghost-equal case (the file holds
	// the buffer's bytes); a look's rebind or a merge never sets it, so
	// they no longer decide where bytes go. A save writes only to base's
	// entry (enterStore under d.mu, Local.Replace under its lock); with no
	// base (ok false: nothing read or written, e.g. a folder missing at
	// open or reload) only by an exclusive create, else it asks.
	base wbase
	// lookOwed: a look gave way to a flight (busy) and is owed when that
	// flight ends (end): a detached save that landed under a discard's
	// reload is then seen (R106), not left for the next event.
	lookOwed bool
	// lookSeq (rule S): bumped by every commit, flight start and end, a
	// question raised or ended, a look's panic, and Close. A look records
	// it at entry and writes only while it is unchanged (lookOKLocked).
	lookSeq uint64
	// ghostSaid: the document took in the file's text whole (an open, a
	// reload) and those bytes were a retired save's (a ghost): GhostNote
	// says so while the file holds them (R106, map path 4).
	ghostSaid filestore.Hash
	inFlight  chan struct{} // non-nil while a save, reload or merge runs; closed when it ends
	flight    Flight        // what inFlight is (closestate.go)
	discard   *discard      // a discard asked and not ended (closestate.go)
	// asked: a save asked for while something was in flight; it is started
	// when that ends, also after Close (pane review 3, independent review).
	asked    *askedSave
	stopWatc func()
	closed   bool
	// gate is the editor's close gate (R98, closegate.go): every flight
	// starts through it, so none starts once a close has decided.
	gate *closegate.Gate
	// The saves, by ticket (R106, saveticket.go): the only memory of each.
	nextTicket uint64
	recs       map[uint64]*saveRec
	told       map[uint64]SaveOutcome // the outcome of the newest saves whose record is dropped
	toldWhy    map[uint64]string

	ext extState // what the merge of a change on disk keeps (external.go)
	// format is how the file is stored (encoding, byte order mark) as last
	// loaded, written or brought in. A save writes it, whatever format
	// the buffer was opened with: an agent's write that drops a BOM is the
	// file's format from then on.
	format buffer.Format

	// reloads counts the reloads asked for: the text they bring is the
	// file's, so editors let go of every enter's-blanks marker when it
	// moves (a reload is committed as the smallest edit, which may not
	// touch the line; autoindent.go).
	reloads atomic.Uint64
	// reloadRevs is the revisions a reload made (Reload): recorded as the
	// person's (Human) so that one undo takes a reload back, they are the
	// disk's for what the person has seen (Editor.SeenAsIs, R84). The
	// newest few; older ones are long behind any painted frame.
	diskMu     sync.Mutex
	reloadRevs []buffer.Rev

	modRev buffer.Rev // Modified's cache: the answer for revision modRev
	modVal bool
	modOK  bool

	// bufferIsAskedLocked's cache: the answer for revision askRev and the
	// asked content askFor (one encoding of the buffer per revision, not
	// one per frame).
	askRev buffer.Rev
	askFor filestore.Hash
	askVal bool
	askOK  bool

	fixedWhy string
}

// NewDocument returns a scratch document holding text, with no file.
func NewDocument(text string, opts buffer.Options) *Document {
	b := buffer.New(rope.FromString(text), opts)
	return &Document{Buf: b, Hist: history.New(b, history.Options{}), opts: opts, format: b.Snapshot().Format()}
}

// NewDocumentBytes returns a scratch document decoded from raw bytes,
// preserving Format.BOM/EOL/Encoding as OpenDocument does, with no file.
func NewDocumentBytes(raw []byte, opts buffer.Options) (*Document, error) {
	b, err := buffer.Open(bytes.NewReader(raw), opts)
	if err != nil {
		return nil, err
	}
	return &Document{Buf: b, Hist: history.New(b, history.Options{}), opts: opts, format: b.Snapshot().Format()}, nil
}

// OpenDocument reads name from store. A missing file opens empty and is
// created by the first save. Bytes that are not valid text open read-only
// (see ReadOnlyReason). When the store can watch files, a change on disk
// is brought in (or asked about) without waiting for a save.
//
// A killed save is not recovered (R43): what it left beside the file is
// deleted here, never offered as text (R34). A crash loses what was not
// saved.
func OpenDocument(ctx context.Context, store filestore.Store, name string, opts buffer.Options) (*Document, error) {
	rctx, bind := filestore.Bind(ctx) // R109: the read and the held folder are one resolution
	taken := false
	owned := false
	var at filestore.At
	defer func() {
		if !owned {
			if !taken {
				at, _ = bind.Take()
			}
			at.Release()
		}
	}()
	data, id, err := store.Read(rctx, name)
	takenAt, aerr := bind.Take()
	at = takenAt
	taken = true
	if err != nil {
		return nil, err
	}
	if errors.Is(aerr, filestore.ErrTooManyDirs) {
		return nil, aerr
	}
	b, err := buffer.Open(bytes.NewReader(data), opts)
	if err != nil {
		return nil, err
	}
	d := &Document{Buf: b, Hist: history.New(b, history.Options{}), Path: name, Store: store, opts: opts, seen: id, entry: id.Entry, base: baseOf(id), linked: id.Linked, format: b.Snapshot().Format(), at: at}
	d.sayGhostLocked(id) // a file reopened after a dropping close may hold that close's save, landed late (R106, map path 4)
	store.RemoveLeftovers(ctx, name)
	if cancel, err := store.Watch(name, d.diskEvent); err == nil {
		d.stopWatc = cancel
	}
	owned = true
	return d, nil
}

// Close stops watching the file and recording history. A save that is
// still running, or was asked for and waits its turn, is waited for: a
// clean exit finishes the person's save. One that fails says so in Status.
// Nothing in flight of a document whose text the person discarded is
// waited for: a save of that text is not theirs any more (R97: the way
// out of a save that hangs), and the discard's own reload of the file
// keeps nothing either (review round 3: a host's Store.Read that hangs held
// the close, and with it StateDir and the Book; R105).
func (d *Document) Close() {
	snap := d.Buf.Snapshot()
	dropped := d.discardedFlightRunning(snap)
	stop := d.closeLocked()
	if stop != nil {
		stop()
	}
	d.Hist.Close()
	if !dropped {
		d.WaitSave()
	}
	d.decls.Drop()
	d.releaseAt() // a save still running holds its own reference (review B1)
}

// SetOnPanic gives the document its owner's report of a panic on a
// goroutine it starts (a save, a reload or merge, a recheck), and its
// buffer's (R100: an embedded editor's host is told; embed stops). Until
// set, safego.Unowned. A flight that panics ends all the same: Status says
// it failed, nothing is left in flight, and the next save tries again.
func (d *Document) SetOnPanic(fn func(what string, r any, stack []byte)) {
	d.onPanic.Store(&fn)
	d.Buf.SetOnPanic(fn)
}

// panicked reports a panic on one of the document's goroutines.
func (d *Document) panicked(what string, r any, stack []byte) {
	if fn := d.onPanic.Load(); fn != nil && *fn != nil {
		(*fn)(what, r, stack)
		return
	}
	safego.Unowned(what, r, stack)
}

// flightPanicked is the handler of a flight's goroutine (a save, a reload,
// a merge): the flight ends as one that failed would (done closed,
// nothing in flight, Status SaveFailed saying why, a save asked for
// meanwhile started), so the person's text stays saveable; then the owner
// is told. Every section of the document's under d.mu unlocks by defer
// (TestDocumentLocksUnlockByDefer), so the panic left the lock free.
func (d *Document) flightPanicked(done chan struct{}) func(what string, r any, stack []byte) {
	return func(what string, r any, stack []byte) {
		why := fmt.Sprintf("Not saved: internal error (%v); your text is kept, save again", r)
		var cleared bool // the flight is taken off: done is closed whatever follows
		var lateLook bool
		var wake func()
		safego.Run("view: ending a flight that panicked", safego.Unowned, func() {
			d.mu.Lock()
			defer d.mu.Unlock()
			if d.inFlight != done {
				return // ended already
			}
			snap := d.Buf.Snapshot()
			d.inFlight, cleared = nil, true
			d.lookSeq++
			if d.state == SaveSaving {
				d.state, d.reason = SaveIdle, ""
			}
			d.failed, d.saveFailed = why, why
			for _, r := range d.recs {
				if r.flight == done && r.outcome == SaveRunning {
					if r.left { // its call was entered: the bytes may be out, in doubt
						r.settle(SaveUnknown, why)
					} else {
						r.settle(SaveRefused, why)
						d.tellLocked(r)
						delete(d.recs, r.ticket)
					}
					r.tell()
				}
			}
			wake = d.wake
			d.startAskedLocked(snap)
			if d.inFlight == nil && d.lookOwed {
				d.lookOwed = false
				lateLook = !d.closed
			}
		})
		if cleared {
			close(done)
			if wake != nil {
				wake()
			}
		}
		d.panicked(what, r, stack)
		if lateLook {
			safego.Go("view: a look owed when a flight panicked", d.panicked, func() {
				d.look(onEvent)
				d.bringIn()
			})
		}
	}
}

// savePanicked is the handler of a save's goroutine. A save still holding
// its flight ends as flightPanicked ends any flight. A retired one that
// gave the flight up (detached) ends as a detached write that returned
// does (review round 3): its store call was entered, so its bytes may be on
// disk and cannot arrive again from it (ghostReturned), and the file is
// looked at (detachedEnd); then the owner is told.
func (d *Document) savePanicked(done chan struct{}, r *saveRec) func(what string, rv any, stack []byte) {
	held := d.flightPanicked(done)
	return func(what string, rv any, stack []byte) {
		var detached bool
		safego.Run("view: ending a retired save that panicked", safego.Unowned, func() {
			d.mu.Lock()
			defer d.mu.Unlock()
			detached = r.detached
		})
		if !detached {
			held(what, rv, stack)
			return
		}
		if r.left {
			ghostReturned(d.Store, d.Path, r, true)
		}
		safego.Run("view: the look after a retired save that panicked", safego.Unowned, d.detachedEnd)
		d.panicked(what, rv, stack)
	}
}

// detachedEnd is the end of a retired save that gave its flight up,
// returned or panicked: nothing of the flight is its own to end; a look as
// a notification's, so its bytes, if they landed, are asked about (a
// ghost).
func (d *Document) detachedEnd() { d.look(onEvent) }

// closeLocked marks d closed and takes its watch's stop.
// discardedFlightRunning reports whether something is in flight on a
// document whose text the person discarded: a save of that text, the
// discard's reload (R97, R105: Close does not wait for it).
func (d *Document) discardedFlightRunning(snap *buffer.Snapshot) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.discardingLocked(snap) && d.inFlight != nil
}

func (d *Document) closeLocked() func() {
	d.mu.Lock()
	defer d.mu.Unlock()
	stop := d.stopWatc
	d.stopWatc, d.closed = nil, true
	d.awayArmed, d.awayFile = 0, overQ{}
	d.lookOwed = false
	d.lookSeq++
	if d.discardingLocked(d.Buf.Snapshot()) {
		d.retireLocked() // a dropping close: its text is no one's, no save of it writes (R106)
	}
	return stop
}

// SetWake registers fn to be called, from any goroutine, when Status
// changes: the view uses it to ask for a frame.
func (d *Document) SetWake(fn func()) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.wake = fn
}

// Source returns the document as a one-item display source.
func (d *Document) Source() DisplaySource { return SingleBuffer{d.Buf} }

// SetFixed makes d read-only for good, whatever its bytes: its buffer
// refuses every edit (command, undo, merge, agent edit), Document.Save
// refuses the save, and reloads still follow what is on disk via
// ReloadReadOnly (staying fixed). ReadOnlyReason says why (or FixedReason
// when why is ""), and keeps the bad-bytes reason when BadBytes is also
// set.
func (d *Document) SetFixed(why string) {
	func() {
		d.mu.Lock()
		defer d.mu.Unlock()
		d.fixedWhy = why
	}()
	d.Buf.Fix()
}

// FixedReason is what ReadOnlyReason says of a document SetFixed made
// read-only: the status strip's word.
const FixedReason = "read-only"

// ReadOnlyReason is "" for an editable document, else why it cannot be
// edited.
// readFixedWhy takes d.mu to read d.fixedWhy (unlock deferred, as TestDocumentLocksUnlockByDefer asks).
func (d *Document) readFixedWhy() string {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.fixedWhy
}

func (d *Document) ReadOnlyReason() string {
	s := d.Buf.Snapshot()
	if !s.ReadOnly() {
		return ""
	}
	var bad string
	if s.BadBytes() {
		bad = badBytesReason(s)
	}
	if s.Fixed() {
		why := d.readFixedWhy()
		if why == "" {
			why = FixedReason
		}
		if bad == "" {
			return why
		}
		if why == FixedReason {
			return bad
		}
		return why + " (" + bad + ")"
	}
	return bad
}

func badBytesReason(s *buffer.Snapshot) string {
	if s.Format().Encoding == buffer.UTF8 {
		return "read-only: not valid UTF-8 (bad bytes shown as �; the file is left as it is)"
	}
	return "read-only: not valid UTF-16 (the file is left as it is)"
}

// Status returns the save state and, for SaveFailed and SaveDiskChanged,
// the reason. It is derived, not the last event: a save in flight, else the
// question about the file, else a cmd-S that was not done while the text
// is not the file's (or there is no file it could be), else the rest.
func (d *Document) Status() (SaveState, string) {
	s := d.Buf.Snapshot()
	d.mu.Lock()
	defer d.mu.Unlock()
	state, reason := d.state, d.reason
	if d.bufferIsAskedLocked(s) {
		state, reason = SaveIdle, "" // the buffer is the asked file's text: nothing to ask (review N5)
	}
	if reason != "" { // the texts below hold the path: built only when there is a reason they could be in (Status runs per document per watch poll)
		if r, ok := strings.CutPrefix(reason, clashOverwriteText(d.Path)); ok && !d.oursLocked(s) {
			reason = clashText(d.Path) + r // nothing of the person's: Overwrite is not offered ("; not saved" kept)
		}
		if why := d.writesBackLocked(s); why != "" && strings.Contains(reason, createHint(d.Path)) {
			reason = why // nothing of the person's: the away question's save is not offered
		}
	}
	if d.failed != "" && state != SaveSaving && (state != SaveDiskChanged || d.ext.pending) &&
		(d.Path == "" || d.Store == nil || s.ReadOnly() || d.oursLocked(s)) {
		return SaveFailed, d.failed
	}
	return state, reason
}

// SaveFailure is why the save the person asked for was not done, "" when
// none is owed: for a close path, which has nobody left to show Status to.
func (d *Document) SaveFailure() string {
	s := d.Buf.Snapshot()
	d.mu.Lock()
	defer d.mu.Unlock()
	if why := d.writesBackLocked(s); why != "" && d.saveFailed != "" {
		return why // nothing of the person's now: a save refuses, and says so (never an answer's words)
	}
	return d.saveFailed // whatever the text is: the file may be gone, or never have been
}

// SaveOwed reports whether a save the person asked for is still to land:
// it runs, waits its turn, or failed (SaveFailure). Such a document is not
// let go of, edited or not.
func (d *Document) SaveOwed() bool {
	owed := func() bool {
		d.mu.Lock()
		defer d.mu.Unlock()
		return d.state == SaveSaving || d.asked != nil || d.inDoubtLocked()
	}()
	return owed || d.SaveFailure() != ""
}

// Unwritten reports whether the text holds what no save will write: it is
// modified, or the person's last save failed, and no save the person asked
// for is under way for this very text (one in flight of this revision, or
// one asked to start when what runs ends). A close that waits for saves
// (R73.1) loses nothing of a document for which it is false (R85).
func (d *Document) Unwritten() bool {
	s := d.Buf.Snapshot()
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.asked != nil || d.savingLocked(s.Rev()) {
		return false
	}
	// the question about the file on disk is up (a change that cannot be
	// brought in, a late write asked about): the buffer's text is not the
	// file's, and closing would lose it
	return d.saveFailed != "" || d.inDoubtLocked() || d.modifiedLocked(s) || d.askingLocked()
}

// SavedNote qualifies the last successful save: "" for an ordinary one,
// else that it went in place, could not be confirmed on the device,
// replaced a change on disk that had not been brought in yet, or wrote the
// person's lines over an agent's change a merge had kept them over.
func (d *Document) SavedNote() string {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.note
}

// OverwriteOffered reports whether the overwrite in place is on offer (a
// save was refused because the file cannot be replaced): the editor's
// notes say so, naming its key for file.overwriteInPlace.
func (d *Document) OverwriteOffered() bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.overwriteWhy != "" && d.writesBackLocked(d.Buf.Snapshot()) == "" // a clean tab's refuses: not offered
}

// Modified reports whether the text differs from the file as last loaded,
// saved or brought in. When a revision of the buffer holds the file's
// text, an ordinary edit counts as a difference without comparing; after
// an undo or redo the texts are compared (as a net change, not byte by
// byte), so undoing back to the saved text clears the flag. When no
// revision holds it (a change on disk was merged beside unsaved typing),
// the text is compared with the file's, once per revision.
func (d *Document) Modified() bool {
	s := d.Buf.Snapshot()
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.modifiedLocked(s)
}

// DiskText returns the text the file is taken to hold, in the buffer's
// form, and the buffer's text now: the saved revision's text, or, when no
// revision holds the file's (a change on disk was merged beside unsaved
// typing), the text kept from that merge. Something that names places in
// the file as it is on disk (a review of the working tree) finds them in
// file and carries them into now (note 12, Revision R2). same reports that
// the two are equal, so that offsets of one are offsets of the other.
func (d *Document) DiskText() (file string, now *buffer.Snapshot, same bool, err error) {
	now = d.Buf.Snapshot()
	d.mu.Lock()
	defer d.mu.Unlock()
	if t, ok := d.fileText(); ok {
		return t, now, ropeIs(now.Text(), t), nil
	}
	if !d.modifiedLocked(now) {
		return now.Text().String(), now, true, nil
	}
	s, err := d.Buf.SnapshotAt(d.savedRev)
	if err != nil {
		return "", now, false, err
	}
	return s.Text().String(), now, false, nil
}

func (d *Document) modifiedLocked(s *buffer.Snapshot) bool {
	if d.bufferIsAskedLocked(s) {
		return false // the file holds exactly this text (R106's general rule, from the buffer's side)
	}
	file, byText := d.fileText()
	if !byText && s.Rev() == d.savedRev || d.ext.isLanding && ropeIs(s.Text(), d.ext.landing) {
		return false
	}
	if d.modOK && d.modRev == s.Rev() {
		return d.modVal
	}
	mod := true
	switch {
	case byText:
		mod = !ropeIs(s.Text(), file)
	default:
		if e, ok := s.Entry(s.Rev()); ok && e.Note != nil && d.savedRev < s.Rev() { // the history's entry: an undo or redo
			if net, err := s.Net(d.savedRev, s.Rev()); err == nil {
				mod = !net.IsEmpty()
			}
		}
	}
	d.modRev, d.modVal, d.modOK = s.Rev(), mod, true
	d.ext.keptOK = false // MergeNote's cache goes with this one
	return mod
}

// ropeIs reports whether r holds exactly the text s.
func ropeIs(r rope.Rope, s string) bool {
	if r.Len() != len(s) {
		return false
	}
	at := 0
	for c := range r.Chunks(0, r.Len()) {
		if s[at:at+len(c)] != c {
			return false
		}
		at += len(c)
	}
	return true
}

// Save starts writing the current text to the file and returns at once;
// Status reports SaveSaving, then the outcome. It reports whether a save
// was started or queued.
//
// R39 (1): the save writes the text the person sees, atomically
// (filestore.Store.Replace), conditional on the file's hash. If the file
// changed since it was last read and the change was not brought in yet,
// the person's text still wins: the save is made over what is there now
// (the other writer's bytes are lost; it re-reads and retries) and the
// saved note says so. Only a file that is found gone stops it, with the
// question (SaveDiskChanged); the next cmd-S then creates it.
//
// A save asked for while a save, reload or merge runs (or the look after
// it) is started when that ends, with the text of that moment; Close waits
// for it. force (cmd-shift-S) is the same save; it is kept for the binding.
//
// A file the person may not write is refused. A file that cannot be
// replaced (other hard links, a directory that cannot be written, ...) is
// refused with the reason, and OverwriteInPlace is then on offer.
func (d *Document) Save(force bool) bool {
	return d.save(force, filestore.Options{}, false)
}

// SaveNoConflict is Save(false) that atomically refuses under d.mu if the
// document has an unmerged disk conflict (DiskConflict), so SaveDocs never
// overwrites or recreates a conflicted file through a TOCTOU race.
func (d *Document) SaveNoConflict() bool {
	return d.save(false, filestore.Options{}, true)
}

// OverwriteInPlace is the explicit, non-atomic save for a file that cannot
// be replaced: its bytes are overwritten where they are. A crash, or
// another program writing at the same moment, can leave a mixture in the
// file, and no copy is kept (R43). It runs only after a save was refused
// for that reason, and reports whether a save was started.
func (d *Document) OverwriteInPlace() bool {
	offered := func() bool {
		d.mu.Lock()
		defer d.mu.Unlock()
		return d.overwriteWhy != ""
	}()
	if !offered {
		return false
	}
	return d.save(false, filestore.Options{Overwrite: true}, false)
}

// overwriteInPlaceSaying is OverwriteInPlace from the person's key: why is
// the refusal of a tab with nothing of theirs (saveSaying).
func (d *Document) overwriteInPlaceSaying() (bool, string) {
	offered := false
	d.locked(func() { offered = d.overwriteWhy != "" })
	if !offered {
		return false, ""
	}
	return d.saveSayingOpt(false, filestore.Options{Overwrite: true})
}

type askedSave struct {
	force      bool
	opt        filestore.Options
	noConflict bool
	// question: the question shown when the person pressed cmd-S (0:
	// none). The queued save is the answer to it if it is still the one
	// asked when the flight ends.
	question uint64
	rec      *saveRec // its ticket, taken when it was asked
}

// SetGate makes g the gate every flight of the document starts through
// (R98): once a close has decided, no save, reload, merge or discard
// starts. Any goroutine.
func (d *Document) SetGate(g *closegate.Gate) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.gate = g
}

// admitLocked admits the start of a flight through the gate; d.mu held.
// The caller installs the flight and then calls the returned leave.
func (d *Document) admitLocked() (leave func(), ok bool) {
	g := d.gate
	if !g.Enter() {
		return nil, false
	}
	return g.Leave, true
}

// askingLocked reports whether the person is asked about the file.
func (d *Document) askingLocked() bool { return d.state == SaveDiskChanged && !d.ext.pending }

// standingLocked reports whether the person is already asked about the
// content id (or, with id nil, about a path that is not a file): a look
// that finds it again raises no new question.
func (d *Document) standingLocked(id *filestore.Identity) bool {
	if !d.askingLocked() {
		return false
	}
	if id == nil {
		return !d.diskRead
	}
	return d.diskRead && id.SameContent(d.disk)
}

// raiseLocked starts a new question unless the one standing is about the
// same thing.
func (d *Document) raiseLocked(id *filestore.Identity) {
	if !d.standingLocked(id) {
		d.question++
		d.awayFile = overQ{}
		d.lookSeq++
	}
}

// startAskedLocked starts the save the person asked for while something
// was in flight, now that it has ended (R39). If the person was asked about
// the file when they pressed cmd-S, and is still asked about the same
// content, the save is the answer and writes over it. A question that is
// new to the person (raised by that flight, or raised again about another
// content) is not answered by it: the save is refused, never silently, the
// question's reason says "not saved", and the next cmd-S is the answer.
// Called with d.mu held.
func (d *Document) startAskedLocked(snap *buffer.Snapshot) {
	a := d.asked
	if a == nil {
		return
	}
	d.asked = nil
	if why := d.writesBackLocked(snap); why != "" {
		d.refuseRecLocked(a, why) // nothing of the person's to answer with: no failure stands
		return
	}
	asking := d.askingLocked()
	answered := asking && a.question != 0 && a.question == d.question
	if asking && !answered && !a.noConflict && !d.discardingLocked(snap) {
		if !strings.HasSuffix(d.reason, "; not saved") {
			d.reason += "; not saved"
		}
		d.failed = "Not saved: the file on disk changed again — save again to keep your text"
		d.saveFailed = d.failed
		d.refuseRecLocked(a, d.failed) // its ticket says so too (Save all, WaitTicket)
		if d.awayShownLocked() && !noOverwriteText(d.Path, d.awayWhy) {
			// R109's prompt: the person has now been refused under it,
			// so their next cmd-S is the answer "keep mine"
			d.awayArmed = d.question
		}
		d.lookSeq++
		return
	}
	d.saveTicketLocked(snap, a.force, a.opt, a.noConflict || !answered, a)
}

// refuseRecLocked settles the ticket of a, a save asked for that is not
// started, as refused (why); a nil a, or one with no ticket, has none to
// settle. d.mu held.
func (d *Document) refuseRecLocked(a *askedSave, why string) {
	if a == nil || a.rec == nil {
		return
	}
	a.rec.settle(SaveRefused, why)
	a.rec.tell()
	d.tellLocked(a.rec)
	delete(d.recs, a.rec.ticket)
}

// saveBeforeLock is a test seam, nil in production: when set, save calls it
// just before acquiring d.mu.
var saveBeforeLock func(d *Document)

func (d *Document) save(force bool, opt filestore.Options, noConflict bool) bool {
	if saveBeforeLock != nil {
		saveBeforeLock(d)
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	snap := d.Buf.Snapshot()
	return d.saveLocked(snap, force, opt, noConflict)
}

// saveSaying is save from the person's key: why is the line the strip
// shows when the save was refused for having nothing of theirs to write.
func (d *Document) saveSaying(force bool) (ok bool, why string) {
	return d.saveSayingOpt(force, filestore.Options{})
}

// saveSayingOpt is saveSaying with the store's options (overwrite in place).
func (d *Document) saveSayingOpt(force bool, opt filestore.Options) (ok bool, why string) {
	if saveBeforeLock != nil {
		saveBeforeLock(d)
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	snap := d.Buf.Snapshot()
	if !d.discardingLocked(snap) && d.Path != "" && d.Store != nil && !snap.ReadOnly() && d.inFlight == nil {
		// saveTicketLocked's cases, in its order
		if why = d.writesBackLocked(snap); why == "" && d.nothingOfYoursLocked(snap) {
			why = nothingOfYours
		}
	}
	ok = d.saveLocked(snap, force, opt, false)
	if ok {
		why = ""
	}
	return ok, why
}

func (d *Document) saveLocked(snap *buffer.Snapshot, force bool, opt filestore.Options, noConflict bool) bool {
	_, ok := d.saveTicketLocked(snap, force, opt, noConflict, nil)
	return ok
}

// saveTicketLocked is saveLocked, returning the save's ticket; a is the
// queued request being started (its ticket was taken when it was asked),
// nil for a new one. A request that is refused here is told so by its
// ticket. d.mu held.
func (d *Document) saveTicketLocked(snap *buffer.Snapshot, force bool, opt filestore.Options, noConflict bool, a *askedSave) (uint64, bool) {
	by := "cmd-S"
	switch {
	case opt.Overwrite:
		by = "overwrite in place"
	case noConflict:
		by = "save all"
	}
	refuse := func(why string) { d.refuseRecLocked(a, why) }
	switch {
	case d.discardingLocked(snap):
		refuse("discarded")
		return 0, false // the person discarded the text: no path writes it
	case noConflict && d.state == SaveDiskChanged && !d.ext.pending:
		refuse("changed on disk")
		return 0, false // SaveDocs never overwrites or recreates a conflicted file
	case d.Path == "" || d.Store == nil:
		d.failed, d.saveFailed = "no file name", "no file name"
		refuse(d.failed)
	case snap.ReadOnly():
		d.failed = "Read-only — cannot save" // and no save failed (SaveFailure)
		refuse(d.failed)
	case d.inFlight != nil:
		// Something is in flight: the save is started when it ends (end).
		if q := d.asked; a == nil && q != nil && q.rec != nil {
			// one asked already: this is the same save (the text is taken
			// when it starts); a person's cmd-S is the stronger request
			if !noConflict {
				q.force, q.opt, q.noConflict, q.rec.by = force, opt, false, by
				if q.question == 0 && d.askingLocked() { // the person is answering the question shown
					q.question = d.question
				}
			}
			return q.rec.ticket, true
		}
		r := d.newTicketLocked(SaveQueued)
		r.by = by
		if a != nil && a.rec != nil {
			r = a.rec
		}
		q := &askedSave{force: force, opt: opt, noConflict: noConflict, rec: r}
		if d.askingLocked() { // the person is answering the question shown
			q.question = d.question
		}
		d.asked = q
		return r.ticket, true
	case d.writesBackLocked(snap) != "":
		// nothing of the person's to write back over an agent's delete or
		// non-text write (R39 as amended 2026-12-10)
		refuse(d.writesBackLocked(snap)) // nothing owed: no failure stands (SaveOwed)
		return 0, false
	case d.nothingOfYoursLocked(snap):
		// nothing of the person's to win with (the front's ruling amending
		// R39 (1)): the change on disk is brought in, never written over
		refuse(nothingOfYours)
		d.bringInLocked(snap)
		return 0, false
	default:
		leave, ok := d.admitLocked()
		if !ok {
			d.failed = "the editor is closing: not saved" // R98: nothing is written once a close has decided
			refuse(d.failed)
			return 0, false
		}
		defer leave()
		if a == nil && d.awayArmed != 0 && !d.awayShownLocked() {
			// rule W: a cmd-S answers the away question only while it is
			// shown; an arm left after the question went (a failed answer,
			// a look that ended it) writes nothing on its own: asked again
			d.awayArmed = 0
			d.lookSeq++
		}
		shown := d.seen
		if d.diskRead && !d.ext.pending && (d.state == SaveDiskChanged || d.answered != 0 && d.answered == d.question && d.oursLocked(snap)) {
			// the person was asked about it (now, or answered already and
			// that save failed for another reason): cmd-S is the answer "mine";
			// an answer counts only while the text that gave it is theirs
			shown = d.disk
			d.answered = d.question
		}
		expect, ok := shown.Expect()
		if !ok {
			d.failed, d.saveFailed = "the file was not read yet", "the file was not read yet"
			refuse(d.failed)
			break
		}
		r := (*saveRec)(nil)
		if a != nil && a.rec != nil {
			r = a.rec
		} else {
			r = d.newTicketLocked(SaveRunning)
			r.by = by
		}
		clean := !d.oursLocked(snap)  // before a save in doubt is retired (oursLocked counts it)
		d.retireOlderLocked(r.ticket) // a save in doubt from before is superseded: its bytes are ghosts
		done := make(chan struct{})
		r.outcome, r.flight, r.snap, r.format, r.entry, r.from = SaveRunning, done, snap, d.format, d.base.entry, d.base
		d.inFlight, d.flight, d.state, d.reason = done, FlightSave, SaveSaving, ""
		d.lookSeq++
		format := d.format
		safego.Go("view: a document's save", d.savePanicked(done, r), func() { d.write(snap, format, expect, opt, noConflict, clean, done, r) })
		return r.ticket, true
	}
	return 0, false
}

// errNothingOfYours: a save of a text with nothing unsaved found the file
// changed under it (nothingOfYours).
var errNothingOfYours = errors.New(nothingOfYours)

// errRetired: the save's ticket was retired (a discard, an undiscard, a
// dropping close) before its write: nothing was written.
var errRetired = errors.New("not written: the text was discarded while the save was under way")

// replaceFile is the one step that makes a save visible on disk: the
// store's conditional replace (R12, R106). It goes ahead only while t is
// the document's current ticket, checked under d.mu immediately before the
// call (which is never made under it: a store may hang). Every attempt of
// a save, its retries included, comes here with the save's own ticket, so
// a retired save never writes, on any path. No other code of view calls
// the store's Replace (replaceguard_test.go). Residual: if the store is
// already inside the call when t is retired, the write may still land;
// write then never records it as the person's save, and the look after it
// sees the change on disk as an outside one (R39).
func (d *Document) replaceFile(ctx context.Context, r *saveRec, expect filestore.Expect, hash filestore.Hash, format buffer.Format, data []byte, opt filestore.Options) (filestore.Result, error) {
	if err := d.enterStore(r, hash, format, expect.Exclusive); err != nil {
		return filestore.Result{}, err
	}
	// The file the save writes is the record's: the document's base when
	// it started (rule W), checked by the store against the folder it
	// writes through (Local.Replace, under its lock), whatever a fresh read
	// of a retry found. An exclusive create has none: nothing may be there.
	if !expect.Exclusive {
		expect.Entry = r.entry
	}
	return d.Store.Replace(ctx, d.Path, expect, hash, data, opt)
}

// errBaseMoved: rule W refused a save at the write: the document's base is
// not the one the save started under (a reload or an answer moved it).
var errBaseMoved = errAway{why: "not saved: this tab's file is not the one the save started from; the text stays here. Save again to write it"}

// enterStore is replaceFile's check, under d.mu: r's ticket is live, and
// the document's base is still the one r writes (rule W: r.entry, or none
// for an exclusive create). Its record then says its store call is
// entered (from here its bytes may be on disk, whatever the store
// answers).
func (d *Document) enterStore(r *saveRec, hash filestore.Hash, format buffer.Format, exclusive bool) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if !d.liveLocked(r.ticket) {
		return errRetired
	}
	switch {
	case d.base.ok != r.from.ok || !sameEntry(d.base.entry, r.from.entry):
		return errBaseMoved // a reload, or another save's landing, moved it
	case r.moved.ok && r.moved.q != 0 && r.moved.q != d.question:
		// the answer to a question no longer standing (retired or
		// overtaken by a later one) writes nothing
		return errBaseMoved
	case r.moved.over && (d.awayFile.q != r.moved.q || !sameEntry(d.awayFile.id.Entry, r.entry)):
		// clash Overwrite answer: only while the recorded identity stands
		return errBaseMoved
	case exclusive:
		if d.base.ok && !r.moved.ok { // a tab with a base creates only as an answer
			return errBaseMoved
		}
	case r.moved.ok:
		// another file than base's: the ghost holding these bytes, or the
		// answer to the question standing now
	case !d.base.ok || !sameEntry(d.base.entry, r.entry):
		return errBaseMoved
	}
	r.left, r.hash, r.format = true, hash, format // a save in doubt that lands later brings its format in
	return nil
}

// clean: snap held nothing of the person's when the save started
// (oursLocked); such a save never writes over a change it finds on disk
// (nothingOfYours).
func (d *Document) write(snap *buffer.Snapshot, format buffer.Format, expect filestore.Expect, opt filestore.Options, noConflict, clean bool, done chan struct{}, r *saveRec) {
	ctx := context.Background()
	var buf bytes.Buffer
	buf.Grow(snap.Text().Len())
	err := encodeAs(&buf, snap, format)
	if err == nil {
		format = formatOf(snap, format) // the written bytes' format, scanned outside the lock
	}
	var res filestore.Result
	hash := sha256.Sum256(buf.Bytes())
	// storeErr is the last answer the store itself gave: a call refused as
	// retired (replaceFile) never reached it and says nothing of the bytes.
	var storeErr error
	replace := func(e filestore.Expect) (filestore.Result, error) {
		res, err := d.replaceFile(ctx, r, e, hash, format, buf.Bytes(), opt)
		if !errors.Is(err, errRetired) && !errors.Is(err, errBaseMoved) {
			storeErr = err
		}
		return res, err
	}
	var at filestore.At
	overAns := false
	if err == nil {
		// R109 step 1: the path still names the identity, or the person's
		// answer rebinds it; else refused, nothing written.
		var moved rebound
		at, expect, moved, err = d.placeForSave(ctx, noConflict, hash, expect, r)
		defer at.Release()
		ctx = filestore.WithAt(ctx, at)
		if moved.ok {
			// the person's answer (or the ghost): the file the path names
			// now is the one this save writes (its directory entry, checked
			// by the store), the base once it lands
			func() {
				d.mu.Lock()
				defer d.mu.Unlock()
				r.entry, r.moved = expect.Entry, moved
			}()
			overAns = moved.over
		}
	}
	var bind *filestore.Binder
	if err == nil && !at.Valid() {
		// No identity yet (its folder did not exist at open): the write
		// holds the folder it resolved, the document's from now on.
		ctx, bind = filestore.Bind(ctx)
		defer func() {
			if bind != nil { // panicked before adoptAt: release the folder it bound
				a, _ := bind.Take()
				a.Release()
			}
		}()
	}
	if err == nil {
		res, err = replace(expect)
	}
	// R39: the file changed under the save and the change was not brought
	// in. The person's text wins: save over what is there now. A file that
	// is gone (and stays gone a moment) or is not text is asked about
	// instead; the next cmd-S, the answer, writes over it.
	over, asked, askWhy := false, filestore.Identity{}, ""
	overText, overHave := "", false // the text of the bytes the R39 loop writes over
	for try := 0; errors.Is(err, filestore.ErrChanged) && !expect.Exclusive && !overAns; try++ {
		if try == 8 {
			err = errors.New("File kept changing during save — try saving again")
			break
		}
		data, id, rerr := d.Store.Read(ctx, d.Path)
		if rerr == nil && !id.Exists && !expect.Absent {
			time.Sleep(settleRead)
			data, id, rerr = d.Store.Read(ctx, d.Path)
			if rerr == nil && !id.Exists {
				asked, askWhy = id, "deleted"
				break
			}
		}
		if rerr == nil && id.Exists && !isText(data, snap, d.opts) {
			asked, askWhy = id, nonTextWhy
			break
		}
		e, ok := id.Expect()
		if rerr != nil || !ok {
			break
		}
		if clean && !(id.Hashed && id.Hash == hash) {
			// nothing of the person's to win with: the look after this
			// save finds the change and it is brought in (a file that
			// holds these very bytes is no change: written again)
			err = errNothingOfYours
			break
		}
		over, expect = true, e
		overText, overHave = textOf(data, d.opts)
		res, err = replace(e) // the same ticket: retired, nothing is written
	}
	if bind != nil {
		d.adoptAt(bind, err, res.Now.Entry, expect.Exclusive, r)
		bind = nil
	}
	var refused *filestore.RefusedError
	if overAns && errors.Is(err, filestore.ErrNeedsOverwrite) {
		why := "cannot be replaced"
		if errors.As(err, &refused) && refused.Why != "" {
			why += " (" + refused.Why + ")"
		}
		err = errAway{why: cannotReplaceText(d.Path, why), noArm: true}
	}
	if overAns && (errors.Is(err, filestore.ErrChanged) || errors.Is(err, filestore.ErrOtherFile)) {
		err = errAway{why: clashChangedText(d.Path), noArm: true, clearDisk: true}
	}
	if errors.Is(err, filestore.ErrOtherFile) || expect.Exclusive && (errors.Is(err, filestore.ErrChanged) || errors.Is(err, fs.ErrNotExist)) {
		// rule W at the store, under its lock: the path is not the file the
		// text was read from (or, with no base, something is there)
		err = errAway{why: "not saved: " + d.Path + " is not the file this tab read its text from (" + err.Error() + "); the text stays here. " + createHint(d.Path)}
	}
	var away errAway
	if errors.As(err, &away) {
		func() {
			d.mu.Lock()
			defer d.mu.Unlock()
			if r.outcome == SaveRetired { // discarded meanwhile: nothing to ask
				if !r.detached {
					d.state, d.reason = SaveIdle, ""
					d.lookSeq++
				}
				return
			}
			d.failed, d.saveFailed = away.why, away.why
			d.ext.pending = false // asked: nothing is brought in under the question (the next look finds it again)
			prev := d.awayFile
			arm := !away.noArm && !d.closed
			d.awayLocked(d.awayPlace(), away.why, arm)
			if arm && away.file.Exists {
				d.awayFile = overQ{q: d.question, id: away.file, rev: prev.rev}
			} else if !arm && away.noArm && !away.clearDisk && d.reopened && d.diskRead && d.disk.Exists && prev.q != 0 && noOverwriteText(d.Path, away.why) {
				d.awayFile = overQ{q: d.question, id: prev.id, rev: prev.rev, noOver: true}
			}
			if away.noArm {
				d.overwriteWhy = ""
			}
			if away.clearDisk {
				d.diskRead = false
			}
			r.settle(SaveRefused, away.why) // refusing the prompt refuses its ticket too
			d.tellLocked(r)
		}()
		if r.detached {
			d.detachedEnd()
			return
		}
		defer d.tellRec(r)
		// No look through the path: what it names is not this document's
		// file (review round 5: a look there merged or marked clean).
		d.end(done)
		return
	}
	if err == nil && askWhy == "" && at.Valid() {
		// R109 step 7: the bytes went through the held folder, to the file
		// the person opened; if the path names another file now, the
		// document is not clean (asked), whatever is at the path.
		if p, perr := at.Where(d.Path); p != filestore.Same {
			why := fmt.Sprintf("saved into the folder this tab opened (%s), but %s now leads elsewhere; marked unsaved. %s", shortDir(at), d.Path, d.awayText(p, at, perr))
			asked := func() bool {
				d.mu.Lock()
				defer d.mu.Unlock()
				if r.outcome == SaveRetired {
					return false // retired meanwhile: its bytes are a ghost (below)
				}
				d.seeLocked(filestore.Identity{Exists: true, Hash: hash, Hashed: true, Size: int64(buf.Len())}, format)
				d.failed, d.saveFailed = why, why
				d.awayLocked(p, why, true)
				// the person's file (the one the path names) was not saved:
				// the ticket says so, as the prompt does
				r.settle(SaveRefused, why)
				d.tellLocked(r)
				return true
			}()
			if asked {
				if r.detached {
					d.detachedEnd()
					return
				}
				defer d.tellRec(r)
				d.end(done)
				return
			}
		}
	}
	why := afterOther
	func() { // unlocked by defer: a panic here leaves d.mu free for the flight's end (flightPanicked)
		d.mu.Lock()
		defer d.mu.Unlock()
		d.lookSeq++
		switch {
		case errors.Is(err, errRetired) || r.outcome == SaveRetired:
			// Retired: the person discarded the text (or undiscarded it, or
			// the document was let go, or a newer save superseded it) while
			// this save was under way. It is never the person's save:
			// nothing is recorded as written. If its call was entered, its
			// bytes are a ghost (saveticket.go): one that the store took is
			// asked about by the merge, never brought in quietly; one
			// refused is none.
			if r.left {
				// by the store's last answer (review N4 b): refused, its
				// bytes are not on disk; taken, or of unknown outcome, the
				// call is over and they cannot arrive again from it
				ghostReturned(d.Store, d.Path, r, storeErr == nil || errors.Is(storeErr, filestore.ErrUnknownOutcome))
			}
			if !r.detached {
				d.state, d.reason = SaveIdle, ""
			}
		case askWhy != "":
			d.ask(asked, askWhy+"; not saved")
			d.failed = "Save failed: file was " + askWhy
			d.saveFailed = d.failed
		case err == nil:
			// rule W: the file written is the text's now (its entry as the
			// store wrote it; an exclusive create's is the first base)
			if e := res.Now.Entry; !e.IsZero() {
				d.base = wbase{entry: e, ok: true}
			} else {
				d.base = wbase{entry: r.entry, ok: true} // none from the store (a host's): unchecked by entry
			}
			d.reopened = false
			d.away, d.awayWhy, d.awayArmed, d.awayFile = filestore.Same, "", 0, overQ{}
			d.state, d.reason, d.note, d.failed, d.saveFailed = SaveSaved, "", "", "", ""
			d.overwriteWhy, d.diskRead = "", false
			// before the merge is cleared: what this save replaced
			overKept := d.overKeptLocked(snap, res, expect, overText, overHave)
			d.ext.haveBase, d.ext.merged = false, false // the file is the person's text
			d.newEpisode()
			switch {
			case res.How == filestore.Overwritten:
				d.note = "in place, not crash-safe"
			case over:
				d.note = "overwrote unmerged disk changes"
			case !res.Durable:
				d.note = "not confirmed on disk"
			}
			d.note = savedNote(d.note, overKept)
			// The store vouches for the file only if it read it back after
			// its last step. Otherwise the hints stay empty, differ from any
			// real file, and the look below reads the disk.
			seen := filestore.Identity{Exists: true, Hash: hash, Hashed: true, Size: int64(buf.Len())}
			if res.Now.Hashed && !res.ChangedSince && res.Now.Hash == hash {
				seen = res.Now
			}
			d.seeLocked(seen, format)
			d.savedAt(snap) // only now: the write has fully succeeded
			d.recordedWrite(snap)
			ghostForgive(d.Store, d.Path, d.base.entry, hash) // a live save landed these bytes: theirs is the person's
			d.ghostSaid = filestore.Hash{}                    // the file is this save's now
			r.settle(SaveLanded, "")
		case errors.Is(err, errNothingOfYours):
			// nothing written, nothing owed: no failure stands (SaveOwed)
			r.settle(SaveRefused, nothingOfYours)
			d.state, d.reason = SaveIdle, ""
		default:
			if errors.Is(err, filestore.ErrUnknownOutcome) {
				r.settle(SaveUnknown, err.Error())
			} else {
				r.settle(SaveRefused, err.Error())
			}
			if errors.As(err, &refused) && errors.Is(err, filestore.ErrNeedsOverwrite) {
				d.overwriteWhy = refused.Why
			}
			d.state, d.reason, d.failed = SaveIdle, "", err.Error()
			d.saveFailed = d.failed
		}
		if askWhy != "" {
			r.settle(SaveRefused, d.failed)
		}
		if r.outcome != SaveUnknown {
			d.tellLocked(r) // its record goes when it is told (tellRec)
		}
		if err == nil && askWhy == "" && r.outcome == SaveLanded && d.seen.Kind != filestore.Absent {
			why = afterSaved
		}
	}()
	if r.detached {
		d.detachedEnd()
		return
	}
	defer d.tellRec(r) // after the flight's end: a waiter finds the document as the save left it
	// After every save result, whatever it was: what does the file hold
	// now? Still "in flight", so no other look and no other save runs; a
	// save asked for meanwhile is remembered (save) and started below.
	d.look(why)
	d.end(done)
}

// end finishes what is in flight: a save asked for meanwhile starts (in
// the same critical section, so that WaitSave never finds the document idle
// between the two, R73.1), and a change on disk found meanwhile is brought
// in.
func (d *Document) end(done chan struct{}) {
	for { // the looks that gave way to this flight, one gave way meanwhile included
		owed := false
		d.locked(func() { owed, d.lookOwed = d.lookOwed, false })
		if !owed {
			break
		}
		d.look(afterOther)
	}
	if d.canMerge(true) {
		d.merge(context.Background(), Agent)
	}
	lateLook := false
	wake := func() func() {
		d.mu.Lock()
		defer d.mu.Unlock()
		snap := d.Buf.Snapshot()
		d.inFlight = nil
		d.lookSeq++
		// A save queued while another op was in flight never auto-confirms a
		// DiskConflict the person had not seen when they pressed cmd-S.
		d.startAskedLocked(snap) // Snapshot takes no lock; refused while discarded
		if d.inFlight == nil {
			d.discardStepLocked(snap) // install FlightDiscard under d.mu before closing done
		}
		if d.inFlight == nil && d.lookOwed {
			// a look gave way after the loop above: owed to no flight now
			d.lookOwed, lateLook = false, !d.closed
		}
		return d.wake
	}()
	close(done)
	if wake != nil {
		wake()
	}
	if lateLook {
		d.look(onEvent)
	}
}

// lookWhy says what a look at the file follows.
type lookWhy uint8

const (
	onEvent    lookWhy = iota // a notification from the store, or a timer
	afterSaved                // a save that the store vouched for: its hints belong to our content
	afterOther                // any other end of a save, reload or merge
)

// Busy reports whether a save, reload or merge is in flight, including the
// look at the file that follows a save (its result is already published
// then: Status says saved).
func (d *Document) Busy() bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.inFlight != nil
}

// WaitSave blocks until no save (or reload, or merge) is in flight.
func (d *Document) WaitSave() {
	for {
		ch := d.flightNow()
		if ch == nil {
			return
		}
		<-ch
	}
}

// flightNow is what is in flight, nil if nothing.
func (d *Document) flightNow() chan struct{} {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.inFlight
}

// diskEvent is the store's change notification: look, and bring in what
// changed (on the store's goroutine).
func (d *Document) diskEvent(filestore.Identity) {
	d.look(onEvent)
	d.bringIn()
}

// CheckDisk looks at the file now, as a notification from the store would.
// A change it finds is brought in by the next notification, by the end of
// what is in flight, or by MergeDisk (a host calls it each frame while
// Status is SaveDiskChanged and CanMergeDisk).
func (d *Document) CheckDisk() { d.look(onEvent) }

// look reads the file and sets the state from what it finds:
//
//   - the content seen (only touched, or changed and changed back): no
//     change; the new hints are adopted;
//   - the content of a save whose outcome was unknown: that save landed;
//   - nothing (deleted) or not a file: the person is asked (SaveDiskChanged,
//     DiskConflict);
//   - any other content: SaveDiskChanged with a change to bring in
//     (external.go: CanMergeDisk), which decides whether it is text.
//
// A look that follows a save runs while that save is still in flight. Any
// other look gives way to what is in flight: its own look comes after.
func (d *Document) look(why lookWhy) {
	if d.Path == "" || d.Store == nil {
		return
	}
	for attempt := 0; ; attempt++ {
		if !d.lookOnce(why, attempt > 0) {
			return
		}
		if why != onEvent || attempt >= 7 {
			// A flight's own look leaves lookOwed for end() to drain; an event
			// look caps retries at 8 and leaves lookOwed set (unless closed)
			// so the next flight end or look drains it.
			return
		}
	}
}

func (d *Document) lookOnce(why lookWhy, retry bool) (stale bool) {
	inSave := why != onEvent
	ctx := context.Background()
	var seq uint64
	var was CloseState // what the dots read before anything of this look (placeForLook's heal included)
	seen, stop := func() (filestore.Identity, bool) {
		d.mu.Lock()
		defer d.mu.Unlock()
		if d.closed {
			return filestore.Identity{}, true
		}
		busy := d.inFlight != nil
		if busy && !inSave {
			d.lookOwed = true // under the lock that saw the flight: its end runs it
			return filestore.Identity{}, true
		}
		if retry && !d.lookOwed {
			return filestore.Identity{}, true // already satisfied by a flight's end or another look
		}
		if !inSave {
			d.lookOwed = false
		}
		seq = d.lookSeq
		was = d.closeStateLocked(d.Buf.Snapshot())
		return d.seen, false
	}()
	if stop {
		return false
	}
	ended := false
	defer func() {
		if !ended {
			d.lookPanicked()
		}
	}()
	at, rel, asked, refused := d.placeForLook(ctx, &seq) // R109: through the identity, or asked
	defer rel()
	if asked {
		ended = true
		return refused
	}
	ctx = filestore.WithAt(ctx, at)
	seen = func() filestore.Identity { // a rebind may have looked
		d.mu.Lock()
		defer d.mu.Unlock()
		return d.seen
	}()
	// A save that the store vouched for, and a stat that shows nothing
	// new: the file need not be read again.
	var id filestore.Identity
	var err error
	read := true
	if why == afterSaved {
		if st, e := d.Store.Stat(ctx, d.Path); e == nil && st.SameHints(seen) {
			id, read = seen, false
		}
	}
	if read {
		_, id, err = d.Store.Read(ctx, d.Path)
	}

	var through filestore.At // the folder the read went through, if it read
	if read {
		through = at
	}
	// No file read: positively none only if the name itself holds no
	// entry. The read above may have followed a link (a dangling one reads
	// as none) and the held folder may be a link's target's, so the name
	// is read again by path with no link followed anywhere (NoLinks): a
	// link on the way or at the name refuses, a missing name reads none.
	absent := false
	if read && err == nil && !id.Exists {
		_, nid, nerr := d.Store.Read(filestore.NoLinks(context.Background()), d.Path)
		absent = nerr == nil && !nid.Exists
	}
	changed, wake, ok, refused := d.lookLanded(inSave, seen, id, err, through, absent, &seq, was)
	ended = true
	if refused {
		return true
	}
	if ok && changed && !inSave && wake != nil {
		wake()
	}
	return false
}

// lookPanicked bumps lookSeq and marks lookOwed when a look panics (unless
// closed) so no older look commits over anything it touched and a later look
// or flight end drains the missed check; writes no state or question.
func (d *Document) lookPanicked() {
	d.mu.Lock()
	defer d.mu.Unlock()
	if !d.closed {
		d.lookSeq++
		d.lookOwed = true
		d.goneSure = false
	}
}

// lookLanded is look's decision, under d.mu: what the file now holds means
// for the document. ok is false when something committed since the look
// began (stale true, lookOwed set) or the document closed (stale false).
//
// through: the folder id was read through, when it was read (rule W: such
// a read that is the whole buffer, through the folder still held, is the
// file the text was read from, its base).
//
// absent: the read found no file and the name holds no entry at all (no
// dangling link); only then may goneSure be set.
func (d *Document) lookLanded(inSave bool, seen, id filestore.Identity, err error, through filestore.At, absent bool, seq *uint64, was CloseState) (changed bool, wake func(), ok, stale bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.closed {
		return false, nil, false, false
	}
	if !d.lookOKLocked(seq) || !inSave && (d.inFlight != nil || d.seen != seen) { // rule S: something committed since this look began
		d.lookRefuseLocked()
		return false, nil, false, true
	}
	defer d.lookWroteLocked(seq)
	d.goneSure = false // every committed look decides it again
	before := [2]any{d.state, d.reason}
	snap := d.Buf.Snapshot()        // what the holds-buffer case decides on and commits
	pre := d.closeStateLocked(snap) // this section's own change, whatever moved since was
	switch {
	case err != nil:
		if errors.Is(err, filestore.ErrNotRegular) {
			d.raiseLocked(nil)
			d.state, d.reason, d.diskRead, d.ext.pending = SaveDiskChanged, "no longer a file", false, false
			// a save queued meanwhile is refused at the flight's end, saying so (startAskedLocked)
		}
	case id.SameContent(d.seen):
		if d.diskRead || !id.SameHints(d.seen) {
			d.newEpisode() // the file moved, if only back to what was seen
		}
		d.seen, d.diskRead, d.ext.pending = id, false, false
		d.baseFromReadLocked(id, through, d.Buf.Snapshot())
		if through.Valid() {
			// the reopened folder's file holds the text the tab read: an
			// empty merge, committed (nothing to bring in). Not after a
			// clash: seen is then the file a merge kept a line of the
			// person's over (ext.haveBase), never shown whole
			d.reopenCommitLocked(id, d.at, d.ext.haveBase)
		}
		if d.state == SaveDiskChanged && !d.awayShownLocked() {
			d.state, d.reason = SaveIdle, "" // changed back (the away question is not about the content: it stands)
		}
		// A save in doubt of the bytes the file holds is owed nothing:
		// landed or not, those bytes are there, and they are the saved
		// revision's (the pair).
		if id.Hashed {
			d.resolveDoubtsLocked(id.Hash)
		}
	case id.Exists && id.Hashed && d.landed(id.Hash) != nil:
		// A save whose answer was lost did reach the file. The text of
		// that save is on disk: its revision is the saved one, whatever
		// the buffer holds now (typed since, undone to before it, ...);
		// Modified compares with it. Saves in doubt from before it are
		// overtaken; those after it may still land.
		x := d.landed(id.Hash)
		x.settle(SaveLanded, "") // in doubt until now: it landed
		if sameBase(d.base, x.from) {
			d.base = baseOf(id) // a landed save (rule W): the file it wrote, as read now
			d.reopened = false
		}
		d.tellLocked(x)
		delete(d.recs, x.ticket)
		ghostForgive(d.Store, d.Path, id.Entry, id.Hash)
		d.newEpisode()
		d.away, d.awayWhy, d.awayArmed, d.awayFile = filestore.Same, "", 0, overQ{}
		d.seeLocked(id, x.format)
		d.diskRead, d.ext.pending = false, false
		d.ext.haveBase, d.ext.merged = false, false // the file is the person's text, of x.snap
		d.savedAt(x.snap)
		d.recordedWrite(x.snap)
		d.state, d.reason, d.note = SaveSaved, "", ""
		if x.ticket == d.nextTicket { // the person's last save was this one
			d.failed, d.saveFailed = "", ""
		}
		d.markSavedIfSame(id.Hash)
	case id.Exists && id.Hashed && d.holdsLocked(snap, id.Hash):
		// Any outside change (another program's write, a late one of any
		// kind) that leaves the file holding exactly the buffer's text:
		// the document is clean as of snap, the snapshot decided on;
		// nothing is asked and nothing claimed (R106: not "saved").
		if holdsDecided != nil {
			holdsDecided(d)
		}
		d.cleanAsFileLocked(id, snap)
		d.baseFromReadLocked(id, through, snap)
		d.reopenCommitLocked(id, through, false)
		if d.baseHeldLocked() {
			d.clearAwayLocked()
		}
	case d.inDoubtLocked():
		// A save's answer was lost and the file holds something else: what
		// it was based on cannot be told, so nothing is brought in.
		d.newEpisode()
		d.ask(id, "a save's outcome is unknown and the file holds something else")
	case !id.Exists:
		d.goneSure = absent // the question asked still stands, or is raised below
		if d.standingLocked(&id) {
			d.disk = id // still the question asked; its reason (e.g. "; not saved") stays
			break
		}
		if !d.diskRead || d.disk.Exists {
			d.newEpisode()
		}
		d.raiseLocked(&id)
		d.disk, d.diskRead, d.ext.pending = id, true, false
		d.state, d.reason = SaveDiskChanged, "deleted"
	default:
		if d.diskRead && id.SameContent(d.disk) && id.SameHints(d.disk) && (d.awayFile.q != d.question || sameEntry(id.Entry, d.awayFile.id.Entry)) {
			break // the person is being asked about this very content
		}
		if d.standingLocked(&id) && (d.awayFile.q != d.question || sameEntry(id.Entry, d.awayFile.id.Entry)) {
			// the same content written again (a new inode, a touch): the
			// question asked still stands, and an answer to it still holds
			d.disk = id
			break
		}
		if !d.ext.pending || !id.SameContent(d.ext.next) || !id.SameHints(d.ext.next) {
			// Not the stay of a content that was looked at before: what
			// the merge observed (read twice, how long it has been there)
			// was observed of another write.
			d.newEpisode()
		}
		d.ext.pending, d.ext.next = true, id
		d.disk, d.diskRead = id, true
		if !d.awayShownLocked() { // an away question shown stays shown while the change is brought in
			d.state, d.reason = SaveDiskChanged, ""
		}
	}
	now := d.closeStateLocked(snap)
	return before != [2]any{d.state, d.reason} || was != now || pre != now, d.wake, true, false
}

// savedAt records snap as the revision whose text the file (seen) holds:
// the saved pair moves together, whatever was typed since snap. When the
// buffer's saved mark is already past snap (it only moves forward: a newer
// revision was confirmed since), no revision can be named, and snap's text
// is kept as the file's, as after a merge beside unsaved text. Called with
// d.mu held, after seen is set.
func (d *Document) savedAt(snap *buffer.Snapshot) {
	d.modOK = false
	if d.Buf.MarkSaved(snap) == nil || !d.seen.Hashed {
		d.savedRev = snap.Rev()
		return
	}
	d.ext.base, d.ext.baseHash, d.ext.haveBase = snap.Text().String(), d.seen.Hash, true
}

// recordedWrite records that a real save of snap landed on disk. Called with
// d.mu held; never called by Reload, Discard, or external Merge.
func (d *Document) recordedWrite(snap *buffer.Snapshot) {
	d.writeSeq++
	if snap.Rev() > d.writtenRev {
		d.writtenRev = snap.Rev()
	}
}

// InDoubt reports whether a save's outcome is still unknown: it may land
// later, or never. Such a file is not saved, whatever its text (a close
// asks; embed's Dirty, Unsaved and Sleep count it).
func (d *Document) InDoubt() bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.inDoubtLocked()
}

// doubt is a save whose outcome the store could not tell: the bytes'
// hash, the snapshot and format they were made from, and its saveSeq.
// landed returns the live save in doubt that wrote the bytes with hash h
// (the newest), or nil. Called with d.mu held.
func (d *Document) landed(h filestore.Hash) *saveRec {
	var x *saveRec
	for _, r := range d.recs {
		if r.outcome == SaveUnknown && r.hash == h && (x == nil || r.ticket > x.ticket) {
			x = r
		}
	}
	return x
}

// markSavedIfSame marks the buffer's current text as saved if it encodes
// (in the file's format) to the bytes with hash h, and reports whether it
// did. Called with d.mu held.
func (d *Document) markSavedIfSame(h filestore.Hash) bool {
	return d.markSavedIfSameAt(d.Buf.Snapshot(), h)
}

// markSavedIfSameAt is markSavedIfSame on snap, the snapshot the caller
// commits with. d.mu held.
func (d *Document) markSavedIfSameAt(snap *buffer.Snapshot, h filestore.Hash) bool {
	var buf bytes.Buffer
	if encodeAs(&buf, snap, d.format) == nil && sha256.Sum256(buf.Bytes()) == h {
		d.savedAt(snap)
		if !d.inDoubtLocked() { // nothing is unsaved; a save in doubt is still owed
			d.failed, d.saveFailed = "", ""
		}
		return true
	}
	return false
}

// encodeAs writes snap's text as a file in format f (its encoding and byte
// order mark; line endings are in the text). A read-only snapshot, and
// one already in that format, writes as Snapshot.Encode does.
// formatOf is the format of snap's text written by encodeAs in f: f's
// encoding and byte order mark, the text's line endings. A read-only
// snapshot writes its file's bytes back: f.
func formatOf(snap *buffer.Snapshot, f buffer.Format) buffer.Format {
	if snap.ReadOnly() {
		return f
	}
	return snap.FormatAs(f)
}

// seeLocked records that the file holds the bytes id names, in format f:
// seen and format always move together, describing the same bytes. d.mu held.
func (d *Document) seeLocked(id filestore.Identity, f buffer.Format) { d.seen, d.format = id, f }

func encodeAs(w io.Writer, snap *buffer.Snapshot, f buffer.Format) error {
	sf := snap.Format()
	if snap.ReadOnly() || sf.Encoding == f.Encoding && sf.BOM == f.BOM {
		return snap.Encode(w)
	}
	bw := bufio.NewWriter(w)
	if f.BOM {
		switch f.Encoding {
		case buffer.UTF16LE:
			bw.WriteString("\xFF\xFE")
		case buffer.UTF16BE:
			bw.WriteString("\xFE\xFF")
		default:
			bw.WriteString("\xEF\xBB\xBF")
		}
	}
	text := snap.Text()
	if f.Encoding != buffer.UTF16LE && f.Encoding != buffer.UTF16BE {
		for c := range text.Chunks(0, text.Len()) {
			bw.WriteString(c)
		}
		return bw.Flush()
	}
	put := func(u uint16) {
		if f.Encoding == buffer.UTF16LE {
			bw.WriteByte(byte(u))
			bw.WriteByte(byte(u >> 8))
		} else {
			bw.WriteByte(byte(u >> 8))
			bw.WriteByte(byte(u))
		}
	}
	for c := range text.Chunks(0, text.Len()) {
		for _, r := range c {
			if r1, r2 := utf16.EncodeRune(r); r1 != utf8.RuneError {
				put(uint16(r1))
				put(uint16(r2))
			} else {
				put(uint16(r))
			}
		}
	}
	return bw.Flush()
}

// Reload replaces the buffer's text by the file's: the person's "load what
// is on disk" (cmd-alt-R), the other answer to the question. It is one
// transaction of the human's, in a group of its own, so one undo brings
// the previous text back. Like Save it returns at once and reports whether
// it started (TryReload says why not).
func (d *Document) Reload() bool { return d.TryReload() == nil }

// ErrSaveUnderWay: a reload asked while a save of the document is under
// way (or queued) is refused, never waited for and never silent: the
// save is the person's and goes on (front ruling 2026-11-26).
var ErrSaveUnderWay = errors.New("reload after the save ends")

// TryReload is Reload, saying why it did not start: ErrSaveUnderWay while
// a save runs or waits its turn, else what else holds the file.
func (d *Document) TryReload() error {
	if d.reloadAs(nil, FlightReload) {
		return nil
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	switch {
	case d.flight == FlightSave && d.inFlight != nil, d.asked != nil:
		return ErrSaveUnderWay
	case d.closed:
		return errors.New("the file is closed: not reloaded")
	case d.inFlight != nil && d.flight == FlightMerge:
		return errors.New("reload after the change on disk is taken in")
	case d.inFlight != nil:
		return errors.New("a reload is under way")
	case d.Path == "" || d.Store == nil:
		return errors.New("no file to reload from")
	}
	return errors.New("the editor is closing: not reloaded") // R98: a close has decided
}

// ReloadSince is Reload for a discard the person asked for at revision
// rev (the close prompt's discard): the file's text replaces the buffer's
// only if the person made no edit since rev. If they have typed since,
// they chose to keep editing: nothing is loaded and nothing is said. An
// edit by another writer (a merge) does not stop it.
func (d *Document) ReloadSince(rev buffer.Rev) bool { return d.reloadAs(&rev, FlightReload) }

// typedSince reports whether the person made an entry after rev in cur.
func typedSince(cur *buffer.Snapshot, rev buffer.Rev) bool {
	for e := range cur.Entries(rev) {
		if e.Actor == Human {
			return true
		}
	}
	return false
}

func (d *Document) reloadAs(since *buffer.Rev, kind Flight) bool {
	return d.inflight(kind, d.reloadFn(since, kind), false) // it retires the saves before it (R106 (6))
}

// reloadAsLocked starts a reload while d.mu is held (used by discardStepLocked
// inside end so FlightDiscard is installed before d.mu is released).
func (d *Document) reloadAsLocked(since *buffer.Rev, kind Flight) bool {
	return d.inflightLocked(kind, d.reloadFn(since, kind))
}

func (d *Document) reloadFn(since *buffer.Rev, kind Flight) func(ctx context.Context) string {
	return func(ctx context.Context) string {
		data, id, err := d.reloadRead(ctx)
		if err != nil {
			return err.Error()
		}
		nb, err := buffer.Open(bytes.NewReader(data), d.opts)
		if err != nil {
			return err.Error()
		}
		ns := nb.Snapshot()
		readOnly := d.Buf.Snapshot().ReadOnly()
		if !readOnly && ns.ReadOnly() {
			return "Could not reload: file is not valid text"
		}
		// The human asked for it: the human's entry, so the human's undo
		// takes it back; a group of its own, so it takes back only this.
		// It replaces the whole text of one revision, so it is made at
		// that revision or not at all (head-only): rebased over a
		// keystroke it would conflict and load nothing. A keystroke that
		// lands first is part of the text replaced, and comes back with
		// the same undo.
		text := ns.Text().String()
		d.reloads.Add(1) // enter's blanks become the file's text (autoindent.go)
		if id.Hashed {   // it is recorded as the file's below
			defer d.bringing(text)()
		} else { // no hash to record it by: nothing may be proven of the buffer meanwhile (HoldsBytes)
			d.locked(func() { d.ext.unhashed = true }) // one flight at a time
			defer d.locked(func() { d.ext.unhashed = false })
		}
		var loaded buffer.Rev // the revision that holds the file's text
		reloadRO := func() (buffer.Rev, string, bool) {
			if since != nil {
				gone := func() bool {
					d.mu.Lock()
					defer d.mu.Unlock()
					gone := kind == FlightDiscard && d.discard == nil
					if !gone && typedSince(d.Buf.Snapshot(), *since) {
						d.discard = nil
						gone = true
					}
					return gone
				}()
				if gone {
					return 0, "", false
				}
			}
			rev, err := d.Buf.ReloadReadOnly(ns)
			if err != nil {
				return 0, err.Error(), false
			}
			d.fromDisk(rev)
			return rev, "", true
		}
		if readOnly {
			var msg string
			var ok bool
			loaded, msg, ok = reloadRO()
			if !ok {
				return msg
			}
		} else {
			for attempt := 0; ; attempt++ {
				cur := d.Buf.Snapshot()
				if since != nil {
					gone := func() bool {
						d.mu.Lock()
						defer d.mu.Unlock()
						gone := kind == FlightDiscard && d.discard == nil
						if !gone && typedSince(cur, *since) {
							d.discard = nil // the person typed since the discard: their text stays, and is theirs
							gone = true
						}
						return gone
					}()
					if gone {
						return ""
					}
				}
				cs, err := change.New(cur.Text().Len(), change.Replace{Start: 0, End: cur.Text().Len(), Text: text})
				if err != nil {
					return err.Error()
				}
				res, err := d.Buf.Apply(buffer.Tx{Actor: Human, Base: cur.Rev(), Changes: cs, Group: buffer.GroupNew, HeadOnly: true})
				if errors.Is(err, buffer.ErrReadOnly) {
					var msg string
					var ok bool
					loaded, msg, ok = reloadRO()
					if !ok {
						return msg
					}
					break
				}
				if err != nil {
					return err.Error()
				}
				if !res.Stale && len(res.Conflicts) == 0 {
					d.fromDisk(res.Rev)
					loaded = res.Rev
					break
				}
				if attempt == 7 {
					// Nothing was loaded: the file is not "seen", and the look
					// that follows finds the change again.
					return "Reload cancelled: file was being edited — try again"
				}
			}
		}
		at, err := d.Buf.SnapshotAt(loaded)
		if err != nil {
			return "not loaded: " + err.Error()
		}
		d.mu.Lock()
		defer d.mu.Unlock()
		d.overwriteWhy = ""                            // the text is the file's now: no refused save's offer stands
		if kind == FlightDiscard || d.discard != nil { // the file's text is loaded: a discard is done
			// The person dropped the text: a save of it in doubt is owed
			// nothing more (it may still land; nothing here can stop it).
			d.discard = nil
		}
		d.newEpisode()
		d.seeLocked(id, ns.Format())
		d.diskRead, d.ext.pending, d.ext.haveBase, d.ext.merged = false, false, false, false
		d.entry = id.Entry  // a reload takes the file the name points to now
		d.base = baseOf(id) // and its text with it (rule W); no folder there: no base
		d.reopened = false
		d.sayGhostLocked(id)
		d.state, d.reason, d.note = SaveIdle, "", ""
		d.question++ // the file's text is loaded: no answer given before holds for a later question
		d.awayFile = overQ{}
		d.lookSeq++             // reload committed (rule S)
		if !d.inDoubtLocked() { // a save in doubt is still owed whatever is loaded
			d.failed, d.saveFailed = "", ""
		}
		// The file's text is the loaded revision's, whatever was typed
		// since it was committed: the pair moves together.
		d.savedAt(at)
		if id.Hashed {
			d.markSavedIfSame(id.Hash)
		}
		return ""
	}
}

// inflight runs fn as saves run: one at a time, followed by a look at the
// file; on the caller's goroutine when wait is set, else on its own. fn
// returns "" or why it failed. It reports whether fn ran or was started.
func (d *Document) inflight(kind Flight, fn func(ctx context.Context) string, wait bool) bool {
	done := func() chan struct{} {
		d.mu.Lock()
		defer d.mu.Unlock()
		if d.Path == "" || d.Store == nil || d.inFlight != nil || d.closed {
			return nil
		}
		leave, ok := d.admitLocked()
		if !ok {
			return nil // R98: a close has decided
		}
		defer leave()
		done := make(chan struct{})
		d.inFlight, d.flight = done, kind
		d.lookSeq++
		if kind == FlightReload {
			// R106 (6): a reload from disk retires the saves before it (a
			// late landing is asked about), here, with the flight
			// installed: before its goroutine can end (review N3)
			d.retireLocked()
		}
		return done
	}()
	if done == nil {
		return false
	}
	run := func() {
		if why := fn(context.Background()); why != "" {
			d.setFailed(why)
		}
		d.look(afterOther)
		d.end(done)
	}
	if wait { // on the caller's goroutine, guarded all the same: the flight ends on a panic
		safego.Run("view: a document's flight (reload or merge)", d.flightPanicked(done), run)
	} else {
		safego.Go("view: a document's flight (reload or merge)", d.flightPanicked(done), run)
	}
	return true
}

// inflightLocked starts an async flight with d.mu already held.
func (d *Document) inflightLocked(kind Flight, fn func(ctx context.Context) string) bool {
	if d.Path == "" || d.Store == nil || d.inFlight != nil || d.closed {
		return false
	}
	leave, ok := d.admitLocked()
	if !ok {
		return false // R98: a close has decided
	}
	defer leave()
	done := make(chan struct{})
	d.inFlight, d.flight = done, kind
	d.lookSeq++
	safego.Go("view: a document's flight (reload or merge)", d.flightPanicked(done), func() {
		if why := fn(context.Background()); why != "" {
			d.setFailed(why)
		}
		d.look(afterOther)
		d.end(done)
	})
	return true
}

// setFailed records why what was in flight failed.
func (d *Document) setFailed(why string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.failed = why
}

// fromDisk records that rev is a reload's (disk) text.
func (d *Document) fromDisk(rev buffer.Rev) {
	d.diskMu.Lock()
	defer d.diskMu.Unlock()
	d.reloadRevs = append(d.reloadRevs[max(0, len(d.reloadRevs)-63):], rev)
}

// FromDisk reports whether revision rev is a reload's: the disk's text,
// though its entry is Human (one undo takes it back). Not the person's
// edit for what he has seen (R84).
func (d *Document) FromDisk(rev buffer.Rev) bool {
	d.diskMu.Lock()
	defer d.diskMu.Unlock()
	return slices.Contains(d.reloadRevs, rev)
}
