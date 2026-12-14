package ui

import (
	"context"
	"slices"
	"sync"
	"time"

	"github.com/somefunprojects/kaagaz/internal/safego"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/view"
)

// ---------------------------------------------------------------- the close modal (R95)
//
// The editor never saves on its own at close. When documents are not
// clean, a close (the window's, quit, a tab's, a host's request) opens the
// close modal in the editor's own pane: it names the files and offers Save
// all, Discard all and Cancel, and takes all input until answered (the
// keys manager's component: drawn and answered in modal.go). Save all goes
// through the one save (SaveDocs); Discard all belongs to the close that
// asked (Drops): it ends the modal at once and reads nothing. The outcome
// reaches every request that joined.

// CloseWhy is what asks for the close.
type CloseWhy uint8

const (
	CloseQuit      CloseWhy = iota // the program's quit (cmd-Q)
	CloseWindow                    // the window's close button
	CloseTab                       // one tab (its document, if no other tab holds it)
	CloseHostClose                 // a host's RequestClose
	CloseHostSleep                 // a host's RequestSleep
)

// OutcomeKind is how the close modal ended.
type OutcomeKind uint8

const (
	OutcomeSaved     OutcomeKind = iota + 1 // Save all: every document saved
	OutcomeDiscarded                        // Discard all: every document's text dropped
	OutcomeCancelled                        // Cancel: everything as it was
)

// Outcome is the close modal's outcome. After a Save all that did not save
// every document, Kind is OutcomeSaved and Left names those not saved, with
// their results: the modal stays open (CloseModalOpen) and done is called
// again with its final outcome. Discard all (OutcomeDiscarded) ends it at
// once with Drops: the close that asked drops those documents' text when
// it closes, and only then (Dropped, DropText).
type Outcome struct {
	Kind  OutcomeKind
	Left  []FileResult
	Drops []Drop
}

// Drop is a document the person answered Discard all for, at the revision
// the prompt showed: a whole close's check counts it as no obstacle while
// its text is still that revision, whatever runs on it (its saves were
// stopped at the answer). Nothing is dropped until the close is decided.
type Drop struct {
	Doc *view.Document
	Rev buffer.Rev
}

// Dropped reports whether d is in drops at the revision it has now. Any
// goroutine; a close reads it under the gate's look.
func Dropped(drops []Drop, d *view.Document) bool {
	for _, x := range drops {
		if x.Doc == d {
			return d.Buf.Snapshot().Rev() == x.Rev
		}
	}
	return false
}

// DropText drops the text of every document in drops still at its
// revision (view.Document.Discard): after the close's check passed and
// the gate shut, so no discard's reload starts and nothing is read. Any
// goroutine.
func DropText(drops []Drop) {
	for _, x := range drops {
		if Dropped(drops, x.Doc) {
			x.Doc.Drop()
		}
	}
}

// CloseChoice is the person's choice in the close modal.
type CloseChoice uint8

const (
	ChooseCancel CloseChoice = iota
	ChooseSaveAll
	ChooseDiscardAll
)

type closeModal struct {
	why   CloseWhy
	docs  []*view.Document
	dones []func(Outcome)
	busy  bool         // a Save all runs
	left  []FileResult // what the last Save all left, and why
	down  int          // the button pressed and not let go (-1 none; modal.go)
	btn   [3]port.Rect // the buttons as the last frame painted them (modal.go)
	// needsAnswer: a document it named asked (unsaved text no save will
	// write, a disk conflict, a save that failed) at some point since it
	// opened: only the person's answer ends it (an agent edit or a disk
	// event that makes it clean never does, R95). Until then it only waits
	// for saves under way and applies (R97), and ends by itself when they
	// are over (settleModal).
	needsAnswer bool
}

// noteAsks marks m as needing the person's answer if a document it names
// asks now. UI goroutine.
func (m *closeModal) noteAsks() {
	for _, d := range m.docs {
		if d.CloseState().Asks() {
			m.needsAnswer = true
			return
		}
	}
}

// OpenCloseModal asks the person about docs (nil: every document not
// clean now, read from the close state) before a close; done is called on
// the UI goroutine with the outcome. A request while the modal is open
// joins it: its documents are added and it gets the outcome too. UI
// goroutine.
func (w *Workspace) OpenCloseModal(h port.Host, why CloseWhy, docs []*view.Document, done func(Outcome)) {
	if docs == nil {
		for _, f := range w.CloseStates() {
			if !f.Clean() {
				docs = append(docs, f.Doc)
			}
		}
	}
	if done == nil {
		done = func(Outcome) {}
	}
	if m := w.modal; m != nil {
		if why != CloseTab {
			m.why = why // a quit's over a tab's
		}
		for _, d := range docs {
			if !slices.Contains(m.docs, d) {
				m.docs = append(m.docs, d)
			}
		}
		m.dones = append(m.dones, done)
		m.noteAsks()
		w.changed()
		return
	}
	if len(docs) == 0 && (why == CloseTab || len(w.gate.Holding()) == 0) {
		done(Outcome{Kind: OutcomeSaved})
		return
	}
	w.endPress()
	w.dragSplit, w.pressClosed = false, ""
	w.modal = &closeModal{why: why, docs: slices.Clone(docs), dones: []func(Outcome){done}, down: -1}
	w.modal.noteAsks()
	w.modalHeld = w.keyDown // the key that closed is down: it never answers (heldKeyEvent)
	if h == nil {
		h = w.hostOr()
	}
	w.syncFocus(h) // end any active IME composition cleanly as typed (R91/R95)
	w.changed()
}

// CloseModalOpen reports whether the close modal is open. UI goroutine.
func (w *Workspace) CloseModalOpen() bool { return w.modal != nil }

// TestAnswerCloseModal answers the open close modal as the person would:
// for tests only (the stand-in shows nothing). UI goroutine.
func (w *Workspace) TestAnswerCloseModal(c CloseChoice) { w.chooseClose(c) }

// chooseClose is the modal's answer: Cancel ends it; Discard all ends it
// at once (dropAll); Save all runs the one save off the UI goroutine and
// ends it (a Save all that leaves documents unsaved keeps it open, telling
// every request what is left).
func (w *Workspace) chooseClose(c CloseChoice) {
	m := w.modal
	if m == nil || m.busy {
		return
	}
	end := func(h port.Host, o Outcome) { w.endModal(m, h, o) }
	switch c {
	case ChooseCancel:
		end(w.hostOr(), Outcome{Kind: OutcomeCancelled}) // everything as it was; the keys are where they were
		return
	case ChooseDiscardAll:
		end(w.hostOr(), Outcome{Kind: OutcomeDiscarded, Drops: dropAll(m.docs)})
		return
	}
	m.busy, m.left = true, nil
	docs := slices.Clone(m.docs)
	w.loader("the close modal's answer", func() {
		res := w.SaveDocs(context.Background(), docs)
		w.post(func(h port.Host) {
			if w.modal != m {
				return
			}
			m.busy = false
			var left []FileResult
			doneSet := map[*view.Document]bool{}
			for i, r := range res {
				d := docs[i]
				doneSet[d] = true
				if !(r.Outcome == FileSaved || r.Outcome == FileAlreadyClean) || !docClean(d) {
					if r.Outcome == FileSaved || r.Outcome == FileAlreadyClean {
						r.Outcome = FileRefused
						if r.Why == "" {
							r.Why = "changed while closing"
						}
					}
					left = append(left, r)
				} else {
					m.docs = slices.DeleteFunc(m.docs, func(x *view.Document) bool { return x == d })
				}
			}
			for _, d := range m.docs {
				if doneSet[d] {
					continue
				}
				if !docClean(d) {
					left = append(left, FileResult{Path: w.docName(d), Outcome: FileRefused, Why: "unsaved"})
				}
			}
			if m.why != CloseTab {
				for _, f := range w.CloseStates() {
					if f.Clean() || doneSet[f.Doc] {
						continue
					}
					if !slices.Contains(m.docs, f.Doc) {
						m.docs = append(m.docs, f.Doc)
					}
					if !slices.ContainsFunc(left, func(r FileResult) bool { return r.Path == f.Path }) {
						why := "unsaved"
						if f.State.DiskConflict {
							_, s := f.Doc.Status()
							why = firstOf(s, "changed on disk")
						}
						left = append(left, FileResult{Path: f.Path, Outcome: FileRefused, Why: why})
					}
				}
			}
			if len(left) > 0 {
				m.left = left
				for _, fn := range m.dones {
					fn(Outcome{Kind: OutcomeSaved, Left: left}) // the modal stays open
				}
				w.changed()
				return
			}
			end(h, Outcome{Kind: OutcomeSaved})
		})
	})
}

// dropAll is Discard all, in the answer's own delivery and with no disk
// (for every close the modal serves: R95, R97, R106): every save of docs
// is stopped (retired: it never writes as the person's from now; one the
// store is already inside may still land, and is then seen as an outside
// change), and each document is named with the revision the person saw.
// Nothing is dropped here: the close that asked drops them once it is
// decided (a tab's at once, closeTabNow; a whole close after its check
// passed and the gate shut, closeStep and embed's decideAs). If the check
// fails, the prompt asks again and every file still holds its text.
// UI goroutine.
func dropAll(docs []*view.Document) []Drop {
	drops := make([]Drop, 0, len(docs))
	for _, d := range docs {
		d.StopSaves()
		drops = append(drops, Drop{Doc: d, Rev: d.Buf.Snapshot().Rev()})
	}
	return drops
}

// endModal ends the modal m with o: every request that joined is told.
// UI goroutine.
func (w *Workspace) endModal(m *closeModal, h port.Host, o Outcome) {
	if w.modal == m {
		w.modal = nil
	}
	for _, fn := range m.dones {
		fn(o)
	}
	if o.Kind != OutcomeCancelled && (m.why != CloseTab || w.reviewTab() == nil) {
		w.cancelLandWait() // the landing held by the prompt (landPending) goes with the review it closed
	}
	if !w.closed {
		if h == nil {
			h = w.hostOr()
		}
		w.syncFocus(h) // restore focus to the box or editor behind the modal (R91/R95)
	}
	w.changed()
}

// settleModal ends a modal that only waited (R97: for saves under way
// and, for a whole close, multi-file applies holding the close gate) by
// itself once nothing it names is unclean and no apply holds the gate: the
// close goes on (OutcomeSaved). A modal one of whose documents ever asked
// (needsAnswer) is the person's to answer: an edit or a disk event that
// makes it clean never ends it (R95). A whole close's modal names every
// document that turned unclean while it was up. Not while Save all or
// Discard all runs: their result ends it. UI goroutine (the frame's close
// step).
func (w *Workspace) settleModal(h port.Host) {
	m := w.modal
	if m == nil || m.busy {
		return
	}
	m.noteAsks() // a save it waited for failed: now the person answers
	if m.why != CloseTab {
		for _, f := range w.CloseStates() {
			// a quit's drops waiting on this prompt (closeStep) are answered
			if !f.Clean() && !Dropped(w.quitDrops, f.Doc) && !slices.Contains(m.docs, f.Doc) {
				m.docs = append(m.docs, f.Doc)
				w.changed()
			}
		}
		m.noteAsks()
		if len(w.gate.Holding()) > 0 {
			return
		}
	}
	if m.needsAnswer {
		return
	}
	for _, d := range m.docs {
		if !docClean(d) {
			return
		}
	}
	w.endModal(m, h, Outcome{Kind: OutcomeSaved})
}

// FileOutcome is what became of one file's save or discard.
type FileOutcome uint8

const (
	FileSaved     FileOutcome = iota + 1 // the file holds the text as it was when its save started
	FileRefused                          // not written: Why says why
	FileUnknown                          // the store could not tell whether it was written (in doubt, h8)
	FileTimedOut                         // no answer within its bound: it may still land
	FileDiscarded                        // its text was dropped and the file's loaded
	// FileAlreadyClean: the file already holds the text, though no save
	// of the person's wrote it (someone else's write of the very text, or
	// the text came to equal the file's): nothing written, nothing claimed
	// (R106: when the disk equals the buffer, nothing is claimed).
	FileAlreadyClean
)

func (o FileOutcome) String() string {
	return [...]string{FileSaved: "saved", FileRefused: "refused", FileUnknown: "unknown", FileTimedOut: "timed out", FileDiscarded: "discarded", FileAlreadyClean: "already clean"}[o]
}

// FileResult is one file's result.
type FileResult struct {
	Path    string
	Outcome FileOutcome
	Why     string
	// Ticket is the save this result is about (R106: a save is known by
	// its ticket alone); 0 when no save was asked (nothing to write, or
	// refused before one started, or a discard).
	Ticket uint64
}

// DefaultSaveWait bounds each of SaveDocs's saves when Config.SaveWait is 0.
const DefaultSaveWait = 10 * time.Second

func (w *Workspace) saveWait() time.Duration {
	if w.cfg.SaveWait > 0 {
		return w.cfg.SaveWait
	}
	return DefaultSaveWait
}

// SaveDocs is the one save of a close (Save all, a host's SaveAll, dt
// save-all, one tab's answer): each document whose close state asks it is
// saved as cmd-S saves it (R39), in parallel, each bounded by
// Config.SaveWait and ctx, and one result per document comes back, read
// from the document (never guessed). Any goroutine; it blocks.
func (w *Workspace) SaveDocs(ctx context.Context, docs []*view.Document) []FileResult {
	res := make([]FileResult, len(docs))
	var wg sync.WaitGroup
	for i, d := range docs {
		wg.Add(1)
		safego.Go("save document", w.panicked, func() {
			defer wg.Done()
			res[i] = w.saveDoc(ctx, w.docName(d), d, w.saveWait())
		})
	}
	wg.Wait()
	return res
}

// docName is d's workspace name. Any goroutine.
func (w *Workspace) docName(d *view.Document) string {
	w.mu.Lock()
	defer w.mu.Unlock()
	for name, x := range w.names {
		if x == d {
			return name
		}
	}
	return d.Path
}

// saveEnded waits for what runs on d, within ctx.
func (w *Workspace) saveEnded(ctx context.Context, d *view.Document) bool {
	return w.bounded(ctx, d.WaitSave)
}

// bounded runs fn (a wait or a look at the disk) and waits for it within
// ctx: false when ctx ended first (fn goes on, its result unwaited).
func (w *Workspace) bounded(ctx context.Context, fn func()) bool {
	ch := make(chan struct{})
	safego.Go("bounded disk wait", w.panicked, func() { fn(); close(ch) })
	select {
	case <-ch:
		return true
	case <-ctx.Done():
		return false
	}
}

func (w *Workspace) saveDoc(ctx context.Context, name string, d *view.Document, wait time.Duration) FileResult {
	ctx, cancel := context.WithTimeout(ctx, wait)
	defer cancel()
	timedOut := FileResult{Path: name, Outcome: FileTimedOut}
	initCS := d.CloseState()
	if initCS.Kept == view.KeptDiscarded {
		return FileResult{Path: name, Outcome: FileRefused, Why: "discarded"}
	}
	if st, _ := d.Status(); st == view.SaveDiskChanged {
		// what was asked may have healed (a link put back): look again
		// before refusing (review round 5, R109); within the same bound as
		// the save (review round 7: a hung disk hung SaveDocs)
		if !w.bounded(ctx, d.CheckDisk) {
			return timedOut
		}
	}
	_, initWriteSeq := d.Written()
	initReloads := d.ReloadCount()
	if !w.saveEnded(ctx, d) {
		return timedOut
	}
	if d.DiskConflict() {
		_, why := d.Status()
		return FileResult{Path: name, Outcome: FileRefused, Why: firstOf(why, "changed on disk")}
	}
	cs := d.CloseState()
	if cs.Kept == view.KeptDiscarded {
		return FileResult{Path: name, Outcome: FileRefused, Why: "discarded"}
	}
	if !cs.Pending() {
		if _, curWriteSeq := d.Written(); curWriteSeq != initWriteSeq {
			return FileResult{Path: name, Outcome: FileSaved} // a save of the person's landed while this waited
		}
		if initCS.Pending() && d.ReloadCount() != initReloads {
			return FileResult{Path: name, Outcome: FileRefused, Why: "reloaded from disk"}
		}
		return FileResult{Path: name, Outcome: FileAlreadyClean} // clean, by no save of the person's: nothing claimed (R106)
	}
	// The save is known by its ticket alone (R106): its outcome is what
	// the result says, never a counter of anyone's writes.
	t, ok := d.SaveTicket(true)
	if !ok {
		_, why := d.Status()
		if d.CloseState().Kept == view.KeptDiscarded {
			return FileResult{Path: name, Outcome: FileRefused, Why: "discarded"}
		}
		if d.DiskConflict() {
			return FileResult{Path: name, Outcome: FileRefused, Why: firstOf(why, "changed on disk")}
		}
		return FileResult{Path: name, Outcome: FileRefused, Why: firstOf(d.SaveFailure(), why, "the save did not start")}
	}
	switch o, why := d.WaitTicket(ctx, t); o {
	case view.SaveLanded:
		return FileResult{Path: name, Outcome: FileSaved, Ticket: t} // the file holds the text as it was when this save started
	case view.SaveUnknown:
		return FileResult{Path: name, Outcome: FileUnknown, Why: why, Ticket: t} // why: the store's answer (a lost link, a host store's panic)
	case view.SaveRefused:
		_, st := d.Status()
		return FileResult{Path: name, Outcome: FileRefused, Why: firstOf(why, st, "not written"), Ticket: t}
	case view.SaveRetired:
		return FileResult{Path: name, Outcome: FileRefused, Why: "discarded or superseded while it was under way", Ticket: t}
	default: // queued or running: the bound came first
		timedOut.Ticket = t // still alive (R106 (9)): it may land, and is the person's if it does
		return timedOut
	}
}

// DiscardDocs is the one discard of a close (Discard all, a host's
// DiscardAll, dt discard-all, one tab's answer): each document's text is
// dropped and the file's loaded (view.Document.Discard: never written by
// any path), and one result per document comes back once its discard has
// ended (FileDiscarded) or its bound has (FileTimedOut: Config.SaveWait,
// as each save's, or ctx; a discard behind a hung save waits for it). Any
// goroutine; it blocks.
func (w *Workspace) DiscardDocs(ctx context.Context, docs []*view.Document) []FileResult {
	ctx, cancel := context.WithTimeout(ctx, w.saveWait()) // the discards run together: one bound is each one's
	defer cancel()
	res := make([]FileResult, len(docs))
	for i, d := range docs {
		res[i] = FileResult{Path: w.docName(d), Outcome: FileDiscarded}
		if !docClean(d) {
			d.Discard()
		}
	}
	for i, d := range docs {
		timedOut := false
		for {
			if d.CloseState().Flight == view.FlightNone {
				break
			}
			select {
			case <-ctx.Done():
				res[i].Outcome = FileTimedOut
				timedOut = true
			case <-time.After(5 * time.Millisecond):
				continue
			}
			break
		}
		if !timedOut {
			cs := d.CloseState()
			if cs.Kept != view.KeptClean && cs.Kept != view.KeptDiscarded {
				res[i].Outcome = FileRefused
				res[i].Why = "changed during discard"
			}
		}
	}
	return res
}

func docClean(d *view.Document) bool {
	return FileState{Doc: d, State: d.CloseState()}.Clean()
}

// discardedOverSave: the person discarded d's text while a save of it
// was in flight (its outcome unknown yet, perhaps never): the quit's
// forced way out of a hung save (R97).
func discardedOverSave(d *view.Document) bool {
	return FileState{Doc: d, State: d.CloseState()}.DiscardedOverSave()
}

func firstOf(s ...string) string {
	for _, x := range s {
		if x != "" {
			return x
		}
	}
	return ""
}
