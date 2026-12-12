package ui

import (
	"strings"

	"github.com/somefunprojects/kaagaz/agentport"
	"github.com/somefunprojects/kaagaz/comments"
	"github.com/somefunprojects/kaagaz/port"
)

// A comment on a tour (the brief's fallback, DECISIONS "a comment on a
// tour"): in a tour tab the comment key with nothing selected opens the
// input slot over the tour; enter puts what was typed on the clipboard as
// the compact form writes a comment (agentport.RenderTourNote), quoted with
// the tour's title and, the caret in a stop's excerpt, that stop's sentence
// and PATH:LINES, as they were when the box opened. It is no Book entry: a
// tour has no file in the worktree to anchor to, and nothing is kept once
// the slot closes; the tour asked again closes it (hostInput). A selection
// in an excerpt, or a file entered in place, is commented on as code, as in
// any results tab.

const inputTourComment inputKind = 8

// tourCommentHere is the comment key in a tour tab with no selection: it
// opens the slot (open already: left as it is, with what is typed) and
// reports true; false anywhere else, where the key does what it does.
func (w *Workspace) tourCommentHere(h port.Host) bool {
	if w.inp != nil && w.inp.kind == inputTourComment {
		return true
	}
	p := w.focusedResults()
	if w.comp != nil || w.target() != paneRight || p == nil || !p.tourBoxRules() {
		return false
	}
	if ed, _ := w.caretEditor(); ed != nil && (!ed.Selections().Main().Empty() || len(ed.Selections().Ranges()) > 1) {
		return false
	}
	n := &agentport.TourNote{Title: p.title, Stops: len(p.stops)}
	if k := p.tourStopIn(); k >= 0 {
		n.Stop, n.Sentence = k+1, p.stops[k].cells[1].Text // as the row shows it (display.SafeLine)
		if x := p.xs[k]; len(x.ranges) > 0 {
			n.Path, _ = w.rel(x.path)
			n.Lines = comments.Lines{First: x.ranges[0].First, Last: x.ranges[0].Last}
		}
	}
	w.closeInput(h, true)
	in := w.openInput(h, inputTourComment, paneRight, "")
	in.tour, in.tourSets = n, p.sets
	in.ed.MaxLen = w.cfg.Book.MaxBody()
	w.syncFocus(h)
	return true
}

// tourBoxRules reports whether p is a tour whose comment key (nothing
// selected) opens the tour's box rather than commenting on code: the tour
// itself, no file entered, its stops' excerpts all there.
func (p *mbPane) tourBoxRules() bool {
	return p.by == byTour && p.m.Entered() == "" && len(p.stops) == len(p.xs)
}

// tourStopIn is the stop (from 0) whose excerpt has the caret, or -1: the
// caret on a title, paragraph, sentence or head row is in no stop.
func (p *mbPane) tourStopIn() int {
	f, _ := p.list.Focused()
	if f == 0 || p.list.OffText || p.aim != 0 {
		return -1
	}
	for i, st := range p.stops {
		if id, ok := p.m.ID(st.code); ok && id == f {
			return i
		}
	}
	return -1
}

// tourCommentSend is enter in the slot: the comment, quoted, goes to the
// clipboard and the slot closes; empty, the slot stays and says so.
func (w *Workspace) tourCommentSend(h port.Host) {
	in := w.inp
	body := strings.TrimSpace(in.ed.Text())
	if body == "" {
		w.say("Tour comment: Enter to copy, Esc to cancel")
		return
	}
	w.closeInput(h, true)
	n := *in.tour
	n.Body = body
	h.WriteClipboard(agentport.RenderTourNote(n))
	w.say("Tour comment copied — paste in agent session")
}
