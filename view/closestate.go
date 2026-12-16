package view

import (
	"github.com/somefunprojects/kaagaz/text/buffer"
)

// ---------------------------------------------------------------- the one close state of a document (h13)
//
// What a close, a Sleep, a save-all, the close prompt, the tab's dot and
// everything a host is told need to know of a document is CloseState:
// derived, under the document's lock, from the fields its saves, reloads,
// merges and discards write (the only writers). No other place computes an
// answer of its own.
//
// Kept (what the file holds of the text):
//   - KeptClean: the file holds the text; nothing is owed.
//   - KeptUnsaved: the text is not the file's (modified), or a save the
//     person asked for failed (SaveFailure).
//   - KeptInDoubt: a save's outcome is unknown (it may land later, or
//     never): never taken as saved (h8).
//   - KeptDiscarded: the person discarded the text (R85b's discard): no
//     save writes it, by any path; the file's text is loaded as soon as
//     nothing else runs. Typing in it again ends the discard, and so does
//     Undiscard (the file reopened: the person's again).
//
// Transitions: an edit makes it Unsaved (a discard ends if the person
// typed); a save that lands makes it Clean, one that fails Unsaved, one
// with no answer InDoubt (Clean when a later read finds its bytes, h8);
// Discard makes it Discarded, and the discard's reload Clean; a reload or
// a merge moves it by what it loads.
//
// Flight (what runs on it now, one at a time): a save, a reload, a merge
// of a change on disk, or a discard's reload.

// Kept is what the file holds of a document's text.
type Kept uint8

const (
	KeptClean Kept = iota
	KeptUnsaved
	KeptInDoubt
	KeptDiscarded
)

// Flight is what runs on a document.
type Flight uint8

const (
	FlightNone Flight = iota
	FlightSave
	FlightReload
	FlightMerge
	FlightDiscard
)

// CloseState is a document's close state.
type CloseState struct {
	Kept   Kept
	Flight Flight
	// Writing: a save of the text as it is now is under way or asked (it
	// starts when what runs ends): a close that waits for it loses nothing.
	Writing bool
	// DiskConflict: the file on disk changed in a way that cannot be
	// brought in (deleted, or not text); SaveDocs refuses it rather than
	// overwriting or recreating the file.
	DiskConflict bool
}

// Unsaved reports whether the text is not on disk: the person is told
// (Dirty, the tab's dot) and a close must save it or name it.
func (s CloseState) Unsaved() bool { return s.Kept == KeptUnsaved || s.Kept == KeptInDoubt }

// Pending is Unsaved, or a save in flight whose outcome is not known yet:
// what Close waits for and Sleep refuses on.
func (s CloseState) Pending() bool { return s.Unsaved() || s.Flight == FlightSave }

// Owed reports whether the document must stay a tab and show its dot:
// Pending, or a save asked to start when what runs ends (R82).
func (s CloseState) Owed() bool { return s.Pending() || s.Writing }

// Asks reports whether closing the document now would drop text no save
// will write, or close over a disk conflict: what a close prompt asks
// about (R85b, R95). A discarded document asks nothing.
func (s CloseState) Asks() bool { return (s.Unsaved() || s.DiskConflict) && !s.Writing }

// CloseState is the document's close state now. Any goroutine.
func (d *Document) CloseState() CloseState {
	snap := d.Buf.Snapshot()
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.closeStateLocked(snap)
}

// closeStateLocked is CloseState on snap, d.mu held.
func (d *Document) closeStateLocked(snap *buffer.Snapshot) (st CloseState) {
	if d.inFlight != nil {
		st.Flight = d.flight
	}
	switch {
	case d.discardingLocked(snap):
		st.Kept = KeptDiscarded
		return st
	case d.inDoubtLocked():
		st.Kept = KeptInDoubt
	case d.saveFailed != "" || d.modifiedLocked(snap):
		st.Kept = KeptUnsaved
	}
	st.Writing = d.asked != nil || d.savingLocked(snap.Rev())
	st.DiskConflict = d.state == SaveDiskChanged && !d.ext.pending && !d.bufferIsAskedLocked(snap)
	return st
}

// discard is a discard the person asked for at revision rev.
type discard struct {
	rev   buffer.Rev
	tries int
}

const discardTries = 8

// discardingLocked reports whether the document's text is discarded: a
// discard asked and not ended, and no edit of the person's since (one ends
// it). d.mu held.
func (d *Document) discardingLocked(snap *buffer.Snapshot) bool {
	if d.discard == nil {
		return false
	}
	if typedSince(snap, d.discard.rev) {
		d.discard = nil // typed again: the text is the person's
		return false
	}
	return true
}

// Discard discards the text (the close prompt's discard, R85b): from now
// no save writes it, a save asked before is dropped, and the file's text is
// loaded as soon as nothing else runs (ReloadSince: never over typing that
// comes after). Any goroutine.
func (d *Document) Discard() {
	snap := d.Buf.Snapshot()
	d.mu.Lock()
	defer d.mu.Unlock()
	d.discard, d.asked = &discard{rev: snap.Rev()}, nil
	d.retireLocked()    // a save under way of the text before never writes (R106)
	d.overwriteWhy = "" // nor is an overwrite in place on offer for it
	d.clearAwayAllLocked()
	d.discardStepLocked(snap)
}

// Drop is Discard for a document its close lets go of (a close's Discard
// all): no save writes the text, and no discard's reload ever starts, so
// nothing is read for text nobody will see; Close does not wait for what
// runs on it. Any goroutine.
func (d *Document) Drop() {
	snap := d.Buf.Snapshot()
	d.mu.Lock()
	defer d.mu.Unlock()
	d.discard, d.asked = &discard{rev: snap.Rev(), tries: discardTries}, nil
	d.retireLocked()
	d.overwriteWhy = ""
	d.clearAwayAllLocked()
}

// StopSaves stops every save of the document (the close prompt's Discard
// all, R106): a save under way or in doubt is retired (it never writes as
// the person's from now), one asked behind what runs never starts. The
// text stays as it is: it is unsaved until a save lands or the close that
// asked drops it. Any goroutine.
func (d *Document) StopSaves() {
	d.mu.Lock()
	defer d.mu.Unlock()
	stopped := d.asked != nil
	for _, r := range d.recs {
		stopped = stopped || r.outcome == SaveQueued || r.outcome == SaveRunning || r.outcome == SaveUnknown
	}
	d.asked = nil
	d.retireLocked()
	if stopped {
		// the file does not hold what the person asked to save (a deleted
		// file's cmd-S among them): it says not saved until a save lands
		d.failed, d.saveFailed = "stopped", "stopped"
	}
}

// Undiscard ends a discard: the person sees the document again (a reopen),
// and its text is theirs. With no discard standing it does nothing: a
// multibuffer taking an open tab calls it (ui), and a save of the person's
// under way or queued then is theirs, never retired (review N1, N2).
// While one stands no save is live (Discard retired them, none starts
// since), so its retire is the ruling's letter, never a save's end. Any
// goroutine.
func (d *Document) Undiscard() {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.discard == nil {
		return
	}
	d.discard = nil
	d.retireLocked() // a save taken before the discard never writes (R106)
}

// discardStepLocked starts the discard's reload if one is due and nothing
// runs, with d.mu held so FlightDiscard is installed atomically before d.mu
// is released.
func (d *Document) discardStepLocked(snap *buffer.Snapshot) {
	if !d.discardingLocked(snap) || d.inFlight != nil || d.discard.tries >= discardTries {
		return
	}
	d.discard.tries++
	rev := d.discard.rev
	d.reloadAsLocked(&rev, FlightDiscard)
}

// SavedRev is the revision whose text the file holds (the last save that
// landed, or the text loaded): a save of revision r landed if SavedRev is r
// or later. Any goroutine.
func (d *Document) SavedRev() buffer.Rev {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.savedRev
}

// Written reports the highest revision actually written to disk by a save
// (never updated by Reload, Discard, or external Merge) and a monotonic count
// of completed saves. Any goroutine.
func (d *Document) Written() (buffer.Rev, uint64) {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.writtenRev, d.writeSeq
}

// ReloadCount reports how many reloads (including discard reloads) have started
// on the document. Any goroutine.
func (d *Document) ReloadCount() uint64 {
	return d.reloads.Load()
}
