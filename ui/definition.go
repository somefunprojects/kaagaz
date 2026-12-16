package ui

import (
	"cmp"
	"context"
	"fmt"
	"go/token"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	tokens "github.com/somefunprojects/kaagaz/index/classify"
	"github.com/somefunprojects/kaagaz/internal/display"
	"github.com/somefunprojects/kaagaz/internal/safego"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/rope"
	"github.com/somefunprojects/kaagaz/view"
	"github.com/somefunprojects/kaagaz/view/decor"
	"github.com/somefunprojects/kaagaz/view/filestore"
	"github.com/somefunprojects/kaagaz/view/syntax"
	"github.com/somefunprojects/kaagaz/wire"
)

// ---------------------------------------------------------------- go to the definition (cmd-click, CmdDefinition)
//
// DECISIONS.md, "Go to the definition". The answer is asked off the UI
// goroutine; it lands unless the person moved on by key, edit or a newer
// request (R72): the wheel, a press or the host taking the keys is not.

// DefRequest asks the definition of Name at a position in the tab's file:
// Path is the tab's (under the editor's root), Line and Col 1-based, Col
// in bytes of the text gopls reads there (R75 a): the buffer's while it is
// unsaved, else the file's, a byte order mark's three counted.
type DefRequest struct {
	Path      string
	Line, Col int
	Name      string
	Kind      LookKind       // what is asked there
	Seen      filestore.Hash // hover: the disk bytes the tab last read (lookup.Request.Seen)
}

// LookKind is what a lookup at a position asks: one pending lookup of any
// kind at a time (Workspace.defAt), each replacing the last.
type LookKind uint8

const (
	LookDef  LookKind = iota // the definition (cmd-B, cmd-click)
	LookRefs                 // every reference, the declaration included (CmdReferences)
	LookImpl                 // implementations, from gopls alone (CmdImplementations)
)

// lookCmd is each kind's command.
var lookCmd = map[string]LookKind{CmdDefinition: LookDef, CmdReferences: LookRefs, CmdImplementations: LookImpl}

// lookWords is how the strip names a kind's answer: "%s %s" with the name;
// none is a format of it; noun and nouns are without it.
var lookWords = [...]struct{ of, the, one, many, none, noun, nouns, abbr string }{
	LookDef:  {"the definition of", "the definition of", "definition of", "definitions of", "no definition found for %s", "definition", "definitions", "defs"},
	LookRefs: {"references to", "the references to", "1 reference to", "references to", "no references found to %s", "reference", "references", "refs"},
	LookImpl: {"implementations of", "the implementations of", "1 implementation of", "implementations of", "no implementations of %s found", "implementation", "implementations", "impls"},
}

// DefFunc answers a definition request: the lookups `dt def` asks, in-process.
type DefFunc func(ctx context.Context, r DefRequest) (wire.LookupResult, error)

// SetDef gives the window the lookup its cmd-click asks (lookup/serve);
// nil: none. Any goroutine.
func (w *Workspace) SetDef(fn DefFunc) { w.defFn.Store(&fn) }

// SetDef is Workspace.SetDef.
func (c *Control) SetDef(fn DefFunc) { c.w.SetDef(fn) }

// DoingFunc says what the lookup a cmd-click waits on is doing, in editor
// speak ("loading packages"; "" nothing to say), and since when (zero:
// count from the question). lookup/serve gives gopls's (front.Handle.Doing).
type DoingFunc func() (what string, since time.Time)

// SetDoing gives the window what its waiting line asks while a Go lookup
// waits; nil: the line says only that it waits. Any goroutine.
func (w *Workspace) SetDoing(fn DoingFunc) { w.doingFn.Store(&fn) }

// SetDoing is Workspace.SetDoing.
func (c *Control) SetDoing(fn DoingFunc) { c.w.SetDoing(fn) }

func (w *Workspace) newWaitTicker() (<-chan time.Time, func()) {
	if w.waitTick != nil {
		return w.waitTick()
	}
	t := time.NewTicker(time.Second)
	return t.C, t.Stop
}

// waitLine keeps the waiting line of the lookup at at saying what gopls
// does and for how long ("finding X (gopls: loading packages 6s)…"), once
// a second, while that line is still the one shown, until ctx ends (the
// caller cancels it when the answer is in; at.ctx ends at esc or a newer
// lookup). Any goroutine.
func (w *Workspace) waitLine(ctx context.Context, at *place, of, name string) {
	p := w.doingFn.Load()
	if p == nil || *p == nil {
		return
	}
	doing, asked := *p, time.Now()
	safego.Go("ui: the lookup's waiting line", w.panicked, func() {
		ch, stop := w.newWaitTicker()
		defer stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ch:
			}
			what, since := doing()
			if what == "" {
				continue
			}
			if since.Before(asked) {
				since = asked
			}
			line := fmt.Sprintf("finding %s %s (gopls: %s %ds)…", of, name, what, int(time.Since(since).Seconds()))
			w.post(func(h port.Host) {
				if w.noteOwner == at && w.msg == w.note { // still this lookup's line
					w.sayOpening(at, line)
					h.Invalidate()
				}
			})
		}
	})
}

func (w *Workspace) def() DefFunc {
	if p := w.defFn.Load(); p != nil {
		return *p
	}
	return nil
}

// defAnswer is a definition answer, read off the UI goroutine.
type defAnswer struct {
	hits   []wire.LookupHit     // inside the workspace, one per column, by the workspace's name of the file
	ext    string               // the first hit outside it, "" none
	exts   int                  // how many are outside it (R75 #6)
	said   string               // the answer's first note, and how many more
	files  []wire.Resolved      // several hits: each one's file, checked as dt show --refs checks it
	layer  string               // who counted the lines, until the landing (R74, notShown)
	asked  map[string]askedText // the open files as they were at the question, until the last bind
	why    string               // why the whole answer is not shown (askedIn), "" it may be
	err    error
	kind   LookKind
	more   int    // references the lookup dropped or cut (LookRefs: counted in the line)
	self   string // the file asked in, and the name's offset there at the question
	selfAt int
	refsAt func() // LookDef: ask the references on the same place, asker and back (the definition is the name itself)
	// confirm, an answer from the last walk: walk and read the confirm's
	// answer; same, the place is confirmed (defconfirm.go)
	confirm func(ctx context.Context) (defAnswer, bool)
	onDef   bool // LookRefs asked by refsAt: the name itself and one other shown is that one
	// defsOnly: references answered by a second process on the repo
	// (wire.NoteRefsElsewhere): the index's definitions, worded as those
	defsOnly bool
}

// refsCue ends every line of a defsOnly answer (and its list's title).
const refsCue = " (refs need gopls)"

// askedText is an open file at a definition's question.
type askedText struct {
	doc     *view.Document
	text    rope.Rope
	rev     buffer.Rev
	unsaved bool
	seen    filestore.Hash // the bytes on disk the buffer last saw
	format  buffer.Format  // and how those are encoded
}

// askedNow is the open files as they are.
func (w *Workspace) askedNow() map[string]askedText {
	m := make(map[string]askedText, len(w.tabs))
	for name, t := range w.tabs {
		seen, format, _ := t.doc.SeenAs()
		s := t.doc.Buf.Snapshot()
		m[name] = askedText{t.doc, s.Text(), s.Rev(), t.doc.Modified(), seen, format}
	}
	return m
}

// reviewCaret is the excerpt editor with the caret in the review tab's code
// list, and its file's tab; nil if the caret is off text, in none, or in a
// read-only copy.
func (w *Workspace) reviewCaret() (*view.Editor, *tab) {
	l := w.focusedCode()
	if l == nil || l.OffText || w.rv.code.src == nil {
		return nil, nil
	}
	id, fe := l.Focused()
	if fe == nil {
		return nil, nil
	}
	if p := w.rv.code.src.Current().PathOf(id); p != "" {
		if t := w.tabs[p]; t != nil && fe.Doc == t.doc {
			return fe, t
		}
	}
	return nil, nil
}

// defTarget is the editor with the keys that can look a name up: the file
// pane's, the multibuffer excerpt's, or the review excerpt's with the caret.
func (w *Workspace) defTarget() (*view.Editor, *tab) {
	switch w.target() {
	case paneLeft:
		return w.focusedEditor(), w.focusedFile()
	case paneRight:
		if w.focusIs(kindResults) {
			return w.mbCaret()
		}
		if w.focusIs(kindReview) {
			return w.reviewCaret()
		}
	}
	return nil, nil
}

// defPress is for a cmd-press at p (window coordinates): what to run
// after the press went to its editor. Only a press that put the caret at
// the text under it looks the name up (not one on the gutter, a mark or a
// box: none of them puts the caret there).
func (w *Workspace) defPress(h port.Host, p port.Point) func() {
	tg, ok := w.textTargetAt(p)
	if !ok {
		return func() {}
	}
	off, ok := tg.ed.OffsetAt(tg.at)
	_, _, at, on := nameUnder(tg.ed, tg.at)
	return func() {
		cur, t := w.defTarget()
		if m := tg.ed.Selections().Main(); !ok || cur != tg.ed || !m.Empty() || m.Head != off {
			return
		} else if !on { // a blank, punctuation or no character: as a keyword's (definition)
			w.say("No symbol at cursor to find %s", lookWords[LookDef].of)
			return
		}
		w.definition(h, tg.ed, t, at, LookDef) // the pressed character: the name nameIn finds there
	}
}

// definition finds the definition (or what else k asks) of the name at
// off in ed (t's file).
func (w *Workspace) definition(h port.Host, ed *view.Editor, t *tab, off int, k LookKind) {
	tv, wd := ed.TextView(), lookWords[k]
	name, s, ok := nameAt(tv.Text, off)
	fn := w.def()
	switch {
	case ok && k != LookDef && !inCode(t.path, tv.Text, s):
		w.say("No %s in comments or strings", wd.nouns)
		return
	case !ok || isDefKeyword(t.path, name):
		w.say("No symbol at cursor to find %s", wd.of)
		return
	case fn == nil:
		w.say("No lookup outside a git worktree: %s %s", wd.of, name)
		return
	}
	pt := tv.Text.OffsetToPoint(s)
	at, from := w.takePlace(), w.target()
	if w.defAt != nil {
		w.withdraw(w.defAt) // this request replaces it
	}
	w.defAt = at
	back, _ := w.here() // to the click, whatever the hand does meanwhile
	back.asked = true
	// any edit to the buffer since the text the column is of: moved on
	at.look = &lookAsk{asker: w.askerOf(ed), buf: t.doc.Buf, rev: tv.Rev, keys: w.keys, what: wd.the + " " + name, path: t.path}
	at.lands = func() bool { return w.lookLands(at) } // asked at the answer, and again once the target is read
	lands, first := at.lands, k
	var ask func(k LookKind)
	ask = func(k LookKind) { // again for references (refsAt): the same place, asker and back, one lookup
		w.dropConfirm() // a newer lookup: the older answer's confirm and mark go
		wd := lookWords[k]
		at.lands, at.look.what = lands, wd.the+" "+name
		// the open files as they are now, each leg: as a lookup asked at this moment reads them
		req := DefRequest{Path: t.path, Line: pt.Line + 1, Col: pt.Col + 1, Name: name, Kind: k}
		asked := w.askedNow()
		q, known := asked[t.path], true
		if !q.unsaved { // gopls reads the file, not the buffer
			var mark int
			mark, known = diskCol(q.format, t.doc.Buf.Snapshot(), req.Line, req.Col)
			req.Col += mark
		}
		w.mu.Lock()
		w.checks++ // Loading and Busy until the answer is taken in
		w.mu.Unlock()
		finding := fmt.Sprintf("finding %s %s…", wd.of, name)
		if strings.HasSuffix(t.path, ".go") { // gopls's alone, waited for (R72 ends the wait)
			finding = fmt.Sprintf("finding %s %s (waiting for gopls)…", wd.of, name) // no ": " after the name: the strip's answer lines have it
		}
		w.sayOpening(at, finding)
		h.Invalidate()
		w.loader("definition", func() {
			if strings.HasSuffix(t.path, ".go") {
				wctx, cancel := context.WithCancel(at.ctx)
				defer cancel() // the answer is in, or defAsk panicked
				w.waitLine(wctx, at, wd.of, name)
			}
			var conf Confirm
			d := w.defAsk(at.ctx, w.defFast(k, fn, &conf), req, q, known)
			d.asked, d.kind, d.self, d.selfAt, d.onDef = asked, k, t.path, s, k != first
			if conf != nil { // the same reading of the confirm's answer
				d.confirm = func(ctx context.Context) (d defAnswer, same bool) {
					d = w.defAsk(ctx, func(ctx context.Context, _ DefRequest) (wire.LookupResult, error) {
						v, ok, err := conf(ctx)
						same = ok
						return v, err
					}, req, q, known)
					return d, same && d.why == "" && d.err == nil
				}
			}
			if k == LookDef {
				d.refsAt = func() { ask(LookRefs) }
			}
			w.postDone(w.checkDone, func(h port.Host) {
				w.unsayOpening(at)
				defer h.Invalidate()
				defer w.changed()
				if at.lands() { // the one decision (lookLands)
					w.defLanded(h, name, from, back, at, d)
				}
			})
		})
	}
	ask(k)
}

// lookAsk is the pending lookup's question (definition, references,
// implementations share it: Workspace.defAt), on its place from the request
// to the landing or the drop.
type lookAsk struct {
	asker  *vtab          // the tab that asked: its answer lands only while it is a tab
	closed bool           // the asker is closing (tabClosing): dropped
	under  *vtab          // the tab an older open showed in the asker's side meanwhile (asRequest): it lands over it
	buf    *buffer.Buffer // the asked file's buffer and its revision at the question
	rev    buffer.Rev
	keys   uint64 // w.keys at the question
	what   string // "the definition of X"
	path   string
}

// lookLands is the one decision on a pending lookup's answer (R72): it
// reports whether the answer may still land, and drops it if not, with one
// line saying why. Dropped by: an esc, a newer lookup, a newer file shown
// (another tab shown in a side: showIn) or Close, silently (the order of
// opens: its place is gone); the asking tab closed, by any means
// ("dropped: the tab is closed"); an edit of the asked buffer; a key other
// than a bare modifier, wherever it went (counted in Event before any
// surface takes it). Nothing else: a scroll, the wheel, a pointer press
// anywhere (the shown tab's own tab included), the keys moving by a press,
// focus to the host. It never lands in the background (when). Called at
// the answer, at the turn once the target is read, and when a tab closes.
// UI goroutine.
func (w *Workspace) lookLands(at *place) bool {
	q := at.look
	if w.ended(at) {
		return false
	}
	switch {
	case q.closed || q.asker != nil && w.whereIs(q.asker) == paneNone:
		w.say("%s cancelled: tab closed", q.what)
	case q.buf.Snapshot().Rev() != q.rev:
		w.say("%s discarded: %s changed", q.what, display.SafeLine(q.path))
	case w.keys != q.keys:
		w.say("%s discarded: cursor moved", q.what)
	default:
		return true
	}
	w.withdraw(at)
	return false
}

// lookAway reports whether the side of the tab that asked p's lookup shows
// another tab now (the person or a host switched it, by pointer: a key
// dropped it already): the answer then lands in the background ("ready:
// ctrl-alt-shift-O"), never over the tab chosen. Switched back to the asking
// tab before the answer, it lands; so it does over a tab an older open put
// there meanwhile (the order of opens: the newer request wins). UI goroutine.
func (w *Workspace) lookAway(p *place) bool {
	a := p.look.asker
	s := w.sideOf(w.whereIs(a))
	return a != nil && s != nil && s.cur != a && (s.cur != p.look.under || p.look.under == nil)
}

// tabClosing tells the pending lookup that v closes, before the tab shown
// next is shown (lookLands drops it if v asked). UI goroutine.
func (w *Workspace) tabClosing(v *vtab) {
	if c := w.defConf; c != nil && v.kind == kindFile && v.ed == c.ed {
		w.dropConfirm()
	}
	if at := w.defAt; at != nil && at.look != nil && at.look.asker == v && !w.ended(at) {
		at.look.closed = true
		at.lands()
	}
}

// askerOf is the tab whose text ed is: a file tab's view, or the results
// or review tab of the list role (an excerpt); nil if none.
func (w *Workspace) askerOf(ed *view.Editor) *vtab {
	for p := range w.sides {
		for _, v := range w.sides[p].tabs {
			if v.kind == kindFile && v.ed == ed {
				return v
			}
		}
	}
	if v := w.focusedTab(); v != nil && (v.kind == kindResults || v.kind == kindReview) {
		return v
	}
	if s := w.sideOf(w.listSide()); s != nil && s.cur != nil && (s.cur.kind == kindResults || s.cur.kind == kindReview) {
		return s.cur
	}
	return nil
}

// defAsk asks fn for the definition r and reads the answer (off the UI
// goroutine). The one place the request is made: a position, with the name
// there, so the index never reads it in disk text. q is the file asked in
// as it was; known, whether the column could be said in the bytes read.
func (w *Workspace) defAsk(ctx context.Context, fn DefFunc, r DefRequest, q askedText, known bool) (d defAnswer) {
	file := w.storePath(r.Path)
	var before filestore.Identity
	if !q.unsaved {
		before, _ = w.cfg.Store.Stat(ctx, file) // none: refused after (askedIn)
	}
	v, err := fn(ctx, r)
	if err != nil {
		return defAnswer{err: err}
	}
	switch {
	case v.Changed:
		d.why = notShownChanged
	case v.Layer == wire.LayerGopls && strings.HasSuffix(r.Path, ".go"): // the index goes by the name
		d.why = w.askedIn(ctx, file, before, v.AskedFed, q, known)
	}
	d.layer, d.exts = v.Layer, v.Outside
	d.defsOnly = r.Kind == LookRefs && v.Fallback == wire.NoteRefsElsewhere
	// distinct notes in order, the fallback first: the index puts it in Notes too
	var said []string
	heard := map[string]bool{"": true}
	for i, n := range append([]string{v.Fallback}, v.Notes...) {
		if !heard[n] && (i > 0 || !d.defsOnly) { // defsOnly: its headline says the fallback
			said = append(said, n)
		}
		heard[n] = true
	}
	if len(said) > 0 {
		d.said = said[0]
	}
	if len(said) > 1 {
		d.said += fmt.Sprintf(" (+%d notes)", len(said)-1)
	}
	switch {
	case r.Kind != LookImpl || d.why != "":
	case v.Layer != wire.LayerGopls: // never by name
		d.why = "Find implementations needs gopls; " + cmp.Or(v.Fallback, "it gave no answer")
	case v.Fallback != "": // gopls answered, with an error about the name: its reason
		d.why = "Find implementations: " + strings.TrimPrefix(v.Fallback, "gopls error: ")
	}
	if r.Kind != LookDef {
		d.more = max(0, v.Dropped-v.Outside)
		for _, g := range v.Groups {
			d.more += max(0, g.Count-len(g.Hits)) // past the cap
		}
	}
	seen := map[string]bool{}    // the answer notes stale hits itself
	names := map[string]string{} // w.rel once per path: it asks the disk (4,000 hits, 569 files)
	for _, g := range v.Groups {
		for _, hit := range g.Hits {
			// one outside is named, never resolved; but a file under this
			// gopls's GOROOT or GOMODCACHE opens read-only, by its real path (libfiles.go)
			lib := hit.External && w.addLib(hit.Path, hit.Lib)
			if !hit.External {
				n, ok := names[hit.Path]
				if !ok {
					n = hit.Path
					if r, err := w.rel(hit.Path); err == nil {
						n = r
					}
					names[hit.Path] = n
				}
				hit.Path = n
			}
			// by column: two on one line are two
			k := fmt.Sprintf("%s:%d:%d", hit.Path, hit.Line, hit.Col)
			switch {
			case seen[k]:
			case hit.External && !lib:
				d.ext = cmp.Or(d.ext, fmt.Sprintf("%s:%d", hit.Path, hit.Line))
				d.exts++
			default:
				d.hits = append(d.hits, hit)
			}
			seen[k] = true
		}
	}
	if len(d.hits) > 1 {
		c := &Control{w: w} // resolve reads the workspace only
		d.files = make([]wire.Resolved, len(d.hits))
		got := map[string]wire.Resolved{} // each file once: resolve reads and counts it whole
		for i, hit := range d.hits {
			if err := ctx.Err(); err != nil {
				return defAnswer{err: err}
			}
			if f, ok := got[hit.Path]; ok {
				d.files[i] = f
				continue
			}
			// the file alone: a line counted in a buffer may be past the disk's end
			if w.isLib(hit.Path) { // an outside file: checked in its own folder (an agent's resolve never takes one)
				d.files[i] = resolveLocal(filepath.Dir(hit.Path), w.rel, wire.Ref{Path: hit.Path})
			} else {
				d.files[i] = c.resolve(ctx, wire.Ref{Path: hit.Path})
			}
			got[hit.Path] = d.files[i]
			if err := ctx.Err(); err != nil {
				return defAnswer{err: err}
			}
		}
	}
	return d
}

// askedIn is why gopls's answer may be one to another question, "" if it is
// not (R75 a): the column is known in the bytes gopls read, and they are
// the text asked in: the buffer fed at that revision, or, for a saved
// file, the bytes the buffer last saw, untouched from before the request
// to after it (not merely the same again).
func (w *Workspace) askedIn(ctx context.Context, file string, before filestore.Identity, fed *int64, q askedText, known bool) string {
	switch {
	case !known:
		return notShownBytes
	case q.unsaved:
		switch {
		case fed == nil || *fed == int64(q.rev):
			return ""
		case *fed == 0:
			return notShownUnsaved // saved since, or never fed
		}
		return notShownChanged
	case fed != nil && *fed != 0:
		return notShownChanged
	}
	_, after, err := w.cfg.Store.Read(ctx, file)
	if err != nil || !after.SameHints(before) || after.Hash != q.seen {
		return notShownChanged
	}
	return ""
}

// defLanded shows an answer the person still waits for: one place in the
// file pane, several as a multibuffer, or a line saying why nothing.
// References: the several that may be shown are sorted out first, and one
// left is one place; the line counts the rest.
func (w *Workspace) defLanded(h port.Host, name string, from paneID, back navPlace, at *place, d defAnswer) {
	wd, refs := lookWords[d.kind], d.kind != LookDef // refs: a list of places, not one definition
	// defsOnly: definitions, never read as references; the cue is in every line (lines)
	if d.defsOnly {
		wd = lookWords[LookDef]
	}
	tail := ""
	if d.said != "" {
		tail = " · " + display.SafeLine(d.said)
	}
	if d.why != "" && refs && strings.HasPrefix(d.why, notShownHead) { // the whole answer: what, and how many
		w.refuseForms(at, d.lines("no "+wd.many+" "+name+" shown", "none shown", len(d.hits), d.why, tail))
		return
	}
	if d.why != "" {
		w.refuse(at, d.outside(d.why))
		return
	}
	shown, out, why, oneLine := w.mayShow(name, &d)
	if d.onDef && len(shown) == 2 { // the name itself and one other that may be shown: that one (its buffer is as asked: the caller's lands)
		if i := slices.IndexFunc(shown, func(i int) bool { return w.atSelf(&d, d.hits[i]) }); i >= 0 {
			shown = []int{shown[1-i]}
		}
	}
	switch {
	case refs && len(shown) == 1 && len(d.hits) > 1:
		d.hits = d.hits[shown[0] : shown[0]+1] // the rest are counted in its line
	case len(d.hits) == 1:
		out, why = 0, "" // checked at the landing
	}
	if len(d.hits) == 1 {
		hit := d.hits[0]
		lands := at.lands
		at.lands = func() bool { // at the landing, after any wait for a turn or a read
			if !lands() {
				return false
			}
			var doc *view.Document
			if t := w.tabs[hit.Path]; t != nil {
				doc = t.doc
			}
			if no := d.notShown(name, hit, doc); no != "" {
				if refs {
					w.refuseForms(at, d.lines("no "+wd.many+" "+name+" shown", "none shown", out+1, cmp.Or(why, no), tail))
				} else {
					w.refuse(at, d.outside(no))
				}
				return false
			}
			return true
		}
		if w.tabs[hit.Path] == nil && !at.lands() {
			return // unsaved at the question, closed since: nothing to read
		}
		if (d.kind == LookRefs || d.kind == LookDef && d.exts == 0) && w.tabs[hit.Path] != nil && hit.Path == d.self && !hit.ColsUnconverted {
			if !at.lands() {
				return
			}
			if w.atSelf(&d, hit) {
				// the very name asked about (its buffer is as asked: lands): nothing moves
				if d.kind == LookDef { // on the definition itself: its references, the same lookup asked on
					d.refsAt()
					return
				}
				w.withdraw(at)
				w.sayForms(d.lines("no other "+wd.many+" "+name, "no other "+wd.nouns, out, why, tail))
				return
			}
		}
		w.openAt(h, at, hit.Path, func(h port.Host, t *tab, err error) {
			if err != nil {
				w.failed(at, &d, fmt.Sprintf("%s %s, %s, could not be opened: %v", wd.the, name, display.SafeLine(w.pathText(hit.Path)), err))
				return
			}
			w.departed(back)
			w.opened(t.path)
			w.nav.quiet++ // recorded: the show and the jump are one
			defer func() { w.nav.quiet-- }()
			w.jumpLands(h) // in this file too: a drag would stretch from the click to the name
			boxed := w.comp != nil
			if p := w.whereIs(at.look.asker); p != paneNone && at.look.asker.kind == kindFile {
				if w.viewIn(t, p) == nil && w.fileTab(t) != nil {
					w.secondView(t, w.fileTab(t), p) // a tab only in the other side: a view here, that side keeps what it shows
				}
				w.showIn(t, p) // in the side of the tab that asked, never over another side's (lookLands)
			} else {
				w.show(t)
			}
			w.setFocus(h, paneLeft)
			if boxed && w.comp == nil {
				w.holdKeys() // the box it parked: the next words are not this file's (R84)
				w.syncFocus(h)
			}
			snap := t.doc.Buf.Snapshot()
			hit, _ := d.inBuffer(hit, t.doc, snap)
			a, b := identAt(snap.Text(), hit)
			t.ed.Jump(h, a, b) // one reveal rule for every jump (Editor.Jump)
			switch {
			case refs:
				w.sayForms(d.lines(fmt.Sprintf("%s %s: %s:%d", wd.one, name, display.SafeLine(w.pathText(hit.Path)), hit.Line), "1 "+wd.noun, out, why, tail))
			case d.exts > 0:
				w.tell(at, d.outside("")+tail)
			default:
				w.say("definition of %s: %s:%d%s", name, display.SafeLine(w.pathText(hit.Path)), hit.Line, tail)
			}
			if d.confirm != nil {
				w.confirm(name, t, a, b, d.hits[0], d.confirm)
			}
		})
		return
	}
	switch {
	case refs && out > 0 && len(shown) == 0:
		w.refuseForms(at, d.lines("no "+wd.many+" "+name+" shown", "none shown", out, why, tail))
		return
	case out > 0 && len(shown) == 0:
		w.refuse(at, d.outside(why))
		return
	case !refs && len(shown) > 1 && oneLine:
		// none of them is the first's to stand in for (references on one line are one excerpt)
		w.refuse(at, d.outside(fmt.Sprintf("%s%d on one line", notShownHead, len(shown))))
		return
	}
	w.withdraw(at)
	switch {
	case d.err != nil:
		w.say("Failed to show %s %s: %s", wd.the, name, display.SafeLine(d.err.Error()))
	case refs && len(d.hits) == 0 && d.exts+d.more > 0:
		w.refuseForms(at, d.lines("no "+wd.many+" "+name+" shown", "none shown", 0, "", tail))
	case len(d.hits) == 0 && d.ext != "":
		more := ""
		if d.exts > 1 {
			more = fmt.Sprintf(" and %d more", d.exts-1)
		}
		w.tell(at, fmt.Sprintf("%s · %s defined outside workspace: %s%s (not opened)%s", d.outside(""), name, display.SafeLine(d.ext), more, tail)) // the count first: the header has no room for the rest
	case len(d.hits) == 0 && d.exts > 0:
		w.refuse(at, d.outside("")+tail) // dropped where the answer was made: no place to name
	case len(d.hits) == 0 && d.defsOnly:
		none := fmt.Sprintf("no definition of %s (refs need gopls in the other window)", name)
		w.sayForms([]string{none + tail, none, "no definition" + refsCue, "none" + refsCue})
	case len(d.hits) == 0:
		w.say("%s%s", fmt.Sprintf(wd.none, name), tail)
	default:
		out0 := out
		line := func(why string) []string { // the strip's line, again after each bind that refuses
			if n := len(shown) - (out - out0); refs {
				head, short := fmt.Sprintf("%d %s %s", n, wd.many, name), fmt.Sprintf("%d %s", n, wd.nouns)
				if n == 1 { // the rest refused at their binds
					head, short = wd.one+" "+name, "1 "+wd.noun
				}
				return d.lines(head, short, out, why, tail)
			}
			return []string{d.outside(fmt.Sprintf("%d %s", out, why))}
		}
		xs, err := w.defExcerpts(name, &d, shown, &out, &why, line)
		if err != nil {
			w.failed(at, &d, fmt.Sprintf("Failed to show the %s %s: %s", wd.many, name, display.SafeLine(err.Error())))
			return
		}
		w.jumpLands(h)
		if w.comp != nil {
			w.parkComposer(h) // the keys go to the definitions, held off their code (R84)
			w.holdOff(true)
		}
		title := name // cmd-B's: the name; a list kind's says what it lists
		if d.layer == wire.LayerIndex && !refs {
			title += " · by name" // its own tab: gopls's answer later opens beside it, never over it
		}
		if refs {
			title = wd.many + " " + name
			if d.defsOnly {
				title += refsCue
			}
		}
		w.quietly(func() { err = w.openResultsFrom(h, byLookup, title, xs, true, true) }) // the place left is the click (departed, below)
		if err != nil {                                                                   // a tab of its own title: the same question again replaces it
			w.failed(at, &d, fmt.Sprintf("Failed to show the %s %s: %s", wd.many, name, display.SafeLine(err.Error())))
			return
		}
		w.departed(back) // back shows the place clicked; the results stay a tab
		switch {
		case refs:
			w.sayForms(line(why))
		case out > 0: // a first bind's refusal among them
			w.refuse(at, d.outside(fmt.Sprintf("%d %s", out, why)))
		case d.exts > 0:
			w.refuse(at, d.outside("")+tail)
		case d.layer == wire.LayerIndex: // "by name" once, in the head: the tail's own goes (alone, before " · ", or the notes count)
			if rest, ok := strings.CutPrefix(tail, " · by name"); ok && (rest == "" || strings.HasPrefix(rest, " · ") || strings.HasPrefix(rest, " (+")) {
				tail = rest
			}
			w.say("%d by name: %s%s", len(shown), name, tail)
		default:
			w.say("%d definitions of %s%s", len(shown), name, tail)
		}
	}
}

// atSelf reports whether hit is the very name asked about, in the file
// asked in, open. Only while its buffer is as asked (the place lands).
func (w *Workspace) atSelf(d *defAnswer, hit wire.LookupHit) bool {
	t := w.tabs[hit.Path]
	if t == nil || hit.Path != d.self || hit.ColsUnconverted {
		return false
	}
	snap := t.doc.Buf.Snapshot()
	hit, _ = d.inBuffer(hit, t.doc, snap)
	return identStart(snap.Text(), hit) == d.selfAt
}

// mayShow sorts d's hits into the several that may be shown (indices of
// d.hits) and those that may not: how many, and the first's why; oneLine,
// whether those shown are all on one line.
func (w *Workspace) mayShow(name string, d *defAnswer) (shown []int, out int, why string, oneLine bool) {
	oneLine = true
	for i, hit := range d.hits {
		var doc *view.Document
		if t := w.tabs[hit.Path]; t != nil {
			doc = t.doc
		}
		no := d.notShown(name, hit, doc)
		if i < len(d.files) {
			switch f := d.files[i]; {
			case no != "" || doc != nil:
			case f.State != wire.Found && d.kind != LookDef:
				no = notShownHead + string(f.State) // gone since the answer (an agent deleted it): the rest are still shown
			case f.State != wire.Found: // cmd-B: its excerpts refuse the whole answer, as before
			case hit.Line < 1 || hit.Line > f.Total:
				no = notShownChanged // no such line, though the file is yet to be read
			}
		}
		if no != "" {
			out, why = out+1, cmp.Or(why, no)
			continue
		}
		if len(shown) > 0 {
			first := d.hits[shown[0]]
			oneLine = oneLine && hit.Path == first.Path && hit.Line == first.Line
		}
		shown = append(shown, i)
	}
	return shown, out, why, oneLine
}

// abbr is the short word of a kind's noun ("references": "refs").
func abbr(noun string) string {
	for _, wd := range lookWords {
		if noun == wd.noun || noun == wd.nouns {
			return wd.abbr
		}
	}
	return noun
}

// lines is a list answer's line (references) and its shorter forms, for
// a header or key line with less room (Workspace.sayForms): head (short,
// its short form), how many are not shown of each kind (out of the
// answer's own, the first's why; outside the workspace; dropped or cut by
// the lookup), "by name" for an index answer, then the notes (tail). Every
// form keeps, in this order, the count, "by name", and how many are not
// shown in all: the kinds give way first, then the name asked.
func (d *defAnswer) lines(head, short string, out int, why, tail string) []string {
	var kinds, brief []string
	add := func(n int, long, terse string) {
		if n > 0 {
			kinds = append(kinds, fmt.Sprintf("%d %s%s", n, notShownHead, long))
			brief = append(brief, fmt.Sprintf("%d %s%s", n, notShownHead, terse))
		}
	}
	why = strings.TrimPrefix(why, notShownHead)
	add(out, why, why)
	add(d.exts, "outside the workspace", "outside")
	add(d.more, "dropped by the lookup", "dropped")
	byName, by := "", ""
	if d.layer == wire.LayerIndex { // by name only now (2026-12-01), or a remote server of an older build
		byName, by = "by name, not by type", "by name"
	}
	join := func(sep string, parts ...string) string {
		return strings.Join(slices.DeleteFunc(parts, func(p string) bool { return p == "" }), sep)
	}
	total := ""
	if n := out + d.exts + d.more; n > 0 {
		total = fmt.Sprintf("%d not shown", n)
	}
	tiny := short // the narrowest: "3 refs"
	if n, word, ok := strings.Cut(short, " "); ok && n != "" && n[0] >= '0' && n[0] <= '9' {
		tiny = n + " " + abbr(word)
	}
	if d.defsOnly { // part of the headline, never a tail a narrow form drops
		head, short, tiny = head+refsCue, short+refsCue, tiny+refsCue
	}
	full := join(", ", slices.Concat([]string{head}, kinds, []string{byName})...)
	forms := []string{full + tail, full,
		join(", ", slices.Concat([]string{head}, brief, []string{by})...),
		join(", ", slices.Concat([]string{tiny}, brief, []string{by})...),
		join(", ", head, by, total),
		join("; ", strings.TrimSpace(short+" "+by), total), // no ", ": the key line cuts there
		join("; ", strings.TrimSpace(tiny+" "+by), total)}
	return slices.Compact(forms)
}

// The words of an answer not shown (R74). They name no file, so that the
// header has room for them at any ordinary width.
const (
	notShownHead    = "not shown: "
	notShownUnsaved = notShownHead + "unsaved"
	notShownChanged = notShownHead + "changed"
	notShownBytes   = notShownHead + "not UTF-8"
)

// outside is why, also naming how many of the answer's are outside the
// workspace (R75 #6): one sentence. With no other why, it is all of it.
func (d *defAnswer) outside(why string) string {
	switch {
	case d.exts == 0:
		return why
	case why == "":
		return fmt.Sprintf("%d %soutside the workspace", d.exts, notShownHead)
	}
	return fmt.Sprintf("%s, %d outside", why, d.exts)
}

// failed says detail of an answer that could not be shown. With some
// outside the count comes first, as a refusal's: the detail is long, and
// what is last is what no header has room for.
func (w *Workspace) failed(at *place, d *defAnswer, detail string) {
	detail, _, _ = strings.Cut(detail, "\n") // one line: the strip shows one
	detail, _, _ = strings.Cut(detail, `\x0a`)
	if d.exts > 0 {
		w.tell(at, d.outside(notShownHead+"unreadable")+" · "+detail)
		return
	}
	w.say("%s", detail)
}

// defExcerpts are the excerpts of the several that may be shown: a line
// once, however many of them are on it. Each is checked again when it is
// bound, at once for an open file, after its read for another: a file that
// is not the text counted says so in its row and in the strip (out, first:
// how many were not shown, and the first's why; the binds add to them,
// a definition's line as one, the references on it each; line is what the
// strip says then).
func (w *Workspace) defExcerpts(name string, d *defAnswer, shown []int, out *int, first *string, line func(why string) []string) ([]mbExcerpt, error) {
	var res []wire.Resolved
	var lines [][]wire.LookupHit // each excerpt's hits: each one is checked and counted, of every kind
	seen := map[string]int{}
	for _, i := range shown {
		hit, r := d.hits[i], d.files[i]
		k := fmt.Sprintf("%s:%d", hit.Path, hit.Line)
		if j, ok := seen[k]; ok {
			lines[j] = append(lines[j], hit)
			continue
		}
		seen[k] = len(lines)
		r.Lines = &wire.LineRange{From: hit.Line, To: hit.Line}
		r.Ref.Lines = r.Lines
		res, lines = append(res, r), append(lines, []wire.LookupHit{hit})
	}
	xs, err := (&Control{w: w}).excerpts(res)
	if err != nil {
		return nil, err
	}
	asked := map[string]askedText{} // kept for the binds: these files' alone
	for _, on := range lines {
		if q, ok := d.asked[on[0].Path]; ok {
			asked[on[0].Path] = q
		}
	}
	d.asked = asked
	for i := range xs {
		on, told := lines[i], false
		xs[i].check = func(doc *view.Document, copied [32]byte) string {
			bad, why1 := 0, "" // each one on the line is checked: one that may not be shown is counted, never shown with the rest
			for _, hit := range on {
				why := ""
				if doc != nil {
					why = d.notShown(name, hit, doc)
				} else if hit.Fed != 0 || d.fed(hit) && d.asked[hit.Path].unsaved || copied != hit.Disk {
					// a copy past the cap is the file's bytes: only a line
					// proved counted in those very bytes stands in it (R75 c)
					why = notShownChanged
				}
				if why != "" {
					bad, why1 = bad+1, cmp.Or(why1, why)
				}
			}
			if bad > 0 && !told {
				told = true
				*out += bad
				*first = cmp.Or(*first, why1)
				w.sayForms(line(why1))
			}
			if bad < len(on) {
				return "" // the line stands for the others
			}
			return why1
		}
	}
	return xs, nil
}

// fed reports whether hit's lines count in the text gopls is fed: a Go
// file's buffer while it is unsaved. Every other line counts on the disk.
func (d *defAnswer) fed(hit wire.LookupHit) bool {
	return d.layer == wire.LayerGopls && strings.HasSuffix(hit.Path, ".go")
}

// notShown is why hit may not land as the definition of name in doc (nil:
// not open yet, asked again then), "" if it may. It is asked at the landing
// and at an excerpt's bind.
//
// R74: a line counted on the disk never lands in a file unsaved at the
// question or now; a gopls range that spelled the name when it answered
// (R64a) must still spell it, and one never checked lands only in a clean
// file. Calib 2: it lands only in the text it was counted in (sameText).
func (d *defAnswer) notShown(name string, hit wire.LookupHit, doc *view.Document) string {
	if d.fed(hit) && hit.Fed == -1 { // lookup.FedMoved: counted in text no one here fed or can check, a library's too
		return notShownChanged
	}
	q, open := d.asked[hit.Path]
	unsaved := doc != nil && doc.Modified()
	if !d.fed(hit) && (unsaved || q.unsaved || d.layer == wire.LayerIndex && hit.Stale) {
		return notShownUnsaved
	}
	if doc == nil {
		return ""
	}
	gopls := d.layer == wire.LayerGopls
	if gopls && hit.ColsUnconverted && unsaved {
		return notShownUnsaved
	}
	snap := doc.Buf.Snapshot()
	if !d.sameText(hit, q, open, doc, snap, unsaved) {
		return notShownChanged
	}
	inBuf, ok := d.inBuffer(hit, doc, snap)
	if d.kind == LookImpl {
		name = "" // an implementation has its own name: any whole one there
	}
	switch {
	case !ok:
		return notShownBytes
	case gopls && !hit.ColsUnconverted && !spells(snap, inBuf, name):
		return notShownChanged
	}
	return ""
}

// sameText reports whether hit's line in snap is in the text it was
// counted in: the file's very bytes (Disk), or the text at the question
// (for a fed buffer, the very revision fed),
// unchanged down to the end of that line (what a line declares is decided
// by the lines above it: spelling the name does not tell a definition
// from its twin or from itself commented out). It only compares, and can
// only refuse: no line is ever carried from one text to another (R74).
func (d *defAnswer) sameText(hit wire.LookupHit, q askedText, open bool, doc *view.Document, snap *buffer.Snapshot, unsaved bool) bool {
	now := snap.Text()
	if hit.Line < 1 || hit.Line > now.LineCount() {
		return false
	}
	known, buf := hit.Disk != [32]byte{}, d.fed(hit) && q.unsaved
	if known && d.fed(hit) {
		var rev int64 // what the feed names when gopls counted in the text at the question
		if buf {
			rev = int64(q.rev)
		}
		if hit.Fed != rev {
			return false
		}
	}
	if known && !buf && !unsaved {
		if seen, ok := doc.SeenHash(); ok && seen == hit.Disk {
			return true
		}
	}
	if open && (buf || !known || q.seen == hit.Disk) {
		if hit.Line > q.text.LineCount() {
			return false
		}
		end := q.text.LineEnd(hit.Line - 1)
		return end == now.LineEnd(hit.Line-1) && q.text.Slice(0, end).String() == now.Slice(0, end).String()
	}
	return !known && !open && !unsaved // nothing to compare: a clean file just read
}

// inBuffer is hit with its column as the buffer counts it; not ok when
// that cannot be known. A column counted in a fed buffer is the buffer's.
// One counted on the disk is in those bytes, whose format says of a byte
// order mark (no part of the buffer): the document's if it last saw them,
// else that at the question. Each byte that is no UTF-8 is three in the
// buffer, so past one, as in a file of another encoding, it is not known.
func (d *defAnswer) inBuffer(hit wire.LookupHit, doc *view.Document, snap *buffer.Snapshot) (wire.LookupHit, bool) {
	q, open := d.asked[hit.Path]
	if hit.ColsUnconverted || hit.Col < 1 || d.fed(hit) && q.unsaved {
		return hit, true // no column to read, or the buffer's
	}
	seen, format, _ := doc.SeenAs()
	if open && seen != hit.Disk {
		format = q.format
	}
	col := hit.Col
	if format.BOM && hit.Line == 1 {
		col -= len("\ufeff")
	}
	_, known := diskCol(format, snap, hit.Line, col)
	if hit.Col = col; !known {
		hit.Col = 0 // the whole line, never what stands at that byte
	}
	return hit, known
}

// diskCol is how many bytes further right col of line in snap is in the
// file's bytes of that format; not known past a byte that is no UTF-8, or
// in another encoding. Both ways use it: the question's column (R75 a) and
// the answer's (inBuffer).
func diskCol(format buffer.Format, snap *buffer.Snapshot, line, col int) (mark int, known bool) {
	if format.Encoding != buffer.UTF8 {
		return 0, false
	}
	if format.BOM && line == 1 {
		mark = len("\ufeff")
	}
	if text := snap.Text(); snap.BadBytes() && line <= text.LineCount() {
		i := strings.IndexRune(text.Line(line-1).String(), utf8.RuneError)
		return mark, i < 0 || i >= col-1
	}
	return mark, true
}

// spells reports whether hit's range in snap is name, whole ("": any name).
func spells(snap *buffer.Snapshot, hit wire.LookupHit, name string) bool {
	text, col := snap.Text(), hit.Col-1
	at := text.LineStart(hit.Line-1) + col
	if col < 0 || at > text.LineEnd(hit.Line-1) {
		return false
	}
	got, a, ok := nameAt(text, at)
	return ok && a == at && (got == name || name == "")
}

// refuse ends at's request and says why after what giving its place back
// says (another open's note), unless a newer definition was asked since.
func (w *Workspace) refuse(at *place, why string) {
	w.withdraw(at)
	w.tell(at, why)
}

// refuseForms is refuse with forms (sayForms).
func (w *Workspace) refuseForms(at *place, forms []string) {
	w.withdraw(at)
	w.post(func(h port.Host) {
		if w.defAt == at {
			w.sayForms(forms)
			h.Invalidate()
		}
	})
}

// tell says what is not shown of at's answer, as refuse does.
func (w *Workspace) tell(at *place, what string) {
	w.post(func(h port.Host) {
		if w.defAt == at {
			w.say("%s", what)
			h.Invalidate()
		}
	})
}

// nameAt is the identifier at off (or ending there) and its start; only
// refWindow bytes either side are read: a word they cut short is no name.
func nameAt(text rope.Rope, off int) (string, int, bool) {
	if off > text.Len() {
		return "", 0, false
	}
	ln := text.OffsetToPoint(off).Line
	ls, le := text.LineStart(ln), text.LineEnd(ln)
	start, end := max(ls, text.ClipOffset(off-refWindow, rope.Right)), min(le, text.ClipOffset(off+refWindow, rope.Left)) // never inside a character
	line := text.Slice(start, end).String()
	for _, c := range []int{off - start, off - start - 1} {
		a, b := view.WordAt(line, max(c, 0))
		if a == 0 && start > ls || b == len(line) && end < le {
			continue // cut short by the window
		}
		if r, _ := utf8.DecodeRuneInString(line[a:b]); a < b && (r == '_' || unicode.IsLetter(r)) {
			return line[a:b], start + a, true
		}
	}
	return "", 0, false
}

// nameUnder is the name the character under at (a point of ed) is part of,
// its start and that character's offset (view.Editor.CharAt): none on no
// character, a blank or punctuation, though the caret a press puts there
// touches a name.
func nameUnder(ed *view.Editor, at port.Point) (string, int, int, bool) {
	from, _, ok := ed.CharAt(at)
	if !ok {
		return "", 0, 0, false
	}
	name, s, ok := nameAt(ed.TextView().Text, from)
	return name, s, from, ok && from < s+len(name)
}

// isDefKeyword reports whether name is a language keyword that has no
// symbol definition to look up.
func isDefKeyword(path, name string) bool {
	return strings.HasSuffix(path, ".go") && token.IsKeyword(name)
}

// inHoverCode reports whether [from, to) is code (not a comment, string, or
// keyword) for cmd-hover: O(log N) via cached syntax tokens when current, with
// a bounded classifier fallback before the first background scan lands.
func (w *Workspace) inHoverCode(path string, buf *buffer.Buffer, rev buffer.Rev, text rope.Rope, from, to int) bool {
	if code, known := w.codeByTokens(path, buf, rev, from, to); known {
		return code
	}
	if text.Len() <= 64<<10 {
		return inCode(path, text, from)
	}
	return true
}

// codeByTokens is inHoverCode by the cached syntax tokens alone: known
// false when none are current for rev (nothing is tokenized here).
func (w *Workspace) codeByTokens(path string, buf *buffer.Buffer, rev buffer.Rev, from, to int) (code, known bool) {
	if w.syntax == nil || buf == nil {
		return false, false
	}
	toks := w.syntax.Tokens(buf, path)
	if toks == nil || toks.Rev() != rev {
		return false, false
	}
	code = true
	toks.Spans(from, to, func(sp syntax.Span) {
		if sp.Class == syntax.Comment || sp.Class == syntax.String || sp.Class == syntax.Keyword {
			code = false
		}
	})
	return code, true
}

// inCode reports whether off in text (path's) is outside the comments and
// strings of the files the index can tell them in.
func inCode(path string, text rope.Rope, off int) bool {
	lang, _ := tokens.For(path)
	if lang.Tokens == nil {
		return true
	}
	return tokens.At(lang.Tokens([]byte(text.String())), off) == tokens.TokenCode
}

// identStart is where hit's identifier starts in text, -1 if none is there.
func identStart(text rope.Rope, hit wire.LookupHit) int {
	if a, b := identAt(text, hit); hit.Col >= 1 && b > a && a == text.LineStart(min(max(hit.Line, 1), text.LineCount())-1)+hit.Col-1 {
		return a
	}
	return -1
}

// identAt is the range to select for hit in text: its identifier, else
// its whole line.
func identAt(text rope.Rope, hit wire.LookupHit) (int, int) {
	ln := min(max(hit.Line, 1), text.LineCount()) - 1
	a, b := text.LineStart(ln), text.LineEnd(ln)
	if s := a + hit.Col - 1; !hit.ColsUnconverted && hit.Col >= 1 && s <= b {
		if name, at, ok := nameAt(text, s); ok && at == s {
			return s, s + len(name)
		}
	}
	return a, b
}

// defHints is the key strip's key for definitions (R66): where a name at
// the caret can be looked up.
func (w *Workspace) defHints() []hint {
	ed, t := w.defTarget()
	if ed == nil || t == nil || w.def() == nil {
		return nil
	}
	if name, _, ok := nameAt(ed.TextView().Text, ed.Selections().Main().Head); !ok || isDefKeyword(t.path, name) {
		return nil
	}
	key := w.keyHint(CmdDefinition)
	if key == "" {
		return nil // its key does another thing now (follows the PATH:LINE under the caret)
	}
	return []hint{{key, "definition"}}
}

// ---------------------------------------------------------------- cmd-hover (underline + pointing hand)

// textTarget is one live text view (file pane, review excerpt, or results
// excerpt) under a window point, resolved after overlays and chrome.
type textTarget struct {
	ed   *view.Editor
	list *view.List
	item view.ItemID
	tab  *tab
	at   port.Point // point in ed's coordinates
}

// overOverlay reports whether window point p hits an overlay or chrome above
// the pane bodies.
func (w *Workspace) overOverlay(p port.Point) bool {
	if w.modal != nil || w.dropdown.open() || w.onDivider(p) {
		return true
	}
	if w.comp != nil && in(w.lay.compBox, p) {
		return true
	}
	if w.inp != nil && (in(w.lay.inputBox, p) ||
		w.inp.open != nil && in(w.lay.quick, p) ||
		(w.inp.symFile != nil || w.inp.symWS != nil) && in(w.lay.sym, p)) {
		return true
	}
	for _, row := range w.lay.rows {
		if in(row.kill, p) || in(row.r, p) {
			return true
		}
	}
	return false
}

// textTargetAt resolves the live text view under p (window coordinates),
// shared by defHoverAt, shapeAt, and defPress.
func (w *Workspace) textTargetAt(p port.Point) (textTarget, bool) {
	if w.overOverlay(p) {
		return textTarget{}, false
	}
	q, r := w.sideAt(p)
	if q == noSide {
		return textTarget{}, false
	}
	local := port.Point{X: p.X - r.Min.X, Y: p.Y - r.Min.Y}
	v := w.sides[q].cur
	if v == nil {
		return textTarget{}, false
	}
	switch v.kind {
	case kindFile:
		if w.paneEmpty(q) || v.ed == nil || v.file == nil {
			return textTarget{}, false
		}
		if v.ed.UnderAt(local).Kind != view.UnderText {
			return textTarget{}, false
		}
		return textTarget{ed: v.ed, tab: v.file, at: local}, true
	case kindReview:
		if w.gitUp() || w.rv.code.list == nil || w.rv.code.src == nil {
			return textTarget{}, false
		}
		l := w.listOfTab(v)
		if l != w.rv.code.list || l.UnderAt(local).Kind != view.UnderText {
			return textTarget{}, false
		}
		item, ed, at, ok := l.TextAt(local)
		if !ok || ed == nil {
			return textTarget{}, false
		}
		t := w.tabs[w.rv.code.src.Current().PathOf(item)]
		if t == nil || ed.Doc != t.doc {
			return textTarget{}, false
		}
		return textTarget{ed: ed, list: l, item: item, tab: t, at: at}, true
	case kindResults:
		if v.res == nil || v.res.list == nil {
			return textTarget{}, false
		}
		l := v.res.list
		if l.UnderAt(local).Kind != view.UnderText {
			return textTarget{}, false
		}
		item, ed, at, ok := l.TextAt(local)
		if !ok || ed == nil {
			return textTarget{}, false
		}
		t := w.tabs[v.res.m.PathOf(item)]
		if t == nil || ed.Doc != t.doc {
			return textTarget{}, false
		}
		return textTarget{ed: ed, list: l, item: item, tab: t, at: at}, true
	}
	return textTarget{}, false
}

// defHover is the single token underlined while Cmd is held over a name Go to
// Definition would accept: one byte range of one view at one buffer revision.
// Zero when nothing is hovered. Refreshed on pointer, scroll, modifier, focus
// events, and after Frame only while Cmd is held (never scanned per frame when
// Cmd is up); never calls gopls.
type defHover struct {
	ed       *view.Editor
	list     *view.List
	item     view.ItemID
	doc      *view.Document
	winFirst int
	winLast  int
	rev      buffer.Rev
	from, to int
}

// updateDefHover refreshes w.defHover from the current pointer position and
// modifiers, invalidating the frame only when the hovered token changed.
func (w *Workspace) updateDefHover(h port.Host) {
	next := w.defHoverAt(w.ptr.at)
	if next != w.defHover {
		w.defHover = next
		h.Invalidate()
	}
}

// defHoverAt resolves the identifier under p (window coordinates) that a
// cmd-click would accept, without running any lookup.
func (w *Workspace) defHoverAt(p port.Point) defHover {
	if !w.ptr.in || w.ptr.down || w.ptr.mods != port.ModCmd || w.closed || w.def() == nil {
		return defHover{}
	}
	tg, ok := w.textTargetAt(p)
	if !ok {
		return defHover{}
	}
	return w.nameIn(tg, w.inHoverCode)
}

// nameIn is the identifier under tg's point in code (code decides: cmd-hover's
// inHoverCode, the rest's tokenCode), not a keyword; zero if none.
func (w *Workspace) nameIn(tg textTarget, code func(path string, buf *buffer.Buffer, rev buffer.Rev, text rope.Rope, from, to int) bool) defHover {
	name, s, _, ok := nameUnder(tg.ed, tg.at)
	tv := tg.ed.TextView()
	if !ok || isDefKeyword(tg.tab.path, name) || !code(tg.tab.path, tg.tab.doc.Buf, tv.Rev, tv.Text, s, s+len(name)) {
		return defHover{}
	}
	var winFirst, winLast int
	if tg.ed.Window != nil {
		if win, ok := tg.ed.Window(tg.tab.doc.Buf.Snapshot()); ok {
			winFirst, winLast = win.First, win.Last
		}
	}
	return defHover{
		ed:       tg.ed,
		list:     tg.list,
		item:     tg.item,
		doc:      tg.tab.doc,
		winFirst: winFirst,
		winLast:  winLast,
		rev:      tv.Rev,
		from:     s,
		to:       s + len(name),
	}
}

// defHoverSpan returns the underline decoration for the currently hovered
// cmd-click token when it belongs to this view, snapshot range, and still sits
// under the pointer on the live layout of this frame.
func (w *Workspace) defHoverSpan(ed *view.Editor, l *view.List, it *view.TextItem, snap *buffer.Snapshot, from, to int) (decor.Span, bool) {
	dh := w.defHover
	if dh.ed == nil || dh.from >= dh.to || w.ptr.mods != port.ModCmd || !w.ptr.in || w.ptr.down {
		return decor.Span{}, false
	}
	if snap.Rev() != dh.rev || dh.to <= from || dh.from >= to {
		return decor.Span{}, false
	}
	var paintEd *view.Editor
	var vt float32
	if l == nil {
		if dh.list != nil || dh.ed != ed || dh.doc != ed.Doc {
			return decor.Span{}, false
		}
		paintEd = ed
	} else {
		if dh.list != l || it == nil || dh.doc != it.Doc {
			return decor.Span{}, false
		}
		if it.Window != nil {
			if win, ok := it.Window(snap); !ok || win.First != dh.winFirst || win.Last != dh.winLast {
				return decor.Span{}, false
			}
		}
		var ok bool
		vt, ok = l.TextOrigin(dh.item)
		if !ok {
			return decor.Span{}, false
		}
		paintEd = dh.ed
	}
	if p := w.box.painting; p != noSide {
		r := w.lay.body[p]
		if !in(r, w.ptr.at) {
			return decor.Span{}, false
		}
		top, _, _, ok1 := paintEd.RowInView(dh.from)
		_, bot, viewH, ok2 := paintEd.RowInView(dh.to - 1)
		localY := w.ptr.at.Y - r.Min.Y - vt
		if !ok1 || !ok2 || localY < 0 || localY >= viewH || localY < top || localY >= bot {
			return decor.Span{}, false
		}
	}
	return decor.Span{From: dh.from, To: dh.to, Underline: w.th.You}, true
}

// defHoverMatches reports whether the pointing-hand cursor applies to text
// target tg at window point p.
func (w *Workspace) defHoverMatches(tg textTarget, p port.Point) bool {
	dh := w.defHover
	if dh.ed == nil || dh.from >= dh.to || w.ptr.mods != port.ModCmd || p != w.ptr.at || dh.doc == nil {
		return false
	}
	if dh.doc.Buf.Snapshot().Rev() != dh.rev {
		return false
	}
	return dh.ed == tg.ed && dh.list == tg.list && dh.item == tg.item && dh.doc == tg.tab.doc
}
