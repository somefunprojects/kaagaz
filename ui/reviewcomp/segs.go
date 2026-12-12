package reviewcomp

import (
	"fmt"
	"maps"
	"slices"
	"sort"
	"strconv"

	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/ui/mbuf"
	"github.com/somefunprojects/kaagaz/view"
	"github.com/somefunprojects/kaagaz/view/composite"
	"github.com/somefunprojects/kaagaz/view/filestore"
)

// A composite is made of segments (R103 Stage 0 part 3: a mark rebuilds
// that file only). A segment is what one row of the document makes (its
// claim, a section's head, the lapsed marks: segRow), or one file's
// consecutive items in a lane, under the file's head (segFile), or the
// "changed" banner (segBanner). A full build (Begin, Step) makes a store
// of every item, cut into its segments; a patch (patch.go) makes a store of
// the segments of the files that changed and shows them in the place of
// the ones they replace, every other segment shared with the last
// snapshot. What a full build would show and what a patch shows are the
// same (zz_patch_equiv_test.go).
//
// State: a store and its segments are made by one build or patch and
// never changed after it is shown (a fold copies the segment: foldSeg);
// a snapshot lives as long as anything holds it. The lookups of the
// segments patched since the last full build are a persistent map laid
// over that build's (pmap): a full build starts them again.

// store is the items one build or patch made, in order, and what they are
// looked up by (indexes into its items).
type store struct {
	items  []view.Item
	state  []*itemState // per item: the review item it belongs to, or nil
	byID   map[view.ItemID]int
	heads  map[reviewdoc.ContentID]view.ItemID
	texts  map[reviewdoc.ContentID][]view.ItemID
	slotOf map[view.ItemID]string
	bySlot map[string]*itemState
	liveOf map[view.ItemID]*excerpt
	secAt  map[int]reviewdoc.Section // the section of each section head
	// foldAt: per item of a folded file's run, the index of the file head
	// that stands for it (foldedRow)
	foldAt map[reviewdoc.ContentID]int
	segs   []*seg // in order
}

func newStore() *store {
	return &store{heads: map[reviewdoc.ContentID]view.ItemID{}, texts: map[reviewdoc.ContentID][]view.ItemID{},
		slotOf: map[view.ItemID]string{}, bySlot: map[string]*itemState{}, liveOf: map[view.ItemID]*excerpt{},
		byID: map[view.ItemID]int{}}
}

type segKind uint8

const (
	segRow    segKind = iota // one row of the document that is not an item row
	segFile                  // one file's consecutive item rows in a lane
	segBanner                // the "changed since last viewed" banner
)

// seg is a run of a store's items, [lo, hi).
type seg struct {
	st     *store
	lo, hi int
	// r0, r1: the rows of the document it was made from that it shows
	r0, r1 int
	// key orders the segments of a snapshot (ascending) and names the run
	// to the list (view.Blocked): a segment shown again keeps it
	key  uint64
	kind segKind
	// sec: of a segFile's items, of a section head's row (secHead) or of
	// a placeholder's items (the counts of lapsed items are per section: a
	// section head shows them)
	sec     reviewdoc.Section
	secHead bool
	// title: a segFile's items' header title; names: the files (Buffers'
	// names) its items' live excerpts would show (a read landing)
	title string
	names []string
	// spelled: every spelling (an item's NewPath) its rows named, with the
	// name it had then (a reload's patch makes it again when a spelling
	// names another file now: a link retargeted, a file re-cased or
	// renamed to another normal form, with the same bytes: R102 names,
	// review round 2)
	spelled []spelling
	// run: a segFile's number among the runs of its title in its section
	// (builder.fileKey)
	run int
	// head: a segFile that begins with its file's head (the others go on
	// with a run of more than segItems items)
	head bool
	// headID: a segFile's run's head, in this segment or before it
	// (Snapshot.PinHead)
	headID view.ItemID
	// fileFold: a folded file's run (Options.FoldFiles): its file head
	// alone, made by the run's first item (itemState.fileOnly), its rows
	// every item row of the run however many (foldedRow), its contents
	// every item of them
	fileFold bool
	// counts: the files (names) its items placed against MaxFiles, in
	// order: live or past it (a reload's patch works out what a full build
	// would place: sameLive)
	counts []string
	// docs: the documents its items were bound to, as they had their
	// files then (a reload's patch makes it again when one has another
	// text of its file since: a full build binds anew)
	docs []docSeen
	// what the snapshot counts of it (index)
	heads, folded, lapsed, copies int
	reviewed                      []*itemState // reviewed items with a live excerpt
	live                          []reviewdoc.ContentID
	contents                      []reviewdoc.ContentID // its items, in order
}

func (g *seg) len() int { return g.hi - g.lo }

// segItems is how many item rows a segment holds at most: a file's run of
// more goes on in the next segment (no head of its own), so one mark makes
// again at most this many items however many the file has (a generated
// file of hundreds of declarations; Source.PatchBudget). More segments
// cost a patch a word each (the list of them).
const segItems = 4

// docSeen is a document as a segment's items were bound to it.
type docSeen struct {
	name string
	doc  *view.Document
	rev  buffer.Rev
	hash filestore.Hash
	ok   bool
}

// spelling is a path as an item spells it and the name it had (Buffers'
// name; failed: it had none).
type spelling struct {
	path, name string
	failed     bool
}

// namesSame reports whether every spelling g's rows named names the same
// file now (name: the builder's names, of the document a patch makes).
func (g *seg) namesSame(name func(string) (string, error)) bool {
	for _, sp := range g.spelled {
		if n, err := name(sp.path); n != sp.name || (err != nil) != sp.failed {
			return false
		}
	}
	return true
}

// docsSame reports whether every document g was bound to is still its
// file's (the host's open one, where it has one: a document the review
// holds stays the file's while held), its buffer as it was (a change of
// the file brought in edits it), and of the file text it had then where
// both hashes are known (a save). A hash known now and not then is no
// change.
func (g *seg) docsSame(open func(string) *view.Document) bool {
	for _, d := range g.docs {
		if o := open(d.name); o != nil && o != d.doc || d.doc.Buf.Snapshot().Rev() != d.rev {
			return false
		}
		if h, ok := d.doc.SeenHash(); ok && d.ok && h != d.hash {
			return false
		}
	}
	return true
}

// ent is a segment where a snapshot shows it: the index of its first item,
// and the rows of the snapshot's document it shows, [r0, r1).
type ent struct {
	sg     *seg
	start  int
	r0, r1 int
}

// Snapshot is one composite of one review document.
type Snapshot struct {
	// Doc is the document shown; nil before the first Update.
	Doc *reviewdoc.Doc

	ents entList
	n    int
	// base: the last full build's store; ids and cons: the segments patched
	// since, by their items' IDs and contents (nil: none)
	base *store
	ids  *pmap[uint64, *seg]
	cons *pmap[reviewdoc.ContentID, *seg]
	// lives: the live excerpts of each file, in the order of the items,
	// each with the item that shows it
	lives *mbuf.Index[*excerpt]
	// drift: which of lives are drifted now, kept by edit (driftSet);
	// shared by the snapshots that show the same lives (setLives)
	drift *driftSet
	// foldedChanged: Source.FoldedChanged, asked by the sections' rows
	foldedChanged func() []reviewdoc.ContentID
	// keepRemoved: Source.KeepRemoved, asked by BaseHome for deferred copies' cut rule
	keepRemoved func(path string, start, end int) bool
	// the counts and lists the frame's questions read (index): kept by
	// each patch from the segments it takes out and puts in
	reviewedLive map[reviewdoc.Section][]*itemState
	liveItems    []reviewdoc.ContentID
	folded       int
	nheads       int
	copies       int
	lapsed       map[reviewdoc.Section]int
	// kept: per hidden section, the files of its items shown (builder.keptBySec)
	kept map[reviewdoc.Section]int
	// files: the files folded to their head row it was built with
	// (Options.FoldFiles)
	files *fileSet
	// itemHeads: made at the first ask (ItemHeads)
	itemHeads   []view.ItemID
	itemHeadsOK bool
	// baseBy: excerpts indexed by basePath once on first BaseHome (R102)
	baseBy map[string][]baseHomeEnt
}

type baseHomeEnt struct {
	id view.ItemID
	lv *excerpt
}

// HasCopies reports whether s shows any item with read-only copy text.
func (s *Snapshot) HasCopies() bool { return s.copies > 0 }

func (s *Snapshot) Len() int { return s.n }

// entAt is the entry that holds item i.
func (s *Snapshot) entAt(i int) int {
	return s.ents.search(func(e ent) bool { return e.start+e.sg.len() > i })
}

// at is item i's store and index there.
func (s *Snapshot) at(i int) (*store, int) {
	e := s.ents.at(s.entAt(i))
	return e.sg.st, e.sg.lo + i - e.start
}

// entOf is the entry of segment g, or -1 when the snapshot does not show it.
func (s *Snapshot) entOf(g *seg) int {
	k := s.ents.search(func(e ent) bool { return e.sg.key >= g.key })
	if k < s.ents.len() && s.ents.at(k).sg == g {
		return k
	}
	return -1
}

// segOfStore is the segment of store st that holds its item j.
func segOfStore(st *store, j int) *seg {
	k := sort.Search(len(st.segs), func(k int) bool { return st.segs[k].hi > j })
	if k < len(st.segs) && st.segs[k].lo <= j {
		return st.segs[k]
	}
	return nil
}

// loc finds item id: its segment's entry and its index in the segment's
// store.
func (s *Snapshot) loc(id view.ItemID) (k, j int, ok bool) {
	var g *seg
	if sg, hit := s.ids.get(uint64(id)); hit {
		g = sg
	} else if s.base != nil {
		jj, in := s.base.byID[id]
		if !in {
			return 0, 0, false
		}
		g = segOfStore(s.base, jj)
	}
	if g == nil {
		return 0, 0, false
	}
	j, in := g.st.byID[id]
	if !in || j < g.lo || j >= g.hi {
		return 0, 0, false
	}
	if k = s.entOf(g); k < 0 {
		return 0, 0, false
	}
	return k, j, true
}

// PinHead is the index of the file head whose run item i is in: a file's
// head pins while its items are at the top of the view (view.Pinning). A
// section's row, the banner, a ghost placed before a file's head, and a
// ghost whose path differs from the run's title are in none (another file's
// head never pins over it; a ghost inside its own file keeps the file pin).
// One search of the segments and one of the head's: no item is walked
// (R102).
func (s *Snapshot) PinHead(i int) (int, bool) {
	if i < 0 || i >= s.n {
		return 0, false
	}
	g := s.ents.at(s.entAt(i)).sg
	if g.kind != segFile || g.headID == 0 || g.sec == reviewdoc.SectionBinary { // a binary file's rows: no text to read under a pin
		return 0, false
	}
	if g.fileFold { // a folded file's head never pins (front's ruling, piece 10): it is the file's one row
		return 0, false
	}
	if st, k := s.at(i); st.state[k] == nil && !ghostInFile(st, k, g.title) { // a ghost of another file never pins this run's head
		return 0, false
	}
	j, ok := s.Index(g.headID)
	if !ok || j > i {
		return 0, false
	}
	return j, true
}

// ghostInFile reports whether ghost row st.items[k] belongs to file run title
// (builder.ghost puts g.path as CellDim right after the mark cell on the
// ghost's card heading).
func ghostInFile(st *store, k int, title string) bool {
	ci, ok := st.byID[st.items[k].Card]
	if !ok {
		return false
	}
	hd := st.items[ci].Head
	return hd != nil && len(hd.Cells) >= 2 && hd.Cells[1].Role == view.CellDim && hd.Cells[1].Text == title
}

// PinCard is the index of the head of the review item whose rows item i
// is in: under its file's head, an item's heading pins too (view.Pinning).
// The item's card (view.Item.Card) and one search for it: no item walked.
func (s *Snapshot) PinCard(i int) (int, bool) {
	if i < 0 || i >= s.n {
		return 0, false
	}
	if s.ents.at(s.entAt(i)).sg.sec == reviewdoc.SectionBinary {
		return 0, false // as PinHead
	}
	st, j := s.at(i)
	c := st.items[j].Card
	if c == 0 {
		return 0, false
	}
	k, ok := s.Index(c)
	if !ok || k > i {
		return 0, false
	}
	if st, j := s.at(k); st.items[j].Head == nil || st.items[j].Head.Kind != view.HeadItem {
		return 0, false
	}
	return k, true
}

// HoldsCaret is true: a new snapshot is a rebuild of the review being
// read, and the caret's line holds over it (view.CaretHolding).
func (s *Snapshot) HoldsCaret() bool { return true }

// Index is the index of item id in the snapshot.
func (s *Snapshot) Index(id view.ItemID) (int, bool) {
	k, j, ok := s.loc(id)
	if !ok {
		return 0, false
	}
	e := s.ents.at(k)
	return e.start + j - e.sg.lo, true
}

// segOfContent is the segment that shows item c, or nil.
func (s *Snapshot) segOfContent(c reviewdoc.ContentID) *seg {
	var g *seg
	if sg, hit := s.cons.get(c); hit {
		g = sg
	} else if s.base != nil {
		id, ok := s.base.heads[c]
		if !ok {
			return nil
		}
		g = segOfStore(s.base, s.base.byID[id])
	}
	if g == nil || s.entOf(g) < 0 {
		return nil
	}
	if _, ok := g.st.heads[c]; !ok {
		return nil
	}
	return g
}

func (s *Snapshot) stateOf(c reviewdoc.ContentID) *itemState {
	g := s.segOfContent(c)
	if g == nil {
		return nil
	}
	j, ok := g.st.byID[g.st.heads[c]]
	if !ok || j < g.lo || j >= g.hi {
		return nil
	}
	return g.st.state[j]
}

// Head returns the header row of the item with content id c.
func (s *Snapshot) Head(c reviewdoc.ContentID) (view.ItemID, bool) {
	if g := s.segOfContent(c); g != nil {
		return g.st.heads[c], true
	}
	return 0, false
}

// Texts returns the text items of the item with content id c.
func (s *Snapshot) Texts(c reviewdoc.ContentID) []view.ItemID {
	if g := s.segOfContent(c); g != nil {
		return g.st.texts[c]
	}
	return nil
}

// ItemOf returns the review item that item id of the composite belongs to.
func (s *Snapshot) ItemOf(id view.ItemID) *reviewdoc.Item {
	if k, j, ok := s.loc(id); ok {
		if st := s.ents.at(k).sg.st.state[j]; st != nil && s.Doc != nil {
			it, _ := s.Doc.Item(st.it.Content)
			return it
		}
	}
	return nil
}

// PathOf returns the file that text item id is a live excerpt of, or "".
func (s *Snapshot) PathOf(id view.ItemID) string {
	if k, j, ok := s.loc(id); ok {
		if t := s.ents.at(k).sg.st.items[j].Text; t != nil {
			return t.Path
		}
	}
	return ""
}

func (s *Snapshot) copyPartSet(it *reviewdoc.Item) map[partRef]bool {
	bound := map[partRef]bool{}
	for _, tid := range s.Texts(it.Content) {
		if lv := s.liveOf(tid); lv != nil {
			for _, ref := range lv.parts {
				bound[ref] = true
			}
		}
	}
	in := map[partRef]bool{}
	for e := range it.Excerpts {
		for p := range it.Excerpts[e].Parts {
			ref := partRef{Excerpt: e, Part: p}
			if !bound[ref] && !binaryOnly(&it.Excerpts[e], &it.Excerpts[e].Parts[p]) {
				in[ref] = true
			}
		}
	}
	return in
}

// CopyStopRow finds the first 0-based row in read-only fallback copy item id
// matching 1-based inclusive [from, to] on the base or new side, plus the
// 1-based line spans shown there.
func (s *Snapshot) CopyStopRow(id view.ItemID, base bool, from, to int) (row int, spans [][2]int, ok bool) {
	if s.liveOf(id) != nil {
		return 0, nil, false
	}
	it := s.ItemOf(id)
	if it == nil {
		return 0, nil, false
	}
	in := s.copyPartSet(it)
	if len(in) == 0 {
		return 0, nil, false
	}
	row = -1
	var lastRef partRef
	n, oldIdx, newIdx := 0, 0, 0
	for _, l := range it.PaneLines() {
		ref := partRef{Excerpt: l.Excerpt, Part: l.Part}
		if !in[ref] || (l.Kind != reviewdoc.LineHunk && l.Kind != reviewdoc.LineOld && l.Kind != reviewdoc.LineNew && l.Kind != reviewdoc.LineDigest) {
			continue
		}
		pt, err := partOf(it, ref)
		if err != nil {
			continue
		}
		if ref != lastRef || l.Kind == reviewdoc.LineHunk {
			lastRef, oldIdx, newIdx = ref, 0, 0
		}
		if pt.Lines {
			switch l.Kind {
			case reviewdoc.LineOld:
				ln := pt.BaseLine + 1 + oldIdx
				oldIdx++
				if base && ln >= from && ln <= to {
					if row < 0 {
						row = n
					}
					spans = append(spans, [2]int{ln, ln})
				}
			case reviewdoc.LineNew:
				ln := pt.TargetLine + 1 + newIdx
				newIdx++
				if !base && ln >= from && ln <= to {
					if row < 0 {
						row = n
					}
					spans = append(spans, [2]int{ln, ln})
				}
			}
		}
		n++
	}
	return row, spans, row >= 0
}

// CopyTargetOff returns the byte offset in the saved target file corresponding
// to 0-based row of a read-only copy excerpt id, if one exists.
func (s *Snapshot) CopyTargetOff(id view.ItemID, row int) (int, bool) {
	if row < 0 {
		return 0, false
	}
	if lv := s.liveOf(id); lv != nil {
		if !lv.mutable() && lv.Doc != nil && lv.baseOf != nil && lv.baseOf.NewPath != "" {
			bs := lv.Doc.Buf.Snapshot()
			if row < bs.Text().LineCount() {
				off := bs.Text().LineStart(row)
				if bs.Format().BOM {
					off += len(bom)
				}
				return off, true
			}
		}
		return 0, false
	}
	it := s.ItemOf(id)
	if it == nil || it.NewPath == "" {
		return 0, false
	}
	in := s.copyPartSet(it)
	if len(in) == 0 {
		return 0, false
	}
	n := 0
	for _, l := range it.PaneLines() {
		ref := partRef{Excerpt: l.Excerpt, Part: l.Part}
		if !in[ref] || (l.Kind != reviewdoc.LineHunk && l.Kind != reviewdoc.LineOld && l.Kind != reviewdoc.LineNew && l.Kind != reviewdoc.LineDigest) {
			continue
		}
		pt, err := partOf(it, ref)
		if err != nil {
			continue
		}
		if n == row {
			if !pt.Lines {
				return 0, false
			}
			switch l.Kind {
			case reviewdoc.LineHunk, reviewdoc.LineOld:
				if pt.TargetOff >= 0 {
					return pt.TargetOff, true
				}
			case reviewdoc.LineNew:
				if l.TargetOff >= 0 {
					return l.TargetOff, true
				}
				if pt.TargetOff >= 0 {
					return pt.TargetOff + max(0, l.Off), true
				}
			}
			return 0, false
		}
		n++
	}
	return 0, false
}

// LiveForPart returns the live text item ID that owns part (excerpt, part) of
// item c, or 0 if that part is not shown live (e.g. shown only as a copy).
func (s *Snapshot) LiveForPart(c reviewdoc.ContentID, excerpt, part int) view.ItemID {
	for _, tid := range s.Texts(c) {
		if lv := s.liveOf(tid); lv != nil && lv.mutable() {
			for _, ref := range lv.parts {
				if ref.Excerpt == excerpt && ref.Part == part {
					return tid
				}
			}
		}
	}
	return 0
}

// liveOf is the live excerpt text item id shows, or nil.
func (s *Snapshot) liveOf(id view.ItemID) *excerpt {
	if k, _, ok := s.loc(id); ok {
		return s.ents.at(k).sg.st.liveOf[id]
	}
	return nil
}

// slotOf is the place of the item (or ghost) item id is a row of, "" for
// none.
func (s *Snapshot) slotOf(id view.ItemID) string {
	if k, _, ok := s.loc(id); ok {
		return s.ents.at(k).sg.st.slotOf[id]
	}
	return ""
}

// stateAt is the item state of row id (nil for a row of no item: a ghost's).
func (s *Snapshot) stateAt(id view.ItemID) *itemState {
	if k, j, ok := s.loc(id); ok {
		return s.ents.at(k).sg.st.state[j]
	}
	return nil
}

// ItemHeads is the head row of every review item, in the order shown (an
// item's mark control row), and of every folded file's run (its file
// head, which stands for its items: FoldedItems). Made at its first ask and kept with the
// snapshot: a key that steps between items asks; the frame's hints ask
// Heads (R102).
func (s *Snapshot) ItemHeads() []view.ItemID {
	if !s.itemHeadsOK {
		s.itemHeads = make([]view.ItemID, 0, s.nheads)
		for _, e := range s.ents.all() {
			g := e.sg
			for j := g.lo; j < g.hi; j++ {
				it, st := g.st.items[j], g.st.state[j]
				if st != nil && it.Head != nil && (it.Head.Kind == view.HeadItem && it.ID == st.card || st.fileOnly && it.Head.Kind == view.HeadFile) {
					s.itemHeads = append(s.itemHeads, it.ID)
				}
			}
		}
		s.itemHeadsOK = true
	}
	return s.itemHeads
}

// Heads is how many items have a head (len(ItemHeads()), without making
// the list).
func (s *Snapshot) Heads() int { return s.nheads }

// LaneHeads is the index of each section's head row, in order: the lanes
// of the lane strip are the review's sections (ruling R114).
func (s *Snapshot) LaneHeads() []int {
	var out []int
	for _, e := range s.ents.all() { // segRow segments are few: one a section and a few others
		if e.sg.secHead {
			out = append(out, e.start)
		}
	}
	return out
}

// LiveItems is the items with live excerpts (at most those of MaxFiles
// files): the only ones whose lines can drift under a fold.
func (s *Snapshot) LiveItems() []reviewdoc.ContentID { return s.liveItems }

// Folded is how many items' heads are folded.
func (s *Snapshot) Folded() int { return s.folded }

// Home returns the excerpt of file path in which something said about the
// lines first..last of snap belongs, and the lines it shows (mbuf.Index.Home).
func (s *Snapshot) Home(path string, snap *buffer.Snapshot, first, last int) (id view.ItemID, wFirst, wLast int, ok bool) {
	return s.lives.Home(path, snap, first, last)
}

// HomeFresh is Home without its per-snapshot memo (mbuf.Index.HomeFresh).
func (s *Snapshot) HomeFresh(path string, snap *buffer.Snapshot, first, last int) (id view.ItemID, wFirst, wLast int, ok bool) {
	return s.lives.HomeFresh(path, snap, first, last)
}

// Changed returns the ranges of file path, in snap (a snapshot of buf),
// that the review's excerpts show as changed: their focuses.
func (s *Snapshot) Changed(path string, buf *buffer.Buffer, snap *buffer.Snapshot) []composite.Focus {
	if s == nil {
		return nil
	}
	return s.lives.FocusesOf(path, buf, snap)
}

// Blocks, Block and BlockAt make the snapshot a view.Blocked: a segment
// shown again keeps its heights and ticks in the list.
func (s *Snapshot) Blocks() int { return s.ents.len() }

func (s *Snapshot) Block(k int) (key uint64, id any, start, n int) {
	e := s.ents.at(k)
	return e.sg.key, e.sg, e.start, e.sg.len()
}

func (s *Snapshot) BlockAt(i int) int { return s.entAt(i) }

// SameRows reports whether the rows of the review item that row id
// belongs to (or row id alone, of no item) are, in s, what they are in o:
// the same rows, each saying the same. A press aimed at what o painted
// acts on s only then (shown.go, R84/R93): another item changed, of
// another file or of the same one, refuses nothing.
func (s *Snapshot) SameRows(o *Snapshot, id view.ItemID) bool {
	if s == o {
		return true
	}
	if s == nil || o == nil {
		return false
	}
	k, j, ok := s.loc(id)
	ko, jo, ok2 := o.loc(id)
	if !ok || !ok2 {
		return false
	}
	g, h := s.ents.at(k).sg, o.ents.at(ko).sg
	if g == h {
		return true
	}
	st, sto := g.st.state[j], h.st.state[jo]
	if st == nil || sto == nil {
		return st == nil && sto == nil && sameRow(g.st.items[j], h.st.items[jo])
	}
	return sameItemRows(g, st, h, sto)
}

// SameItemRows is SameRows for every row of item c.
func (s *Snapshot) SameItemRows(o *Snapshot, c reviewdoc.ContentID) bool {
	if s == o {
		return true
	}
	if s == nil || o == nil {
		return false
	}
	g, h := s.segOfContent(c), o.segOfContent(c)
	if g == nil && h == nil { // in a folded file in both: its head the same row (piece 10)
		fg := s.foldedSeg(c)
		return fg != nil && fg == o.foldedSeg(c)
	}
	if g == nil || h == nil {
		return false
	}
	if g == h {
		return true
	}
	return sameItemRows(g, s.stateOf(c), h, o.stateOf(c))
}

// sameItemRows reports whether item st's rows in segment g say what item
// sto's say in h: the same content and the same rows.
func sameItemRows(g *seg, st *itemState, h *seg, sto *itemState) bool {
	if st == nil || sto == nil || st.it.Content != sto.it.Content || st.it.State != sto.it.State {
		return false
	}
	i, io := g.lo, h.lo
	for {
		for i < g.hi && g.st.state[i] != st {
			i++
		}
		for io < h.hi && h.st.state[io] != sto {
			io++
		}
		if i >= g.hi || io >= h.hi {
			return i >= g.hi && io >= h.hi
		}
		if !sameRow(g.st.items[i], h.st.items[io]) {
			return false
		}
		i, io = i+1, io+1
	}
}

// sameRow reports whether two rows say the same: identity, kind, fold, a
// header's words and controls, a text item's document and its place.
func sameRow(a, b view.Item) bool {
	if a.ID != b.ID || a.Kind != b.Kind || a.Folded != b.Folded || a.Card != b.Card || (a.Head == nil) != (b.Head == nil) || (a.Text == nil) != (b.Text == nil) {
		return false
	}
	if a.Head != nil {
		x, y := a.Head, b.Head
		if x.Kind != y.Kind || x.Folded != y.Folded || x.Reviewed != y.Reviewed || x.Done != y.Done || x.Total != y.Total || x.Lapsed != y.Lapsed || !slices.Equal(x.Cells, y.Cells) {
			return false
		}
	}
	if a.Text != nil {
		x, y := a.Text, b.Text
		if x.Doc != y.Doc || x.Path != y.Path || x.Locked != y.Locked {
			return false
		}
	}
	return true
}

// itemState's store indexes are of the store it was made in.
func (s *Snapshot) rowItem(st *itemState, j int) view.Item { return st.sto.items[j] }

// segName is a segment's key in words, for a test's failure.
func (g *seg) String() string {
	return fmt.Sprintf("seg %d [%d,%d) kind %d section %d %q", g.key, g.lo, g.hi, g.kind, g.sec, g.title)
}

var _ = strconv.Itoa
var _ = slices.Contains[[]int]

// ShownFiles is how many files of hidden section sec the composite shows
// all the same (Kept, Options.Unsaved): what its row says is shown.
func (s *Snapshot) ShownFiles(sec reviewdoc.Section) int { return s.kept[sec] }

// FoldsFiles reports whether the composite folds the files files to their
// head row, no more and no fewer (Options.FoldFiles).
func (s *Snapshot) FoldsFiles(files map[string]bool) bool { return s.files.equal(files) }

// FoldsFile reports whether the composite folds file title to its head
// row (Options.FoldFiles): of a hidden section too, whose rows it makes
// none, so FoldedHead has none for its items.
func (s *Snapshot) FoldsFile(title string) bool { return s != nil && s.files.has(title) }

// FilesFolded is how many files the composite folds to their head row.
func (s *Snapshot) FilesFolded() int {
	if s == nil || s.files == nil {
		return 0
	}
	return s.files.n
}

// fileSet is a snapshot's folded files: the set a whole build began with
// (base, never written after), and the few files FoldFile changed since
// (over, copied at each), so a fold of one file costs its change, not the
// set (R102: a thousand files folded). nil is none.
type fileSet struct {
	base, over map[string]bool
	n          int // the files folded
}

// fileSetOf is a set of m's files, owning m.
func fileSetOf(m map[string]bool) *fileSet {
	f := &fileSet{base: m}
	for _, v := range m {
		if v {
			f.n++
		}
	}
	return f
}

func (f *fileSet) has(t string) bool {
	if f == nil {
		return false
	}
	if v, ok := f.over[t]; ok {
		return v
	}
	return f.base[t]
}

// with is f with file t folded or not; the changes made one map again
// when they grow past a few.
func (f *fileSet) with(t string, fold bool) *fileSet {
	if f.has(t) == fold {
		return f
	}
	g := &fileSet{}
	if f != nil {
		g.base, g.n = f.base, f.n
		if len(f.over) < 32 {
			g.over = maps.Clone(f.over)
		} else {
			g.base = map[string]bool{}
			for k, v := range f.base {
				if v && f.has(k) {
					g.base[k] = true
				}
			}
			for k, v := range f.over {
				if v {
					g.base[k] = true
				}
			}
		}
	}
	if g.over == nil {
		g.over = map[string]bool{}
	}
	g.over[t] = fold
	if fold {
		g.n++
	} else {
		g.n--
	}
	return g
}

// equal reports whether m's folded files (true) are f's, no more.
func (f *fileSet) equal(m map[string]bool) bool {
	n := 0
	for t, v := range m {
		if v {
			if !f.has(t) {
				return false
			}
			n++
		}
	}
	if f == nil {
		return n == 0
	}
	return n == f.n
}

// foldedSeg is the segment of a folded file's run that holds item c
// (Options.FoldFiles), or nil.
func (s *Snapshot) foldedSeg(c reviewdoc.ContentID) *seg {
	sg, hit := s.cons.get(c)
	if !hit && s.base != nil {
		j, ok := s.base.foldAt[c]
		if !ok {
			return nil
		}
		sg = segOfStore(s.base, j)
	}
	if sg == nil || !sg.fileFold || s.entOf(sg) < 0 {
		return nil
	}
	return sg
}

// FoldedHead is the head of the folded file's run that holds item c: the
// row that stands for it while its file is folded (Options.FoldFiles).
func (s *Snapshot) FoldedHead(c reviewdoc.ContentID) (view.ItemID, bool) {
	if g := s.foldedSeg(c); g != nil && g.len() > 0 {
		return g.st.items[g.lo].ID, true
	}
	return 0, false
}

// FoldedItems is the items of the folded file's run whose head is id, in
// order, or nil when id is no such head.
func (s *Snapshot) FoldedItems(id view.ItemID) []reviewdoc.ContentID {
	if k, j, ok := s.loc(id); ok {
		if g := s.ents.at(k).sg; g.fileFold && j == g.lo {
			return g.contents
		}
	}
	return nil
}

// fileOnlyOf is the item state of item c when c made a folded file's
// head (itemState.fileOnly), or nil.
func (s *Snapshot) fileOnlyOf(c reviewdoc.ContentID) *itemState {
	if g := s.foldedSeg(c); g != nil && g.len() > 0 {
		if st := g.st.state[g.lo]; st != nil && st.fileOnly && st.it.Content == c {
			return st
		}
	}
	return nil
}

// headStateOf is the item state of item c that made a head: its own
// (stateOf), or its folded file's (fileOnlyOf).
func (s *Snapshot) headStateOf(c reviewdoc.ContentID) *itemState {
	if st := s.stateOf(c); st != nil {
		return st
	}
	return s.fileOnlyOf(c)
}
