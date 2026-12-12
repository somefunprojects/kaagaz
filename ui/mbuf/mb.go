package mbuf

import (
	"crypto/sha256"
	"errors"
	"slices"
	"sort"
	"strings"
	"sync"

	"github.com/somefunprojects/kaagaz/comments"
	"github.com/somefunprojects/kaagaz/internal/display"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/view"
	"github.com/somefunprojects/kaagaz/view/composite"
	"github.com/somefunprojects/kaagaz/view/decor"
)

// MB is a multibuffer for the consumers that are not the review (tours,
// search, references; note 06 plan §6): a view.DisplaySource of header
// rows and live excerpts, made from the ordered entries the consumer hands
// over whole (Set). A host places a view.List over it.
//
// Every excerpt is a window on the file's own Document (Buffers.Acquire):
// typing in it edits the file, and the file's tab shows it. Closing the
// tab lets go of the tab's hold only; the excerpt goes on with the same
// Document.
//
// Undo (R51): one history per file, shared with its tab. A List over an MB
// with ViewUndo undoes the person's latest group among its files; a change
// no excerpt shows is shown first (TextItem.Reveal: unfold, grow just
// enough). An undo another writer's edit refuses leaves a note in the item
// (UndoRefused).
//
// Enter (R51(4)): the view shows one file whole in place of the entries,
// until Back.
//
// Comments (step 5): marks in every item that shows a line of a range
// (Shown), the box under the first (BoxHome); the host draws them.
//
// Expand, shrink and zoom (step 6): the reader's, from the cells an
// excerpt's head gets (Entry.Of) or a key (ExpandItem, ZoomItem). They
// change the counts, never a marker: what is bound stays bound.
//
// Fold (job B of "everything is a tab"): a head row folds what it heads,
// the entries after it up to the next head of its rank or higher
// (Entry.Rank): they are Folded items (view.Item.Folded), laid out at no
// height, painted never. The head says how much ("⋯ N lines · unfold",
// R70b) and what a fold must not hide silently (Notes). Folds are kept per
// head key across Set, while that key is in the entries.
//
// Rebind (step 7, rebind.go): a live excerpt whose text is deleted only
// says so; an excerpt made again after it was let go is found by the
// whole-line anchors of its first bind, if unique then and now, else Gone.
type MB struct {
	disk Disk
	b    *Builder[*live]
	ids  composite.IDs
	// MaxFiles is how many files are held live at most (default
	// DefaultMaxFiles); items of further files are read-only copies.
	MaxFiles int
	// Say, if set, is told a quiet note for the strip.
	Say func(note string)
	// Edges: each live excerpt's edge counts are kept (edges.go), the
	// lines its expand control would show. Set before the first Set.
	Edges bool

	mu  sync.Mutex
	cur *mbSnap

	// UI goroutine (Set, Rebuild, Seen, Close)
	es     []Entry
	lives  map[string]*live          // by entry key
	copies map[string]*view.Document // read-only copies, by path
	sums   map[string][32]byte       // the bytes each copy was made from (Code.Check)
	// fromTab: per copy made from the text of the file's open document
	// (Buffers.Open) instead of the disk, that document and its revision
	// then (Promote makes it again when either moves)
	fromTab map[string]tabText
	stale   []*view.Document       // copies made again this build: closed at its end
	recent  []string               // paths, the latest seen first
	pathOf  map[view.ItemID]string // the file of each code item of the last build
	copyOf  map[view.ItemID]bool   // code items of the last build that are copies
	states  map[string]stateOf     // by entry key
	folded  map[string]bool        // the reader's folds, by head key
	hidden  map[string]string      // per entry key folded away, the folded head that hides it (each build)
	notes   map[view.ItemID]string // per folded head, what its fold hides that is said (SetNotes)
	heads   []Head                 // the last build's heads that head something
	bound   map[string]*bound      // what each entry key was first bound to (rebind.go)
	sets    int                    // how many times Set ran
	closed  bool

	// entered: the whole file shown in place of the entries (Enter), or
	// nil. Rebuilds go on underneath; Back shows them again.
	entered *entered
}

// entered is a file shown whole in place of the entries.
type entered struct {
	path string
	doc  *view.Document
	id   view.ItemID // its text item's
	snap *mbSnap
}

// DefaultMaxFiles is the cap on files held live by one multibuffer (note
// 06 plan §2; the review pane's cap).
const DefaultMaxFiles = 64

// Entry is one item of a multibuffer, named by the consumer's Key. A
// rebuild keeps the identity (item ID) of every key it had, and a live
// excerpt keeps its window counts, so the reader's place, caret and
// scroll survive it.
type Entry struct {
	Key  string
	Head *view.HeadRow // a header row, or
	Code *Code         // an excerpt of a file, or
	// Own is text the consumer made, shown as it is: never a file's. Its
	// item has no path whatever Own says (PathOf ""), and nothing of it is
	// held, counted against the cap, read or bound.
	Own *view.TextItem
	// Of, on a header row, is the key of the code entry it heads: while
	// that excerpt is live the row gets its cells (expand above and below,
	// shrink, zoom), set against the row's right edge.
	Of string
	// Rank, on a header row: it folds the entries after it up to the next
	// head of its rank or higher. 0 is a file's head; a group's heading
	// (ui's results lists) is 1.
	Rank int
}

// Code is an excerpt: lines of a file around its focuses.
type Code struct {
	Path string
	// Ranges are the focuses: lines of the file's text on disk, from 1,
	// inclusive. Unsaved edits are mapped through (Revision R2's map),
	// unless Check is set.
	Ranges        []Lines
	Before, After int // context lines above the first focus and below the last
	// Locked, if set, is why the text cannot be edited here.
	Locked string
	// Anchors, if set (one per range), are the anchors the consumer kept
	// from an earlier multibuffer (MB.Anchors): the excerpt is found by
	// them, not by Ranges' line numbers (rebind.go), unless this
	// multibuffer bound the entry itself already.
	Anchors []Anchor
	// Check, if set, makes Ranges lines of the text the item shows as it is
	// when first bound, with no map: it is asked then whether that is the
	// text they count in. It is given the document, or the SHA-256 of the
	// bytes a read-only copy was made from (doc nil), and says why not ("":
	// it is). Refused, the item is Gone and says why.
	Check func(doc *view.Document, copied [32]byte) string
}

// Lines is a range of lines, from 1, inclusive.
type Lines struct{ First, Last int }

// Disk is the host's side of a multibuffer: the files' documents, and a
// read of a file's bytes on disk for an item past the cap (an error such as
// "loading…" until the read lands, then the consumer builds again).
type Disk interface {
	Buffers
	Copy(path string) (string, error)
}

// State is what an entry's item is now.
type State uint8

const (
	Loading State = iota // its file is being read (Why: ErrLoading)
	Live                 // a window on the file's own buffer
	Copy                 // read-only, from a read of the disk (past the cap)
	Gone                 // could not be bound (Why)
	// Deleted: live, and every byte of a focus was deleted in the buffer
	// (by anyone: typing, a merge or a reload from disk). The item says so
	// in its top row, with the text it was bound to; its window stays at
	// the collapse point and nothing is bound again (note 06 plan §1).
	Deleted
	// Failed: its file could not be read or named (Why, with how to retry
	// from the host). It stays failed until the host retries (R59a):
	// neither a build nor the cap moving reads it again, and no copy of
	// older text is shown in its place.
	Failed
)

var stateNames = [...]string{Loading: "loading", Live: "live", Copy: "copy", Gone: "gone", Deleted: "deleted", Failed: "failed"}

// ErrLoading is the error of a file whose read is under way (Buffers.Acquire,
// Disk.Copy): the consumer is built again when it lands. Any other error is
// a failure (Failed).
var ErrLoading = errors.New("loading…")

// unread is the state of an item whose file has no text yet: loading, or
// failed.
func unread(err error) State {
	if errors.Is(err, ErrLoading) {
		return Loading
	}
	return Failed
}

func (s State) String() string { return stateNames[s] }

type stateOf struct {
	s   State
	why string
}

// live is a live excerpt with what it was made from.
type live struct {
	Excerpt
	ranges []Lines
	// quote: per focus, its first line when it was bound (what "text
	// deleted" says it was)
	quote []string
	// run is the live excerpts of consecutive code entries on this one's
	// document, at is this one's place in it, and hider the folded head
	// that hides it ("" for none): what the clip is of (run; set by each
	// build, UI goroutine).
	run   *run
	at    int
	hider string
	// note: why the last undo or redo asked for in this item was not made
	// because another writer changed the same text since ("" for none).
	// Shown under the window's last line while the buffer is at noteRev
	// (the note is of that moment: any edit, here or anywhere, may change
	// the stack's top). UI goroutine.
	note    string
	noteRev buffer.Rev
	// same is every live excerpt of the build on this one's document,
	// this one too (set by each build; UI goroutine): the lines they show
	// bound what this one's edge counts offer (edges).
	same []*live
	// edgeN and edgeRev are the item's edge counts (-1: none; edges.go) and
	// the buffer's revision they were counted at (Recount); foldN, folded away,
	// the lines it gives its head's "N lines" then (-1: not folded away).
	edgeN   [2]int
	foldN   int
	edgeRev buffer.Rev
	// memo, during a pass over the items (remember), keeps windows per
	// snapshot; nil otherwise.
	memo *winMemo
}

// Row block keys of the notes an MB item shows (an Excerpt's own blocks
// are keyed from 1 by focus).
const (
	keyDeleted    = 1 << 62
	keyShownAbove = 1<<62 + 1
	// KeyUndoNote is the Key of the row that says why an undo asked for
	// in an excerpt was not made.
	KeyUndoNote = 1<<62 + 2
)

// refused is the item's view.TextItem.UndoRefused: an undo another
// writer's edit overlaps says so in the item. Nothing was changed. (An undo
// whose change is outside the window is not refused in an MB's view: the
// List shows the change first, R51; the editor's own refusal of one, in a
// List without ViewUndo, says so in the strip only.)
func (lv *live) refused(why string, line int) {
	if line >= 0 {
		return
	}
	lv.noteRev = lv.Doc.Buf.Snapshot().Rev()
	lv.note = "these lines changed since; not undone"
	if strings.Contains(why, "the agent") { // view's actorNames
		lv.note = "agent edited these lines; not undone"
	}
}

// noteOf is the note to show in snap: none once the buffer moved on.
func (lv *live) noteOf(snap *buffer.Snapshot) string {
	if lv.note == "" || snap.Rev() != lv.noteRev {
		return ""
	}
	return lv.note
}

// window is the item's window of snap: the excerpt's lines (Excerpt.Window:
// its focus markers and counts) less those another item of its run shows
// (run.clip, note 06 plan §1). The clip is computed for every snapshot and
// never stored: the counts and markers are the excerpt's alone. A clip
// that leaves no line shows one row, "shown above" or "shown below". A
// focus whose text is all deleted adds a row that says so, under the line
// where the text was.
//
// Notes are rows under a line, not above one: an embedded editor's view
// cannot rest in a block above its window's first line (view, setScrollU).
func (lv *live) window(snap *buffer.Snapshot) (view.Window, bool) {
	if c := lv.memo; c != nil {
		if r, ok := c.win[lv]; ok && r.snap == snap {
			return r.w, r.ok
		}
		w, ok := lv.clip(snap)
		c.win[lv] = memoWin{snap, w, ok}
		return w, ok
	}
	return lv.clip(snap)
}

// clip is window, computed.
func (lv *live) clip(snap *buffer.Snapshot) (view.Window, bool) {
	w, ok := lv.own(snap)
	if !ok {
		return w, false
	}
	shownBy := ""
	if c, ok := lv.run.clipOf(lv.at, snap, lv.memo); ok {
		switch {
		case c.hide != "":
			shownBy = c.hide
			w = view.Window{First: w.Last, Last: w.Last, Hide: true}
		case c.f != w.First || c.l != w.Last:
			w.Above, w.Below, w.First, w.Last = c.f-w.First, w.Last-c.l, c.f, c.l
			kept := w.Blocks[:0]
			for _, b := range w.Blocks {
				if b.Line >= w.First && b.Line <= w.Last {
					kept = append(kept, b)
				}
			}
			w.Blocks = kept
		}
	}
	if why, line := lv.deleted(snap); why != "" {
		w.Blocks = append(w.Blocks, view.RowBlock{Key: keyDeleted, Line: max(w.First, min(line, w.Last)), Below: true, Lines: []string{why}, BaseLine: -1, Note: true})
	}
	if note := lv.noteOf(snap); note != "" && !w.Hide {
		w.Blocks = append(w.Blocks, view.RowBlock{Key: KeyUndoNote, Line: w.Last, Below: true, Lines: []string{note}, BaseLine: -1, Note: true})
	}
	if w.Hide {
		w.Blocks = append(w.Blocks, view.RowBlock{Key: keyShownAbove, Line: w.Last, Below: true, Lines: []string{shownBy}, BaseLine: -1, Note: true})
	}
	return w, true
}

// run is the live excerpts of consecutive code entries on one document
// (set by each build; UI goroutine): the scope of the clip. Every line any
// of them shows is shown once, by one item:
//
//   - an item whose lines a later item of the run shows all of, and more
//     on both sides, shows none; its note says where its lines show:
//     "shown above" (earlier items show all of them), "shown below" (none
//     of them) or "shown above and below";
//   - any other item shows its lines less those an earlier one shows
//     ("shown above" if that is all of them).
//
// No item left showing lines lies inside a later one's with lines of that
// one on both sides (the first rule), so what earlier items show of an
// item is a run of its first lines, of its last lines, or both: what
// remains is one run of lines.
//
// Folds: the items that count are those the reader sees. A folded item's
// lines (its head's "N lines") are those it would show with its fold open:
// the items that count for it are those the reader sees and those the
// same fold hides.
type run struct {
	lives []*live
	// the last clip worked out, per fold (the hider; "" for what the
	// reader sees), and what it was worked out from (the counts move
	// without a new snapshot: OwnEdit, Grow)
	snap *buffer.Snapshot
	pass *winMemo // the pass (remember) that last checked the counts
	ctx  [][2]int // each item's counts (composite.Excerpt.Context)
	own  []lineSpan
	out  map[string][]clipped
}

type lineSpan struct {
	f, l int
	ok   bool
}

type clipped struct {
	f, l int
	hide string // "shown above", "shown below", "shown above and below", or "" for lines f..l
}

// clipOf is the clip of the run's item i in snap; ok is false for an item
// not in snap.
func (r *run) clipOf(i int, snap *buffer.Snapshot, pass *winMemo) (clipped, bool) {
	if r == nil {
		return clipped{}, false
	}
	// an item's own lines are its focuses (fixed in one snapshot) and its
	// counts: the counts are what is checked each time, the lines read
	// only when one moved (500 excerpts of one file: find-3). Within one
	// pass (remember: nothing grows meanwhile) they are checked once, not
	// once per item (R102: a recount of 2,500 excerpts of one file).
	if pass != nil && r.pass == pass && r.snap == snap {
		return r.clipFold(i)
	}
	r.pass = pass
	same := r.snap == snap && len(r.ctx) == len(r.lives)
	ctx := make([][2]int, len(r.lives))
	for k, o := range r.lives {
		b, a := o.X.Context()
		ctx[k] = [2]int{b, a}
		same = same && r.ctx[k] == ctx[k]
	}
	if !same {
		own := make([]lineSpan, len(r.lives))
		for k, o := range r.lives {
			f, l, ok := o.lines(snap)
			own[k] = lineSpan{f, l, ok}
		}
		r.snap, r.ctx, r.own, r.out = snap, ctx, own, map[string][]clipped{}
	}
	return r.clipFold(i)
}

// clipFold is clipOf of item i from the run's own lines as last read.
func (r *run) clipFold(i int) (clipped, bool) {
	own := r.own
	fold := r.lives[i].hider
	out, ok := r.out[fold]
	if !ok {
		out = r.work(own, fold)
		r.out[fold] = out
	}
	return out[i], own[i].ok
}

// shownAt is the note of an item with a later one around it (the first
// rule): where its lines are shown, in the items before it (done, the
// lines they show, of those in the run's view: in) and else in the one
// around it, below.
func shownAt(a lineSpan, done []clipped, in []bool) string {
	above := 0
	for ln := a.f; ln <= a.l; ln++ {
		for j, o := range done {
			if in[j] && o.hide == "" && o.f <= ln && ln <= o.l {
				above++
				break
			}
		}
	}
	switch above {
	case 0:
		return "shown below"
	case a.l - a.f + 1:
		return "shown above"
	}
	return "shown above and below"
}

// work is the clip of every item of the run the reader sees with fold
// open (none: ""), from their own lines; the others are left out.
func (r *run) work(own []lineSpan, fold string) []clipped {
	n := len(own)
	in := make([]bool, n)
	for i, lv := range r.lives {
		in[i] = own[i].ok && (lv.hider == "" || lv.hider == fold)
	}
	out := make([]clipped, n)
	below := make([]bool, n)
	for i := range n {
		a := own[i]
		for j := i + 1; j < n && in[i] && !below[i]; j++ {
			b := own[j]
			below[i] = in[j] && b.f < a.f && b.l > a.l
		}
	}
	for i := range n {
		a := own[i]
		if !in[i] {
			continue
		}
		if below[i] {
			out[i] = clipped{f: a.f, l: a.l, hide: shownAt(a, out[:i], in)}
			continue
		}
		pre, suf := a.f-1, a.l+1 // the last line shown above from the top, the first from the bottom
		for j := range i {
			b := own[j]
			if !in[j] || below[j] {
				continue
			}
			if b.f <= a.f && b.l >= a.f {
				pre = max(pre, b.l)
			}
			if b.l >= a.l && b.f <= a.l {
				suf = min(suf, b.f)
			}
		}
		out[i] = clipped{f: pre + 1, l: suf - 1}
		if pre+1 > suf-1 {
			out[i] = clipped{f: a.f, l: a.l, hide: "shown above"}
		}
	}
	return out
}

// own is the item's window of snap before the clip: the excerpt's
// (Excerpt.Window).
func (lv *live) own(snap *buffer.Snapshot) (view.Window, bool) { return lv.Excerpt.Window(snap) }

// lines is the lines of snap the item shows before the clip (own).
func (lv *live) lines(snap *buffer.Snapshot) (first, last int, ok bool) {
	return lv.X.Lines(snap)
}

// ownEdit is the item's view.TextItem.OwnEdit: the counts follow the
// reader's own edit. (A folded item has no editor: none is made there.)
func (lv *live) ownEdit(snap *buffer.Snapshot, first, last int) {
	lv.X.OwnEdit(snap, first, last)
}

// deleted says, if a focus of lv lost every byte in snap, that it did and
// what it was, and the line where it was ("" if none did).
func (lv *live) deleted(snap *buffer.Snapshot) (string, int) {
	fs, ok := lv.X.Focuses(snap)
	if !ok {
		return "", 0
	}
	text := snap.Text()
	for k, f := range fs {
		q := ""
		if k < len(lv.quote) {
			q = lv.quote[k]
		}
		// Deleted: every byte went in one replacement. A rewrite that kept
		// only the focus's last line break (a reload's refined edit keeps
		// what the old and new texts share at their ends) left no text of
		// it either: the focus shrank to that break, and says so too.
		if f.Deleted || (q != "" && f.End-f.Start <= 2 && strings.Trim(text.Slice(f.Start, f.End).String(), "\r\n") == "") {
			return "text deleted · was: " + q, text.OffsetToPoint(f.Start).Line
		}
	}
	return "", 0
}

// quoteOf is the first line of snap's range r, cut to a row.
func quoteOf(snap *buffer.Snapshot, r [2]int) string {
	text := snap.Text()
	a := max(0, min(r[0], text.Len()))
	b := max(a, min(r[1], text.LineEnd(text.OffsetToPoint(a).Line)))
	return cutRow(text.Slice(a, b).String())
}

// cutRow is line trimmed and cut to a row.
func cutRow(line string) string {
	q := strings.TrimSpace(line)
	if rs := []rune(q); len(rs) > 60 {
		q = string(rs[:59]) + "…"
	}
	return q
}

// New returns an empty multibuffer over the host's files.
func New(disk Disk) *MB {
	return &MB{disk: disk, b: NewBuilder[*live](disk), MaxFiles: DefaultMaxFiles, cur: &mbSnap{},
		lives: map[string]*live{}, copies: map[string]*view.Document{}, sums: map[string][32]byte{}, fromTab: map[string]tabText{}, states: map[string]stateOf{}, folded: map[string]bool{}, hidden: map[string]string{}, bound: map[string]*bound{}}
}

// Snapshot implements view.DisplaySource.
func (m *MB) Snapshot() view.SourceSnapshot {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.entered != nil {
		return m.entered.snap
	}
	return m.cur
}

// ActBack is the action of the entered file's head cell "back" (Back).
const ActBack = "mbuf.back"

// ActOpenPath is the action of a file header's path cells (CellDir, CellPath):
// a single primary click opens the file as a tab at its first excerpt/hit.
const ActOpenPath = "mbuf.openPath"

// Enter shows the file of code item id (or of the excerpt the head row id
// heads, Entry.Of) whole, in place of the entries, until Back (R51(4)):
// one head row (the path, "whole file", a "back" cell) and one text item on
// the file's own document, its whole text. It returns the ID of that text
// item; ok is false for an item that is not a live excerpt, or while a
// file is entered already. The excerpts stay held and keep their counts,
// folds and identity; a view over the MB keeps the reader's place across
// (view.List.Place, Carry, Restore: the host's part).
func (m *MB) Enter(id view.ItemID) (view.ItemID, bool) {
	if m.entered != nil {
		return 0, false
	}
	key := ""
	for _, e := range m.es {
		eid := view.ItemID(m.ids.ID(e.Key))
		switch {
		case e.Code != nil && eid == id:
			key = e.Key
		case e.Head != nil && e.Of != "" && eid == id:
			key = e.Of
		}
	}
	lv := m.lives[key]
	path := ""
	for _, e := range m.es {
		if e.Key == key && e.Code != nil {
			path = e.Code.Path
		}
	}
	if lv == nil || path == "" {
		return 0, false
	}
	fid := view.ItemID(m.ids.ID("\x00entered\x00" + path))
	dir, base := splitPath(path)
	var cells []view.HeadCell
	if dir != "" {
		cells = append(cells, view.HeadCell{Role: view.CellDir, Text: dir, Action: ActOpenPath})
	}
	cells = append(cells, view.HeadCell{Role: view.CellPath, Text: base, Action: ActOpenPath}, view.HeadCell{Role: view.CellPlace, Text: "whole file"},
		view.HeadCell{Role: view.CellSpring}, view.HeadCell{Role: view.CellDim, Text: "back", Action: ActBack})
	hid := view.ItemID(m.ids.ID("\x00entered-head\x00" + path))
	snap := &mbSnap{items: []view.Item{
		{ID: hid, Kind: view.Header, Head: &view.HeadRow{Kind: view.HeadFile, Cells: cells}},
		{ID: fid, Kind: view.TextWindow, EstLines: lv.Doc.Buf.Snapshot().Text().LineCount(),
			Text: &view.TextItem{Doc: lv.Doc, Path: path, Main: true}},
	}}
	m.mu.Lock()
	m.entered = &entered{path: path, doc: lv.Doc, id: fid, snap: snap}
	m.mu.Unlock()
	m.pathOf[fid] = path
	return fid, true
}

// Back shows the entries again after Enter. It reports whether a file was
// entered.
func (m *MB) Back() bool {
	if m.entered == nil {
		return false
	}
	m.mu.Lock()
	m.entered = nil
	m.mu.Unlock()
	m.Rebuild()
	return true
}

// Entered is the file shown whole (Enter), or "".
func (m *MB) Entered() string {
	if m.entered == nil {
		return ""
	}
	return m.entered.path
}

// splitPath is path's directory (with its slash) and its last element.
func splitPath(p string) (dir, base string) {
	i := strings.LastIndexByte(p, '/')
	return p[:i+1], p[i+1:]
}

type mbSnap struct{ items []view.Item }

func (s *mbSnap) Len() int             { return len(s.items) }
func (s *mbSnap) Item(i int) view.Item { return s.items[i] }

// Set makes es the entries, in order, and builds. UI goroutine (where
// documents may be acquired). Each code entry's path is named here, once
// (Buffers.Name): two spellings of one file are one file from here on, in
// the items (TextItem.Path), Files, the cap and the holds.
func (m *MB) Set(es []Entry) {
	m.sets++
	m.es = slices.Clone(es)
	for k := range m.folded { // a fold ends with its head (ui: a search run again, its file no longer a hit)
		if !slices.ContainsFunc(es, func(e Entry) bool { return e.Key == k && e.Head != nil }) {
			delete(m.folded, k)
		}
	}
	for i, e := range m.es {
		if e.Code != nil {
			c := *e.Code
			c.Path, _ = m.b.Name(c.Path)
			m.es[i].Code = &c
		}
	}
	m.build()
}

// Shows reports whether a live excerpt is on doc.
func (m *MB) Shows(doc *view.Document) bool { return m.b.Shows(doc) }

// Rebuild builds the entries again: a file asked for has been read.
func (m *MB) Rebuild() {
	if !m.closed {
		m.build()
	}
}

// reveal is the item's view.TextItem.Reveal (R51, R52): an undo of a change
// no item shows goes to the excerpt nearest it if that excerpt holds it
// (folded away, the heads that hide it unfold) or comes within Step lines
// of it; the counts grow on the side the lines are, just enough.
// Further away the change is not the excerpt's: reveal reports false and
// the view enters the file instead. Then the MB builds: the editors ask
// for their windows again. It reports whether the item shows first..last
// now, before the clip (an item above on the same file shows what the clip
// takes; the List looks again).
func (m *MB) reveal(key string, lv *live, snap *buffer.Snapshot, first, last int) bool {
	f, l, ok := lv.X.Lines(snap)
	if !ok || first < f-Step || last > l+Step {
		return false
	}
	for h := m.hidden[key]; h != "" && m.folded[h]; h = m.hidden[key] {
		delete(m.folded, h) // a head hidden under a folded group unfolds next
		m.Rebuild()
	}
	if first < f || last > l {
		lv.X.Grow(snap, max(0, f-first), max(0, last-l))
	}
	m.Rebuild()
	f, l, ok = lv.X.Lines(snap)
	return ok && f <= first && last <= l
}

// Step is the lines a shrink takes on a side (and how near an undo's
// change must be for reveal to grow an excerpt to it).
const Step = composite.DefaultContext

// GrowStep is the lines an expand adds on a side (the gutter's expand
// control, a head's ↑ ↓, the keys), up to the file's edge (FASTLANE 2).
const GrowStep = 20

// Actions of an excerpt's head cells (Entry.Of): the action, a ":", then the
// entry key of the excerpt.
const (
	ActAbove  = "mbuf.above:"  // GrowStep more lines above
	ActBelow  = "mbuf.below:"  // GrowStep more lines below
	ActShrink = "mbuf.shrink:" // Step fewer lines on each side
	ActZoom   = "mbuf.zoom:"   // the whole file, or back
	ActFold   = "mbuf.fold:"   // a head's: fold what it heads, or unfold (FoldHead); the head's key follows
)

// cells is head h of the excerpt of key with the excerpt's cells after it:
// a copy, so the consumer's row is not changed. They are quiet (dim text,
// each a pointer target the height of the row): the accent is the agent's
// (note 06 §7.1), and a head with five buttons would shout.
func (m *MB) cells(h *view.HeadRow, key string, lv *live) *view.HeadRow {
	c := *h
	zoom := "zoom"
	if lv.X.Zoomed() {
		zoom = "unzoom"
	}
	c.Cells = append(slices.Clone(h.Cells), view.HeadCell{Role: view.CellSpring},
		view.HeadCell{Role: view.CellDim, Text: "↑", Action: ActAbove + key},
		view.HeadCell{Role: view.CellDim, Text: "↓", Action: ActBelow + key},
		view.HeadCell{Role: view.CellDim, Text: "−", Action: ActShrink + key},
		view.HeadCell{Role: view.CellDim, Text: zoom, Action: ActZoom + key})
	return &c
}

// Action does the action of an excerpt's head cell (ActAbove...). It
// reports whether action was one of them; the host keeps the reader's row
// (view.List.Hold) before, so the line pressed at stays put.
func (m *MB) Action(action string) bool {
	if key, ok := strings.CutPrefix(action, ActFold); ok {
		m.FoldHead(view.ItemID(m.ids.ID(key)))
		return true
	}
	for _, a := range [...]string{ActAbove, ActBelow, ActShrink, ActZoom} {
		key, ok := strings.CutPrefix(action, a)
		if !ok {
			continue
		}
		if lv := m.lives[key]; lv != nil {
			m.act(a, key, lv)
		}
		return true
	}
	return false
}

// ExpandItem, ShrinkItem and ZoomItem do what the head cells of item id
// do (the keys: the excerpt with the caret). Each reports whether id is a
// live excerpt.
func (m *MB) ExpandItem(id view.ItemID, above bool) bool {
	if above {
		return m.actItem(id, ActAbove)
	}
	return m.actItem(id, ActBelow)
}

func (m *MB) ShrinkItem(id view.ItemID) bool { return m.actItem(id, ActShrink) }
func (m *MB) ZoomItem(id view.ItemID) bool   { return m.actItem(id, ActZoom) }

func (m *MB) actItem(id view.ItemID, a string) bool {
	for _, e := range m.es {
		if e.Code != nil && view.ItemID(m.ids.ID(e.Key)) == id {
			if lv := m.lives[e.Key]; lv != nil {
				m.act(a, e.Key, lv)
				return true
			}
		}
	}
	return false
}

// act changes the counts (expand, shrink, zoom) or the fold of the excerpt
// of key, then builds: the editors ask for their windows again, and the
// heads' cells say what a press does now. No marker moves.
func (m *MB) act(a, key string, lv *live) {
	snap := lv.Doc.Buf.Snapshot()
	switch a {
	case ActAbove:
		lv.X.Grow(snap, GrowStep, 0)
	case ActBelow:
		lv.X.Grow(snap, 0, GrowStep)
	case ActShrink:
		lv.X.Grow(snap, -Step, -Step)
	case ActZoom:
		lv.X.Zoom()
	}
	m.Rebuild()
}

// Shown returns the lines (from 0) of snap, a snapshot of its file's
// buffer, that item id shows: the excerpt's window less what the item just
// above shows of the same buffer (the clip). ok is false for an item that
// is not a live excerpt or shows no line of its own ("shown above").
//
// What is said about a range of a file (a comment's gutter mark) shows in
// every item that shows a line of it (note 06 plan §5).
func (m *MB) Shown(id view.ItemID, snap *buffer.Snapshot) (first, last int, ok bool) {
	if en := m.entered; en != nil && id == en.id {
		return 0, max(0, snap.Text().LineCount()-1), true
	}
	lv := m.liveOf(id)
	if lv == nil {
		return 0, 0, false
	}
	w, ok := lv.window(snap)
	if !ok || w.Hide {
		return 0, 0, false
	}
	return w.First, w.Last, true
}

// BoxHome returns the item in which a box about lines first..last (from 0)
// of snap, a snapshot of file path's buffer, belongs, and the lines it
// shows: the first item, in the order of the entries, that shows a line of
// them (Shown). A range shown by two items has its box under one only, the
// first (note 06 plan §10, question 2: the default); every item that shows
// it has its mark.
func (m *MB) BoxHome(path string, snap *buffer.Snapshot, first, last int) (id view.ItemID, wFirst, wLast int, ok bool) {
	if en := m.entered; en != nil {
		if en.path != path {
			return 0, 0, 0, false
		}
		return en.id, 0, max(0, snap.Text().LineCount()-1), true
	}
	for _, e := range m.es {
		if e.Code == nil || e.Code.Path != path {
			continue
		}
		lv := m.lives[e.Key]
		if lv == nil || m.hidden[e.Key] != "" {
			continue // folded away: no box under it
		}
		w, has := lv.window(snap)
		if !has || w.Hide || w.Last < first || w.First > last {
			continue
		}
		return view.ItemID(m.ids.ID(e.Key)), w.First, w.Last, true
	}
	return 0, 0, 0, false
}

// Place is where entering code item id goes when the reader's caret is
// not in it (R51(4); ui's enter): the start of its first focus, in the
// document it shows (the file's own, or a read-only copy's), at doc's text
// of now. ok is false for an item that shows no text (loading, failed,
// gone).
func (m *MB) Place(id view.ItemID) (doc *view.Document, off int, ok bool) {
	for _, e := range m.es {
		if e.Code == nil || view.ItemID(m.ids.ID(e.Key)) != id {
			continue
		}
		if lv := m.lives[e.Key]; lv != nil && m.states[e.Key].s == Live {
			fs, has := lv.X.Focuses(lv.Doc.Buf.Snapshot())
			if !has || len(fs) == 0 {
				return nil, 0, false
			}
			return lv.Doc, fs[0].Start, true
		}
		if c := m.copies[e.Code.Path]; c != nil && m.states[e.Key].s == Copy {
			first, _ := span(e.Code.Ranges)
			text := c.Buf.Snapshot().Text()
			return c, text.LineStart(max(0, min(first-1, text.LineCount()-1))), true
		}
		return nil, 0, false
	}
	return nil, 0, false
}

// PathOf returns the file of code item id of the last build ("" for none).
func (m *MB) PathOf(id view.ItemID) string { return m.pathOf[id] }

func (m *MB) liveOf(id view.ItemID) *live {
	for _, e := range m.es {
		if e.Code != nil && view.ItemID(m.ids.ID(e.Key)) == id {
			return m.lives[e.Key]
		}
	}
	return nil
}

// ID returns the item ID of key, if an entry of the last Set has it.
func (m *MB) ID(key string) (view.ItemID, bool) {
	for _, e := range m.es {
		if e.Key == key {
			return view.ItemID(m.ids.ID(key)), true
		}
	}
	return 0, false
}

// State says what the item of entry key is now, and why when that is not
// Live. Deleted is of the buffer's head, asked now.
func (m *MB) State(key string) (State, string) {
	st := m.states[key]
	if lv := m.lives[key]; st.s == Live && lv != nil {
		if why, _ := lv.deleted(lv.Doc.Buf.Snapshot()); why != "" {
			return Deleted, why
		}
	}
	return st.s, st.why
}

// States returns the State of every code entry, in the entries' order.
func (m *MB) States() []State {
	var out []State
	for _, e := range m.es {
		if e.Code != nil {
			s, _ := m.State(e.Key)
			out = append(out, s)
		}
	}
	return out
}

// Counts returns how many code items are live and how many are copies.
func (m *MB) Counts() (live, copies int) {
	for _, st := range m.states {
		switch st.s {
		case Live:
			live++
		case Copy:
			copies++
		}
	}
	return live, copies
}

// Files returns the files held live, sorted.
func (m *MB) Files() []string {
	var out []string
	for p := range m.b.held {
		out = append(out, p)
	}
	sort.Strings(out)
	return out
}

// Seen tells the multibuffer which items the reader has in view. A copy
// among them is to be live: its file goes first in line for the cap, and
// the file seen least lately with no unsaved edits gives its place. It
// reports whether a build is due (Rebuild).
func (m *MB) Seen(ids []view.ItemID) bool {
	limit := m.maxFiles()
	top := func(p string) bool {
		i := slices.Index(m.recent, p)
		return i >= 0 && i < limit
	}
	due := false
	var seen []string
	for _, id := range ids {
		if p, ok := m.pathOf[id]; ok && !slices.Contains(seen, p) {
			seen = append(seen, p)
		}
	}
	for i := len(seen) - 1; i >= 0; i-- {
		p := seen[i]
		was := top(p)
		m.recent = slices.Insert(slices.DeleteFunc(m.recent, func(q string) bool { return q == p }), 0, p)
		if !was && top(p) && m.isCopy(p) {
			due = true
		}
	}
	if len(m.recent) > 4*limit {
		m.recent = m.recent[:4*limit]
	}
	return due
}

// tabText is what a copy was made from when its file was open: the
// document and its revision.
type tabText struct {
	doc *view.Document
	rev buffer.Rev
}

// Promote builds when a read-only copy no longer shows what the person's
// open document of its file has (Buffers.Open): the file has unsaved edits
// (live, uncounted), or it is open and the files open fit in the cap (they
// go first in line), or the copy is not of that document's text now (it
// was made from the disk, or the document moved on, or it closed). A copy
// of an open file is made from the document's text, never read from disk
// (the tab may be behind the disk; it is what the person has): nothing is
// read here, and a build makes each copy once per change of that text. UI
// goroutine, each frame, whether the multibuffer is painted or not. It
// reports whether it built.
func (m *MB) Promote() bool {
	if m.closed {
		return false
	}
	open := -1 // files of the entries open without unsaved edits, counted once if asked
	due := false
	for p := range m.copies {
		d := m.disk.Open(p)
		src, made := m.fromTab[p]
		if d == nil {
			if due = made; due { // its document closed: the disk's text now
				break
			}
			continue
		}
		if d.Modified() || !made || src.doc != d || src.rev != d.Buf.Snapshot().Rev() {
			due = true
			break
		}
		if open < 0 {
			open = len(m.openFiles())
		}
		if open <= m.maxFiles() {
			due = true
			break
		}
	}
	if due {
		m.Rebuild()
	}
	return due
}

// openFiles is the files of the entries the person has open (Buffers.Open)
// without unsaved edits, in the entries' order: first in line for the cap.
func (m *MB) openFiles() []string {
	var out []string
	for _, e := range m.es {
		if e.Code == nil || slices.Contains(out, e.Code.Path) {
			continue
		}
		if d := m.disk.Open(e.Code.Path); d != nil && !d.Modified() {
			out = append(out, e.Code.Path)
		}
	}
	return out
}

func (m *MB) isCopy(p string) bool {
	for id, c := range m.copyOf {
		if c && m.pathOf[id] == p {
			return true
		}
	}
	return false
}

func (m *MB) maxFiles() int {
	if m.MaxFiles <= 0 {
		return DefaultMaxFiles
	}
	return m.MaxFiles
}

// Close releases every excerpt and lets go of the files.
func (m *MB) Close() {
	if m.closed {
		return
	}
	m.closed = true
	for k, lv := range m.lives {
		lv.X.Release()
		delete(m.lives, k)
	}
	m.b.Close()
	for p, d := range m.copies {
		d.Close()
		delete(m.copies, p)
	}
	m.mu.Lock()
	m.cur = &mbSnap{}
	m.mu.Unlock()
}

// build makes the items of m.es.
func (m *MB) build() {
	m.b.Begin(m.maxFiles())
	// Which files are live when there are more than the cap: every file
	// open with unsaved edits (the Builder does not count them: a copy
	// would hide them), then those open in a tab, then those seen lately,
	// then in the entries' order.
	want := map[string]bool{}
	for _, e := range m.es {
		if e.Code != nil {
			want[e.Code.Path] = true
		}
	}
	for _, p := range m.openFiles() {
		m.b.File(p)
	}
	for _, p := range m.recent {
		if want[p] {
			m.b.File(p)
		}
	}

	var items []view.Item
	headAt := map[string]int{} // the item of the head row of each code key (Entry.Of)
	keep := map[string]bool{}
	usedCopy := map[string]bool{}
	m.pathOf, m.copyOf = map[view.ItemID]string{}, map[view.ItemID]bool{}
	if en := m.entered; en != nil {
		m.pathOf[en.id] = en.path
	}
	m.states = map[string]stateOf{}
	var prev *live // the live excerpt of the code entry before, if it was live
	var cur *run   // its run
	var edgeAt []edgeOf
	byDoc := map[*view.Document][]*live{} // the live excerpts of each document (live.same)
	for _, e := range m.es {
		id := view.ItemID(m.ids.ID(e.Key))
		switch {
		case e.Head != nil:
			if e.Of != "" {
				headAt[e.Of] = len(items)
			}
			items = append(items, view.Item{ID: id, Kind: view.Header, Head: e.Head})
		case e.Own != nil:
			t := *e.Own
			t.Path = ""
			items = append(items, view.Item{ID: id, Kind: view.TextWindow, EstLines: t.Doc.Buf.Snapshot().Text().LineCount(), Text: &t})
		case e.Code != nil && len(e.Code.Ranges) > 0:
			m.pathOf[id] = e.Code.Path
			items = append(items, m.code(id, e, keep, usedCopy)...)
			lv := m.lives[e.Key]
			if !keep[e.Key] {
				lv = nil
			}
			if lv != nil {
				if prev == nil || prev.Doc != lv.Doc {
					cur = &run{} // consecutive excerpts of one buffer: one run, clipped together
				}
				lv.run, lv.at = cur, len(cur.lives)
				cur.lives = append(cur.lives, lv)
				byDoc[lv.Doc] = append(byDoc[lv.Doc], lv)
				edgeAt = append(edgeAt, edgeOf{len(items) - 1, e.Key, lv})
				if i, ok := headAt[e.Key]; ok {
					items[i].Head = m.cells(items[i].Head, e.Key, lv)
				}
			}
			prev = lv
		}
	}
	for _, ls := range byDoc {
		for _, lv := range ls {
			lv.same = ls
		}
	}
	for k, lv := range m.lives {
		if !keep[k] {
			m.letGo(k, lv)
		}
	}
	remember(m.lives, func() { items = m.fold(items) })
	m.countEdges(edgeAt)
	for _, lv := range m.lives {
		lv.edgeRev = lv.Doc.Buf.Snapshot().Rev() // what Recount counts from
	}
	m.b.Done()
	for p, d := range m.copies {
		if !usedCopy[p] {
			d.Close()
			delete(m.copies, p)
			delete(m.sums, p)
		}
	}
	for p := range m.fromTab {
		if m.copies[p] == nil {
			delete(m.fromTab, p)
		}
	}
	for _, d := range m.stale {
		d.Close()
	}
	m.stale = nil
	m.mu.Lock()
	m.cur = &mbSnap{items: items}
	m.mu.Unlock()
}

// code makes the item of a code entry: live, a copy past the cap, or a
// row that says why it is neither yet.
func (m *MB) code(id view.ItemID, e Entry, keep, usedCopy map[string]bool) []view.Item {
	c := e.Code
	f := m.b.File(c.Path)
	var tm ErrTooMany
	switch {
	case f.Err == nil:
		lv := m.lives[e.Key]
		if lv == nil || lv.Doc != f.Doc || !slices.Equal(lv.ranges, c.Ranges) {
			if lv != nil {
				m.letGo(e.Key, lv)
			}
			var rs [][2]int
			rec := m.boundOf(e.Key, c)
			if rec != nil {
				// made again after it was let go: found by its anchors
				if rec.gone != "" && rec.goneDoc == f.Doc && rec.goneSet == m.sets {
					return m.gone(id, e.Key, c.Path, rec.gone, rec.goneQuote)
				}
				why, q := comments.ReasonNone, ""
				if rs, why, q = rebind(rec, f.nowText()); why != comments.ReasonNone {
					rec.gone, rec.goneDoc, rec.goneSet, rec.goneQuote = why, f.Doc, m.sets, q
					return m.gone(id, e.Key, c.Path, why, q)
				}
				rec.gone, rec.goneDoc, rec.deleted = comments.ReasonNone, nil, false
			} else if c.Check != nil {
				if why := c.Check(f.Doc, [32]byte{}); why != "" {
					return m.refuse(id, e.Key, c.Path, why)
				}
				for _, r := range c.Ranges {
					rs = append(rs, diskSpan(f.nowText(), r))
				}
			} else {
				for _, r := range c.Ranges {
					ds := diskSpan(f.Disk, r)
					buf, _, _ := f.Map(ds)
					if buf[0] == buf[1] && ds[0] < ds[1] {
						// every line named was deleted in the unsaved buffer:
						// the excerpt would show a neighbour as these lines
						line, _, _ := strings.Cut(f.Disk[ds[0]:ds[1]], "\n")
						m.states[e.Key] = stateOf{Gone, "text deleted"}
						return []view.Item{notice(id, c.Path+": text deleted (unsaved edits) · was: "+cutRow(line))}
					}
					rs = append(rs, buf)
				}
			}
			x, err := composite.NewExcerpt(f.Doc.Buf, f.Now, rs, c.Before, c.After)
			if err != nil {
				m.states[e.Key] = stateOf{Gone, err.Error()}
				return []view.Item{notice(id, c.Path+": "+err.Error())}
			}
			if rec == nil {
				rec = stamp(f, rs, c.Ranges)
				rec.path = c.Path
				m.bound[e.Key] = rec
			}
			lv = &live{Excerpt: Excerpt{X: x, Doc: f.Doc}, ranges: slices.Clone(c.Ranges), quote: rec.quote}
			m.lives[e.Key] = lv
		}
		keep[e.Key] = true
		key := e.Key
		m.b.Add(c.Path, e.Key, id, lv)
		m.states[e.Key] = stateOf{s: Live}
		return []view.Item{{ID: id, Kind: view.TextWindow, EstLines: estLines(c),
			Text: &view.TextItem{Doc: f.Doc, Window: lv.window, OwnEdit: lv.ownEdit, UndoRefused: lv.refused, Path: c.Path, Locked: c.Locked,
				Decor:  lv.Decor(decor.Span{Tick: decor.TickFind}), // its hits: a tick in the lane, nothing painted
				Reveal: func(snap *buffer.Snapshot, first, last int) bool { return m.reveal(key, lv, snap, first, last) },
				More:   func(snap *buffer.Snapshot) (int, int) { return m.more(lv, snap) }}}}
	case errors.As(f.Err, &tm):
		doc := m.copies[c.Path]
		src, made := m.fromTab[c.Path]
		if d := m.disk.Open(c.Path); d != nil {
			// open: a copy of the text the person has, not of the disk
			if snap := d.Buf.Snapshot(); doc == nil || !made || src.doc != d || src.rev != snap.Rev() {
				if doc != nil {
					m.stale = append(m.stale, doc)
				}
				text := snap.Text().String()
				doc = view.NewDocument(text, buffer.Options{})
				m.copies[c.Path], m.sums[c.Path] = doc, sha256.Sum256([]byte(text))
				m.fromTab[c.Path] = tabText{d, snap.Rev()}
			}
		} else if made && doc != nil { // made from a document since closed: the disk's now
			m.stale = append(m.stale, doc)
			delete(m.copies, c.Path)
			delete(m.fromTab, c.Path)
			doc = nil
		}
		if doc == nil {
			var b *buffer.Buffer
			data, err := m.disk.Copy(c.Path)
			if err == nil { // decoded as opening the file does: bytes need not be UTF-8
				b, err = buffer.Open(strings.NewReader(data), buffer.Options{})
			}
			if err != nil {
				m.states[e.Key] = stateOf{unread(err), err.Error()}
				return []view.Item{notice(id, c.Path+": "+err.Error())}
			}
			doc = view.NewDocument(b.Snapshot().Text().String(), buffer.Options{})
			m.copies[c.Path], m.sums[c.Path] = doc, sha256.Sum256([]byte(data))
		}
		return m.copyItems(id, e, doc, "not live ("+tm.Error()+")", usedCopy)
	case m.copies[c.Path] != nil && errors.Is(f.Err, ErrLoading):
		// made live, and its file is being read: the copy stays until then
		// (the reader's rows do not jump to a "loading" row and back). A
		// read that failed shows that it failed, never the older copy.
		return m.copyItems(id, e, m.copies[c.Path], "not live yet ("+f.Err.Error()+")", usedCopy)
	default:
		m.states[e.Key] = stateOf{unread(f.Err), f.Err.Error()}
		return []view.Item{notice(id, c.Path+": "+f.Err.Error())}
	}
}

// gone is the item of an excerpt that could not be found again (rebind):
// a dim row with why and the text it was bound to.
func (m *MB) gone(id view.ItemID, key, path string, why comments.OrphanReason, quote string) []view.Item {
	m.states[key] = stateOf{Gone, string(why)}
	return []view.Item{notice(id, path+": gone ("+string(why)+") · was: "+quote)}
}

// refuse is the item of an excerpt Code.Check refused: why, and no line.
func (m *MB) refuse(id view.ItemID, key, path, why string) []view.Item {
	m.states[key] = stateOf{Gone, why}
	return []view.Item{notice(id, path+": "+why)}
}

// copyItems are the items of a read-only copy: a row that says it is not
// live, with Open, then the lines.
func (m *MB) copyItems(id view.ItemID, e Entry, doc *view.Document, why string, usedCopy map[string]bool) []view.Item {
	c := e.Code
	usedCopy[c.Path] = true
	if c.Check != nil {
		var src *view.Document // a copy of an open document's text is checked as that document
		if t, ok := m.fromTab[c.Path]; ok {
			src = t.doc
		}
		if why := c.Check(src, m.sums[c.Path]); why != "" {
			return m.refuse(id, e.Key, c.Path, why)
		}
	}
	m.copyOf[id] = true
	m.states[e.Key] = stateOf{Copy, why}
	note := view.Item{ID: view.ItemID(m.ids.ID("\x00not-live\x00" + e.Key)), Kind: view.Header, Head: &view.HeadRow{Kind: view.HeadNotice, Cells: []view.HeadCell{
		{Role: view.CellDim, Text: "not live"}, {Role: view.CellSpring}, {Role: view.CellButton, Text: "Open", Action: ActOpen + c.Path},
	}}}
	return []view.Item{note, {ID: id, Kind: view.TextWindow, EstLines: estLines(c),
		Text: &view.TextItem{Doc: doc, Window: fixedWindow(c), Locked: why}}}
}

// ActOpen starts the action of a copy's Open cell; the path follows.
const ActOpen = "mbuf.open:"

// Its text names a file and says an error: untrusted, escaped here.
func notice(id view.ItemID, text string) view.Item {
	return view.Item{ID: id, Kind: view.Header, Head: &view.HeadRow{Kind: view.HeadNotice, Cells: []view.HeadCell{{Role: view.CellDim, Text: display.SafeLine(text)}}}}
}

// estLines is the rows an excerpt is taken to have until it is laid out.
func estLines(c *Code) int {
	first, last := span(c.Ranges)
	return max(1, last-first+1+c.Before+c.After)
}

func span(rs []Lines) (first, last int) {
	first, last = rs[0].First, rs[0].Last
	for _, r := range rs[1:] {
		first, last = min(first, r.First), max(last, r.Last)
	}
	return first, max(first, last)
}

// fixedWindow is the window of a copy: the lines asked for, with context.
func fixedWindow(c *Code) func(*buffer.Snapshot) (view.Window, bool) {
	first, last := span(c.Ranges)
	before, after := c.Before, c.After
	return func(snap *buffer.Snapshot) (view.Window, bool) {
		n := snap.Text().LineCount()
		f := max(0, min(first-1-before, n-1))
		return view.Window{First: f, Last: max(f, min(last-1+after, n-1))}, true
	}
}

// diskSpan is the bytes of lines r of text: from the start of the first to
// the start of the line after the last (or the end).
func diskSpan(text string, r Lines) [2]int {
	a := lineStart(text, max(1, r.First)-1)
	b := lineStart(text, max(r.First, r.Last))
	return [2]int{a, max(a, b)}
}

// lineStart is the offset of line k (from 0) of text, or its length.
func lineStart(text string, k int) int {
	off := 0
	for ; k > 0; k-- {
		i := strings.IndexByte(text[off:], '\n')
		if i < 0 {
			return len(text)
		}
		off += i + 1
	}
	return off
}

// CodeOf is the code item a head row id heads (Entry.Of), or id itself if
// it is a code item; ok is false for neither.
func (m *MB) CodeOf(id view.ItemID) (view.ItemID, bool) {
	for _, e := range m.es {
		if view.ItemID(m.ids.ID(e.Key)) != id {
			continue
		}
		switch {
		case e.Code != nil:
			return id, true
		case e.Head != nil && e.Of != "":
			return view.ItemID(m.ids.ID(e.Of)), true
		}
	}
	return 0, false
}

// FirstCodeOf returns the first code item headed by head row id (or id itself
// if it is a code item): Entry.Of if set, else the first Code entry under id
// before the next header of the same or higher rank (a multi-hit file header
// in search results).
func (m *MB) FirstCodeOf(id view.ItemID) (view.ItemID, bool) {
	if c, ok := m.CodeOf(id); ok {
		return c, true
	}
	for i, e := range m.es {
		if e.Head == nil || view.ItemID(m.ids.ID(e.Key)) != id {
			continue
		}
		for j := i + 1; j < len(m.es); j++ {
			if m.es[j].Head != nil && m.es[j].Rank >= e.Rank {
				break
			}
			if m.es[j].Code != nil {
				return view.ItemID(m.ids.ID(m.es[j].Key)), true
			}
		}
		break
	}
	return 0, false
}

// TargetOf returns the file path and 1-based first line of code item id from
// its entry spec (available even while loading, folded, or failed/deleted).
func (m *MB) TargetOf(id view.ItemID) (path string, line int, ok bool) {
	for _, e := range m.es {
		if e.Code != nil && view.ItemID(m.ids.ID(e.Key)) == id {
			ln := 1
			if len(e.Code.Ranges) > 0 && e.Code.Ranges[0].First > 0 {
				ln = e.Code.Ranges[0].First
			}
			return e.Code.Path, ln, true
		}
	}
	return "", 0, false
}
