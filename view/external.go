package view

import (
	"bytes"
	"context"
	"crypto/sha256"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/somefunprojects/kaagaz/internal/safego"
	"github.com/somefunprojects/kaagaz/internal/yield"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/view/filestore"
	"github.com/somefunprojects/kaagaz/view/merge3"
)

// How long a file content must stay the same before it is brought into the
// buffer (R39 (3)). settleRead separates the two reads every merge makes: a
// content that changed between them is still being written and is a
// transient. settleCut is how long a content that looks cut short
// (merge3.EndsEarly), or holds zero bytes the file did not have, must have
// been on disk before it is believed: a writer that truncated the file and
// paused, or a killed write that made the file longer than the bytes it
// copied in (R34: such zeros are never offered as text). A content that is
// not text after settleCut is asked about. Variables for tests only.
var (
	settleRead = 50 * time.Millisecond
	settleCut  = 2 * time.Second
)

// ReviewCommand is the host's command the editor's merge note names the
// key of, for reviewing the change (Editor.KeyName; none: nothing said).
const ReviewCommand = "pane.review"

// extState is what the merge of a change on disk remembers. Texts and
// hashes only: no place in the buffer.
type extState struct {
	// pending: the file holds next, which is not what was seen and has not
	// been brought in or asked about yet.
	pending bool
	next    filestore.Identity
	// base is the file's text as last brought in, kept when the buffer then
	// held unsaved text too, so that no revision of the buffer is that
	// text. baseHash is the file content it was decoded from; it is used
	// only while that is still what was seen (see fileText).
	base     string
	baseHash filestore.Hash
	haveBase bool
	// stable is a file content that was read twice, settleRead apart, and
	// did not change: it need not be waited for again.
	stable     filestore.Hash
	haveStable bool
	// odd is a content that looks cut short, or is not text, first seen at
	// oddSince; it is not brought in (nor asked about) before settleCut.
	odd      filestore.Hash
	oddSince time.Time
	haveOdd  bool
	// stable and odd are facts about one stay of a content in the file,
	// not about the content: look forgets them (newEpisode) whenever the
	// file is seen to have moved, also to a content it held before.

	// waitUntil: nothing is tried before (the file is being written); wait
	// says why, and is shown only while that change is pending.
	waitUntil time.Time
	wait      string
	// landing is the file's text from the moment a merge or a reload
	// commits it to the buffer until it is recorded as the file's
	// (bringing): a buffer holding it has nothing unsaved meanwhile.
	landing   string
	isLanding bool
	// unhashed: a reload of a file with no hash (gone) is landing (HoldsBytes)
	unhashed bool

	// changed: the lines the last merge brought in, since the person's
	// last save or reload; merged: one was made. Where the person's text
	// stands over the agent's is not kept: MergeNote computes it (keptAt).
	changed string
	merged  bool
	// kept is keptAt's answer while keptOK and Modified's cache hold.
	kept   string
	keptOK bool
}

// newEpisode forgets what was observed about the file content of the
// moment. Called with d.mu held.
func (d *Document) newEpisode() {
	d.ext.haveStable, d.ext.haveOdd = false, false
	d.ext.waitUntil, d.ext.wait = time.Time{}, ""
}

// fileText returns the text of the file as seen when no revision of the
// buffer holds it (a merge beside unsaved text). Called with d.mu held.
func (d *Document) fileText() (string, bool) {
	if d.ext.haveBase && d.seen.Hashed && d.ext.baseHash == d.seen.Hash {
		return d.ext.base, true
	}
	return "", false
}

// CanMergeDisk reports whether there is a change on disk to bring in now:
// one that was found, is not being waited for, and nothing is in flight.
func (d *Document) CanMergeDisk() bool { return d.canMerge(false) }

// canMerge is CanMergeDisk; inFlight says the caller is what is in flight.
func (d *Document) canMerge(inFlight bool) bool {
	s := d.Buf.Snapshot()
	var ok bool
	d.locked(func() { ok = d.canMergeLocked(s, inFlight) })
	return ok
}

// canMergeLocked is canMerge on s, with d.mu held.
func (d *Document) canMergeLocked(s *buffer.Snapshot, inFlight bool) bool {
	return (d.ext.pending && d.ext.next.Exists && d.ext.next.Hashed || d.reopenClashRetryLocked(s)) &&
		(inFlight && d.flight != FlightDiscard || d.inFlight == nil) && !d.closed &&
		!time.Now().Before(d.ext.waitUntil) && !s.ReadOnly()
}

// nothingOfYours is what a save says that has nothing of the person's to
// write over a change on disk not brought in yet (the front's ruling
// amending R39 (1)): it writes nothing, and the change is brought in.
const nothingOfYours = "disk changed, not saved: nothing of yours to save; bringing the change in"

// nothingOfYoursLocked reports whether a save of snap now would write the
// file's last seen text over a change on disk that was found and not
// brought in yet: snap holds nothing of the person's (oursLocked) and the
// change is pending (not asked about), an away question standing or not:
// nothing of the person's answers one. d.mu held.
func (d *Document) nothingOfYoursLocked(snap *buffer.Snapshot) bool {
	return d.ext.pending && !d.oursLocked(snap)
}

// nonTextWhy is the question about a file replaced by what is not text.
const nonTextWhy = "replaced with non-text content"

// The refusals of a save with nothing of the person's under the question
// about an agent's delete or non-text write, the reopen clash, or a failed
// answer to one (R39 as amended 2026-12-10): it never writes the tab's
// text back over what was done on disk. The way to write it back: an edit,
// then a save (the person's answer); a clash's: reload.
const (
	deletedNotSaved = "Deleted on disk · not saved (no changes) · edit, then save, to write it back"
	notTextNotSaved = "Replaced on disk (not text) · not saved (no changes) · edit, then save, to write it back"
	clashNotSaved   = "Came back in a new folder · not saved (no changes) · reload to take it"
	changedNotSaved = "Changed on disk · not saved (no changes) · edit, then save, to write it back"
)

// writesBackLocked is the refusal of a save of snap now, on any write
// path, or "": a question stands (any kind: a change, a delete, non-text,
// the reopen clash, an away finding; or the person answered one and that
// save failed) and snap holds nothing of theirs (oursLocked). It is the one
// "anything of yours?" answer for every question: the save, Status,
// SaveFailure, the strips and every offer of Overwrite or "keep mine" read
// it. d.mu held.
func (d *Document) writesBackLocked(snap *buffer.Snapshot) string {
	// a question stands: asked, an away finding (shown, or behind a
	// change being brought in), or an answer of the person's that failed
	// (its words may be gone) about the file still as read (a change
	// found since is brought in, not refused)
	asked := d.askingLocked() || d.awayWhy != "" || d.answered != 0 && d.answered == d.question && d.saveFailed != "" && d.diskRead && !d.ext.pending
	if !asked || d.oursLocked(snap) {
		return ""
	}
	switch {
	case d.diskRead && !d.disk.Exists:
		return deletedNotSaved
	case strings.HasPrefix(d.reason, nonTextWhy):
		return notTextNotSaved
	case d.reopened || isClashText(d.Path, strings.TrimSuffix(d.reason, "; not saved")):
		return clashNotSaved // the reopen clash, armed or not: nothing of theirs clashes
	}
	return changedNotSaved // any other question; its file is still there
}

// CleanRefusal is what a save now would refuse with, the tab holding
// nothing of the person's under the question about an agent's delete or
// non-text write (R39 as amended 2026-12-10); "" when a save answers it
// with the person's text. A strip offers the save only then.
func (d *Document) CleanRefusal() string {
	s := d.Buf.Snapshot()
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.writesBackLocked(s)
}

// oursLocked reports whether snap holds something of the person's to save:
// a save of theirs is in doubt, or it is Modified and its text is not the
// file's as last seen (typed and backspaced back to it is nothing of
// theirs). Lengths are compared first;
// texts only when they are equal. d.mu held.
func (d *Document) oursLocked(snap *buffer.Snapshot) bool {
	if d.inDoubtLocked() {
		return true // the file may hold a save of theirs: their text now is theirs to write
	}
	if !d.modifiedLocked(snap) {
		return false
	}
	if file, ok := d.fileText(); ok {
		return !ropeIs(snap.Text(), file)
	}
	saved, err := d.Buf.SnapshotAt(d.savedRev)
	if err != nil || saved.Text().Len() != snap.Text().Len() {
		return true
	}
	return !ropeIs(snap.Text(), saved.Text().String())
}

// bringInLocked starts the merge of the pending change now if it can be
// made now; else the wait it is under (waitFor) brings it in at its end.
// d.mu held.
func (d *Document) bringInLocked(s *buffer.Snapshot) {
	if d.canMergeLocked(s, false) {
		d.inflightLocked(FlightMerge, func(ctx context.Context) string { d.merge(ctx, Agent); return "" })
	}
}

// reopenClashRetryLocked reports whether the standing question is a reopen
// clash whose buffer has moved since that clash was judged: the person's
// edit may have removed the clash, so a merge is worth trying again.
// d.mu held.
func (d *Document) reopenClashRetryLocked(s *buffer.Snapshot) bool {
	return d.reopened && d.askingLocked() && d.diskRead && d.disk.Exists && d.disk.Hashed &&
		d.awayFile.q != 0 && d.awayFile.q == d.question && s.Rev() != d.awayFile.rev
}

// isText reports whether data opens as text, with no more zero bytes than
// the text it would replace (R34: zeros a killed or unfinished write left
// are never taken for text).
func isText(data []byte, now *buffer.Snapshot, opts buffer.Options) bool {
	nb, err := buffer.Open(bytes.NewReader(data), opts)
	if err != nil || nb.Snapshot().ReadOnly() {
		return false
	}
	return bytes.Count(data, []byte{0}) <= strings.Count(now.Text().String(), "\x00")
}

// MergeDisk brings a change of the file on disk into the buffer, as one
// turn of actor (an agent that writes files), off the caller's goroutine.
// The document does this by itself on every change the store reports; a
// host also calls it each frame. It reports whether it started.
func (d *Document) MergeDisk(actor buffer.ActorID) bool {
	if !d.CanMergeDisk() {
		return false
	}
	return d.inflight(FlightMerge, func(ctx context.Context) string { d.merge(ctx, actor); return "" }, false)
}

// bringIn is MergeDisk by the agent, on the caller's goroutine.
func (d *Document) bringIn() {
	if d.CanMergeDisk() {
		d.inflight(FlightMerge, func(ctx context.Context) string { d.merge(ctx, Agent); return "" }, true)
	}
}

// recheck looks at the file again and asks for a frame: a content that
// was waited for may now be brought in.
func (d *Document) recheck() {
	d.look(onEvent)
	d.bringIn()
	var wake func()
	d.locked(func() { wake = d.wake })
	if wake != nil {
		wake()
	}
}

// waitFor puts the next try off by dt, with why as the note.
func (d *Document) waitFor(dt time.Duration, why string) {
	d.locked(func() { d.ext.waitUntil, d.ext.wait = time.Now().Add(dt), why })
	time.AfterFunc(dt, func() {
		defer safego.Catch("view: a document's recheck", d.panicked)
		d.recheck()
	})
}

// ask is the question (R40(a)): nothing can be brought in. Called with
// d.mu held.
func (d *Document) ask(id filestore.Identity, why string) {
	d.goneSure = false
	if d.standingLocked(&id) && strings.TrimSuffix(d.reason, "; not saved") != why {
		d.question++
	}
	d.raiseLocked(&id)
	d.awayFile = overQ{}
	d.lookSeq++
	d.disk, d.diskRead, d.ext.pending = id, true, false
	d.state, d.reason = SaveDiskChanged, why
	// A save queued meanwhile is not dropped here: the flight's end starts
	// it if it answers this very question, else refuses it saying so
	// (startAskedLocked).
}

// merge brings the file's change into the buffer (R39 (3), R40(a)). The
// file's new text is compared with the text last seen on disk, and those
// changes are made in the buffer, as one turn of actor. A clean buffer so
// becomes the file's text; unsaved text elsewhere stays as it is, and stays
// unsaved; where a change on disk meets unsaved text the person's text is
// kept. Either way the note says which lines (MergeNote); nothing asks.
//
// A content is believed complete only when two reads settleRead apart
// return it; one that looks cut short, or has zero bytes the last one did
// not, only once it has been on disk for settleCut; before that it is a
// transient and nothing is done. A content that is not text then is asked
// about (SaveDiskChanged), never loaded.
//
// The edits are made only against the very revision they were computed
// from (a head-only transaction). If the person types in between, they are
// computed again. The file's format (encoding, byte order mark) comes in
// with its text: the next save writes the agent's format.
func (d *Document) merge(ctx context.Context, actor buffer.ActorID) {
	held, rel := d.held() // R109: the document's own file, never what the path names now
	defer rel()
	ctx = filestore.WithAt(ctx, held)
	data, id, err := d.Store.Read(ctx, d.Path)
	if err != nil {
		d.waitFor(settleRead, "File is being written on disk — waiting…")
		return
	}
	if !id.Exists || !id.Hashed {
		return // the look that follows says what the file is now
	}
	if func() bool {
		// the file holds exactly the buffer's text: clean, nothing asked
		// or claimed, whoever wrote it (R106); decided and committed on
		// one snapshot in one section
		d.mu.Lock()
		defer d.mu.Unlock()
		snap := d.Buf.Snapshot()
		if !d.holdsLocked(snap, id.Hash) {
			return false
		}
		if holdsDecided != nil {
			holdsDecided(d)
		}
		d.cleanAsFileLocked(id, snap)
		d.baseFromReadLocked(id, held, snap)
		d.reopenCommitLocked(id, held, false)
		return true
	}() {
		return
	}
	if r := ghostOf(d.Store, d.Path, id.Entry, id.Hash); r != nil {
		// a retired save's bytes, by its record: never brought in as an
		// agent's change (R106 (ii)); the person is asked. After the
		// general rule above; the one ghost check (a look leaves any
		// change it cannot call clean to this merge).
		func() {
			d.mu.Lock()
			defer d.mu.Unlock()
			d.newEpisode()
			if d.standingLocked(&id) && d.reason != ghostWhy {
				// a ghost question is its own question (R39, R106): an
				// answer given to the question about these bytes before they
				// were known for a retired save's does not answer it
				d.question++
			}
			d.ask(id, ghostWhy)
		}()
		ghostAsked(d.Store, d.Path, r)
		return
	}
	var (
		seen, savedRev, fileFmt = filestore.Identity{}, buffer.Rev(0), buffer.Format{}
		base                    string
		haveBase, stable        bool
	)
	d.locked(func() {
		seen, savedRev, fileFmt = d.seen, d.savedRev, d.format
		base, haveBase = d.fileText()
		stable = d.ext.haveStable && d.ext.stable == id.Hash
		if id.SameContent(seen) {
			d.seen, d.ext.pending, d.diskRead = id, false, false
			d.baseFromReadLocked(id, held, d.Buf.Snapshot())
			d.reopenCommitLocked(id, held, d.ext.haveBase)
			if d.state == SaveDiskChanged && !d.awayShownLocked() {
				d.state, d.reason = SaveIdle, ""
			}
			d.lookSeq++
		}
	})
	if id.SameContent(seen) {
		return
	}
	if !stable {
		time.Sleep(settleRead)
		_, id2, err := d.Store.Read(ctx, d.Path)
		if err != nil || !id2.Hashed || id2.Hash != id.Hash {
			d.waitFor(settleRead, "File is being written on disk — waiting…")
			return
		}
		d.locked(func() { d.ext.stable, d.ext.haveStable = id.Hash, true })
	}
	nb, err := buffer.Open(bytes.NewReader(data), d.opts)
	notText := err != nil || nb.Snapshot().ReadOnly()
	theirs, format := "", fileFmt
	if !notText {
		theirs, format = nb.Snapshot().Text().String(), nb.Snapshot().Format()
	}
	if !haveBase {
		// the revision that was loaded or last written holds it
		s, err := d.Buf.SnapshotAt(savedRev)
		var enc bytes.Buffer
		switch {
		case !seen.Exists:
			base = "" // the file did not exist
		case err == nil && encodeAs(&enc, s, fileFmt) == nil && sha256.Sum256(enc.Bytes()) == seen.Hash:
			base = s.Text().String()
		case func() bool {
			// decided and taken on one snapshot (a keystroke after it is
			// the person's, kept by the merge, never part of the base)
			cur := d.Buf.Snapshot()
			mod := true
			d.locked(func() { mod = d.modifiedLocked(cur) })
			if !mod {
				base = cur.Text().String()
			}
			return !mod
		}():
		default:
			d.locked(func() { d.ask(id, "changed on disk (could not diff)") })
			return
		}
	}
	zeros := strings.Count(theirs, "\x00") > strings.Count(base, "\x00")
	if notText || zeros || merge3.EndsEarly(base, theirs) {
		var left time.Duration
		d.locked(func() {
			if !d.ext.haveOdd || d.ext.odd != id.Hash {
				d.ext.odd, d.ext.oddSince, d.ext.haveOdd = id.Hash, time.Now(), true
			}
			left = settleCut - time.Since(d.ext.oddSince)
		})
		if left > 0 {
			d.waitFor(left, "File appears truncated on disk — waiting for write to finish…")
			return
		}
		if notText || zeros {
			d.locked(func() { d.ask(id, nonTextWhy) })
			return
		}
		// text that looked cut short and stayed: a real deletion of the
		// last lines, late, not lost
	}
	// A reopen merge that clashes commits nothing (the front's final
	// ruling, 2026-12-04): no text, no seen, no base. Because d.mu cannot
	// be held across Buf.Apply (subscribers take d.mu; R101), each try
	// computes edits and judges clash on one snapshot cur, then commits
	// only if the buffer is still at cur.Rev() (HeadOnly for edits, or
	// under d.mu for empty edits and for asking clash). Any edit in
	// between re-runs the judge on the new snapshot.
	defer d.bringing(theirs)()
	var rep merge3.Report
	applied := false
	for range 8 {
		cur := d.Buf.Snapshot()
		curText := cur.Text().String()
		var edits []merge3.Edit
		edits, rep = merge3.Keep(base, curText, theirs)
		var reopen, stale bool
		d.locked(func() {
			stale = d.closed || held.Valid() && d.at != held || d.seen != seen
			reopen = d.reopened && held.Valid() && d.at == held
		})
		if stale {
			return
		}
		if reopen && len(merge3.Kept(base, merge3.Apply(curText, edits), theirs)) > 0 {
			done := false
			d.locked(func() {
				if d.closed || held.Valid() && d.at != held || d.seen != seen {
					done = true
					return
				}
				if d.Buf.Snapshot().Rev() != cur.Rev() {
					return // person edited since cur: re-judge on the new snapshot
				}
				if d.reopened && held.Valid() && d.at == held {
					d.askReopenClashLocked(id, cur.Rev())
					done = true
				}
			})
			if done {
				return
			}
			continue
		}
		if len(edits) == 0 {
			done := false
			d.locked(func() {
				if mergeLocked != nil {
					mergeLocked(d)
				}
				if d.closed || held.Valid() && d.at != held || d.seen != seen {
					done = true
					return
				}
				if d.Buf.Snapshot().Rev() != cur.Rev() {
					return // person edited since cur: compare again
				}
				d.commitMergeLocked(id, held, format, theirs, rep, cur)
				done = true
			})
			if done {
				return
			}
			continue
		}
		reps := make([]change.Replace, len(edits))
		for i, e := range edits {
			reps[i] = change.Replace{Start: e.Start, End: e.End, Text: e.Text}
		}
		cs, err := change.New(cur.Text().Len(), reps...)
		if err != nil {
			d.locked(func() { d.ask(id, "changed on disk (could not merge): "+err.Error()) })
			return
		}
		ok, staleApply, err := d.applyExact(actor, cur, cs, held, seen)
		if staleApply {
			return
		}
		if err != nil {
			d.locked(func() { d.ask(id, "changed on disk (could not merge): "+err.Error()) })
			return
		}
		if ok {
			applied = true
			break
		}
		// the person typed in this very moment: compare again
	}
	if !applied {
		d.waitFor(settleRead, "Disk change collided with typing — retrying…")
		return
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if mergeLocked != nil {
		mergeLocked(d)
	}
	if d.seen == seen && (!held.Valid() || d.at == held) { // no save or rebind in between
		snap := d.Buf.Snapshot() // the one snapshot this commit marks saved against
		d.commitMergeLocked(id, held, format, theirs, rep, snap)
	}
}

// askReopenClashLocked records a reopen clash judged on rev without
// committing any text, seen or base (2026-12-04 ruling). If Overwrite is
// already armed for this very file, only awayFile.rev advances so the armed
// answer stands. d.mu held.
func (d *Document) askReopenClashLocked(id filestore.Identity, rev buffer.Rev) {
	d.ext.landing, d.ext.isLanding = "", false
	if d.awayAnswerLocked() && d.awayFile.q == d.question && d.awayShownLocked() &&
		id.Exists && id.Hashed && !id.Linked && sameEntry(id.Entry, d.awayFile.id.Entry) && id.SameContent(d.awayFile.id) {
		d.awayFile.rev = rev
		d.disk, d.diskRead, d.ext.pending = id, true, false
		d.lookSeq++
		return
	}
	d.ask(id, clashText(d.Path))
	if id.Exists && id.Hashed && !id.Linked && !id.Entry.IsZero() && id.Entry.Same(d.entry) {
		d.awayFile = overQ{q: d.question, id: id, rev: rev}
	}
}

// commitMergeLocked records a non-clashing (or non-reopen) merge under d.mu.
// snap is the snapshot marked saved if it matches the file's hash. d.mu held.
func (d *Document) commitMergeLocked(id filestore.Identity, held filestore.At, format buffer.Format, theirs string, rep merge3.Report, snap *buffer.Snapshot) {
	d.reopenCommitLocked(id, held, false)
	d.seeLocked(id, format)
	d.diskRead, d.ext.pending = false, false
	d.newEpisode()
	d.modOK = false
	// No revision holds the file's text while unsaved text stays
	// beside it: keep the text, for Modified and the next merge.
	d.ext.haveBase = false
	if !d.markSavedIfSameAt(snap, id.Hash) {
		d.ext.base, d.ext.baseHash, d.ext.haveBase = theirs, id.Hash, true
	} else {
		// the buffer is the file's text whole: R109's clean tab follows
		// the path silently (independent review)
		d.baseFromReadLocked(id, held, snap)
	}
	if d.awayShownLocked() && !d.baseHeldLocked() {
		// the away question stands (a reopen merge that clashed moves no
		// base): still asked, whatever this merge brought in
		d.note = ""
	} else {
		d.clearAwayLocked()
		d.state, d.reason, d.note = SaveIdle, "", ""
	}
	d.ext.changed = linesNote("agent changed line ", "agent changed lines ", rep.Changed)
	d.ext.merged = true
	d.lookSeq++
}

// keptAt is the clause of the note that says where the person's text
// stands over a change of the agent's: computed from the saved revision, s
// and the file as brought in (merge3.Kept), never carried from a merge.
// While no merge is beside unsaved text, the saved revision is the file:
// nothing is kept. It is cached with Modified's answer, which is dropped
// whenever the revision, the saved revision or the file changes. Called
// with d.mu held.
func (d *Document) keptAt(s *buffer.Snapshot) string {
	file, ok := d.fileText()
	if !ok {
		return ""
	}
	if !d.modifiedLocked(s) {
		return ""
	}
	if !d.ext.keptOK {
		saved, err := d.Buf.SnapshotAt(d.savedRev)
		if err != nil {
			return ""
		}
		d.ext.kept = linesNote("kept your edits over agent change at lines ", "", merge3.Kept(saved.Text().String(), s.Text().String(), file))
		d.ext.keptOK = true
	}
	return d.ext.kept
}

// overKeptLocked is what a save of snap wrote over while a merge's note
// stands (B and D of rv/fable-save-merge): "overwrote agent change at lines
// N", the lines of snap where the bytes the save replaced held a change from
// the saved text that snap does not keep; else "". replaced is the text of
// those bytes: the file as brought in when the store replaced the hash the
// merge read (have false: the caller decoded none), else the text the R39
// loop read. A save that wrote nothing, created the file, or wrote another
// file names none. Asked at the landing, before the merge is cleared.
// Called with d.mu held.
func (d *Document) overKeptLocked(snap *buffer.Snapshot, res filestore.Result, expect filestore.Expect, replaced string, have bool) string {
	if !d.ext.merged || expect.Absent || expect.Exclusive || res.How == filestore.Already || res.How == filestore.Created {
		return ""
	}
	if !have {
		if !d.ext.haveBase || expect.Hash != d.ext.baseHash {
			return ""
		}
		replaced = d.ext.base
	}
	saved, err := d.Buf.SnapshotAt(d.savedRev)
	if err != nil {
		return ""
	}
	return linesNote("overwrote agent change at lines ", "", merge3.Overwritten(saved.Text().String(), snap.Text().String(), replaced))
}

// textOf is data's text as a merge would read it; false if it is not text.
func textOf(data []byte, opts buffer.Options) (string, bool) {
	nb, err := buffer.Open(bytes.NewReader(data), opts)
	if err != nil || nb.Snapshot().ReadOnly() {
		return "", false
	}
	return nb.Snapshot().Text().String(), true
}

// savedNote joins a save's note with the agent change it wrote over: one
// line, with "overwrote" said once.
func savedNote(note, overKept string) string {
	switch {
	case overKept == "":
		return note
	case note == "":
		return overKept
	case note == "overwrote unmerged disk changes":
		return overKept + " and unmerged disk changes"
	}
	return note + "; " + overKept
}

// linesNote names lines for a note: one, or many when there are several
// (many "": one either way), then the lines; "" for none.
func linesNote(one, many string, ls []merge3.Lines) string {
	if len(ls) == 0 {
		return ""
	}
	w := one
	if many != "" && (len(ls) > 1 || ls[0].To > ls[0].From) {
		w = many
	}
	var parts []string
	for i, l := range ls {
		if i == 3 {
			parts = append(parts, fmt.Sprintf("%d more", len(ls)-3))
			break
		}
		switch {
		case l.To <= l.From:
			parts = append(parts, fmt.Sprint(l.From))
		default:
			parts = append(parts, fmt.Sprintf("%d-%d", l.From, l.To))
		}
	}
	return w + strings.Join(parts, ", ")
}

// mergeNote is the quiet note of a merge from its clauses: "agent changed
// lines 40-52", and where the person's text is kept.
func mergeNote(changed, kept string) string {
	var s []string
	for _, c := range []string{changed, kept} {
		if c != "" {
			s = append(s, c)
		}
	}
	if len(s) == 0 {
		return "reloaded changes from disk"
	}
	return strings.Join(s, "; ") // the editor adds the review key (ReviewCommand)
}

// bringing marks text as the file's while it is committed to the buffer
// and recorded as such (merge, Reload): Modified is false for a buffer that
// holds it, also between the two. The func returned ends the mark.
func (d *Document) bringing(text string) (end func()) {
	d.locked(func() { d.ext.landing, d.ext.isLanding = text, true })
	return func() {
		d.locked(func() { d.ext.landing, d.ext.isLanding = "", false })
	}
}

// locked runs fn with d.mu held, and lets go of it however fn ends (a
// panic included: R100, the document stays saveable).
func (d *Document) locked(fn func()) {
	d.mu.Lock()
	defer d.mu.Unlock()
	fn()
}

// mergeBeforeCommit is a test seam, nil in production: when set, applyExact
// calls it after the merge was computed against cur (the head it checked)
// and before the commit, so a test can land a keystroke in that window on
// every run instead of racing for it.
var mergeBeforeCommit func(d *Document)

// holdsDecided is a test seam, nil in production: when set, it runs where
// the file was found to hold the buffer's text and before that is
// committed (merge, lookLanded), so a test can land a keystroke there.
var holdsDecided func(d *Document)

// mergeLocked is a test seam, nil in production: when set, merge calls it
// inside its last section under d.mu (a test panics there: the lock must
// be let go and the flight end, R100).
var mergeLocked func(d *Document)

// applyExact applies cs, computed against cur, as one turn of actor, only
// if cur is still the head. It reports false, with nothing applied and
// nothing published, when the buffer has moved since: Apply would rebase by
// byte overlap, which joins a keystroke and the agent's edit inside one
// line, so the transaction is head-only and the merge is computed again.
func (d *Document) applyExact(actor buffer.ActorID, cur *buffer.Snapshot, cs change.Set, held filestore.At, seen filestore.Identity) (ok, stale bool, err error) {
	yield.Point("view.mergeBeforeCommit")
	if mergeBeforeCommit != nil {
		mergeBeforeCommit(d)
	}
	d.locked(func() {
		stale = d.closed || held.Valid() && d.at != held || d.seen != seen
	})
	if stale {
		return false, true, nil
	}
	turn := d.Buf.BeginTurn(actor)
	defer d.Buf.EndTurn(turn)
	res, err := d.Buf.Apply(buffer.Tx{Actor: actor, Base: cur.Rev(), Changes: cs, Turn: turn, HeadOnly: true})
	if err != nil {
		return false, false, err
	}
	return !res.Stale && len(res.Conflicts) == 0, false, nil
}

// MergeNote says why a change on disk waits, while it does, else what the
// last merge did since the person's last save or reload, and where the
// person's text stands over the agent's now: quiet, for the strip.
func (d *Document) MergeNote() string {
	s := d.Buf.Snapshot()
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.ext.pending && d.ext.wait != "" {
		return d.ext.wait
	}
	if !d.ext.merged {
		return ""
	}
	return mergeNote(d.ext.changed, d.keptAt(s))
}

// DiskConflict reports whether the person is asked about the file on disk:
// it changed in a way that cannot be brought in (it is gone, or not text).
// Cmd-S answers "my text", cmd-alt-R "the file's".
func (d *Document) DiskConflict() bool {
	s := d.Buf.Snapshot()
	d.mu.Lock()
	defer d.mu.Unlock()
	// a buffer that came to hold exactly the asked file's text has nothing
	// to ask (as CloseState and Modified say; review N5)
	return d.state == SaveDiskChanged && !d.ext.pending && !d.bufferIsAskedLocked(s)
}

// SeenHash is the hash of the file content the document last loaded, wrote
// or brought in: it changes exactly when what the document knows to be on
// disk changes.
func (d *Document) SeenHash() (filestore.Hash, bool) {
	h, _, ok := d.SeenAs()
	return h, ok
}

// OnDisk reports whether the file was on disk when the document last
// loaded, wrote or brought it in (a missing file opens empty).
func (d *Document) OnDisk() bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.seen.Exists
}

// HoldsBytes reports whether snap's text, written as a save would write it
// now (the file's format), is exactly the bytes with hash h, while no merge
// or reload is bringing text in; and that format. One d.mu section: a proof
// for whoever places offsets counted in those bytes into snap (rename),
// trusting no remembered hash.
func (d *Document) HoldsBytes(snap *buffer.Snapshot, h filestore.Hash) (buffer.Format, bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.format, !d.ext.isLanding && !d.ext.unhashed && d.holdsLocked(snap, h)
}

// Stamp is StampSure without sure.
func (d *Document) Stamp() (text *buffer.Snapshot, onDisk, mod bool, format buffer.Format) {
	text, onDisk, mod, format, _ = d.StampSure()
	return
}

// StampSure is the buffer's text, OnDisk, Modified and the file's format
// (SeenAs) under one lock. sure is false while a change on disk waits
// (SaveDiskChanged) or a merge, reload or discard runs (its flight, and
// bringing): the four then say nothing to rely on.
func (d *Document) StampSure() (text *buffer.Snapshot, onDisk, mod bool, format buffer.Format, sure bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	text = d.Buf.Snapshot()
	return text, d.seen.Exists, d.modifiedLocked(text), d.format, !d.ext.isLanding && d.state != SaveDiskChanged && (d.inFlight == nil || d.flight == FlightSave)
}

// Gone reports whether the file is positively known to be deleted on
// disk while the buffer, at revision rev, holds no unsaved edits: the last
// look committed found no entry at the name (goneSure: its read none, and a
// stat through the held folder, following no link, none), the person is
// asked about exactly that ("deleted"), no look is owed (a refused or
// panicked one), no flight runs, nothing is being brought in, no save is in
// doubt, and the folder is the name's (no away question). StampSure is not
// sure then; Gone says the one thing that is. Anything else, or a rev that
// is no longer the buffer's, says false.
func (d *Document) Gone(rev buffer.Rev) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	s := d.Buf.Snapshot()
	return s.Rev() == rev && d.goneSure && d.state == SaveDiskChanged && d.reason == "deleted" &&
		d.diskRead && !d.disk.Exists && !d.lookOwed && d.away == filestore.Same && d.awayWhy == "" &&
		!d.ext.pending && !d.ext.isLanding && d.inFlight == nil && !d.inDoubtLocked() && !d.modifiedLocked(s)
}

// EncodeAs writes snap's text as a file in format f, as a save would.
func EncodeAs(w io.Writer, snap *buffer.Snapshot, f buffer.Format) error {
	return encodeAs(w, snap, f)
}

// SeenAs is SeenHash and how those bytes are encoded: the file's format,
// which follows merges and reloads (the buffer's is the one it opened with).
func (d *Document) SeenAs() (filestore.Hash, buffer.Format, bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.seen.Hash, d.format, d.seen.Hashed
}
