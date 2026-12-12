package ui

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"unicode"

	"github.com/somefunprojects/kaagaz/internal/display"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/view"
	"github.com/somefunprojects/kaagaz/wire"
)

// ---------------------------------------------------------------- search across files
//
// DECISIONS, "Search across files". cmd-shift-F opens the slot as kind
// search; enter asks the lookups' Search in-process (what dt search asks)
// and shows the hits as dt search --show does: Control.Show with the
// references wire.HitRefs makes, so resolving, the excerpts and the
// multibuffer are that path's, and the dropped-hit words that copy's.

const inputSearch inputKind = 3 // 2 is quick open's (job 2)

// String is the kind's name, as Focus and CaretIn say it.
func (k inputKind) String() string {
	return map[inputKind]string{
		inputFind:            "find",
		inputOpen:            "open",
		inputSearch:          "search",
		inputGoto:            "goto",
		inputSymbolFile:      "symbol.file",
		inputSymbolWorkspace: "symbol.workspace",
		inputRename:          "rename",
		inputTourComment:     "tour.comment",
		inputNewFile:         "newfile",
	}[k]
}

// SearchFunc answers a text search: the lookups dt search asks, in-process.
type SearchFunc func(ctx context.Context, r wire.SearchRequest) (wire.LookupResult, error)

// searchSvc is the search cmd-shift-F asks and the Show its hits go through.
type searchSvc struct {
	ask  SearchFunc
	show func(context.Context, wire.ShowRequest) (wire.ViewInfo, error) // its context carries the tab asked in (askedIn, job E)
}

// SetSearch gives the window the search cmd-shift-F asks (lookup/serve);
// nil: none. Any goroutine.
func (c *Control) SetSearch(fn SearchFunc) {
	if fn == nil {
		c.w.searchSvc.Store(nil)
		return
	}
	c.w.searchSvc.Store(&searchSvc{fn, c.Show})
}

// askedIn is the context key saying the search box asked (true):
// Control.Show opens several hits as asked from code (openResultsFrom).
type askedIn struct{}

// errSearchCrashed is a search that ended in a panic (the engine's, or the
// show's): said, as any failure.
var errSearchCrashed = errors.New("the search engine crashed (logged)")

// slotKeeps reports whether command id leaves the open slot open (it runs
// with the box there): save, allow, deny, Toggle Tab Marks (a look); cmd-F, cmd-shift-F and cmd-P,
// which open their own kind in its place or select its text (replace too); next and previous match,
// which step in find and in another kind only say they are find's
// (findKeyHere). Any other command closes the box first, as esc does.
// inputKey and Run ask this: one rule for every kind.
func (w *Workspace) slotKeeps(id string) bool {
	switch id {
	case CmdSave, CmdAllow, CmdDeny, CmdFind, CmdReplace, CmdSearch, CmdReplaceInFiles, CmdQuickOpen, CmdNewFile, CmdFindNext, CmdFindPrevious, CmdGoToLine, CmdSymbolFile, CmdSymbolWorkspace, CmdRename, CmdToggleTabMarks:
		return true
	}
	return false
}

// findKeyHere is next or previous match with a slot of another kind open:
// false, and the strip says what the key does, the box left as it is.
func (w *Workspace) findKeyHere() bool {
	if w.inp == nil || w.inp.kind == inputFind {
		return true
	}
	w.say("%s: next match — %s: find in file", w.keyName(CmdFindNext), w.keyName(CmdFind))
	return false
}

// searching is the slot's search: the one in flight and what the box says.
// Closing the slot or a newer enter cancels the one in flight; its answer
// then opens nothing (Control.do runs no job whose context ended).
type searching struct {
	cancel func() // the search, preview, or apply in flight; nil: none
	seq    int    // raised by every enter / apply
	say    string
	needs  bool // say in NeedsYou's colour
	// replace across files (replace_files.go; active when input.repl is true)
	previewing   bool
	applying     bool
	previewReady bool
	previewQuery string
	previewRev   buffer.Rev
	preview      *replacePreview
}

// openSearch is cmd-shift-F: the box at the top of the pane (the file
// pane's, or a multibuffer's), seeded from a one-line selection, else the
// last search, selected. Again while open: its text selected.
func (w *Workspace) openSearch(h port.Host) {
	if w.inp != nil && w.inp.kind == inputSearch {
		if w.inp.onRepl {
			w.replaceSwap(h) // the keys to the search line
		}
		w.inp.ed.SelectRange(paneHost{h}, 0, len(w.inp.ed.Text()))
		return
	}
	pane, ed := w.findPane()
	if pane == paneNone || pane == paneRight && w.listResults() == nil { // the review (find's pane there): the box goes over the file pane
		pane, ed = paneLeft, nil
	}
	seed := w.lastSearch
	if t, ok := oneLine(ed); ok {
		seed = t
	}
	w.openInput(h, inputSearch, pane, seed).search = &searching{}
	w.syncFocus(h)
}

// oneLine is ed's selection if it is on one line.
func oneLine(ed *view.Editor) (string, bool) {
	if ed == nil {
		return "", false
	}
	r := ed.Selections().Main()
	t := ed.TextView().Text.Slice(r.From(), r.To()).String()
	return t, !r.Empty() && !strings.Contains(t, "\n")
}

// searchRun is enter in the search box: the search in flight is replaced by
// one for the box's text, literal, case-insensitive unless it has an
// upper-case letter (find's rule). The box says "searching…" until the
// answer; the hits open as a multibuffer and the box closes, or the box
// says why nothing opened and stays.
func (w *Workspace) searchRun(h port.Host) {
	in, s := w.inp, w.inp.search
	if s.cancel != nil {
		s.cancel()
		s.cancel = nil
	}
	s.seq++
	q := in.ed.Text()
	w.lastSearch = q
	svc := w.searchSvc.Load()
	s.needs = true
	switch {
	case q == "":
		s.say = "type the text to search for"
		return
	case svc == nil:
		s.say = "Search unavailable: no lookup service"
		return
	}
	life := w.life   // Close ends the search too
	if life == nil { // a Workspace not made by New (tests)
		life = context.Background()
	}
	ctx, cancel := context.WithCancel(context.WithValue(life, askedIn{}, true))
	s.cancel, s.say, s.needs = cancel, "searching…", false
	seq := s.seq
	req := wire.SearchRequest{Pattern: q, IgnoreCase: strings.IndexFunc(q, unicode.IsUpper) < 0}
	w.mu.Lock()
	w.checks++ // Loading and Busy until the answer is taken in
	w.mu.Unlock()
	w.loader("search", func() {
		var v wire.LookupResult
		var said []string
		var info wire.ViewInfo
		shown, err := false, errSearchCrashed // until the engine answers: a panic lands as this
		// every way out lands, so the check ends and the box says something;
		// a panic goes on to safego after (logged, or fails a strict run)
		defer w.postDone(w.checkDone, func(h port.Host) {
			defer h.Invalidate()
			w.searchLanded(h, in, seq, q, v, said, info, shown, err)
		})
		v, err = svc.ask(ctx, req)
		var refs []wire.Ref
		refs, said = wire.HitRefs(v)
		if err == nil && v.Layer != "" && len(refs) > 0 {
			err = errSearchCrashed // a panic in show lands as this
			// a results tab titled by the text (tabs-a); a literal search: each hit spans q
			info, err = svc.show(ctx, wire.ShowRequest{Kind: wire.ShowRefs, Refs: refs, Hits: true, Cols: wire.HitCols(v, refs), Width: len(q), Title: q, From: wire.Origin{Program: "search"}})
			shown = err == nil
		}
	})
}

// searchLanded takes a search's answer in. Shown: the hits opened (the
// slot was open and this was its newest search when they did), said in
// the hint strip and the box closes. Otherwise, if the box still waits for
// it, the box says why nothing opened and stays.
func (w *Workspace) searchLanded(h port.Host, in *input, seq int, q string, v wire.LookupResult, said []string, info wire.ViewInfo, shown bool, err error) {
	live := w.inp == in && in.search.seq == seq
	if live {
		in.search.cancel()
		in.search.cancel = nil
	}
	if !shown && !live {
		return // esc, a newer enter, or the box closed: nothing opened
	}
	tail := said
	tail = append(tail, wire.Coverage(v)...)
	if len(v.Notes) > 0 {
		tail = append(tail, display.SafeLine(v.Notes[0]))
	}
	typed := q // as typed: spaces are part of a literal search (clip would fold them)
	if len(typed) > 40 {
		typed = typed[:cutAt(typed, 40)] + "…"
	}
	quoted := "“" + display.SafeLine(typed) + "”"
	var line string
	switch {
	case shown && len(info.Refs) > 1:
		line = fmt.Sprintf("%d places with %s shown in a multibuffer", len(info.Refs), quoted)
	case shown:
		line = fmt.Sprintf("1 place with %s: %s", quoted, display.SafeLine(wire.Ref{Path: info.Path, Lines: info.Lines}.String()))
	case errors.As(err, new(*unsavedHit)): // the one hit, refused at the landing (Show)
		first, _, _ := strings.Cut(err.Error(), "\n")
		line, shown = "1 place with "+quoted+": "+display.SafeLine(first), true // answered: said in the strip, the box closes
		tail = nil
	case err != nil:
		first, _, _ := strings.Cut(err.Error(), "\n") // Show's list of refused references follows
		line = "search failed: " + display.SafeLine(first)
	case v.Layer == "":
		line = "search unavailable: " + display.SafeLine(v.Fallback)
	case len(said) == 0:
		line = "no matches for " + quoted
	default:
		line = "nothing to show for " + quoted
	}
	if len(tail) > 0 {
		line += " · " + strings.Join(tail, " · ")
	}
	if !shown {
		in.search.say, in.search.needs = line, true
		return
	}
	w.say("%s", line)
	if live {
		w.closeInput(h, false)
	}
}
