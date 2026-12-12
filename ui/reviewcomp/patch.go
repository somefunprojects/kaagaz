package reviewcomp

import (
	"maps"
	"slices"

	"github.com/somefunprojects/kaagaz/internal/work"
	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/ui/mbuf"
	"github.com/somefunprojects/kaagaz/view"
	"github.com/somefunprojects/kaagaz/view/composite"
)

// A patch (R103 Stage 0 part 3) shows a new document by making again only
// the segments (segs.go) of the rows that changed, with the same builder a
// full build runs, in the snapshot's place of the segments they replace.
// The UI goroutine's work is the patched rows' (and a copy of the list of
// segments: words, no item read). It is the same as what a full build of
// the document would show, or the patch is refused (Patch returns false)
// and the caller builds whole:
//
//   - a ghost stands (leaveGhost: rows kept where the reader was): their
//     places are the whole document's;
//   - a file the last build did not count against MaxFiles would be
//     counted now while files are past the cap (mbuf.PatchCap): a full
//     build counts in the document's order;
//   - a patch while a build is under way that would make or replace a live
//     excerpt (the build's commit owns them);
//   - keys run out between two segments (never in practice: 2^32 apart).

// Change is what a new document changed of the one the composite shows.
type Change struct {
	// Rows: the document is the shown one's with these rows changed, and
	// from Tail on (-1: none) rows at the end (reviewdoc.Doc.Since)
	Rows []int
	Tail int
	// Names: files (Buffers' names) read since, whose segments are made
	// again (a read landing)
	Names []string
}

// segRepl replaces entries [k0, k1) of a snapshot with segs, showing the
// rows rows[i] of the new document (nil: each seg's own r0, r1).
type segRepl struct {
	k0, k1 int
	segs   []*seg
}

// addSeg puts the next segment of a full build's store in its snapshot
// (the build's index pass, as it ends each: a tick each, R102).
func (s *Snapshot) addSeg(g *seg) {
	g.key = uint64(s.ents.len()+1) << 32
	s.ents.push(ent{sg: g, start: g.lo, r0: g.r0, r1: g.r1})
	s.count(g, 1)
	for _, st := range g.reviewed {
		if s.reviewedLive == nil {
			s.reviewedLive = map[reviewdoc.Section][]*itemState{}
		}
		s.reviewedLive[st.it.Section()] = append(s.reviewedLive[st.it.Section()], st)
	}
	s.liveItems = append(s.liveItems, g.live...)
}

// count adds segment g's counts to the snapshot's (sign 1) or takes them
// out (-1).
func (s *Snapshot) count(g *seg, sign int) {
	s.folded += sign * g.folded
	s.nheads += sign * g.heads
	s.copies += sign * g.copies
}

// splice is s with the replacements repl (in order, apart) made, showing
// doc: the overlay maps get the new segments' items, the counts follow.
// The entries no replacement falls in keep their rows; the chunks of them
// are shared (entList). nil when no keys are left between two kept
// segments.
func (s *Snapshot) splice(doc *reviewdoc.Doc, repl []segRepl) *Snapshot {
	ns := &Snapshot{Doc: doc, base: s.base, ids: s.ids, cons: s.cons, lives: s.lives, drift: s.drift,
		folded: s.folded, nheads: s.nheads, copies: s.copies, lapsed: s.lapsed, kept: s.kept, files: s.files,
		foldedChanged: s.foldedChanged, keepRemoved: s.keepRemoved}
	gone := map[*itemState]bool{}
	goneC := map[reviewdoc.ContentID]bool{}
	var added, goneSegs []*seg
	n := s.n
	lo, k := uint64(0), 0 // the key of the entry before the next replacement's, and its index
	for _, r := range repl {
		if r.k0 > k {
			lo = s.ents.at(r.k0 - 1).sg.key
		}
		hi := ^uint64(0)
		if r.k1 < s.ents.len() {
			hi = s.ents.at(r.k1).sg.key
		}
		for j := r.k0; j < r.k1; j++ {
			g := s.ents.at(j).sg
			goneSegs = append(goneSegs, g)
			ns.count(g, -1)
			n -= g.len()
			for _, st := range g.reviewed {
				gone[st] = true
			}
			for _, c := range g.live {
				goneC[c] = true
			}
		}
		// keys: a segment in the place of exactly one keeps its key
		one := len(r.segs) == 1 && r.k1 == r.k0+1
		step := (hi - lo) / uint64(len(r.segs)+1)
		if !one && len(r.segs) > 0 && step == 0 {
			return nil
		}
		for i, g := range r.segs {
			switch {
			case one:
				g.key = s.ents.at(r.k0).sg.key
			default:
				g.key = lo + step*uint64(i+1)
			}
			ns.count(g, 1)
			n += g.len()
			added = append(added, g)
		}
		if len(r.segs) > 0 {
			lo = r.segs[len(r.segs)-1].key
		}
		k = max(k, r.k1)
	}
	ns.ents = s.ents.spliced(repl)
	ns.n = n
	work.Add(work.Items, ns.ents.nchunks()/64) // the list of chunks: words, 64 a tick
	// the overlay lookups of the segments put in
	var ids []uint64
	var idSegs []*seg
	var cons []reviewdoc.ContentID
	var conSegs []*seg
	for _, g := range added {
		for j := g.lo; j < g.hi; j++ {
			ids, idSegs = append(ids, uint64(g.st.items[j].ID)), append(idSegs, g)
		}
		for _, c := range g.contents {
			cons, conSegs = append(cons, c), append(conSegs, g)
		}
		work.Add(work.Items, g.len())
	}
	if ns.ids == nil {
		ns.ids = newPmap[uint64, *seg](hashID)
	}
	if ns.cons == nil {
		ns.cons = newPmap[reviewdoc.ContentID, *seg](func(c reviewdoc.ContentID) uint64 { return hashContent(c) })
	}
	ns.ids, ns.cons = dropSegs(ns.ids, ns.cons, goneSegs)
	ns.ids, ns.cons = ns.ids.setAll(ids, idSegs), ns.cons.setAll(cons, conSegs)
	// the lists the frame reads: of the live items only (at most MaxFiles
	// files')
	if len(gone) > 0 || slices.ContainsFunc(added, func(g *seg) bool { return len(g.reviewed) > 0 }) {
		ns.reviewedLive = map[reviewdoc.Section][]*itemState{}
		for ln, list := range s.reviewedLive {
			for _, st := range list {
				if !gone[st] {
					ns.reviewedLive[ln] = append(ns.reviewedLive[ln], st)
				}
			}
		}
		for _, g := range added {
			for _, st := range g.reviewed {
				ns.reviewedLive[st.it.Section()] = append(ns.reviewedLive[st.it.Section()], st)
			}
		}
	} else {
		ns.reviewedLive = s.reviewedLive
	}
	ns.liveItems = s.liveItems
	if len(goneC) > 0 || slices.ContainsFunc(added, func(g *seg) bool { return len(g.live) > 0 }) {
		ns.liveItems = nil
		for _, c := range s.liveItems {
			if !goneC[c] {
				ns.liveItems = append(ns.liveItems, c)
			}
		}
		for _, g := range added {
			ns.liveItems = append(ns.liveItems, g.live...)
		}
	}
	return ns
}

// foldSeg is segment g copied into a store of its own with o's fold state
// applied to its items, and its file head's box (tick): the one place a
// shown segment changes (Refold).
func foldSeg(g *seg, o Options, tick func(string) view.MarkState) *seg {
	src := g.st
	n := g.len()
	st := newStore()
	st.items = slices.Clone(src.items[g.lo:g.hi])
	st.state = make([]*itemState, n)
	states := map[*itemState]*itemState{}
	for j := range st.items {
		it := &st.items[j]
		if it.Head != nil {
			h := *it.Head
			h.Cells = slices.Clone(h.Cells)
			it.Head = &h
		}
		os := src.state[g.lo+j]
		if os != nil && states[os] == nil {
			states[os] = copyState(os, st, g.lo)
		}
		if os != nil {
			st.state[j] = states[os]
		}
		id := it.ID
		st.byID[id] = j
		if sl, ok := src.slotOf[id]; ok {
			st.slotOf[id] = sl
		}
		if lv := src.liveOf[id]; lv != nil {
			st.liveOf[id] = lv
		}
		if ln, ok := src.secAt[g.lo+j]; ok {
			if st.secAt == nil {
				st.secAt = map[int]reviewdoc.Section{}
			}
			st.secAt[j] = ln
		}
	}
	ng := *g
	ng.st, ng.lo, ng.hi = st, 0, n
	ng.reviewed = nil
	for _, os := range g.reviewed {
		ng.reviewed = append(ng.reviewed, states[os])
	}
	ng.folded = 0
	for j := range st.items {
		ns := st.state[j]
		if ns == nil {
			continue
		}
		only := ns.fileOnly && j == ns.fileHeadAt // a folded file's head (foldedRow)
		if st.items[j].ID != ns.card && !only {
			continue
		}
		c := ns.it.Content
		st.bySlot[ns.slot] = ns
		if h, ok := src.heads[c]; ok {
			st.heads[c], st.texts[c] = h, src.texts[c]
		}
		f, note := o.Fold[c], o.FoldNotes[c]
		if !only && (f != ns.folded || f && ns.foldCells > 0 && note != foldNoteOf(st, ns)) {
			st.setFold(ns, f, o.FoldSig[c], note)
		}
		if ns.fileHeadAt >= 0 { // its file head's chevron: every item of the file folded; its box
			h := st.items[ns.fileHeadAt].Head
			h.Folded = ns.fileOnly // what the segment shows, not the wish (refold)
			if m := fileMarkAt(h); m != nil {
				m.Mark = tick(ns.it.Header.Title)
			}
		}
		if st.items[j].Head != nil && st.items[j].Head.Folded && !only {
			ng.folded++
		}
	}
	if g.fileFold {
		ng.folded = g.folded // its head's (indexAt): it stands for the file's items, folded
	}
	st.segs = []*seg{&ng}
	work.Add(work.Items, n)
	return &ng
}

// copyState is item state os, of a store from whose index lo on its
// items were copied into st.
func copyState(os *itemState, st *store, lo int) *itemState {
	ns := *os
	ns.sto = st
	ns.headAt -= lo
	if ns.endAt != 0 {
		ns.endAt -= lo
	}
	if ns.folded {
		ns.under -= lo
		ns.underEnd -= lo
	}
	if ns.fileHeadAt >= 0 {
		ns.fileHeadAt -= lo
	}
	return &ns
}

// Patch shows doc, a document that changed what the shown composite was
// built from as ch says, by making again only the segments of what
// changed (see above). It reports false, changing nothing, when it
// cannot: then the caller builds whole (Begin). o must be what the shown
// composite was built with but for the fold state. UI goroutine.
func (s *Source) Patch(doc *reviewdoc.Doc, o Options, ch Change) bool {
	s.namesFor(doc)
	if s.bd != nil {
		defer s.namesFor(s.bd.b.doc) // the build under way names by its own document again
	}
	s.mu.Lock()
	cur := s.cur
	s.mu.Unlock()
	s.refusal = ""
	if cur.Doc == nil || doc == nil || len(s.ghosts) > 0 {
		s.refusal = "nothing shown, or a ghost"
		return false
	}
	if o.Context <= 0 {
		o.Context = composite.DefaultContext
	}
	if o.MaxFiles <= 0 {
		o.MaxFiles = 64
	}
	if !s.liveSame() {
		s.refusal = "unsaved edits change which files are live"
		return false
	}
	if !cur.FoldsFiles(o.FoldFiles) {
		s.refusal = "the composite folds other files" // FoldFile, or a build, folds them
		return false
	}
	if s.bd != nil && s.restarts >= maxRestarts {
		s.refusal = "a build under way: shown when it ends" // it is not dropped again (Step)
		return false
	}
	// the entries to make again: of the rows changed, of the files read
	redo := map[int]bool{}
	hd := hiderOf(o)
	for _, r := range ch.Rows {
		if r >= ch.Tail && ch.Tail >= 0 {
			continue
		}
		k := cur.entOfRow(r)
		if k < 0 && r < len(doc.Rows) && hd.row(doc.Rows[r]) {
			continue // a hidden row, in no segment (hiddenRow): a mark on it changes no row shown
		}
		if k < 0 {
			s.refusal = "a row the composite does not show"
			return false
		}
		redo[k] = true
	}
	if len(ch.Names) > 0 {
		names := map[string]bool{}
		for _, n := range ch.Names {
			names[n] = true
		}
		work.Add(work.Items, cur.ents.len()/64)
		for k, e := range cur.ents.all() {
			for _, n := range e.sg.names {
				if names[n] {
					redo[k] = true
				}
			}
		}
	}
	tail := cur.ents.len()
	if ch.Tail >= 0 {
		for tail > 0 && cur.ents.at(tail-1).r0 >= ch.Tail && cur.ents.at(tail-1).sg.kind != segBanner {
			tail--
		}
	}
	if len(redo) == 0 && tail == cur.ents.len() {
		s.mu.Lock()
		ns := *cur
		ns.Doc = doc
		s.cur = &ns
		s.mu.Unlock()
		return true
	}
	b := s.patcher(doc, o)
	defer b.end()
	var repl []segRepl
	ks := slices.Sorted(maps.Keys(redo))
	for _, k := range ks {
		if k >= tail {
			continue
		}
		e := cur.ents.at(k)
		if e.sg.secHead || e.sg.kind == segBanner {
			continue // after the files: their counts (below)
		}
		gs, ok := b.rows(cur, k, e.r0, e.r1)
		if !ok {
			b.refuse("a file's place against the cap is new")
			return false
		}
		repl = append(repl, segRepl{k0: k, k1: k + 1, segs: gs})
	}
	// the rows at the end
	if tail < cur.ents.len() || ch.Tail >= 0 && ch.Tail < len(doc.Rows) {
		var gs []*seg
		if ch.Tail >= 0 && ch.Tail < len(doc.Rows) {
			var ok bool
			if gs, ok = b.rows(cur, tail, ch.Tail, len(doc.Rows)); !ok {
				b.refuse("a file's place against the cap is new")
				return false
			}
		}
		repl = append(repl, segRepl{k0: tail, k1: cur.ents.len(), segs: gs})
	}
	lapsed := lapsedOf(cur, repl)
	// the sections' heads whose row or count of lapsed items changed
	b.lapsedBySec = lapsed
	var heads []segRepl
	for k, e := range cur.ents.all() {
		if k >= tail {
			break
		}
		if !e.sg.secHead {
			continue
		}
		if !redo[k] && lapsed[e.sg.sec] == cur.lapsed[e.sg.sec] {
			continue
		}
		gs, ok := b.rows(cur, k, e.r0, e.r1)
		if !ok {
			b.refuse("a file's place against the cap is new")
			return false
		}
		heads = append(heads, segRepl{k0: k, k1: k + 1, segs: gs})
	}
	repl = append(repl, heads...)
	slices.SortFunc(repl, func(a, c segRepl) int { return a.k0 - c.k0 })
	if s.bd != nil && len(b.live) > 0 {
		b.refuse("a build under way owns the excerpts") // its commit does (see above)
		return false
	}
	b.out.index()
	ns := cur.splice(doc, repl)
	if ns == nil {
		b.refuse("no keys left between two segments")
		return false
	}
	ns.lapsed = lapsed
	s.finishPatch(b, cur, ns, repl)
	var segs []*seg
	for _, r := range repl {
		segs = append(segs, r.segs...)
	}
	s.refoldHeads(o, segs) // a mark in one segment ticks its file's box in another
	return true
}

// FoldFile shows the file titled title folded to its head row, or open,
// as o.FoldFiles says now (piece 10): the segments of its runs are made
// again over the runs' rows, the rest of the composite as it is. Its work
// is the file's rows and a word per segment: a fold makes one row a run;
// an open makes the file's items, as a build would (Source.PatchBudget
// bounds it). It reports false, changing nothing, when it cannot (a build
// under way, a ghost, files waiting past the cap, the budget): then the
// caller builds whole. UI goroutine.
func (s *Source) FoldFile(o Options, title string) bool {
	s.mu.Lock()
	cur := s.cur
	s.mu.Unlock()
	s.refusal = ""
	doc := cur.Doc
	if doc == nil || s.bd != nil || len(s.ghosts) > 0 {
		s.refusal = "nothing shown, a build under way, or a ghost"
		return false
	}
	s.namesFor(doc)
	if o.Context <= 0 {
		o.Context = composite.DefaultContext
	}
	if o.MaxFiles <= 0 {
		o.MaxFiles = 64
	}
	if !s.liveSame() {
		s.refusal = "unsaved edits change which files are live"
		return false
	}
	if s.mb.Waiting() {
		// a full build places files against the cap in order: a fold
		// would free a place another file takes
		s.refusal = "files wait past the cap"
		return false
	}
	// the other files as the composite folds them, this one as o says
	files := cur.files.with(title, o.FoldFiles[title])
	if !files.equal(o.FoldFiles) {
		s.refusal = "the composite folds other files"
		return false
	}
	// its runs: the entries of its segments, consecutive (a section's
	// head, another file's row between two runs ends one)
	var runs [][2]int
	for k, e := range cur.ents.all() {
		if e.sg.kind != segFile || e.sg.title != title {
			continue
		}
		if n := len(runs); n > 0 && runs[n-1][1] == k {
			runs[n-1][1] = k + 1
			continue
		}
		runs = append(runs, [2]int{k, k + 1})
	}
	if len(runs) == 0 {
		s.refusal = "the file is not shown"
		return false
	}
	if !o.FoldFiles[title] && s.PatchBudget > 0 {
		// an open makes a row of each of the file's rows at least (rowCost):
		// more than the budget is refused before any of it is made, not
		// made and thrown away (R102: an open of 2,500 items read its file
		// and bound its added lines for a patch refused after)
		rows := 0
		for _, rn := range runs {
			rows += cur.ents.at(rn[1]-1).r1 - cur.ents.at(rn[0]).r0
		}
		if rows*tickRow > s.PatchBudget {
			s.ticks = 0
			s.refusal = "more work than a frame's slice"
			return false
		}
	}
	work.Add(work.Items, cur.ents.len()/64)
	b := s.patcher(doc, o)
	defer b.end()
	b.reload = true // an open file was not placed by the last build: as a full build would place it (PatchCap)
	var repl []segRepl
	for _, rn := range runs {
		gs, ok := b.rows(cur, rn[0], cur.ents.at(rn[0]).r0, cur.ents.at(rn[1]-1).r1)
		if !ok {
			b.refuse("a file's place against the cap is new")
			return false
		}
		repl = append(repl, segRepl{k0: rn[0], k1: rn[1], segs: gs})
	}
	b.lapsedBySec = cur.lapsed // a fold changes no count: the folded run's items are its head's segment's
	b.out.index()
	ns := cur.splice(doc, repl)
	if ns == nil {
		b.refuse("no keys left between two segments")
		return false
	}
	ns.lapsed = lapsedOf(cur, repl)
	ns.files = files
	s.finishPatch(b, cur, ns, repl)
	var segs []*seg
	for _, r := range repl {
		segs = append(segs, r.segs...)
	}
	s.refoldHeads(o, segs)
	return true
}

// Refusal is why the last patch was refused ("" if it was not).
func (s *Source) Refusal() string { return s.refusal }

// liveSame asks whether the files with unsaved edits now leave the live
// files as the last build placed them (Modified).
func (s *Source) liveSame() bool {
	var mod []string
	if s.Modified != nil {
		mod = s.Modified()
		if mod == nil {
			mod = []string{}
		}
	}
	return s.mb.LiveSetSame(mod)
}

// lapsedOf is, per section, the items with lapsed marks of cur's segments
// with the replacements repl made: summed from the segments' counts each
// time, never adjusted (a word a segment).
func lapsedOf(cur *Snapshot, repl []segRepl) map[reviewdoc.Section]int {
	out := map[reviewdoc.Section]int{}
	k := 0
	for _, r := range repl {
		for ; k < r.k0; k++ {
			if g := cur.ents.at(k).sg; g.lapsed != 0 {
				out[g.sec] += g.lapsed
			}
		}
		k = max(k, r.k1)
		for _, g := range r.segs {
			if g.lapsed != 0 {
				out[g.sec] += g.lapsed
			}
		}
	}
	for ; k < cur.ents.len(); k++ {
		if g := cur.ents.at(k).sg; g.lapsed != 0 {
			out[g.sec] += g.lapsed
		}
	}
	return out
}

// entOfRow is the entry that shows row r of the snapshot's document, or -1.
func (s *Snapshot) entOfRow(r int) int {
	k := s.ents.search(func(e ent) bool { return e.r1 > r })
	if k == s.ents.len() || s.ents.at(k).r0 > r {
		return -1
	}
	return k
}

// patcher is a builder for a patch of the shown composite to doc.
func (s *Source) patcher(doc *reviewdoc.Doc, o Options) *builder {
	return &builder{s: s, o: o, doc: doc, used: map[string]bool{}, out: newStore(), fileRun: map[string]int{}, keptBySec: s.Current().kept,
		live: map[string]*excerpt{}, ghosts: nil, changed: s.changed, slots: s.slots, patch: true}
}

// rows makes the segments of doc's rows [r0, r1) into b.out, for the place
// of entry k of cur: the builder as a full build has it there (the last
// item's title, the file runs of the section before). ok is false when the
// patch cannot be made (PatchCap).
func (b *builder) rows(cur *Snapshot, k, r0, r1 int) (gs []*seg, ok bool) {
	b.lastTitle = ""
	b.fileRun = map[string]int{}
	for r := r0 - 1; r >= 0; r-- { // the item row just before, if no section's head is between
		if ir, isItem := b.doc.Rows[r].(*reviewdoc.ItemRow); isItem {
			if !hiderOf(b.o).item(ir.Item) { // after a hidden one, none (hiddenRow)
				b.lastTitle = ir.Item.Header.Title
			}
			break
		}
		if _, head := b.doc.Rows[r].(*reviewdoc.SectionHeader); head {
			break
		}
	}
	// the runs of the section before this one, of the files these rows
	// make (fileKey): a count of theirs alone (R102: a thousand files
	// folded before a fold of one more)
	mine := map[string]bool{}
	for r := r0; r < r1; r++ {
		if ir, isItem := b.doc.Rows[r].(*reviewdoc.ItemRow); isItem {
			mine[ir.Item.Header.Title] = true
		}
	}
	for j := k - 1; j >= 0; j-- {
		g := cur.ents.at(j).sg
		if g.secHead {
			break
		}
		if g.kind == segFile && g.head && mine[g.title] {
			b.fileRun[g.title]++
		}
	}
	from := len(b.out.segs)
	b.seg = nil
	for r := r0; r < r1; r++ {
		if b.overBudget() { // a row is never cut: one may go over, as a build's step does
			return nil, false
		}
		b.ticks += b.rowCost(b.doc.Rows[r])
		work.Add(work.Rows, 1)
		b.row(r, b.doc.Rows[r])
		if b.refused {
			return nil, false
		}
	}
	b.close()
	return b.out.segs[from:], true
}

// overBudget reports whether the patch has done its budget's work
// (Source.PatchBudget) already: another row would refuse it. The rows a
// patch makes are those a build's steps make, one each and never cut: one
// row of more than the budget is made, as a build's step makes it.
func (b *builder) overBudget() bool {
	if bud := b.s.PatchBudget; bud > 0 && b.ticks >= bud {
		b.s.refusal = "more work than a frame's slice"
		return true
	}
	return false
}

// refuse abandons the patch, saying why (unless a deeper refusal said).
func (b *builder) refuse(why string) {
	if b.s.refusal == "" {
		b.s.refusal = why
	}
	b.abandon()
}

// end ends patch b: shown (finishPatch) it keeps what it read, else it is
// abandoned, on a refusal or a panic (R100 recovers it) alike. Each patch
// entry defers it.
func (b *builder) end() {
	if !b.kept {
		b.abandon()
	}
}

// abandon lets go of what a patch that is not shown made, and puts the
// files' places against the cap back as they were (mbuf.PatchUndo).
func (b *builder) abandon() {
	b.s.mb.PatchUndo()
	for k, x := range b.live {
		if x != nil && b.s.live[k] != x && x.X != nil {
			x.X.Release()
		}
	}
	for d, t := range b.tints {
		if b.s.tints[d] != t {
			if b.s.tints[d] != nil {
				t.stop()
			} else {
				t.release(d)
			}
		}
	}
	b.live, b.tints, b.tintsByFile = nil, nil, nil
}

// finishPatch shows ns, the patch b made of cur: its excerpts become the
// source's, the ones of the segments it replaced that it did not keep are
// let go, and the index of live excerpts follows.
func (s *Source) finishPatch(b *builder, cur, ns *Snapshot, repl []segRepl) {
	s.mb.PatchKeep()
	b.kept = true
	work.Add(work.Build, b.ticks)
	s.ticks = b.ticks
	drop := map[string]bool{}
	dropLive := map[string]bool{}
	touched := map[string]bool{}
	for _, r := range repl {
		for k := r.k0; k < r.k1; k++ {
			g := cur.ents.at(k).sg
			for j := g.lo; j < g.hi; j++ {
				id := g.st.items[j].ID
				if lv := g.st.liveOf[id]; lv != nil {
					drop[lv.key] = true
					if lv.mutable() {
						dropLive[lv.key] = true
					}
				}
			}
			for _, n := range g.names {
				touched[n] = true
			}
		}
		for _, g := range r.segs {
			for _, n := range g.names {
				touched[n] = true
			}
		}
	}
	ix := cur.lives
	if !cur.lives.Holds(b.adds, dropLive) { // a mark shows the excerpts it showed: the same index (a key of the scrollbar's ticks)
		ix = cur.lives.Without(dropLive)
		for _, a := range b.adds {
			ix.Put(a.Name, a.Key, a.ID, a.Lv)
			touched[a.Name] = true
		}
		for n := range touched {
			ix.Order(n, func(id view.ItemID) int { i, _ := ns.Index(id); return i })
		}
	}
	ns.setLives(ix, cur)
	if s.bd != nil && cur.Doc != ns.Doc {
		s.bd.stale = true // shown newer than the build under way: dropped at its end (Step)
	}
	s.mu.Lock()
	s.cur = ns
	var cand map[*view.Document]bool
	noteCand := func(d *view.Document) {
		if d == nil {
			return
		}
		if cand == nil {
			cand = map[*view.Document]bool{}
		}
		cand[d] = true
	}
	if len(b.tints) > 0 { // the files it bound: their tints from the new document
		for d, t := range b.tints {
			if old := s.tints[d]; old != t {
				old.stop()
			}
			putTint(&s.tints, &s.tintsByFile, d, t)
		}
	}
	for k, x := range b.live { // as a build's commit: an excerpt made, or one taken out (nil)
		if old := s.live[k]; old != nil && old.Doc != nil && (x == nil || x.Doc != old.Doc) {
			noteCand(old.Doc)
		}
		if x == nil {
			delete(s.live, k)
		} else {
			s.live[k] = x
		}
	}
	building := s.bd != nil
	if !building { // excerpts made again over (bind): the last snapshot showed them
		for _, x := range b.replaced {
			noteCand(x.Doc)
			if x.X != nil {
				x.X.Release()
			}
		}
	}
	for k := range drop {
		if x := s.live[k]; x != nil && !b.used[k] && !building {
			noteCand(x.Doc)
			if x.X != nil {
				x.X.Release()
			}
			delete(s.live, k)
		}
	}
	if !building && len(s.tints) > 0 { // only the files an excerpt shows: no document a reload let go is held (deferred to commit/drop while a build is under way)
		for n := range touched {
			for _, fk := range [2]fileKey{{path: n}, {path: n, deleted: true}} {
				for _, d := range s.tintsByFile[fk] {
					noteCand(d)
				}
			}
		}
		if len(cand) > 0 {
			for _, x := range s.live {
				if x.Doc != nil {
					delete(cand, x.Doc)
					if len(cand) == 0 {
						break
					}
				}
			}
			var inReview map[string]bool // the files the composite has items of: made at the first ask
			for d := range cand {
				t, ok := s.tints[d]
				if !ok {
					continue
				}
				if t != nil && !t.owned && (t.unknown || t.said) {
					// one whose items say "loading…" is kept while the review
					// has the file: it makes them again when it lands
					if inReview == nil {
						inReview = map[string]bool{}
						for _, e := range ns.ents.all() {
							for _, n := range e.sg.counts {
								inReview[n] = true
							}
							for _, n := range e.sg.names {
								inReview[n] = true
							}
						}
					}
					if inReview[t.file.path] {
						continue
					}
				}
				delTint(s.tints, s.tintsByFile, d)
				t.release(d)
			}
		}
	}
	s.mu.Unlock()
	for _, fn := range b.later {
		fn()
	}
	s.applyReaderCtx(b.adds, b.live, false)
	s.mb.SetCurrent(ix)
}

// LivesKey names the live excerpts the snapshot shows: it changes only
// when they do (a key of the review list's scrollbar ticks, which a patch
// of other rows leaves as they were).
func (s *Snapshot) LivesKey() any { return s.lives }

// liveAdd is an excerpt a patch shows: put in the index at the end.
type liveAdd = mbuf.Add[*excerpt]

// addLive records that item id shows excerpt lv of file path: in the build
// (mbuf.Builder.Add), or for a patch's index (finishPatch).
func (b *builder) addLive(path, key string, id view.ItemID, lv *excerpt) {
	if !b.patch {
		b.s.mb.Add(path, key, id, lv)
		return
	}
	n := ""
	if path != "" {
		n, _ = b.s.mb.Name(path)
	}
	b.adds = append(b.adds, liveAdd{Name: n, Key: key, ID: id, Lv: lv})
}

// pastCap is mbuf's PastCap, or a patch's (PatchCap: a file it cannot
// place as a full build would refuses the patch).
func (b *builder) pastCap(path string) bool {
	if !b.patch {
		past := b.s.mb.PastCap(path)
		if past {
			b.placed(path)
		}
		return past
	}
	past, ok := b.s.mb.PatchCap(path, b.reload)
	if !ok {
		b.refused = true
	}
	if past {
		b.placed(path)
		if n, err := b.s.mb.Name(path); err == nil {
			if b.counted == nil {
				b.counted = map[string]bool{}
			}
			b.counted[n] = true // counted, past the cap
		}
	}
	return past
}

// placeable reports whether a patch that cannot place file path as the
// last build did (PatchCap not ok) may still go on: a clean file in a
// reload while a file waits past the cap is placed, and the reload's
// sameLive checks its place. Any other such patch is refused.
func (b *builder) placeable(path string) bool {
	d := b.s.mb.Open(path)
	return b.reload && b.s.mb.Waiting() && (d == nil || !d.Modified())
}

// placed notes that file path was placed against MaxFiles in the segment
// being made (seg.counts).
func (b *builder) placed(path string) {
	if b.seg == nil {
		return
	}
	if n, err := b.s.mb.Name(path); err == nil && !slices.Contains(b.seg.counts, n) {
		b.seg.counts = append(b.seg.counts, n)
	}
}

// file is mbuf's File, or a patch's.
func (b *builder) file(path string) *mbuf.File {
	b.placed(path)
	if !b.patch {
		return b.s.mb.File(path)
	}
	if f := b.patchFiles[path]; f != nil {
		return f
	}
	n, err := b.s.mb.Name(path)
	if err == nil {
		if b.counted == nil {
			b.counted = map[string]bool{}
		}
		b.counted[n] = true
	}
	f := b.s.mb.PatchFile(path)
	if b.patchFiles == nil {
		b.patchFiles = map[string]*mbuf.File{}
	}
	b.patchFiles[path] = f
	return f
}

// dropSegs takes the items of the segments gs (taken out of a snapshot)
// out of its lookups (pmap): nothing they made stays reachable from it.
func dropSegs(ids *pmap[uint64, *seg], cons *pmap[reviewdoc.ContentID, *seg], gs []*seg) (*pmap[uint64, *seg], *pmap[reviewdoc.ContentID, *seg]) {
	var ks []uint64
	var cs []reviewdoc.ContentID
	for _, g := range gs {
		for j := g.lo; j < g.hi; j++ {
			ks = append(ks, uint64(g.st.items[j].ID))
		}
		cs = append(cs, g.contents...)
	}
	return ids.delAll(ks), cons.delAll(cs)
}
