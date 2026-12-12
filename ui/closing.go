package ui

import (
	"errors"
	"maps"
	"slices"

	"github.com/somefunprojects/kaagaz/internal/display"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/view"
)

// ---------------------------------------------------------------- closing with unsaved edits (R95)
//
// A close (the window's button, cmd-Q, the Dock's Quit, a tab's ×, cmd-W,
// the menu) that meets a document that is not clean closes nothing: the
// close modal asks (closemodal.go, modal.go). The window's close and a
// quit ask about every document not clean; a tab's (a file's, a results
// tab's, the review's) about the documents it alone shows. Once the
// person's answer has made them clean (Save all, Discard all), the close
// goes ahead; Cancel closes nothing. The closes of SIGTERM and logout ask
// nothing (R85b's rule stands).

// errAsking: the close is the modal's to answer.
var errAsking = errors.New("Unsaved changes — respond in the close dialog")

// openDocs is every open file's document, by name, sorted. Any goroutine.
func (w *Workspace) openDocs() ([]string, map[string]*view.Document) {
	w.mu.Lock()
	docs := maps.Clone(w.names)
	w.mu.Unlock()
	return slices.Sorted(maps.Keys(docs)), docs
}

// MayClose is the person's close of the whole program, asked before the
// close begins: the window's close button, cmd-Q, the Dock's Quit, the
// window manager's close (giosurface.Options.MayClose). True: every
// document is clean (nothing unsaved, nothing in flight, no multi-file
// apply under way) and the close gate is shut (R98): nothing changes a
// buffer or writes a file from now until the window has closed. Else
// nothing closes and the modal asks (or, open already, the close joins
// it). A save in flight is unsaved until its outcome is known (R97): the
// modal says "saving a.go…" and waits; success lets the quit go on by
// itself, failure keeps it open naming the file and why. Its Save all or
// Discard all quits (Config.Quit) once the gate's check passes (closeStep).
// Like every method of the workspace it runs where no frame or event races
// it.
func (w *Workspace) MayClose() bool {
	if w.closed {
		return true
	}
	if w.gate.Decided() {
		return true // the quit is the person's answer: decided, and nothing has passed the gate since
	}
	if w.quitWanted && w.modal == nil {
		return false // answered already: the frame's close step makes the quit (a second cmd-Q asks nothing again)
	}
	if w.modal == nil && w.closeCheck(nil) {
		return true
	}
	w.askQuit(nil)
	return false
}

// askQuit opens (or joins) the close modal for the program's quit; once
// its answer has made every document clean, the frame's close step checks
// and quits (closeStep).
func (w *Workspace) askQuit(docs []*view.Document) {
	w.OpenCloseModal(w.hostOr(), CloseQuit, docs, func(o Outcome) {
		if o.Kind == OutcomeCancelled || len(o.Left) > 0 || w.cfg.Quit == nil {
			w.quitWanted, w.quitDrops = false, nil // no quit goes on: nothing is dropped for it
			return
		}
		// checked outside any delivery, at the next frame; a prompt that
		// only waited (closeStep) keeps the drops it waited with
		w.quitWanted, w.quitDrops = true, append(w.quitDrops, o.Drops...)
		w.wakeUp()
	})
}

// UnsavedBeyond is the files that are unsaved (FileState.Unsaved) and not
// in drops at the revision the person saw, sorted: what a close answered
// Discard all would still lose. With none, all that stands in its way
// ends by itself (a clean file bringing the disk's text in, a delivery):
// the close waits, it does not ask again (embed's decideAs, closeStep).
// Any goroutine.
func (w *Workspace) UnsavedBeyond(drops []Drop) []string {
	var out []string
	for _, f := range w.CloseStates() {
		if f.Unsaved() && !Dropped(drops, f.Doc) {
			out = append(out, f.Path)
		}
	}
	return out
}

// allClean reports whether every open document's close state is clean; a
// document in drops at the revision the person saw counts as clean,
// whatever runs on it (the quit's Discard all, R97). Any goroutine.
func (w *Workspace) allClean(drops []Drop) bool {
	for _, f := range w.CloseStates() {
		if !f.Clean() && !Dropped(drops, f.Doc) {
			return false
		}
	}
	return true
}

// closeCheck is the whole program's close check (R97, R98): with the gate
// looking, every document clean and no multi-file apply holding it; true
// shuts the gate, and from then nothing changes a buffer or writes a file.
// False changes nothing. UI goroutine, outside any delivery (MayClose,
// closeStep).
func (w *Workspace) closeCheck(drops []Drop) bool {
	for range 3 { // a delivery of another goroutine's (a flight's start) came in: look again
		if w.gate.Decided() {
			return true
		}
		n, ok := w.gate.Look()
		if !ok {
			return false
		}
		if !w.allClean(drops) {
			w.gate.Unlook()
			return false
		}
		if w.gate.Decide(n) {
			return true
		}
	}
	return false
}

// closeStep runs at each frame, outside any delivery: the close modal
// ends by itself once nothing it names is unclean (a save it waited for
// landed, R97), and a quit the modal's answer asked for is checked and
// made (closeStep is where the gate can look: a modal's answer arrives in
// a delivery). UI goroutine.
func (w *Workspace) closeStep(h port.Host) {
	w.settleModal(h)
	if !w.quitWanted || w.modal != nil || w.closed {
		return
	}
	if w.closeCheck(w.quitDrops) {
		DropText(w.quitDrops) // the gate is shut: no discard's reload starts, nothing is read
		w.quitWanted, w.quitDrops = false, nil
		w.cfg.Quit() // OnClose: Loop.Close
		return
	}
	if len(w.gate.Holding()) == 0 && len(w.UnsavedBeyond(w.quitDrops)) == 0 {
		if w.allClean(w.quitDrops) {
			w.wakeUp() // another goroutine's delivery was under way: the next frame looks again
			return
		}
		// only clean files bringing the disk's text in stand in the way:
		// the prompt names them and waits (it ends by itself once they are
		// clean, R97), and the drops wait with it
		var docs []*view.Document
		for _, f := range w.CloseStates() {
			if !f.Clean() && !Dropped(w.quitDrops, f.Doc) {
				docs = append(docs, f.Doc)
			}
		}
		w.askQuit(docs)
		return
	}
	w.quitWanted, w.quitDrops = false, nil
	w.askQuit(nil) // something is not clean again: the modal asks again, nothing dropped
}

// askTabClose asks about names, the documents only a closing tab shows;
// once the answer has made them clean, close runs; after Discard all, in
// the answer's delivery, with its drops (nil for any other answer). With
// none to ask about, close runs now.
func (w *Workspace) askTabClose(h port.Host, names []string, close func(h port.Host, drops []Drop)) {
	var docs []*view.Document
	for _, n := range names {
		if t := w.tabs[n]; t != nil {
			docs = append(docs, t.doc)
		}
	}
	if len(docs) == 0 {
		close(h, nil)
		return
	}
	w.OpenCloseModal(h, CloseTab, docs, func(o Outcome) {
		if o.Kind != OutcomeCancelled && len(o.Left) == 0 {
			close(w.hostOr(), o.Drops) // Discard all: in the answer's delivery, the tab closes without the text
		}
	})
}

// allDropped reports whether every document of names is in drops at the
// revision the person saw: a tab answered Discard all closes without
// their text; one that turned unsaved since is not the person's answer.
func (w *Workspace) allDropped(names []string, drops []Drop) bool {
	if drops == nil {
		return false
	}
	for _, n := range names {
		if t := w.tabs[n]; t != nil && !Dropped(drops, t.doc) {
			return false
		}
	}
	return true
}

// hostOr is the host of the last frame, or one that paints nothing.
func (w *Workspace) hostOr() port.Host {
	if w.host != nil {
		return w.host
	}
	return nopHost{}
}

// sayClose says why a close did not happen.
func (w *Workspace) sayClose(err error) {
	if err != nil && err != errAsking {
		w.say("%s", display.SafeLine(err.Error()))
	}
}
