package embed

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/somefunprojects/kaagaz/internal/diskguard"
	"github.com/somefunprojects/kaagaz/internal/safego"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/ui"
	"github.com/somefunprojects/kaagaz/view"
)

// ---------------------------------------------------------------- close (R95)
//
// The editor never saves on its own at close. Close and Sleep refuse
// (ErrUnsaved, naming the files) while any document's close state is not
// clean: unsaved, a save in doubt, or anything running on it. A host reads
// Unsaved, asks the person, calls SaveAll or DiscardAll (awaited), then
// Close; CloseDiscard is the explicit drop and close. Every answer here is
// read from the one close state of each document (view.CloseState,
// ui.Workspace.CloseStates).

// notClean is the files whose close state is not clean, sorted.
func (e *Editor) notClean() []string { return e.notCleanFor(nil) }

// notCleanFor is notClean; a file in drops at the revision the person saw
// counts as clean, whatever runs on it (the modal's Discard all, R97).
func (e *Editor) notCleanFor(drops []ui.Drop) []string {
	return e.closeStates(func(f ui.FileState) bool { return f.Clean() || ui.Dropped(drops, f.Doc) })
}

// nothingUnsavedBeyond: no file is unsaved but those in drops at their
// revision (ui.Workspace.UnsavedBeyond, the one rule the quit shares).
func (e *Editor) nothingUnsavedBeyond(drops []ui.Drop) bool {
	ws := e.cl.ws.Load()
	return ws == nil || len(ws.UnsavedBeyond(drops)) == 0
}

// unsavedNow is the files that are unsaved (ui.FileState.Unsaved), sorted:
// what Unsaved and State report. A clean file whose change on disk is
// being brought in is not one of them.
func (e *Editor) unsavedNow() []string {
	return e.closeStates(func(f ui.FileState) bool { return !f.Unsaved() })
}

// closeStates is the files, sorted, for which ok is false.
func (e *Editor) closeStates(ok func(ui.FileState) bool) []string {
	ws := e.cl.ws.Load()
	if ws == nil {
		return nil
	}
	var out []string
	for _, f := range ws.CloseStates() {
		if !ok(f) {
			out = append(out, f.Path)
		}
	}
	return out
}

// Close removes the view and ends the editor, if every open file is clean;
// otherwise it changes nothing and returns ErrUnsaved naming the files
// (Unsaved): the editor never saves on its own (R95). Input under way (a
// key, a click, an input method's edit being taken in) is waited for
// first, at most 2 s, holding no lock (R105): never a "busy, try again";
// ErrInputStuck if it did not end. Beyond that it does not block: the
// files are closed and the outbox stopped on a goroutine of its own, Done
// is closed when that is over, or after Options.CloseWait. No input is
// handled and no host callback starts once it has decided (R73).
// Comments not sent stay in the Book (gone with an in-memory one: Err
// wraps ErrUnsent). Close after Close (or CloseDiscard) is nil.
func (e *Editor) Close() (err error) {
	defer safego.Catch("embed: Editor.Close", e.caught(&err))
	return e.decide(false)
}

// CloseDiscard closes whatever is unsaved: the person chose to drop it.
// After Done, Unsaved names the files whose text was dropped; Err does not
// report them. Comments are never dropped by it (ErrUnsent). It waits for
// input under way as Close does; if that did not end in time it closes
// all the same, and the input is dropped with the text.
func (e *Editor) CloseDiscard() {
	defer safego.Catch("embed: Editor.CloseDiscard", e.caught(nil))
	if e.isClosed() {
		return
	}
	var drop []string // a clean file whose disk text was being brought in drops nothing
	if e.decideInput(func() bool { drop = e.unsavedNow(); return true }) != nil {
		drop = e.unsavedNow() // stuck input: dropped with the rest
	}
	if ws := e.cl.ws.Load(); ws != nil {
		for _, f := range ws.CloseStates() {
			if f.Unsaved() {
				// the person drops it: its save under way, if any, never
				// writes from now (its ticket retired, R106); the gate is
				// shut, so no discard's reload starts either
				f.Doc.Discard()
			}
		}
	}
	e.close(drop)
}

// inputWait bounds the wait for input under way (R105): 2 s (a
// time.Duration; tests shorten it).
var inputWait atomic.Int64

func init() { inputWait.Store(int64(2 * time.Second)) }

// decideInput makes a decision with no input taken in between its look
// and its outcome (the gate, client.look and client.shut): it waits for
// input under way to end, looks, and calls decide; decide true shuts the
// gate for good (closing: no input from now), false opens it again. An
// input that came in during the look is let in, and the decision is made
// again. All of it within inputWait, holding no lock (R101): ErrInputStuck
// if input did not let it decide in time; ErrClosed once another decision
// closed the editor. A host never sees "busy".
func (e *Editor) decideInput(decide func() (shut bool)) error {
	return e.decideInputWithin(time.Duration(inputWait.Load()), decide)
}

// decideInputWithin is decideInput with its own bound (0: one look). A
// refused look comes with the gate's next move (lookOrWait); it waits for
// that or the bound, holding no lock, then looks again: no spin, no
// polling, and input that ended between the look and the wait wakes it at
// once (the channel was taken with the look).
func (e *Editor) decideInputWithin(wait time.Duration, decide func() (shut bool)) error {
	deadline := time.Now().Add(wait)
	var timer *time.Timer
	defer func() {
		if timer != nil {
			timer.Stop()
		}
	}()
	for {
		if e.isClosed() {
			return ErrClosed
		}
		n, ok, moved := e.cl.lookOrWait()
		if ok {
			if !e.decideLooked(decide) {
				e.cl.unlook()
				return nil
			}
			if e.cl.shut(n) {
				return nil
			}
			// input came in during the look: it was let in; look again
			if time.Now().After(deadline) {
				return e.inputStuck()
			}
			continue
		}
		left := time.Until(deadline)
		if left <= 0 {
			return e.inputStuck()
		}
		if idleWaitHook != nil {
			idleWaitHook()
		}
		if timer == nil {
			timer = time.NewTimer(left)
		} else {
			timer.Reset(left)
		}
		select {
		case <-moved:
			if e.cl.gate.g.ClosedForGood() {
				return ErrClosed // another decision closed the editor
			}
		case <-timer.C:
			if e.isClosed() {
				return ErrClosed
			}
			return e.inputStuck()
		}
	}
}

// idleWaitHook, set by a test, runs in decideInputWithin after a refused
// look and before its wait (the seam where input may end unseen).
var idleWaitHook func()

// decideLooked calls decide with a look open: a panic in it leaves no look
// open (R100), and the panic goes on.
func (e *Editor) decideLooked(decide func() bool) (shut bool) {
	ok := false
	defer func() {
		if !ok {
			e.cl.unlook()
		}
	}()
	shut = decide()
	ok = true
	return shut
}

// decide is Close's and Sleep's look: with the view's input watched (so no
// edit lands between the look and the close), every file clean (and for
// Sleep nothing else at risk), it closes; else it refuses and nothing
// changes.
func (e *Editor) decide(sleep bool) error { return e.decideAs(sleep, false, nil) }

// closedAnswer: the editor is closed (done), and decideAs's answer then.
func (e *Editor) closedAnswer(sleep, fromModal bool) (done bool, err error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.closedAnswerLocked(sleep, fromModal)
}

// closedAnswerLocked is closedAnswer with e.mu held.
func (e *Editor) closedAnswerLocked(sleep, fromModal bool) (done bool, err error) {
	switch {
	case !e.closed:
		return false, nil
	case fromModal && e.modalDone && (!sleep || e.asleep || e.modalSleepable):
		return true, nil
	case sleep && !e.asleep:
		return true, ErrClosed
	}
	return true, nil
}

// decideAs is decide; fromModal: after the close modal's answer; drops:
// that answer was Discard all (ui.Outcome.Drops), so a file still at the
// revision the person saw is no obstacle, whatever runs on it (R97: the
// explicit drop; its saves were stopped, R106), and its text is dropped
// once the gate shut. A check that fails drops nothing.
func (e *Editor) decideAs(sleep, fromModal bool, drops []ui.Drop) error {
	return e.decideWithin(sleep, fromModal, drops, time.Duration(inputWait.Load()))
}

// decideWithin is decideAs, waiting at most wait for input under way.
func (e *Editor) decideWithin(sleep, fromModal bool, drops []ui.Drop, wait time.Duration) error {
	if done, err := e.closedAnswer(sleep, fromModal); done {
		return err
	}
	refused := ErrUnsaved
	if sleep {
		refused = ErrNotAsleep
	}
	var refusal error
	// bringing: only clean files' disk text is being brought in (a merge, a
	// reload): nothing is unsaved, and the decision waits for it (R98: no
	// buffer changes after the check), within the bound input has
	var bringing []string
	// sleepable: a Sleep that joined this close's modal is answered by it
	// (closedAnswer), so whether it could sleep is decided in the same look
	// as the close, never after the gate shut (a joined Sleep was refused
	// "the editor is closed" when something after the shut, e.g. a flight
	// the shut gate refused, was counted)
	sleepable := false
	decide := func() bool {
		files := e.notCleanFor(drops)
		why := files
		atRisk := files
		if sleep || fromModal {
			atRisk = e.atRiskFor(drops)
		}
		if sleep {
			why = atRisk
		}
		bringing = nil
		switch {
		case len(why) == 0:
			refusal = nil
			sleepable = fromModal && (sleep || len(atRisk) == 0)
			return true
		case e.nothingUnsavedBeyond(drops) && len(why) == len(files):
			// every file left is clean and only bringing the disk's text in
			// (a dropped one is no obstacle: ui.Workspace.UnsavedBeyond)
			refusal, bringing = nil, files
			return false
		case len(files) > 0 && sleep:
			refusal = fmt.Errorf("%w (%w: %s): %s", refused, ErrUnsaved, strings.Join(files, ", "), strings.Join(why, ", "))
		default:
			refusal = fmt.Errorf("%w: %s", refused, strings.Join(why, ", "))
		}
		return false
	}
	deadline := time.Now().Add(wait)
	err := e.decideInputWithin(wait, decide)
	for err == nil && bringing != nil && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
		err = e.decideInputWithin(time.Until(deadline), decide)
	}
	if err == nil && bringing != nil {
		err = fmt.Errorf("%w (reading %s from disk)", ErrInputStuck, strings.Join(bringing, ", "))
	}
	if err != nil {
		if errors.Is(err, ErrClosed) { // another decision closed it meanwhile
			if done, err := e.closedAnswer(sleep, fromModal); done {
				return err
			}
		}
		if sleep {
			return fmt.Errorf("%w: %w", ErrNotAsleep, err)
		}
		return err
	}
	if refusal != nil {
		return refusal
	}
	e.mu.Lock()
	if done, err := e.closedAnswerLocked(sleep, fromModal); done { // another decision closed it after the shut
		e.mu.Unlock()
		return err
	}
	e.asleep = sleep
	if fromModal {
		e.modalDone = true
		e.modalSleepable = sleepable
	}
	e.mu.Unlock()
	ui.DropText(drops) // the gate is shut: no discard's reload starts, nothing is read
	e.close(nil)
	return nil
}

// FileResult is one file's SaveAll or DiscardAll result (ui's: the one
// save and the one discard).
type (
	FileResult  = ui.FileResult
	FileOutcome = ui.FileOutcome
)

const (
	FileSaved     = ui.FileSaved     // the file holds the text as it was when its save started
	FileRefused   = ui.FileRefused   // not written: Why says why
	FileUnknown   = ui.FileUnknown   // the store could not tell whether it was written (in doubt)
	FileTimedOut  = ui.FileTimedOut  // no answer within its bound: it may still land
	FileDiscarded = ui.FileDiscarded // its text dropped, the file's loaded
	// FileAlreadyClean: the file already held the text, by no save of the
	// person's (someone else's write, or the text came to equal it):
	// nothing written, nothing claimed (R106).
	FileAlreadyClean = ui.FileAlreadyClean
)

// SaveAll saves every file whose text is not on disk (unsaved, or a save in
// doubt), in parallel, as cmd-S saves one (R39), each bounded by
// Options.CloseWait and ctx, and returns one result per file, never
// guessed (ui.Workspace.SaveDocs, the one save). It blocks until every
// result is known: call it off the UI thread, then Close.
func (e *Editor) SaveAll(ctx context.Context) (res []FileResult, err error) {
	defer safego.Catch("embed: Editor.SaveAll", e.caught(&err))
	if err := e.inputEnded(); err != nil {
		return nil, err
	}
	docs, ws, err := e.notCleanDocs()
	if err != nil || ws == nil {
		return nil, err
	}
	return ws.SaveDocs(ctx, docs), nil
}

// ErrSaveUnderWay: Reload was asked while a save of the file is under way
// or queued; it is refused, never waited for: reload after the save ends.
var ErrSaveUnderWay = view.ErrSaveUnderWay

// Reload replaces path's text by the file on disk, as the person's
// file.reload (TextReload) does: one undo takes it back (a read-only tab's
// reload has no undo: nothing of the person's was in it). It returns once
// the reload started, or why it did not: ErrSaveUnderWay while a save of
// the file runs or waits its turn (the save goes on). Any goroutine; it
// does not wait for the view.
func (e *Editor) Reload(path string) (err error) {
	defer safego.Catch("embed: Editor.Reload", e.caught(&err))
	defer diskguard.UI("Editor.Reload")() // the host's UI thread: no file system call (R102)
	if e.isClosed() {
		return ErrClosed
	}
	if ws := e.cl.ws.Load(); ws != nil {
		for _, f := range ws.CloseStates() {
			if f.Path == path {
				return f.Doc.TryReload()
			}
		}
	}
	return fmt.Errorf("embed: %s is not open", path)
}

// DiscardAll drops the text of every file not on disk and loads the file's
// (ui.Workspace.DiscardDocs, the one discard: never written by any path),
// one result per file once each discard has ended or ctx has. Then Close.
func (e *Editor) DiscardAll(ctx context.Context) (res []FileResult, err error) {
	defer safego.Catch("embed: Editor.DiscardAll", e.caught(&err))
	if err := e.inputEnded(); err != nil {
		return nil, err
	}
	docs, ws, err := e.notCleanDocs()
	if err != nil || ws == nil {
		return nil, err
	}
	return ws.DiscardDocs(ctx, docs), nil
}

// inputStuck is the error past inputWait: the one place to name what
// held the gate (R98's multi-file applies, once merged).
func (e *Editor) inputStuck() error {
	if hs := e.cl.gate.g.Holding(); len(hs) > 0 {
		// a multi-file apply holds the gate (R98): the close waits for it
		return fmt.Errorf("%w (%s)", ErrInputStuck, strings.Join(hs, ", "))
	}
	return ErrInputStuck
}

// inputEnded waits for input under way to be taken in (an edit being
// typed is in what SaveAll and DiscardAll find), as Close does; input
// after it is the person's next edit.
func (e *Editor) inputEnded() error {
	return e.decideInput(func() bool { return false })
}

func (e *Editor) notCleanDocs() ([]*view.Document, *ui.Workspace, error) {
	if e.isClosed() {
		return nil, nil, ErrClosed
	}
	ws := e.cl.ws.Load()
	if ws == nil {
		return nil, nil, nil
	}
	var docs []*view.Document
	for _, f := range ws.CloseStates() {
		if !f.Clean() {
			docs = append(docs, f.Doc)
		}
	}
	return docs, ws, nil
}

// CloseKind is how a RequestClose or RequestSleep ended (or stands).
type CloseKind uint8

const (
	Closed          CloseKind = iota + 1 // every file was clean: closed (asleep) at once
	ClosedSaved                          // the person chose Save all, every file saved: closed
	ClosedDiscarded                      // the person chose Discard all: closed
	CloseCancelled                       // the person chose Cancel: everything as it was
	CloseSaveFailed                      // Save all left files unsaved (Left): the modal stays open
	CloseRefused                         // not closed for another reason (Why): Sleep's comments in memory, say
)

// CloseOutcome is what a RequestClose or RequestSleep came to.
type CloseOutcome struct {
	Kind CloseKind
	Left []FileResult // CloseSaveFailed: the files not saved, with why
	Why  string       // CloseRefused
}

// RequestClose closes the editor if every file is clean; otherwise it opens
// the close modal in the editor's pane (Save all, Discard all, Cancel),
// which takes all input until answered, and closes once the person's
// choice has made every file clean. Options.OnCloseOutcome is told how it
// ended (and each Save all that left files unsaved). It does not block.
func (e *Editor) RequestClose() {
	defer safego.Catch("embed: Editor.RequestClose", e.caught(nil))
	e.request(false)
}

// RequestSleep is RequestClose for Sleep (ErrNotAsleep's other reasons,
// comments kept in memory only, end it as CloseRefused).
func (e *Editor) RequestSleep() {
	defer safego.Catch("embed: Editor.RequestSleep", e.caught(nil))
	e.request(true)
}

func (e *Editor) request(sleep bool) {
	a := e.ask() // before anything that may panic: a stop tells it (R100)
	// One look now, with no wait: the usual case (no input under way)
	// decides here. Input under way, or coming in during the look: the
	// decision goes on a goroutine, where it waits for the input as Close
	// does; the outcome comes through OnCloseOutcome either way. The
	// caller is never held.
	err := e.decideWithin(sleep, false, nil, 0)
	if errors.Is(err, ErrInputStuck) {
		safego.Go("embed: RequestClose's decision", e.panicked, func() { e.afterDecide(sleep, e.decide(sleep), a) })
		return
	}
	e.afterDecide(sleep, err, a)
}

func (e *Editor) afterDecide(sleep bool, err error, a *closeAsk) {
	switch {
	case err == nil:
		e.answer(a, CloseOutcome{Kind: Closed})
		return
	case errors.Is(err, ErrInputStuck) && len(e.cl.gate.g.Holding()) > 0:
		// a rename or replace across files is being written (R98): the
		// modal says so and waits for it, as for a save under way (R97)
	case !errors.Is(err, ErrUnsaved):
		e.answer(a, CloseOutcome{Kind: CloseRefused, Why: err.Error()})
		return
	case sleep && len(e.atRisk()) > len(e.notClean()):
		// Non-file blockers (e.g. memory-only drafts) cannot be resolved by
		// saving or discarding files: refuse before opening the close modal.
		e.answer(a, CloseOutcome{Kind: CloseRefused, Why: err.Error()})
		return
	}
	why := ui.CloseHostClose
	if sleep {
		why = ui.CloseHostSleep
	}
	e.cl.doOrDrop(func(h port.Host, ws *ui.Workspace) {
		ws.OpenCloseModal(h, why, nil, func(o ui.Outcome) {
			switch {
			case len(o.Left) > 0:
				e.tell(CloseOutcome{Kind: CloseSaveFailed, Left: o.Left}) // not the end: the modal stays open
			case o.Kind == ui.OutcomeCancelled:
				e.answer(a, e.endedOutcome(CloseCancelled))
			default:
				kind := ClosedSaved
				var drops []ui.Drop
				if o.Kind == ui.OutcomeDiscarded {
					kind, drops = ClosedDiscarded, o.Drops
				}
				safego.Go("embed: the close modal's close", e.panicked, func() { // off the UI goroutine: decideAs waits for the answer's own input to end
					err := e.decideAs(sleep, true, drops)
					switch {
					case err == nil:
						e.answer(a, CloseOutcome{Kind: kind})
					case drops != nil && (errors.Is(err, ErrUnsaved) || errors.Is(err, ErrInputStuck) && len(e.cl.gate.g.Holding()) > 0):
						// Discard all's check failed (a file changed since the
						// answer, or an apply across files holds the gate):
						// nothing was dropped, and the prompt asks again
						e.afterDecide(sleep, err, a)
					default:
						e.answer(a, CloseOutcome{Kind: CloseRefused, Why: err.Error()})
					}
				})
			}
		})
	}, func() {
		e.answer(a, e.dropOutcome())
	})
}

// closeAsk is one RequestClose or RequestSleep, waiting for its outcome.
// Every one gets exactly one final outcome (answer), whatever happens: a
// stop while it waits (the close modal open, the workspace never run
// again) answers it CloseRefused (R100). CloseSaveFailed, which leaves the
// modal open, is not final.
type closeAsk struct{ done atomic.Bool }

// asksMu guards every Editor's asks (a short section, no call out).
var asksMu sync.Mutex

// ask registers a request.
func (e *Editor) ask() *closeAsk {
	a := &closeAsk{}
	asksMu.Lock()
	e.asks = append(e.asks, a)
	asksMu.Unlock()
	return a
}

// answer tells a its final outcome, once; a later answer is dropped.
func (e *Editor) answer(a *closeAsk, o CloseOutcome) {
	if !a.done.CompareAndSwap(false, true) {
		return
	}
	asksMu.Lock()
	e.asks = slices.DeleteFunc(e.asks, func(x *closeAsk) bool { return x == a })
	asksMu.Unlock()
	e.tell(o)
}

// answerAll answers every request still waiting (the stop).
func (e *Editor) answerAll(o CloseOutcome) {
	asksMu.Lock()
	pending := slices.Clone(e.asks)
	asksMu.Unlock()
	for _, a := range pending {
		e.answer(a, o)
	}
}

// tell gives the host a request's outcome, on a goroutine of its own (it is
// the one callback that may come after Close began: it reports it).
func (e *Editor) tell(o CloseOutcome) {
	if fn := e.opts.OnCloseOutcome; fn != nil {
		safego.Go("embed: telling OnCloseOutcome", e.panicked, func() {
			safego.Host("OnCloseOutcome", e.hostPanicked, func() { fn(o) })
		})
	}
}
