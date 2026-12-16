package view

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/view/filestore"
)

// R109: a document's write identity is the directory its opening read
// held (filestore.At) and its name there. Every read, stat and save of
// the file goes through it; Where says whether the path the person sees
// still names it. Design: notes/design/r109-save-identity.md.

// wbase is Rule W's record (Document.base): the directory entry the
// buffer's text was last read from or written to; ok false: none.
type wbase struct {
	entry filestore.Entry
	ok    bool
}

// baseOf is the base a read of id gives: the file's directory entry, when
// the read found a file. A file a store gives no entry for (a host's or a
// remote store) is a base all the same, unchecked by entry, as before rule
// W. A read that found no file (a new file's tab, a folder missing) gives
// no base, whatever folder is there: the text was read from no file, so
// the next save creates exclusively, or asks on a store that cannot
// (notes/to-host-2026-12-02.md; independent review, a file that appears at the
// name is never written over unread).
func baseOf(id filestore.Identity) wbase {
	if id.Exists {
		return wbase{entry: id.Entry, ok: true}
	}
	return wbase{}
}

// baseFromReadLocked: id was read through the folder through, still the
// one held, and snap (the snapshot the caller committed in this d.mu
// section) is that file's whole text, unmodified: it is the file the text
// was last read from, the base (rule W, R109 amendment: base moves only on
// a read through the held folder that becomes the whole buffer). d.mu held.
//
// A read through a link at the name (the folder held was reached by one)
// is never a base: a link asks.
func (d *Document) baseFromReadLocked(id filestore.Identity, through filestore.At, snap *buffer.Snapshot) {
	// An empty file never gives a tab with no base its first one: it is
	// what another program's create is before its write (third review
	// re-check), so that tab's next save still creates exclusively.
	if through.Valid() && through == d.at && !d.linked && !id.Linked && id.Exists && (d.base.ok || id.Size > 0) && !d.modifiedLocked(snap) {
		d.base = baseOf(id)
	}
}

// sameBase: both none, or one directory entry.
func sameBase(a, b wbase) bool {
	return a.ok == b.ok && sameEntry(a.entry, b.entry)
}

// sameEntry: one directory entry, or both none.
func sameEntry(a, b filestore.Entry) bool {
	if a.IsZero() || b.IsZero() {
		return a.IsZero() && b.IsZero()
	}
	return a.Same(b)
}

// held returns the document's identity with a reference for one
// operation, and the release (both no-ops for a document with none).
func (d *Document) held() (filestore.At, func()) {
	d.mu.Lock()
	defer d.mu.Unlock()
	a := d.at
	if !a.Valid() || !a.Acquire() {
		return filestore.At{}, func() {}
	}
	return a, a.Release
}

// HeldAt is the document's identity, for its owner's tab matching (ui:
// a tab switch re-resolves and compares). No reference is taken: compare
// only.
func (d *Document) HeldAt() filestore.At {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.at
}

// rebind reads the path as it resolves now and makes the directory that
// read held the document's identity (the old one released). ok is false
// when the read held none (no folder there, or not a local disk); the
// identity is then unchanged.
func (d *Document) rebind(ctx context.Context) (data []byte, id filestore.Identity, ok bool, err error) {
	data, id, ok, _, err = d.rebindWhy(ctx, nil, nil)
	return data, id, ok, err
}

// rebindWhy is rebind, and noDir: the read was of a local disk that has
// no folder at the path (filestore.ErrNoFolder); false with ok false: the
// store binds nothing (a host's or a remote store). cond, when not nil, is
// checked under d.mu where the folder is made the identity (errRetired
// when false, nothing changed).
func (d *Document) rebindWhy(ctx context.Context, seq *uint64, cond func() bool) (data []byte, id filestore.Identity, ok, noDir bool, err error) {
	rctx, b := filestore.Bind(ctx)
	taken := false
	defer func() {
		if !taken { // the read panicked: the folder it bound is nobody's
			a, _ := b.Take()
			a.Release()
		}
	}()
	data, id, err = d.Store.Read(rctx, d.Path)
	a, berr := b.Take()
	taken = true
	if err != nil || !a.Valid() {
		a.Release()
		return data, id, false, errors.Is(berr, filestore.ErrNoFolder), err
	}
	if err := d.setAtSeq(a, id.Entry, seq, cond, func() { d.linked, d.reopened = id.Linked, false; d.awayFile = overQ{} }); err != nil {
		return data, id, false, false, err
	}
	return data, id, true, false, nil
}

// errClosed: the document was closed while an operation ran.
var errClosed = errors.New("the document was closed")

// errStale: a look was refused because something committed since it began (rule S).
var errStale = errors.New("stale look")

// lookOKLocked (rule S): nothing committed since the look holding seq
// began (nil: not a look). d.mu held.
func (d *Document) lookOKLocked(seq *uint64) bool {
	return seq == nil || *seq == d.lookSeq
}

// lookWroteLocked: a commit landed (or the look holding seq committed);
// any other look is stale from now. d.mu held.
func (d *Document) lookWroteLocked(seq *uint64) {
	d.lookSeq++
	if seq != nil {
		*seq = d.lookSeq
	}
}

// lookRefuseLocked: a look was refused because lookSeq moved (rule S).
// Unless the document is closed, mark lookOwed so it runs again (when a
// running flight ends, or on look's retry loop if no flight runs). d.mu held.
func (d *Document) lookRefuseLocked() {
	if !d.closed {
		d.lookOwed = true
	}
}

// setAt makes a the document's identity (its reference taken over), the
// old one released; false, and a released, when the document is closed:
// Close released its identity and nothing may hold one after (review round
// 7: a look's rebind racing Close leaked the folder). Every assignment of
// d.at but Close's goes through here.
func (d *Document) setAt(a filestore.At, e filestore.Entry) bool {
	return d.setAtSeq(a, e, nil, nil, nil) == nil
}

// setAtSeq is setAt with optional rule S guard (seq: refused with errStale
// and lookOwed set when something committed since the look began) and optional
// condition cond (refused with errRetired when false), then tail under the
// same d.mu. On any refusal, a is released.
func (d *Document) setAtSeq(a filestore.At, e filestore.Entry, seq *uint64, cond func() bool, tail func()) error {
	var old filestore.At
	err := func() error {
		d.mu.Lock()
		defer d.mu.Unlock()
		if d.closed {
			return errClosed
		}
		if !d.lookOKLocked(seq) {
			d.lookRefuseLocked()
			return errStale
		}
		if cond != nil && !cond() {
			return errRetired
		}
		old = d.at
		d.at = a
		if !e.IsZero() {
			d.entry = e // the save's directory entry follows the folder held (filestore.Expect.Entry)
		}
		if tail != nil {
			tail()
		}
		d.lookWroteLocked(seq)
		return nil
	}()
	if err != nil {
		a.Release()
		return err
	}
	old.Release()
	return nil
}

// clearOverQLocked drops the clash Overwrite record. While the tab is still
// reopened, clearing overQ also drops d.diskRead so the next look re-reads
// the file instead of breaking on the old d.disk and leaving the tab stuck.
// d.mu held.
func (d *Document) clearOverQLocked() {
	if d.reopened && d.awayFile.q != 0 {
		d.diskRead = false
	}
	d.awayFile = overQ{}
}

// clearAwayAllLocked forgets any finding that the path names another
// folder, and the armed answer: the person chose the path's file (a
// reload, a discard), so the next save asks again if it still differs.
func (d *Document) clearAwayAllLocked() {
	if d.away != filestore.Same || d.awayArmed != 0 || d.awayFile.q != 0 {
		d.lookSeq++ // a question ended (rule S)
	}
	if d.awayShownLocked() {
		d.state, d.reason = SaveIdle, ""
	}
	d.away, d.awayWhy, d.awayArmed = filestore.Same, "", 0
	d.clearOverQLocked()
}

// awayShownLocked reports whether the question shown is the away finding
// (its reason, perhaps with R39's "; not saved" after a refused queued
// cmd-S).
func (d *Document) awayShownLocked() bool {
	return d.state == SaveDiskChanged && d.awayWhy != "" && strings.TrimSuffix(d.reason, "; not saved") == d.awayWhy
}

// reloadRead reads the file a reload brings in: what the path names now.
// If that is not the document's folder, the document rebinds to it (the
// person chose the path's file); any armed answer is retired either way,
// so a save after the reload never writes on the strength of an answer
// given before it (review round 7).
func (d *Document) reloadRead(ctx context.Context) ([]byte, filestore.Identity, error) {
	d.mu.Lock()
	d.clearAwayAllLocked()
	d.mu.Unlock()
	a, rel := d.held()
	defer func() { rel() }()
	if a.Valid() {
		if p, _ := a.Where(d.Path); p != filestore.Same {
			rel()
			rel = func() {}
			data, id, _, err := d.rebind(ctx)
			return data, id, err
		}
	}
	return d.Store.Read(filestore.WithAt(ctx, a), d.Path)
}

// releaseAt drops the document's identity (Close).
func (d *Document) releaseAt() {
	var a filestore.At
	d.locked(func() {
		a = d.at
		d.at = filestore.At{}
		d.lookSeq++
	})
	a.Release()
}

// awayText is the reason a save or look gives when the path no longer
// names the document's identity.
func (d *Document) awayText(p filestore.Place, a filestore.At, err error) string {
	return d.awayTextMode(p, a, err, false)
}

func (d *Document) awayTextMode(p filestore.Place, a filestore.At, err error, readOnly bool) string {
	if readOnly {
		switch p {
		case filestore.Removed:
			return fmt.Sprintf("the folder this tab opened (%s) was removed or replaced, a branch switch perhaps. Reload: take what is there", shortDir(a))
		case filestore.Gone:
			return fmt.Sprintf("the folder this tab opened (%s) cannot be reached (%v). Reload: take what is there", shortDir(a), err)
		}
		return fmt.Sprintf("%s now leads to another file than the one this tab opened (in %s). Reload: take what is there", d.Path, shortDir(a))
	}
	switch p {
	case filestore.Removed:
		return fmt.Sprintf("not saved: the folder this tab opened (%s) was removed or replaced, a branch switch perhaps; the text stays here. %s", shortDir(a), createHint(d.Path))
	case filestore.Gone:
		return fmt.Sprintf("not saved: the folder this tab opened (%s) cannot be reached (%v); the text stays here. %s", shortDir(a), err, createHint(d.Path))
	}
	return fmt.Sprintf("not saved: %s now leads to another file than the one this tab opened (in %s); the text stays here. %s", d.Path, shortDir(a), createHint(d.Path))
}

func shortDir(a filestore.At) string {
	if a.Dir == nil {
		return "?"
	}
	return a.Dir.Path()
}

// awayLocked records that the path no longer names the identity: the
// person is asked (R39's prompt), a new question unless this very finding
// is the one shown. armed: a save was refused for it, so the person's next
// cmd-S is the answer "write it to the path as it is now" (a look finding
// it does not arm: the person has not seen it yet). The arm names the
// question (R39): any later question, a reload, or another finding ends it.
func (d *Document) awayLocked(p filestore.Place, why string, armed bool) {
	// The same finding (its text names the place) stands while it is
	// recorded and shown, or a save is under way after it (that save's
	// state hides the reason, not the question).
	standing := d.away != filestore.Same && d.awayWhy == why && (d.state == SaveSaving || d.askingLocked() && d.awayShownLocked())
	if !standing {
		d.question++
		d.awayFile = overQ{}
	}
	d.lookSeq++ // a question raised or restated (rule S)
	if !standing || !d.awayShownLocked() {
		d.reason = why // shown again; a standing one keeps its "; not saved"
	}
	d.away, d.awayWhy = p, why
	if armed {
		d.awayArmed = d.question
	}
	d.state = SaveDiskChanged
}

// awayAnswerLocked: the person's cmd-S answers the away question shown.
func (d *Document) awayAnswerLocked() bool {
	return d.awayArmed != 0 && d.awayArmed == d.question
}

// baseHeldLocked: the folder held is the base's (rule W): a look that
// finds the path there again ends the away question. One that finds it
// at another file (a look followed the path, the text was not read from
// it) leaves the question and its armed answer standing.
func (d *Document) baseHeldLocked() bool {
	return d.base.ok && (d.base.entry.IsZero() || sameEntry(d.entry, d.base.entry))
}

// clearAwayLocked: the path names the identity again (or it was rebound).
func (d *Document) clearAwayLocked() {
	if d.away == filestore.Same {
		return
	}
	d.lookSeq++ // a question ended (rule S)
	if d.awayShownLocked() {
		d.state, d.reason = SaveIdle, ""
	}
	d.away, d.awayWhy, d.awayArmed = filestore.Same, "", 0
	d.clearOverQLocked()
}

// overQ is the question record of a clash Overwrite question: the question
// number, the file identity (folder entry and content hash) read when
// the clash was found, and the buffer revision at which it was judged.
// noOver marks a standing reopen clash where Overwrite is not offered
// (e.g. ErrNeedsOverwrite) while rev-based clash retry still applies.
// Cleared with the question.
type overQ struct {
	q      uint64
	id     filestore.Identity
	rev    buffer.Rev
	noOver bool
}

func (o overQ) validFor(ent filestore.Entry) bool {
	return o.q != 0 && !o.noOver && o.id.Exists && o.id.Hashed && !o.id.Linked && !o.id.Entry.IsZero() && sameEntry(o.id.Entry, ent)
}

// ClashOverwriteOffered reports whether the standing disk question is a
// clash Overwrite question armed for the next cmd-S (exact label
// "Overwrite" beside "Reload" and "Save As").
func (d *Document) ClashOverwriteOffered() bool {
	s := d.Buf.Snapshot()
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.askingLocked() && !d.bufferIsAskedLocked(s) && d.awayAnswerLocked() && d.awayFile.q == d.question && !d.awayFile.noOver && d.awayShownLocked() &&
		d.writesBackLocked(s) == "" // nothing of the person's: no Overwrite
}

// reopenDeletedShown reports whether the standing question is a reopened
// tab's deleted file (Save As only: nothing there to reload).
func (d *Document) reopenDeletedShown() bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.askingLocked() && strings.TrimSuffix(d.reason, "; not saved") == reopenDeletedText(d.Path)
}

// clashWithoutOverwrite reports whether the standing question is a clash
// question without an Overwrite answer (Reload and Save As only).
func (d *Document) clashWithoutOverwrite() bool {
	s := d.Buf.Snapshot()
	d.mu.Lock()
	defer d.mu.Unlock()
	if !d.askingLocked() || d.bufferIsAskedLocked(s) {
		return false
	}
	if d.writesBackLocked(s) == clashNotSaved {
		return true // nothing of the person's: Reload only
	}
	if d.awayAnswerLocked() && d.awayFile.q == d.question && d.awayShownLocked() {
		return false
	}
	r := strings.TrimSuffix(d.reason, "; not saved")
	return noOverwriteText(d.Path, r)
}

// errAway is a save's refusal because the path names another file.
type errAway struct {
	why       string
	file      filestore.Identity // clash Overwrite: the file identity recorded when asked
	noArm     bool               // question offers no cmd-S answer (Reload / Save As only)
	clearDisk bool               // forget d.diskRead so the next look re-reads what changed
}

func (e errAway) Error() string { return e.why }

// rebound says a save writes another file than its base's (rule W): the
// person's answer to question q, or (q 0) R106's ghost, a file holding
// the buffer's very bytes. The base moves to it only when the write lands
// (write), and the answer writes only while q is the question standing
// (enterStore): an answer retired or overtaken moves nothing.
type rebound struct {
	ok   bool
	q    uint64
	over bool // clash Overwrite answer: writes through Replace with recorded Entry+Hash, no R39 retry
}

// placeForSave runs before a save writes (step 1 of the design). It
// returns the identity to write through (a reference held, released by
// the caller) and the condition to write under, rebound when the save
// writes another file than base's (the condition's Entry is then that
// file's); or an errAway, nothing written and nothing held.
func (d *Document) placeForSave(ctx context.Context, noConflict bool, hash filestore.Hash, expect filestore.Expect, r *saveRec) (filestore.At, filestore.Expect, rebound, error) {
	var base wbase
	var ent filestore.Entry
	var q uint64
	var linked, reopened, deleted bool
	var over overQ
	d.locked(func() {
		base, ent, linked, reopened = d.base, d.entry, d.linked, d.reopened
		deleted = d.diskRead && !d.disk.Exists
		if d.awayAnswerLocked() && !noConflict {
			q = d.question
		}
		if d.awayFile.q != 0 && d.awayFile.q == d.question {
			over = d.awayFile
		}
	})
	if !base.ok {
		// Rule W, no base: the text was read from no file. Only an
		// exclusive create (nothing at the path), else asked; the answer
		// too (answerAway).
		if q != 0 {
			return d.answerAway(ctx, q)
		}
		if !filestore.CreatesExclusively(d.Store) {
			return filestore.At{}, expect, rebound{}, errAway{why: "not saved: this tab has read no file at " + d.Path + " and this store cannot create one only if it is absent; the text stays here. " + createHint(d.Path)}
		}
		excl := filestore.Expect{Absent: true, Exclusive: true}
		a, rel := d.held()
		if !a.Valid() || linked {
			// no folder held, or one reached through a link at the name:
			// by the path, its folders made, a link there never followed
			rel()
			return filestore.At{}, excl, rebound{}, nil
		}
		kept := false
		defer func() {
			if !kept {
				rel()
			}
		}()
		// the folder the tab holds (R108: never another the path reaches
		// through a link put in since); if the path no longer names it,
		// asked, and the answer writes the path as it is now
		if p, perr := a.Where(d.Path); p != filestore.Same {
			return filestore.At{}, expect, rebound{}, errAway{why: d.awayText(p, a, perr)}
		}
		kept = true
		return a, excl, rebound{}, nil
	}
	a, rel := d.held()
	if !a.Valid() {
		return a, expect, rebound{}, nil
	}
	kept := false
	defer func() {
		if !kept {
			rel()
		}
	}()
	p, perr := a.Where(d.Path)
	if p == filestore.Same && (base.entry.IsZero() || sameEntry(ent, base.entry)) {
		kept = true
		return a, expect, rebound{}, nil
	}
	if q != 0 && over.q == q {
		// Answering an armed clash Overwrite question: replace only the
		// recorded entry and hash through the store's lock; never fall
		// through to answerAway's create.
		if p != filestore.Same || !reopened || !over.validFor(ent) {
			return filestore.At{}, expect, rebound{}, errAway{why: d.awayText(p, a, perr)}
		}
		if filestore.ReadsWithoutLinks(d.Store) {
			if _, _, rerr := d.Store.Read(filestore.NoLinks(ctx), d.Path); errors.Is(rerr, filestore.ErrOtherFile) {
				return filestore.At{}, expect, rebound{}, errAway{why: d.awayText(filestore.Moved, a, rerr)}
			}
		}
		kept = true
		return a, filestore.Expect{Hash: over.id.Hash, Entry: over.id.Entry}, rebound{ok: true, q: q, over: true}, nil
	}
	if p == filestore.Same && reopened {
		// a look reopened the folder made in place of base's, and its file
		// clashed (or was never merged): offer Overwrite only when a read
		// succeeded and recorded that file's identity on the question.
		if over.validFor(ent) {
			return filestore.At{}, expect, rebound{}, errAway{why: clashOverwriteText(d.Path), file: over.id}
		}
		if deleted {
			return filestore.At{}, expect, rebound{}, errAway{why: reopenDeletedText(d.Path), noArm: true}
		}
		return filestore.At{}, expect, rebound{}, errAway{why: clashText(d.Path), noArm: true}
	}
	if q != 0 {
		rel()
		rel = func() {}
		return d.answerAway(ctx, q)
	}
	if p == filestore.Removed {
		// R106's ghost: clean only if the file at the path the person sees
		// holds these very bytes, read twice a moment apart (review S2).
		if na, e, ok := d.ghostSame(ctx, hash, r); ok {
			return na, e, rebound{ok: true}, nil
		}
	}
	rel()
	rel = func() {}
	if p == filestore.Same {
		// a look followed the path to another folder, but the text is
		// still the one read from base's (rule W): asked
		return filestore.At{}, expect, rebound{}, errAway{why: fmt.Sprintf("not saved: this tab's text was read from %s, and %s now leads to another file; the text stays here. %s", base.entry.Path, d.Path, createHint(d.Path))}
	}
	return filestore.At{}, expect, rebound{}, errAway{why: d.awayText(p, a, perr)}
}

// answerAway is the person's answer to the away question q: write the
// text to the path only if nothing is there now (the cut of rule W, the
// front's ruling 2026-12-03): an exclusive create by the path, its folders
// made, a link at the name never followed; a store that cannot create
// exclusively writes only if its read finds nothing there. Anything at the
// path asks again, never written over. The base moves to the created file
// when the write lands.
func (d *Document) answerAway(ctx context.Context, q uint64) (filestore.At, filestore.Expect, rebound, error) {
	if filestore.CreatesExclusively(d.Store) {
		return filestore.At{}, filestore.Expect{Absent: true, Exclusive: true}, rebound{ok: true, q: q}, nil
	}
	_, id, err := d.Store.Read(ctx, d.Path)
	if err != nil {
		return filestore.At{}, filestore.Expect{}, rebound{}, errAway{why: fmt.Sprintf("not saved: %s could not be read (%v); the text stays here", d.Path, err)}
	}
	if id.Exists {
		return filestore.At{}, filestore.Expect{}, rebound{}, errAway{why: "not saved: a file is at " + d.Path + ", not the one this tab read its text from; the text stays here. " + createHint(d.Path)}
	}
	return filestore.At{}, filestore.Expect{Absent: true}, rebound{ok: true, q: q}, nil
}

// createHint is what an away question offers: cmd-S creates the file only
// if nothing is at the path; what is there is taken by a reload, or the
// text goes elsewhere.
func createHint(path string) string {
	return "Save again: create " + path + " if nothing is there. Reload: take what is there, drop your edits. Save As: keep your edits in another file"
}

// ghostSame: the path's file holds hash, twice settleRead apart; it is
// then the document's identity (rebound), with a reference for the save.
// It is not the base: the save that writes it makes it so when it lands.
func (d *Document) ghostSame(ctx context.Context, hash filestore.Hash, r *saveRec) (filestore.At, filestore.Expect, bool) {
	rctx, b := filestore.Bind(ctx)
	taken := false
	defer func() {
		if !taken { // the read panicked: the folder it bound is nobody's
			a, _ := b.Take()
			a.Release()
		}
	}()
	_, id, err := d.Store.Read(rctx, d.Path)
	na, _ := b.Take()
	taken = true
	if err != nil || !na.Valid() || !id.Exists || !id.Hashed || id.Hash != hash {
		na.Release()
		return filestore.At{}, filestore.Expect{}, false
	}
	adopted := false
	defer func() {
		if !adopted {
			na.Release()
		}
	}()
	time.Sleep(settleRead)
	_, id2, err := d.Store.Read(filestore.WithAt(ctx, na), d.Path)
	if err != nil || !id2.Exists || !id2.Hashed || id2.Hash != hash {
		return filestore.At{}, filestore.Expect{}, false
	}
	if !na.Acquire() { // the save's own reference; the document keeps na's
		return filestore.At{}, filestore.Expect{}, false
	}
	adopted = true
	if d.setAtSeq(na, id2.Entry, nil, func() bool {
		return r == nil || r.outcome != SaveRetired && !r.detached
	}, func() { d.linked = id.Linked }) != nil {
		na.Release()
		return filestore.At{}, filestore.Expect{}, false
	}
	return na, filestore.Expect{Hash: hash, Entry: id2.Entry}, true
}

// placeForLook runs before a look reads the file. It returns the
// identity to read through (referenced; release it) or done when the
// look has nothing to read: the path names another file and the document
// has unsaved text (asked). A document with nothing unsaved follows the
// path silently (review S1): R39 then brings the path's content in.
func (d *Document) placeForLook(ctx context.Context, seq *uint64) (a filestore.At, rel func(), done, stale bool) {
	// lookClearAway clears d.away under d.mu (when cond holds), unless
	// something committed since the look began (rule S). Returns (ok, stale):
	// ok false means stop; stale true means lookOwed was set.
	lookClearAway := func(cond func() bool) (ok, stale bool) {
		var wake func() // the clear is the dots' change: its own frame (a later look may not see it)
		defer func() {
			if wake != nil {
				wake() // d.mu released (deferred after the unlock)
			}
		}()
		d.mu.Lock()
		defer d.mu.Unlock()
		if d.closed {
			return false, false
		}
		if !d.lookOKLocked(seq) {
			d.lookRefuseLocked()
			return false, true
		}
		if d.away != filestore.Same && (cond == nil || cond()) {
			d.clearAwayLocked()
			d.lookWroteLocked(seq)
			wake = d.wake
		}
		return true, false
	}
	a, rel = d.held()
	kept := false
	defer func() {
		if !kept {
			rel()
		}
	}()
	if !a.Valid() {
		// No folder held (none at open, or a reload found none): hold the
		// one the path names now, if any, so a later look tells a folder
		// put in its place (review: unbound merge). Only reads go through
		// it: where bytes go is base's (rule W).
		rel()
		rel = func() {}
		if _, _, ok, _, err := d.rebindWhy(ctx, seq, nil); !ok || err != nil {
			if errors.Is(err, errStale) {
				return filestore.At{}, func() {}, true, true
			}
			return filestore.At{}, func() {}, errors.Is(err, errClosed), false
		}
		a, rel = d.held()
		if !a.Valid() {
			return a, rel, true, false
		}
		kept = true
		return a, rel, false, false
	}
	snap := d.Buf.Snapshot()
	if lookAfterSnap != nil {
		lookAfterSnap(d)
	}
	p, perr := a.Where(d.Path)
	if p == filestore.Removed && !snap.ReadOnly() {
		// The folder held was removed (a branch switch that dropped it):
		// reopen the one now at the path, by path with no link anywhere,
		// and look through it. Only this look reopens, and only for a
		// removed folder: one that is merely elsewhere (a rename) asks.
		// Not under an armed question: the save that raised it named what
		// it found, and the person's answer is owed that (a merge brought
		// in under it would hide it, or refuse the answer queued behind).
		// Read-only buffers cannot take text in, so they ask instead.
		rel()
		rel = func() {}
		armed := false
		d.locked(func() { armed = d.awayAnswerLocked() })
		if armed {
			return filestore.At{}, func() {}, true, false
		}
		reopened, rerr := d.reopenRemoved(ctx, seq)
		if errors.Is(rerr, errStale) {
			return filestore.At{}, func() {}, true, true
		}
		if errors.Is(rerr, errClosed) {
			return filestore.At{}, func() {}, true, false
		}
		if reopened {
			// the folder-removed question a look raised (unarmed: never
			// under an armed one) is about a folder that is back: ended, so
			// a cmd-S is not its answer (a create only, refused by the file
			// there, asked again without naming it: a loop)
			if ok, st := lookClearAway(nil); !ok {
				return filestore.At{}, func() {}, true, st
			}
			a, rel = d.held()
			if !a.Valid() { // closed meanwhile
				return a, rel, true, false
			}
			p, perr = a.Where(d.Path)
		} else {
			a, rel = d.held()
			if !a.Valid() {
				return a, rel, true, false
			}
		}
	}
	if p == filestore.Same {
		if ok, st := lookClearAway(d.baseHeldLocked); !ok {
			return filestore.At{}, func() {}, true, st
		}
		kept = true
		return a, rel, false, false
	}
	quiet := false
	d.locked(func() {
		// Nothing unsaved and nothing in doubt: nothing to lose, whatever an
		// earlier look found (a checkout that dropped the folder, then one
		// that brought it back). A read-only buffer cannot take text in, so
		// it is never quiet: it gets the away question.
		quiet = d.quietLocked(snap)
	})
	if quiet {
		rel()
		rel = func() {}
		// Again where the folder is made the identity: the person may
		// have typed since snap (typing takes no d.mu), and an edited tab
		// never follows the path (it is asked, below).
		_, id, ok, _, err := d.rebindWhy(ctx, seq, func() bool { return d.quietLocked(d.Buf.Snapshot()) })
		if ok && err == nil {
			a, rel = d.held()
			if !a.Valid() { // closed meanwhile
				return a, rel, true, false
			}
			if ok, st := lookClearAway(nil); !ok {
				return filestore.At{}, func() {}, true, st
			}
			kept = true
			return a, rel, false, false
		}
		if errors.Is(err, errStale) {
			return filestore.At{}, func() {}, true, true
		}
		if errors.Is(err, errClosed) {
			return filestore.At{}, func() {}, true, false
		}
		if err == nil && !id.Exists {
			// No folder at the path (a branch without it): the look goes
			// by the path and finds no file, R39's "deleted on disk"; a
			// later look rebinds when the folder is back. A save still
			// checks the identity first (placeForSave).
			if ok, st := lookClearAway(nil); !ok {
				return filestore.At{}, func() {}, true, st
			}
			return filestore.At{}, func() {}, false, false
		}
		a, rel = d.held()
		if !a.Valid() { // closed meanwhile: nothing to look at
			return a, rel, true, false
		}
		p, perr = a.Where(d.Path)
		if p == filestore.Same {
			kept = true
			return a, rel, false, false
		}
	}
	why := d.awayTextMode(p, a, perr, snap.ReadOnly())
	rel()
	rel = func() {}
	wake, refused := func() (func(), bool) {
		d.mu.Lock()
		defer d.mu.Unlock()
		if d.closed {
			return nil, false
		}
		if !d.lookOKLocked(seq) { // rule S
			d.lookRefuseLocked()
			return nil, true
		}
		d.awayLocked(p, why, false)
		d.lookWroteLocked(seq)
		return d.wake, false
	}()
	if refused {
		return filestore.At{}, func() {}, true, true
	}
	if wake != nil {
		wake()
	}
	return filestore.At{}, func() {}, true, false
}

// lookAfterSnap is a test seam, nil in production: when set, placeForLook
// calls it just after it takes the buffer's snapshot, so a test can land a
// keystroke between that snapshot and the "nothing unsaved" decision made
// from it (zz_save_entry_race_test.go).
var lookAfterSnap func(d *Document)

// quietLocked: nothing unsaved and nothing in doubt in snap, so a look
// may follow the path to another folder (R109). d.mu held.
func (d *Document) quietLocked(snap *buffer.Snapshot) bool {
	return !d.inDoubtLocked() && d.awayArmed == 0 && !snap.ReadOnly() && !d.modifiedLocked(snap)
}

// reopenRemoved holds the folder now at the path in place of a removed
// one (placeForLook), resolved by path with no link followed anywhere
// (filestore.NoLinks): false, nothing changed, when there is none, a link
// is on the way, or no file is in it yet (a checkout that made the folder
// and has not written the file: the folder-removed question stands, and
// its answer creates only if nothing is there, so no base is dropped for a
// file about to appear). The base does not move here: it moves when a
// merge commits that file's text into the buffer (d.reopened, external.go).
func (d *Document) reopenRemoved(ctx context.Context, seq *uint64) (bool, error) {
	if !filestore.ReadsWithoutLinks(d.Store) {
		return false, nil // a store that would ignore NoLinks: asked, as before
	}
	rctx, b := filestore.Bind(filestore.NoLinks(ctx))
	taken := false
	defer func() {
		if !taken { // the read panicked: the folder it bound is nobody's
			a, _ := b.Take()
			a.Release()
		}
	}()
	_, id, err := d.Store.Read(rctx, d.Path)
	na, _ := b.Take()
	taken = true
	if err != nil || !na.Valid() || !id.Exists {
		na.Release()
		return false, nil
	}
	if err := d.setAtSeq(na, id.Entry, seq, nil, func() { d.linked, d.reopened = false, true; d.clearOverQLocked(); d.diskRead = false }); err != nil {
		return false, err
	}
	return true, nil
}

// reopenCommitLocked: a merge (or a look finding the very text the tab
// read) commits the text of the file read through a reopened folder into
// the buffer: that file is the base now (rule W; the front's limits: only
// in the d.mu section of the commit, and only for the folder held, read
// with no link). An aborted, refused or asked merge never gets here, nor
// does one that clashes (merge: it commits nothing). d.mu held.
func (d *Document) reopenCommitLocked(id filestore.Identity, held filestore.At, clash bool) {
	if clash || !d.reopened || !held.Valid() || d.at != held || !id.Exists || !id.Entry.Same(d.entry) { // the last: a stale look's read of the old folder
		return
	}
	d.base, d.reopened, d.awayFile = baseOf(id), false, overQ{}
	if d.saveFailed == d.awayWhy && !d.oursLocked(d.Buf.Snapshot()) {
		d.failed, d.saveFailed = "", "" // nothing of the person's, and the refusal was the clash question's words: it ended with it
	}
	d.clearAwayLocked()
}

// atCtx is ctx carrying the document's identity for one read, and the
// release.
func (d *Document) atCtx(ctx context.Context) (context.Context, func()) {
	a, rel := d.held()
	return filestore.WithAt(ctx, a), rel
}

// awayPlace is the place last found, Moved when none was recorded.
func (d *Document) awayPlace() filestore.Place {
	if d.away != filestore.Same {
		return d.away
	}
	return filestore.Moved
}

// adoptAt makes the folder a save's write resolved (b) the document's
// identity, when it had none (or was an exclusive create) and the save
// succeeded while still live (a retired or detached save never writes d.at).
func (d *Document) adoptAt(b *filestore.Binder, err error, e filestore.Entry, created bool, r *saveRec) {
	a, _ := b.Take()
	if err != nil || !a.Valid() {
		a.Release()
		return
	}
	_ = d.setAtSeq(a, e, nil, func() bool {
		return (r == nil || r.outcome != SaveRetired && !r.detached) && (created || !d.at.Valid())
	}, func() {
		if created {
			d.linked = false // made by name, a link never followed
		}
	})
}

// reopenDeletedText is the question of a reopened tab whose file a look saw
// deleted: nothing is created there (the clash's cut), so no "Save again".
func reopenDeletedText(path string) string {
	return "not saved: " + path + " was deleted after its folder came back (a branch switch?); your edits stay here. Save As: keep them in another file"
}

// noOverwriteText: why is a reopened tab's question that offers neither
// Overwrite nor a create (Reload and Save As only).
func noOverwriteText(path, why string) bool {
	return why == clashText(path) || why == clashChangedText(path) || why == reopenDeletedText(path) || isCannotReplaceText(path, why)
}

// cannotReplaceText is the refusal of an Overwrite whose file cannot be
// replaced (other hard links, another owner): Reload and Save As only.
func cannotReplaceText(path, why string) string {
	return "not saved: " + path + " " + why + cannotReplaceTail
}

const cannotReplaceTail = "; your edits stay here. Reload: take that file, drop your edits. Save As: keep your edits in another file"

func isCannotReplaceText(path, why string) bool {
	return strings.HasPrefix(why, "not saved: "+path+" cannot be replaced") && strings.HasSuffix(why, cannotReplaceTail)
}

// clashText is the question of a tab whose folder came back through a
// branch switch with a file that clashes with its unsaved edits when no
// read of that file succeeded (or before Overwrite is armed).
func clashText(path string) string {
	return "not saved: " + path + " came back in a new folder (a branch switch?) with lines that clash with your edits. Reload: take that file, drop your edits. Save As: keep your edits in another file"
}

// isClashText reports whether why is the reopen clash question, armed
// with Overwrite or not.
func isClashText(path, why string) bool {
	return why == clashText(path) || why == clashOverwriteText(path)
}

// clashOverwriteText is the armed clash question when a read of the file
// at path succeeded: exact label "Overwrite" beside "Reload" and "Save As",
// never "Save again".
func clashOverwriteText(path string) string {
	return "not saved: " + path + " came back in a new folder (a branch switch?) with lines that clash with your edits. Overwrite: replace that file with your edits. Reload: take that file, drop your edits. Save As: keep your edits in another file"
}

// clashChangedText is the refusal when an Overwrite answer finds the file
// changed or deleted since the question was asked: nothing written, no
// Overwrite offered until a fresh read sees what is there.
func clashChangedText(path string) string {
	return "not saved: " + path + " came back in a new folder and changed since you were asked; lines clash with your edits. Reload: take what is there, drop your edits. Save As: keep your edits in another file"
}
