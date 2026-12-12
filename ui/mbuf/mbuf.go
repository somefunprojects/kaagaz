// Package mbuf builds multibuffers: ordered items, each a live excerpt of a
// file's own buffer (note 06, "Plan, 2026-11-21"). It is the code every
// consumer shares; the review pane (ui/reviewcomp) wraps a Builder and
// keeps its own Snapshot and checks.
//
// It imports nothing of review.
package mbuf

import (
	"fmt"
	"iter"
	"sort"
	"sync"

	"github.com/somefunprojects/kaagaz/internal/work"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/view"
	"github.com/somefunprojects/kaagaz/view/composite"
	"github.com/somefunprojects/kaagaz/view/decor"
	"github.com/somefunprojects/kaagaz/view/merge3"
)

// Buffers supplies the documents of files, by their path in the tree
// shown. The host owns them (the workspace's open files; a remote worktree
// later): the same document a file tab shows, so that an excerpt and the
// tab are one buffer.
//
// Name is the host's one name for a file: every spelling of a path the
// host takes for the same file ("a.go", "./a.go", an absolute path) has
// the same name. The builder names a path once, at its boundary
// (Builder.Name), and holds, counts and finds files by that name only;
// Acquire, Release and Open take names.
//
// Acquire holds the file's document for this Buffers until Release (note
// 06 plan §2: a file tab is one holder, each multibuffer one more); asking
// again while it is held holds it once. A file not read yet is an error
// ("loading…") until the read lands; the host then has its consumer build
// again. Release lets go of the hold; the host closes a document nobody
// holds (a dirty one stays, as a tab: one rule for every holder). Open is
// the document of a file the host has open now, without holding or
// reading it, of a file the person has open: in a tab, or with unsaved
// edits (nil if none). One with unsaved edits is always shown live, past
// the cap too; one open in a tab goes first in line for the cap (MB).
type Buffers interface {
	Name(path string) (string, error)
	Acquire(name string) (*view.Document, error)
	Release(name string)
	Open(name string) *view.Document
}

// ErrTooMany is File's error for a file past the build's cap: its items
// are read-only copies.
type ErrTooMany struct{ Max int }

func (e ErrTooMany) Error() string {
	return fmt.Sprintf("over %d files — open the file to edit", e.Max)
}

// Excerpt is a live excerpt: a window on a file's buffer around its
// focuses, with a block of rows (removed lines) at each focus that has one.
type Excerpt struct {
	X    *composite.Excerpt
	Doc  *view.Document
	Old  [][]string // per focus: the rows of its block (none: no block)
	Base []int      // per focus: the base line of the block's first row
	// Blanks, if set, is per focus k, of its text (the buffer's bytes
	// between its bounds), what is drawn visibly of blanks: byte ranges of
	// each row of its block (view.RowBlock.Blanks) and of the text
	// (decor.Span.Blanks). Asked once per snapshot.
	Blanks func(k int, focus []byte) (oldRows [][][2]int, new [][2]int)
	// Removed, if set, gives the window's blocks of snap on lines [first,
	// last] in place of the focuses' (own; ok false: own): the removed rows
	// of a whole-file diff (the review's paint, R117), a focus's block
	// where the diff has its rows at its place.
	Removed func(snap *buffer.Snapshot, first, last int, own []view.RowBlock) ([]view.RowBlock, bool)
	memo    blankMemo
}

// blankMemo is Blanks of every focus of the last snapshot asked for.
type blankMemo struct {
	snap *buffer.Snapshot
	old  [][][][2]int
	new  [][][2]int
}

// Live returns e: what an Index holds of an excerpt (Holder).
func (e *Excerpt) Live() *Excerpt { return e }

// Window is the excerpt's window of snap (view.TextItem.Window).
func (e *Excerpt) Window(snap *buffer.Snapshot) (view.Window, bool) {
	f, l, ok := e.X.Lines(snap)
	if !ok {
		return view.Window{}, false
	}
	fs, _ := e.X.Focuses(snap)
	w := view.Window{First: f, Last: l}
	text := snap.Text()
	for k, lines := range e.Old {
		if len(lines) == 0 {
			continue
		}
		b := view.RowBlock{Key: uint64(k + 1), Line: text.OffsetToPoint(fs[k].Start).Line, Lines: lines, BaseLine: e.Base[k]}
		if e.Blanks != nil {
			b.Blanks = e.blanksOf(snap, fs).old[k]
		}
		w.Blocks = append(w.Blocks, b)
	}
	if e.Removed != nil {
		if bs, ok := e.Removed(snap, f, l, w.Blocks); ok {
			w.Blocks = bs
		}
	}
	return w, true
}

// Decor marks the lines of the focuses: a band, and a bar in the gutter
// (look), or only a tick in the scrollbar's lane (look with Tick alone);
// and, with Blanks set, the blanks of their text that it asks for.
func (e *Excerpt) Decor(look decor.Span) func(snap *buffer.Snapshot, from, to int) []decor.Span {
	return func(snap *buffer.Snapshot, from, to int) []decor.Span {
		fs, ok := e.X.Focuses(snap)
		if !ok {
			return nil
		}
		var out []decor.Span
		for k, f := range fs {
			if f.End > f.Start && f.Start <= to && f.End >= from {
				if look != (decor.Span{}) { // a zero look: the blanks alone
					d := look
					d.From, d.To = f.Start, f.End
					out = append(out, d)
				}
				if e.Blanks != nil {
					out = e.blanks(out, snap, fs, k, from, to)
				}
			}
		}
		return out
	}
}

// blanksOf is Blanks of every focus of snap, made once per snapshot.
func (e *Excerpt) blanksOf(snap *buffer.Snapshot, fs []composite.Focus) *blankMemo {
	if e.memo.snap != snap || len(e.memo.new) != len(fs) {
		text := snap.Text()
		e.memo.snap, e.memo.old, e.memo.new = snap, make([][][][2]int, len(fs)), make([][][2]int, len(fs))
		for j, f := range fs {
			if f.Start >= 0 && f.Start <= f.End && f.End <= text.Len() {
				e.memo.old[j], e.memo.new[j] = e.Blanks(j, []byte(text.Slice(f.Start, f.End).String()))
			}
		}
	}
	return &e.memo
}

// blanks appends a Blanks span for each range of focus k (Blanks) met by
// [from, to).
func (e *Excerpt) blanks(out []decor.Span, snap *buffer.Snapshot, fs []composite.Focus, k, from, to int) []decor.Span {
	for _, r := range e.blanksOf(snap, fs).new[k] {
		if a, z := fs[k].Start+r[0], fs[k].Start+r[1]; a < z && a < to && z > from {
			out = append(out, decor.Span{From: a, To: z, Blanks: true})
		}
	}
	return out
}

// File is one file's document, read once per build.
type File struct {
	Doc  *view.Document
	Disk string
	Now  *buffer.Snapshot
	Same bool
	Err  error
	// counted: the file was counted against the cap (it had no unsaved
	// edits when read)
	counted bool
	edits   []merge3.Edit // disk → now, when they differ
	text    *string       // Now's text, made once when asked (nowText)
}

// nowText is the text of Now as a string, made once per build.
func (f *File) nowText() string {
	if f.text == nil {
		t := f.Now.Text().String()
		f.text = &t
	}
	return *f.text
}

// ToBuffer carries an offset of the file's text into the buffer's, through
// the reader's unsaved changes. end says the offset ends a range.
func (f *File) ToBuffer(off int, end bool) int {
	d := 0
	for _, e := range f.edits {
		ins := e.Start == e.End
		switch {
		// before the offset. Text put in exactly at it is before a range's
		// start and after a range's end: outside the range either way.
		case e.End < off, e.End == off && !ins, ins && e.Start == off && !end:
			d += len(e.Text) - (e.End - e.Start)
		case e.Start < off:
			// inside a changed stretch: a range start goes to its start,
			// a range end to its end
			if end {
				return e.Start + d + len(e.Text)
			}
			return e.Start + d
		default:
			return off + d
		}
	}
	return off + d
}

// Against is f as if its text on disk were text (the text a diff was made
// from, which the document may not hold yet): offsets of text are carried
// into Now's (Map) through what turns text into Now's, in one merge. f
// itself when text is its Disk.
func (f *File) Against(text string) *File {
	if f.Err != nil || f.Now == nil || text == f.Disk {
		return f
	}
	g := *f
	g.Disk = text
	g.edits = nil
	now := f.nowText()
	g.text = f.text
	if g.Same = text == now; !g.Same {
		g.edits, _ = merge3.Merge(text, text, now)
	}
	return &g
}

// Refresh reads f's text again if its buffer moved since it was read (an
// edit that landed while a build was in its steps), so that what is bound
// next is bound in the text as it is: it reports whether it did. No disk
// is read (view.Document.DiskText).
func (f *File) Refresh() bool {
	if f.Doc == nil || f.Err != nil || f.Now == nil || f.Doc.Buf.Snapshot().Rev() == f.Now.Rev() {
		return false
	}
	f.edits, f.text = nil, nil
	f.readDoc()
	return true
}

func (f *File) readDoc() {
	f.Disk, f.Now, f.Same, f.Err = f.Doc.DiskText()
	if f.Err == nil && f.Now.BadBytes() { // undecodable bytes are not shown; a valid fixed file's text is its bytes
		f.Disk, f.Now, f.Same, f.Err = "", nil, false, fmt.Errorf("the file is %s", f.Doc.ReadOnlyReason())
		return
	}
	if f.Err == nil && !f.Same {
		f.edits, _ = merge3.Merge(f.Disk, f.Disk, f.Now.Text().String())
	}
}

// Carry is offset off of text from, carried into text to through what
// changed between them: lines that moved stay with it (an edit above it),
// and an offset inside a changed stretch goes to that stretch's start.
func Carry(from, to string, off int) int {
	return NewCarrier(from, to).Carry(off)
}

// Carrier carries offsets of one text into another, as Carry does, with
// what changed between them worked out once for many offsets.
type Carrier struct {
	f    File
	same bool
	n    int
}

// NewCarrier is the carrier of offsets of from into to.
func NewCarrier(from, to string) *Carrier {
	c := &Carrier{same: from == to, n: len(to)}
	if !c.same {
		c.f.edits, _ = merge3.Merge(from, from, to)
	}
	return c
}

// Carry is offset off of from, in to (a nil carrier: the same text).
func (c *Carrier) Carry(off int) int {
	if c == nil || c.same {
		return off
	}
	return max(0, min(c.f.ToBuffer(off, false), c.n))
}

// CarryEnd is offset off of from, ending a range, in to: text to holds
// inserted at off (a line from lacks there) falls after the range, not in it.
func (c *Carrier) CarryEnd(off int) int {
	if c == nil || c.same {
		return off
	}
	return max(0, min(c.f.ToBuffer(off, true), c.n))
}

// Map carries the range disk of the file's text into the buffer (Revision
// R2): the range there, and the lines of the buffer it covers now.
func (f *File) Map(disk [2]int) (buf [2]int, line, to int) {
	text := f.Now.Text()
	buf = [2]int{f.ToBuffer(disk[0], false), f.ToBuffer(disk[1], true)}
	buf[1] = max(buf[0], min(buf[1], text.Len()))
	line = text.OffsetToPoint(buf[0]).Line
	to = text.OffsetToPoint(max(buf[0], buf[1]-1)).Line
	return buf, line, to
}

// Holder is what a consumer keeps per live excerpt: its own record, which
// has the Excerpt (review's adds the parts it shows and their checks).
type Holder interface {
	Live() *Excerpt
}

type liveAt[T Holder] struct {
	id  view.ItemID
	lv  T
	key string
}

// Index is the live excerpts of one build, each with the item that shows
// it, per file in the order of the items. A nil Index has none.
type Index[T Holder] struct {
	lives map[string][]liveAt[T]
	byKey map[string]liveAt[T]
	homes homeMemo // what Home reads of each file's excerpts, per snapshot
}

func newIndex[T Holder]() *Index[T] {
	return &Index[T]{lives: map[string][]liveAt[T]{}, byKey: map[string]liveAt[T]{}}
}

// homeMemo is, per file, what Home needs of each of its excerpts in one
// snapshot: the lines their focuses span and each focus's lines. It is
// the marker mapping (Excerpt.Focuses) done once per snapshot instead of
// once per comment mark per painted item per frame (review-speed set c:
// 57 ms frames). A snapshot is immutable and a new one is made for every
// revision and every marker change (Buffer.Snapshot), so the pointer is
// the key; every change to the index's excerpts (Put, Order,
// Builder.Add) drops them all. Paths with no excerpt keep nothing. The context counts (Grow, OwnEdit) and Release are
// read fresh on every Home, so they need no invalidation.
type homeMemo struct {
	mu    sync.Mutex
	files map[string]*homeFile
}

type homeFile struct {
	snap *buffer.Snapshot
	ents []homeEnt // one per ix.lives[path], in order
}

type homeEnt struct {
	x          *composite.Excerpt
	ok         bool     // the snapshot holds its markers
	sf, sl     int      // the lines its focuses span (composite's span)
	focusLines [][2]int // per focus: its first line and the line of its last byte
}

func (m *homeMemo) bump() {
	m.mu.Lock()
	m.files = nil
	m.mu.Unlock()
}

// ID returns the item that shows the excerpt added under key.
func (ix *Index[T]) ID(key string) (view.ItemID, bool) {
	if ix == nil {
		return 0, false
	}
	la, ok := ix.byKey[key]
	return la.id, ok
}

// Focuses returns the focuses in snap of the excerpt added under key.
func (ix *Index[T]) Focuses(key string, snap *buffer.Snapshot) ([]composite.Focus, bool) {
	if ix == nil {
		return nil, false
	}
	la, ok := ix.byKey[key]
	if !ok {
		return nil, false
	}
	return la.lv.Live().X.Focuses(snap)
}

// FocusesOf returns the focuses in snap, a snapshot of buf, of every
// excerpt of file path that is on buf (a scrollbar's ticks of what the
// excerpts are about).
func (ix *Index[T]) FocusesOf(path string, buf *buffer.Buffer, snap *buffer.Snapshot) []composite.Focus {
	if ix == nil {
		return nil
	}
	var out []composite.Focus
	for _, la := range ix.lives[path] {
		if x := la.lv.Live().X; x.Buf == buf {
			if fs, ok := x.Focuses(snap); ok {
				out = append(out, fs...)
			}
		}
	}
	return out
}

// All yields every excerpt with the item that shows it: file by file (in
// no set order), and in the order of the items within a file.
func (ix *Index[T]) All() iter.Seq2[view.ItemID, T] {
	return func(yield func(view.ItemID, T) bool) {
		if ix == nil {
			return
		}
		for _, las := range ix.lives {
			for _, la := range las {
				if !yield(la.id, la.lv) {
					return
				}
			}
		}
	}
}

// Home returns the excerpt of file path in which something said about the
// lines first..last of snap (a comment's gutter mark, its box) belongs,
// and the lines that excerpt shows. Two items of one file whose context
// lines overlap show the same line twice; what is said about it is shown
// once, in the excerpt whose change is nearest to it (the first of them,
// if two are as near), so that opening it moves no other excerpt's lines
// and a press on its mark is a press on one thing.
func (ix *Index[T]) Home(path string, snap *buffer.Snapshot, first, last int) (id view.ItemID, wFirst, wLast int, ok bool) {
	if ix == nil {
		return 0, 0, 0, false
	}
	best := -1
	las := ix.lives[path]
	if len(las) == 0 {
		return 0, 0, 0, false // no excerpt of path: nothing kept for it
	}
	ents := ix.homeEnts(path, las, snap)
	lineMax := max(0, snap.Text().LineCount()-1)
	for i, la := range las {
		e := &ents[i]
		if !e.ok || e.x.Released() {
			continue
		}
		before, after := e.x.Context()
		f, l := max(0, e.sf-before), min(lineMax, e.sl+after) // Excerpt.Lines
		if l < first || f > last {
			continue
		}
		d := -1
		for _, fl := range e.focusLines {
			k := max(0, fl[0]-last, first-fl[1])
			if d < 0 || k < d {
				d = k
			}
		}
		if best < 0 || d < best {
			best, id, wFirst, wLast, ok = d, la.id, f, l, true
		}
	}
	return id, wFirst, wLast, ok
}

// HomeFresh is Home without the memo: every excerpt's markers mapped
// afresh. It is the reference the exactness tests hold Home to.
func (ix *Index[T]) HomeFresh(path string, snap *buffer.Snapshot, first, last int) (id view.ItemID, wFirst, wLast int, ok bool) {
	if ix == nil {
		return 0, 0, 0, false
	}
	best := -1
	text := snap.Text()
	for _, la := range ix.lives[path] {
		x := la.lv.Live().X
		f, l, has := x.Lines(snap)
		fs, has2 := x.Focuses(snap)
		if !has || !has2 || l < first || f > last {
			continue
		}
		d := -1
		for _, fc := range fs {
			a := text.OffsetToPoint(fc.Start).Line
			b := text.OffsetToPoint(max(fc.Start, fc.End-1)).Line
			k := max(0, a-last, first-b)
			if d < 0 || k < d {
				d = k
			}
		}
		if best < 0 || d < best {
			best, id, wFirst, wLast, ok = d, la.id, f, l, true
		}
	}
	return id, wFirst, wLast, ok
}

// homeEnts is homeMemo's entry for the excerpts las of file path in snap,
// made if it is not kept.
func (ix *Index[T]) homeEnts(path string, las []liveAt[T], snap *buffer.Snapshot) []homeEnt {
	m := &ix.homes
	m.mu.Lock()
	defer m.mu.Unlock()
	if h := m.files[path]; h != nil && h.snap == snap && len(h.ents) == len(las) {
		same := true
		for i, la := range las {
			if h.ents[i].x != la.lv.Live().X {
				same = false
				break
			}
		}
		if same {
			return h.ents
		}
	}
	text := snap.Text()
	ents := make([]homeEnt, len(las))
	for i, la := range las {
		x := la.lv.Live().X
		ents[i].x = x
		fs, ok := x.Focuses(snap)
		if !ok || len(fs) == 0 {
			continue
		}
		ents[i].ok = true
		ents[i].sf, ents[i].sl = composite.Span(text, fs)
		ents[i].focusLines = make([][2]int, len(fs))
		for k, fc := range fs {
			ents[i].focusLines[k] = [2]int{text.OffsetToPoint(fc.Start).Line, text.OffsetToPoint(max(fc.Start, fc.End-1)).Line}
		}
	}
	if m.files == nil {
		m.files = map[string]*homeFile{}
	}
	m.files[path] = &homeFile{snap: snap, ents: ents}
	return ents
}

// Builder builds the live excerpts of a multibuffer, one build at a time:
// Begin, then File and Add for each item, then Done.
//
// The builder holds (Buffers.Acquire) the file of every live item of its
// last build. It lets go (Release) of a file that no item of a build shows
// any more, and of every file at Close.
type Builder[T Holder] struct {
	bufs     Buffers
	maxFiles int
	counted  int // files of this build counted against maxFiles
	files    map[string]*File
	names    map[string]string // a spelling's name (Buffers.Name)
	cur      *Index[T]         // of the last build done
	// next is the index of the build in progress (Begin to Done), nil
	// between builds. A build may take several frames (reviewcomp's
	// sliced build, R102): until Done, the last build's index stands.
	next *Index[T]
	held map[string]bool // names acquired and not released
	used map[string]bool // names shown by an item of the build in progress
	// done is the files of the last build done as it and the patches
	// since read them (PatchFile), doneCounted how many it counted
	done        map[string]*File
	doneCounted int
	// past: this build placed a file past the cap (PastCap); donePast, the
	// last build done did. pastSet: the files it placed past the cap
	// (unmodified then); uncounted, the files it read with unsaved edits
	// (live, not counted)
	past, donePast           bool
	pastSet, donePastSet     map[string]bool
	uncounted, doneUncounted map[string]bool
	over, doneOver           map[string]bool // placed past the cap by their place alone (OverCapPlace)
	// undo puts back, last first, what the patch in progress changed of
	// the above (PatchFile): a refused patch changes no file's place
	// against the cap (PatchUndo); the holds it took stay until Done
	undo []func()
}

// NewBuilder returns a builder over the host's buffers.
func NewBuilder[T Holder](bufs Buffers) *Builder[T] {
	return &Builder[T]{bufs: bufs, files: map[string]*File{}, names: map[string]string{}, cur: newIndex[T](), held: map[string]bool{}, used: map[string]bool{}}
}

// Name is the host's name of path (Buffers.Name): the one identity of the
// file in the builder and in what it returns. A path the host cannot name
// is its own name, with the error (its File has it too).
func (b *Builder[T]) Name(path string) (string, error) {
	if n, ok := b.names[path]; ok {
		return n, nil
	}
	n, err := b.bufs.Name(path)
	if err != nil {
		return path, err
	}
	b.names[path] = n
	return n, nil
}

func (b *Builder[T]) name(path string) string {
	n, _ := b.Name(path)
	return n
}

// ForgetNames drops the names the builder asked (Name): the next Name of
// each spelling asks Buffers.Name again. A name is one document's: the
// file a link names, or the case a spelling has on disk, may change
// between documents (a link retargeted, seen by the review's reload: R102
// names). Begin calls it; so does a patch of a new document
// (reviewcomp's Patch, PatchReload), which builds without Begin.
func (b *Builder[T]) ForgetNames() { clear(b.names) }

// Begin starts a build: files are read afresh, at most maxFiles of them
// without unsaved edits (a file with unsaved edits is always live), and
// named afresh (ForgetNames).
func (b *Builder[T]) Begin(maxFiles int) {
	b.ForgetNames()
	b.maxFiles = maxFiles
	b.counted, b.past, b.undo = 0, false, nil
	b.pastSet, b.uncounted, b.over = map[string]bool{}, map[string]bool{}, map[string]bool{}
	b.files = map[string]*File{}
	b.next = newIndex[T]()
	b.used = map[string]bool{}
}

// Done ends the build and returns its index. A file held for an earlier
// build that no item of this one shows is released.
func (b *Builder[T]) Done() *Index[T] {
	if b.next != nil { // first: a file let go below is no longer shown (Shows)
		b.cur, b.next = b.next, nil
	}
	b.done, b.doneCounted, b.donePast = b.files, b.counted, b.past
	b.donePastSet, b.doneUncounted, b.doneOver = b.pastSet, b.uncounted, b.over
	b.undo = nil // of the build done before: a patch's undo is that patch's alone
	work.Add(work.Items, len(b.held))
	for p := range b.held {
		if !b.used[p] {
			delete(b.held, p)
			b.bufs.Release(p)
		}
	}
	return b.cur
}

// Close releases every file the builder holds; it shows nothing from now.
func (b *Builder[T]) Close() {
	b.cur, b.next = newIndex[T](), nil
	b.done, b.doneCounted, b.donePast, b.undo = nil, 0, false, nil
	b.donePastSet, b.doneUncounted, b.doneOver = nil, nil, nil
	for p := range b.held {
		delete(b.held, p)
		b.bufs.Release(p)
	}
}

// Held reports whether the builder holds file p.
func (b *Builder[T]) Held(p string) bool { return b.held[b.name(p)] }

// Shows reports whether a live excerpt of the last build, or of the build
// in progress, is on doc: the host must not close doc while one is.
func (b *Builder[T]) Shows(doc *view.Document) bool {
	for _, ix := range [2]*Index[T]{b.cur, b.next} {
		if ix == nil {
			continue
		}
		for _, las := range ix.lives {
			for _, la := range las {
				if la.lv.Live().Doc == doc {
					return true
				}
			}
		}
	}
	return false
}

// building is the index ID, Focuses and Home answer from: the build in
// progress, or the last one.
func (b *Builder[T]) building() *Index[T] {
	if b.next != nil {
		return b.next
	}
	return b.cur
}

// PastCap reports whether File(p) would fail with ErrTooMany without
// acquiring or opening any file.
func (b *Builder[T]) PastCap(p string) bool {
	n, err := b.Name(p)
	if err != nil {
		return false
	}
	if f, ok := b.files[n]; ok {
		_, tooMany := f.Err.(ErrTooMany)
		return tooMany
	}
	if b.counted < b.maxFiles {
		return false
	}
	if d := b.bufs.Open(n); d != nil && d.Modified() {
		return false
	}
	b.past = true
	if b.pastSet != nil {
		b.pastSet[n] = true
	}
	return true
}

// OverCap reports whether file p is past maxFiles by cap position (ignoring
// Modified() and without mutating cap state).
func (b *Builder[T]) OverCap(p string, patch bool) bool {
	if b.maxFiles <= 0 {
		return false
	}
	n, err := b.Name(p)
	if err != nil {
		return false
	}
	if !patch {
		if f, ok := b.files[n]; ok && f.counted {
			_, tooMany := f.Err.(ErrTooMany)
			return tooMany
		}
		return b.counted >= b.maxFiles
	}
	if f, ok := b.done[n]; ok && f.counted {
		_, tooMany := f.Err.(ErrTooMany)
		return tooMany
	}
	if b.donePastSet[n] {
		return true
	}
	return b.donePast || b.doneCounted >= b.maxFiles
}

// OverCapPlace is OverCap for a full build's file not counted (no File
// of it, or one with unsaved edits): past the cap by its place, the build
// leaves a file past it (Waiting), so a patch that moves the cap's
// boundary is refused.
func (b *Builder[T]) OverCapPlace(p string) bool {
	over := b.OverCap(p, false)
	if f := b.files[b.name(p)]; over && (f == nil || !f.counted) {
		b.past, b.over[b.name(p)] = true, true
	}
	return over
}

// OverPlaced reports whether the last build placed file n past the cap by
// its place alone; Full, whether it counted MaxFiles files or more (a file
// after them is past by its place).
func (b *Builder[T]) OverPlaced(n string) bool { return b.doneOver[n] }
func (b *Builder[T]) Full() bool               { return b.doneCounted >= b.maxFiles }

// File returns file p's document as this build reads it. Past the build's
// file cap, or when it cannot be edited, Err says why. A file the person
// has open with unsaved edits (Buffers.Open) is not counted against the
// cap: a copy would hide the edits.
func (b *Builder[T]) File(p string) *File {
	n, err := b.Name(p)
	if f, ok := b.files[n]; ok {
		return f
	}
	f := &File{}
	b.files[n] = f
	if err != nil {
		f.Err = err
		return f
	}
	if d := b.bufs.Open(n); d == nil || !d.Modified() {
		b.counted++
		f.counted = true
		if b.counted > b.maxFiles {
			b.past = true
			f.Err = ErrTooMany{Max: b.maxFiles}
			return f
		}
	} else if b.uncounted != nil {
		b.uncounted[n] = true
	}
	b.read(n, f)
	if f.Doc != nil {
		b.used[n] = true
	}
	return f
}

// read acquires file n into f and reads its text.
func (b *Builder[T]) read(n string, f *File) {
	f.Doc, f.Err = b.bufs.Acquire(n)
	if f.Err != nil {
		return
	}
	b.held[n] = true
	f.readDoc()
}

// A patch (reviewcomp's: the segments of a few files made again, the
// rest of the last build's composite kept) places its files exactly as the
// build done last placed them, never touching a build in progress, and only
// while that is provably what a full build would place now: which files
// are live is the first maxFiles files counted in the document's order, so
// a file the last build did not place, a file whose unsaved edits came or
// went (a file with them is live and not counted), or one past the cap
// that now has unsaved edits, decides the set anew: the patch is refused
// and the review built whole (PatchCap, LiveSetSame).

// PatchCap reports whether a patch can place file p as the last build did
// (ok), and if so whether p is past the cap. fresh: the patch shows items
// the last build did not (a reload).
func (b *Builder[T]) PatchCap(p string, fresh bool) (past, ok bool) {
	n, err := b.Name(p)
	if err != nil {
		return false, true
	}
	counts := true
	if d := b.bufs.Open(n); d != nil && d.Modified() {
		counts = false
	}
	if f, in := b.done[n]; in {
		if f.counted != counts {
			// its unsaved edits came or went: the set stays only while no
			// file waits past the cap (and, counted now, a place stays free:
			// filling the last would put a file after it past the cap)
			return false, !b.donePast && (!counts || b.doneCounted+1 < b.maxFiles)
		}
		_, tooMany := f.Err.(ErrTooMany)
		return tooMany, true
	}
	if b.donePastSet[n] {
		return true, counts
	}
	// a file the last build did not place: with fresh (a reload's items,
	// not the last build's), live as a full build would place it while no
	// file waits past the cap and a place stays free after it
	if fresh && !counts {
		return false, true
	}
	return false, fresh && !b.donePast && b.doneCounted+b.saved()+1 < b.maxFiles
}

// saved is how many files the last build read with unsaved edits have
// none now: a full build counts them (PatchFile counts each it reads).
func (b *Builder[T]) saved() int {
	k := 0
	for n := range b.doneUncounted {
		if d := b.bufs.Open(n); d == nil || !d.Modified() {
			k++
		}
	}
	return k
}

// PatchFile is File for a patch, of a file PatchCap placed as not past
// the cap: read afresh, counted as the last build counted it. What it
// changes stays only once the patch is kept (PatchKeep, PatchUndo).
func (b *Builder[T]) PatchFile(p string) *File {
	n, err := b.Name(p)
	f := &File{}
	if err != nil {
		f.Err = err
		return f
	}
	old, in := b.done[n]
	// the hold PatchFile takes (read) stays: the next build's Done lets go
	// of a file it does not show. Released now, the host may let go of the
	// document just read, and the rebuild reads it again (a rebuild loop)
	wasCounted, wasUncounted := b.doneCounted, b.doneUncounted[n]
	b.undo = append(b.undo, func() {
		if in {
			b.done[n] = old
		} else {
			delete(b.done, n)
		}
		b.doneCounted = wasCounted
		if wasUncounted {
			b.doneUncounted[n] = true
		} else {
			delete(b.doneUncounted, n)
		}
	})
	if in {
		f.counted = old.counted
		if d := b.bufs.Open(n); !f.counted && b.doneUncounted[n] && (d == nil || !d.Modified()) {
			// saved since: counted now, as a full build counts it (PatchCap: there was room)
			b.doneCounted++
			f.counted = true
			delete(b.doneUncounted, n)
		}
	} else if d := b.bufs.Open(n); d == nil || !d.Modified() {
		b.doneCounted++ // new to the count (PatchCap: there was room)
		f.counted = true
	} else if b.doneUncounted != nil {
		b.doneUncounted[n] = true
	}
	b.read(n, f)
	if b.done == nil {
		b.done = map[string]*File{}
	}
	b.done[n] = f
	return f
}

// PatchUndo puts the cap state back as it was before the patch in
// progress read its files (PatchFile): the patch is refused. The files it
// acquired stay held until the next Done. PatchKeep
// keeps it: the patch is shown.
func (b *Builder[T]) PatchUndo() {
	for i := len(b.undo) - 1; i >= 0; i-- {
		b.undo[i]()
	}
	b.undo = nil
}

func (b *Builder[T]) PatchKeep() { b.undo = nil }

// Placed reports whether the last build placed file n against the cap
// (counted, live or past it).
func (b *Builder[T]) Placed(n string) bool {
	f, ok := b.done[n]
	return ok && f.counted || b.donePastSet[n]
}

// PastPlaced reports whether the last build placed file n past the cap.
func (b *Builder[T]) PastPlaced(n string) bool {
	if b.donePastSet[n] {
		return true
	}
	f, ok := b.done[n]
	if !ok {
		return false
	}
	_, tooMany := f.Err.(ErrTooMany)
	return tooMany
}

// LivePlaced reports whether the last build counted file n live.
func (b *Builder[T]) LivePlaced(n string) bool {
	f, ok := b.done[n]
	if !ok || !f.counted {
		return false
	}
	_, tooMany := f.Err.(ErrTooMany)
	return !tooMany
}

// Waiting reports whether the last build left a file past the cap.
func (b *Builder[T]) Waiting() bool { return b.donePast }

// LiveSetSame reports whether the files with unsaved edits now, modified
// (names; nil: every file the last build placed is asked, which reads as
// many files as it placed), leave the live set as the last build had it:
// none past the cap has them (it would be live), none it counted does
// while a file waits past the cap (its place would go to that one), and
// the files it placed with them that have none now (saved or undone),
// counted all together, leave a place free while no file waits.
func (b *Builder[T]) LiveSetSame(modified []string) bool {
	mod := map[string]bool{}
	if modified == nil {
		for n := range b.done {
			if d := b.bufs.Open(n); d != nil && d.Modified() {
				mod[n] = true
			}
		}
		for n := range b.donePastSet {
			if d := b.bufs.Open(n); d != nil && d.Modified() {
				mod[n] = true
			}
		}
	} else {
		for _, n := range modified {
			mod[n] = true
		}
	}
	for n := range mod {
		if b.donePastSet[n] {
			return false
		}
		if f, ok := b.done[n]; ok && f.counted && b.donePast {
			return false
		}
	}
	gone := 0 // files it placed with unsaved edits that have none now
	for n := range b.doneUncounted {
		if !mod[n] {
			gone++
		}
	}
	// a rebuild counts all of them: with a file waiting, or no place left
	// free after them (a file after it would go past), the set changes
	return gone == 0 || !b.donePast && b.doneCounted+gone < b.maxFiles
}

// Read is file p's File as the build in progress, or the last one and the
// patches since, read it; nil when it was not read. It reads, counts and
// acquires nothing.
func (b *Builder[T]) Read(p string) *File { return b.files[b.name(p)] }

// Open is the host's open document of file n, if any (Buffers.Open).
func (b *Builder[T]) Open(n string) *view.Document { return b.bufs.Open(n) }

// SetCurrent makes ix the index of the composite shown (a patch's): what
// Shows answers from between builds.
func (b *Builder[T]) SetCurrent(ix *Index[T]) {
	if ix != nil {
		b.cur = ix
	}
}

// Add is an excerpt a patch shows: item ID, named Key, shows Lv of the
// file named Name.
type Add[T Holder] struct {
	Name, Key string
	ID        view.ItemID
	Lv        T
}

// Holds reports whether ix has every excerpt of adds as it is (key, item
// and excerpt) and no other under the keys drop holds: a patch that would
// make the same index (its excerpts each one it showed).
func (ix *Index[T]) Holds(adds []Add[T], drop map[string]bool) bool {
	if ix == nil || len(adds) != len(drop) {
		return false
	}
	for _, a := range adds {
		la, ok := ix.byKey[a.Key]
		if !ok || !drop[a.Key] || la.id != a.ID || any(la.lv) != any(a.Lv) {
			return false
		}
	}
	return true
}

// Without is a copy of ix without the excerpts whose keys drop holds.
func (ix *Index[T]) Without(drop map[string]bool) *Index[T] {
	out := newIndex[T]()
	if ix == nil {
		return out
	}
	for n, las := range ix.lives {
		var keep []liveAt[T]
		for _, la := range las {
			if !drop[ix.keyOf(la)] {
				keep = append(keep, la)
			}
		}
		if len(keep) > 0 {
			out.lives[n] = keep
		}
	}
	for k, la := range ix.byKey {
		if !drop[k] {
			out.byKey[k] = la
		}
	}
	return out
}

func (ix *Index[T]) keyOf(la liveAt[T]) string { return la.key }

// Put adds to ix (a copy being made: Without) that item id, named key,
// shows lv of the file named name; Order puts a file's excerpts back in
// the order of their items.
func (ix *Index[T]) Put(name, key string, id view.ItemID, lv T) {
	la := liveAt[T]{id: id, lv: lv, key: key}
	ix.lives[name] = append(ix.lives[name], la)
	ix.byKey[key] = la
	ix.homes.bump()
}

// Order sorts the excerpts of file name by pos (their items' places).
func (ix *Index[T]) Order(name string, pos func(view.ItemID) int) {
	las := ix.lives[name]
	sort.SliceStable(las, func(i, j int) bool { return pos(las[i].id) < pos(las[j].id) })
	ix.homes.bump()
}

// Add records that item id, named key, shows live excerpt lv of file path.
// A file held for an earlier build stays held while an item shows it.
func (b *Builder[T]) Add(path, key string, id view.ItemID, lv T) {
	n := b.name(path)
	if b.held[n] {
		b.used[n] = true
	}
	la := liveAt[T]{id: id, lv: lv, key: key}
	ix := b.building()
	ix.lives[n] = append(ix.lives[n], la)
	ix.byKey[key] = la
	ix.homes.bump()
}

// ID, Focuses and Home answer for the build in progress, or the last one.
func (b *Builder[T]) ID(key string) (view.ItemID, bool) { return b.building().ID(key) }

func (b *Builder[T]) Focuses(key string, snap *buffer.Snapshot) ([]composite.Focus, bool) {
	return b.building().Focuses(key, snap)
}

func (b *Builder[T]) Home(path string, snap *buffer.Snapshot, first, last int) (view.ItemID, int, int, bool) {
	return b.building().Home(b.name(path), snap, first, last)
}
