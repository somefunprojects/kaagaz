package reviewcomp

import (
	"maps"
	"slices"
	"sort"
	"strconv"

	"github.com/somefunprojects/kaagaz/internal/work"
	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/view"
	"github.com/somefunprojects/kaagaz/view/composite"
)

// A reload (an agent's edit, the person's save, cmd-R) is a new build of
// the review: every item a new value. PlanReload, off the UI goroutine (the
// loader's), says which segments of the new document are the same rows as
// segments of the one before (reviewdoc.SameRow: every byte); PatchReload,
// on it, shows the new document with those segments as they are and makes
// the others: the work is the files that changed, plus a word per segment.
// Refused (a full build instead) where Patch is, and where the reload
// would leave a ghost: the reader's item changed or went.

// span is a segment as the builder would cut a document's rows (seg).
type span struct {
	r0, r1 int
	kind   segKind
	sec    reviewdoc.Section // a section head's
	head   bool              // a section's head
	title  string
	run    int
	fhead  bool // a segFile that begins with its file's head
	fold   bool // a folded file's run (seg.fileFold)
}

// spansOf cuts rows into segments as builder.row does (without the banner,
// which is no row), with the rows hd hides in none (hiddenRow) and each
// run of a file of files in one (foldedRow).
func spansOf(rows []reviewdoc.Row, hd hider, files map[string]bool) []span {
	var out []span
	last := ""
	runs := map[string]int{}
	gap := false // a hidden row since the last span: the next begins anew
	for r, row := range rows {
		if hd.row(row) {
			if _, ok := row.(*reviewdoc.ItemRow); ok {
				last = ""
			}
			gap = true
			continue
		}
		after := gap
		gap = false
		switch x := row.(type) {
		case *reviewdoc.ItemRow:
			t := x.Item.Header.Title
			if files[t] { // a folded file's run: its head's segment (foldedRow)
				if n := len(out); n > 0 && !after && out[n-1].fold && out[n-1].title == t && last == t {
					out[n-1].r1 = r + 1
					continue
				}
				out = append(out, span{r0: r, r1: r + 1, kind: segFile, title: t, run: runs[t], fhead: true, fold: true})
				runs[t]++
				last = t
				continue
			}
			if n := len(out); n == 0 || after || out[n-1].kind != segFile || t != last || out[n-1].r1-out[n-1].r0 >= segItems {
				head := n == 0 || out[n-1].kind != segFile || t != last
				run := runs[t]
				if head {
					runs[t]++
				} else {
					run--
				}
				out = append(out, span{r0: r, kind: segFile, title: t, run: run, fhead: head})
				last = t
			}
			out[len(out)-1].r1 = r + 1
		case *reviewdoc.SectionHeader:
			last = ""
			runs = map[string]int{}
			out = append(out, span{r0: r, r1: r + 1, kind: segRow, sec: x.Section, head: true})
		default:
			out = append(out, span{r0: r, r1: r + 1, kind: segRow})
		}
	}
	return out
}

// Reload is what a reload changed of the review's rows (PlanReload).
type Reload struct {
	from, to *reviewdoc.Doc
	// hide, files: the sections hidden and the files folded as its
	// segments were cut (PlanReloadHiding, PlanReloadFolding);
	// hidGone, hidMade: the items in no segment (hiddenRow) of from not in
	// to as they were, and of to not in from; kept: to's files shown of
	// each hidden section (builder.keptBySec)
	hide             Hidden
	files            map[string]bool
	hidGone, hidMade []*reviewdoc.Item
	kept             map[reviewdoc.Section]int
	fromSegs         []span
	segs             []span
	// reuse: per segment of to, the segment of from it is (-1: none);
	// keep: it is in order with the others kept (a longest run of them
	// in from's order), so it keeps its place's key
	reuse []int
	keep  []bool
}

// To is the document the reload made.
func (p *Reload) To() *reviewdoc.Doc { return p.to }

// PlanReload compares from and to, the documents before and after a
// reload, segment by segment. It reads every byte of both: any goroutine
// but the UI's.
func PlanReload(from, to *reviewdoc.Doc) *Reload { return PlanReloadHiding(from, to, 0) }

// PlanReloadHiding is PlanReload for a composite that hides the sections
// hide (Options.Hide); PatchReload refuses it for any other.
func PlanReloadHiding(from, to *reviewdoc.Doc, hide Hidden) *Reload {
	return PlanReloadFolding(from, to, hide, nil)
}

// PlanReloadFolding is PlanReloadHiding for a composite that also folds
// the files files to their head row (Options.FoldFiles); PatchReload
// refuses it for any other. files is read only.
func PlanReloadFolding(from, to *reviewdoc.Doc, hide Hidden, files map[string]bool) *Reload {
	if from == nil || to == nil {
		return nil
	}
	hd := hider{hide: hide}
	p := &Reload{from: from, to: to, hide: hide, files: files, fromSegs: spansOf(from.Rows, hd, files), segs: spansOf(to.Rows, hd, files)}
	if hide != 0 {
		p.hiddenItems(hd)
	}
	// from's segments by their first row's item (or kind of row), to find
	// a match without a pass per segment
	byFirst := map[any][]int{}
	keyOf := func(rows []reviewdoc.Row, sp span) any {
		switch x := rows[sp.r0].(type) {
		case *reviewdoc.ItemRow:
			return x.Item.Content
		case *reviewdoc.SectionHeader:
			return "section|" + strconv.Itoa(int(x.Section))
		}
		return "row|" + strconv.Itoa(int(sp.kind)) + "|" + typeName(rows[sp.r0])
	}
	for i, sp := range p.fromSegs {
		k := keyOf(from.Rows, sp)
		byFirst[k] = append(byFirst[k], i)
	}
	p.reuse = make([]int, len(p.segs))
	used := map[int]bool{}
	for j, sp := range p.segs {
		p.reuse[j] = -1
		for _, i := range byFirst[keyOf(to.Rows, sp)] {
			fs := p.fromSegs[i]
			if used[i] || fs.r1-fs.r0 != sp.r1-sp.r0 || fs.kind != sp.kind || fs.run != sp.run || fs.head != sp.head || fs.fhead != sp.fhead {
				continue
			}
			same := true
			if sp.fhead {
				// its file head says the whole file's +N -M (R114): the
				// same only while the file's other runs add and remove
				// as many lines
				fa, fr := from.FileLines(sp.title)
				ta, tr := to.FileLines(sp.title)
				same = fa == ta && fr == tr
			}
			for d := 0; same && d < sp.r1-sp.r0; d++ {
				same = reviewdoc.SameRow(from.Rows[fs.r0+d], to.Rows[sp.r0+d])
			}
			if same {
				p.reuse[j] = i
				used[i] = true
				break
			}
		}
	}
	// the reused ones in from's order: a longest increasing run keeps keys
	p.keep = make([]bool, len(p.segs))
	var idx []int   // positions j in to, of the reused
	var tails []int // patience sorting: index into idx of the smallest tail of each length
	prev := make([]int, len(p.segs))
	for j := range p.segs {
		if p.reuse[j] < 0 {
			continue
		}
		idx = append(idx, j)
		v := p.reuse[j]
		k := sort.Search(len(tails), func(k int) bool { return p.reuse[idx[tails[k]]] >= v })
		prev[j] = -1
		if k > 0 {
			prev[j] = idx[tails[k-1]]
		}
		if k == len(tails) {
			tails = append(tails, len(idx)-1)
		} else {
			tails[k] = len(idx) - 1
		}
	}
	if len(tails) > 0 {
		for j := idx[tails[len(tails)-1]]; j >= 0; j = prev[j] {
			p.keep[j] = true
		}
	}
	return p
}

// hiddenItems works out the plan's hidGone, hidMade and kept: what a
// reload changed of the items in no segment, and the files shown of the
// hidden sections.
func (p *Reload) hiddenItems(hd hider) {
	was := map[reviewdoc.ContentID]*reviewdoc.Item{}
	for _, it := range p.from.Items {
		if hd.item(it) {
			was[it.Content] = it
		}
	}
	p.kept = map[reviewdoc.Section]int{}
	files := map[string]bool{}
	for _, it := range p.to.Items {
		sec := it.Section()
		if !p.hide.Has(sec) {
			continue
		}
		if !hd.item(it) {
			if f := itemFile(it); !files[f] { // a file is in one section (Item.Section)
				files[f] = true
				p.kept[sec]++
			}
			continue
		}
		if old, ok := was[it.Content]; ok && reviewdoc.SameItem(old, it) {
			delete(was, it.Content)
			continue
		}
		p.hidMade = append(p.hidMade, it)
	}
	for _, it := range p.from.Items {
		if was[it.Content] == it {
			p.hidGone = append(p.hidGone, it)
		}
	}
}

func typeName(r reviewdoc.Row) string {
	switch r.(type) {
	case *reviewdoc.BaseRow:
		return "base"
	case *reviewdoc.BannerRow:
		return "banner"
	case *reviewdoc.NoticeRow:
		return "notice"
	case *reviewdoc.WorkspaceRow:
		return "ws"
	case *reviewdoc.IgnoredRow:
		return "ignored"
	case *reviewdoc.LapsedRow:
		return "lapsed"
	case *reviewdoc.Placeholder:
		return "ph"
	}
	return "?"
}

// ReloadResult is what a reload's patch took out and put in, for the
// pane's own state (folds, base comments).
type ReloadResult struct {
	Gone []reviewdoc.ContentID // items not in the new document
	Made []*reviewdoc.Item     // items of the segments made
}

// PatchReload shows p's new document from the composite shown (see above).
// It reports false, changing nothing, when it cannot: then the caller
// builds whole. o is what the composite was built with but for the fold
// state. UI goroutine.
func (s *Source) PatchReload(o Options, p *Reload) (ReloadResult, bool) {
	if p != nil {
		s.namesFor(p.to)
	}
	var res ReloadResult
	s.refusal = ""
	s.mu.Lock()
	cur := s.cur
	s.mu.Unlock()
	if p == nil || cur.Doc == nil || s.bd != nil || len(s.ghosts) > 0 || cur.ents.len() == 0 || cur.ents.at(0).sg.kind != segBanner {
		s.refusal = "no plan, a build under way, or a ghost"
		return res, false
	}
	if p.hide != o.Hide {
		s.refusal = "the plan hides other sections"
		return res, false
	}
	if !maps.Equal(p.files, o.FoldFiles) || !cur.FoldsFiles(o.FoldFiles) {
		s.refusal = "the plan folds other files"
		return res, false
	}
	if len(o.Unsaved) > 0 {
		s.refusal = "unsaved edits show items of a hidden section" // the plan knows no edits
		return res, false
	}
	doc := p.to
	if !s.liveSame() {
		s.refusal = "unsaved edits change which files are live"
		return res, false
	}
	if o.Context <= 0 {
		o.Context = composite.DefaultContext
	}
	if o.MaxFiles <= 0 {
		o.MaxFiles = 64
	}
	// rows of from not to take as they are: changed by marks between from
	// and the document shown
	dirty := func(int) bool { return false }
	if cur.Doc != p.from {
		rows, tail, ok := cur.Doc.Since(p.from.Gen())
		if !ok {
			rows, tail, ok = p.from.Since(cur.Doc.Gen())
		}
		if !ok {
			s.refusal = "the plan is of another document"
			return res, false
		}
		set := map[int]bool{}
		for _, r := range rows {
			set[r] = true
		}
		dirty = func(r int) bool { return set[r] || tail >= 0 && r >= tail }
	}
	// each segment of to: an entry of the shown composite, or made
	// plans[j]: the entry reused for segment j of to, -1: made (made[j])
	plans := make([]int32, len(p.segs))
	madeSegs := map[int][]*seg{}
	reused := make([]bool, cur.ents.len())
	work.Add(work.Items, (len(p.segs)+cur.ents.len())/64) // the lists of segments: words
	for j, sp := range p.segs {
		plans[j] = -1
		i := p.reuse[j]
		if i < 0 {
			continue
		}
		fs := p.fromSegs[i]
		k := cur.entOfRow(fs.r0)
		if k < 0 || cur.ents.at(k).r0 != fs.r0 || cur.ents.at(k).r1 != fs.r1 || reused[k] {
			continue
		}
		clean := true
		for r := fs.r0; clean && r < fs.r1; r++ {
			clean = !dirty(r)
		}
		if g := cur.ents.at(k).sg; clean && g.kind == sp.kind && g.secHead == sp.head && g.docsSame(s.mb.Open) && g.namesSame(s.mb.Name) {
			plans[j], reused[k] = int32(k), true
		}
	}
	b := s.patcher(doc, o)
	defer b.end()
	b.reload = true
	// the items of the segments taken out, and the places of the new ones
	// (assignSlots, the banner's count: changeNote), from those alone
	var gone []*reviewdoc.Item
	for k, e := range cur.ents.all() {
		if reused[k] {
			continue
		}
		if e.sg.fileFold { // a folded file's run: every item it stands for (foldedRow)
			for _, c := range e.sg.contents {
				if it, ok := cur.Doc.Item(c); ok {
					gone = append(gone, it)
				}
			}
			continue
		}
		for j := e.sg.lo; j < e.sg.hi; j++ {
			if st := e.sg.st.state[j]; st != nil && e.sg.st.items[j].ID == st.card {
				gone = append(gone, st.it)
			}
		}
	}
	gone = append(gone, p.hidGone...) // the items in no segment that went or changed (hiddenItems)
	var made []*reviewdoc.Item
	for j, sp := range p.segs {
		if plans[j] >= 0 {
			continue
		}
		for r := sp.r0; r < sp.r1; r++ {
			switch x := doc.Rows[r].(type) {
			case *reviewdoc.ItemRow:
				made = append(made, x.Item)
			case *reviewdoc.Placeholder:
				made = append(made, x.Items...)
			}
		}
	}
	made = append(made, p.hidMade...)
	work.Add(work.Items, len(gone)+len(made))
	has := func(c reviewdoc.ContentID) bool { _, ok := doc.Item(c); return ok }
	sl := s.newSlotting(nil, len(made))
	sl.hasFn = has
	nc := &noteCount{hadDoc: cur.Doc, hasDoc: doc, gone: map[string]int{}}
	for _, it := range gone {
		sl.old(it)
		nc.old(it)
	}
	for _, it := range made {
		sl.neu(it)
		nc.neu(it)
	}
	// the source's places: the new ones in, the gone ones out (after the
	// patch is sure: below)
	slots := make(map[reviewdoc.ContentID]string, len(sl.next))
	for c, v := range sl.next {
		slots[c] = v
	}
	b.overSlots = slots
	changed := s.changed
	if w := nc.words(); w != "" {
		changed = w
	}
	b.changed = changed
	// the files the segments taken out placed against MaxFiles: those made
	// must place the same ones (mbuf.PatchCap refuses any other)
	waiting := s.mb.Waiting()
	removedCounts := map[string]bool{}
	for k, e := range cur.ents.all() {
		if !reused[k] {
			for _, n := range e.sg.counts {
				removedCounts[n] = true
			}
		}
	}
	// make the segments, the sections' heads last (their counts of lapsed
	// items are the new segments')
	lapsed := map[reviewdoc.Section]int{}
	for j, sp := range p.segs {
		if plans[j] >= 0 {
			lapsed[cur.ents.at(int(plans[j])).sg.sec] += cur.ents.at(int(plans[j])).sg.lapsed
			continue
		}
		if sp.head {
			continue
		}
		gs, ok := b.rowsAt(p, j)
		if !ok {
			b.refuse("a file's place against the cap is new")
			return res, false
		}
		madeSegs[j] = gs
		for _, g := range gs {
			lapsed[g.sec] += g.lapsed
		}
	}
	// a file placed by a segment taken out and by none made (or the other
	// way) changes the live set: with no file waiting past the cap, as a
	// full build changes it (every file placed is live; a new one counted
	// by PatchCap where there was room); with one waiting, built whole
	madeCounts := map[string]bool{}
	for j := range p.segs {
		for _, g := range madeSegs[j] {
			for _, n := range g.counts {
				madeCounts[n] = true
			}
		}
	}
	if waiting {
		for n := range removedCounts {
			if !madeCounts[n] {
				b.refuse("a file's place against the cap changes")
				return res, false
			}
		}
		for n := range madeCounts {
			if !removedCounts[n] && s.mb.Placed(n) { // one new to the review: sameLive checks its place
				b.refuse("a file's place against the cap changes")
				return res, false
			}
		}
	}
	b.lapsedBySec = lapsed
	kept := p.kept
	if kept == nil {
		kept = map[reviewdoc.Section]int{}
	}
	b.keptBySec = kept
	for j, sp := range p.segs {
		if !sp.head {
			continue
		}
		if k := int(plans[j]); k >= 0 {
			if lapsed[sp.sec] == cur.lapsed[sp.sec] && kept[sp.sec] == cur.kept[sp.sec] {
				continue
			}
			plans[j] = -1 // its count of lapsed items, or of files shown, changed
			reused[k] = false
		}
		gs, ok := b.rowsAt(p, j)
		if !ok {
			b.refuse("a file's place against the cap is new")
			return res, false
		}
		madeSegs[j] = gs
	}
	// the banner
	banner := cur.ents.at(0).sg
	if changed != s.changed || o.BaseGone != s.baseGone {
		b.seg = nil
		b.open(segBanner, 0)
		if o.BaseGone != "" {
			b.head(-1, nil, "own|basegone", view.HeadBanner,
				view.HeadCell{Text: o.BaseGone}, view.HeadCell{Role: view.CellSpring}, view.HeadCell{Role: view.CellButton, Text: "Use HEAD as base", Action: ActUseHead})
		}
		if changed != "" {
			b.head(-1, nil, "own|changed", view.HeadBanner,
				view.HeadCell{Text: changed}, view.HeadCell{Role: view.CellSpring}, view.HeadCell{Role: view.CellButton, Text: "OK", Action: ActDismiss})
		}
		b.close()
		banner = b.out.segs[len(b.out.segs)-1]
	}
	b.out.index()
	// the entries, in to's order: the kept keep their keys; the others
	// (made, or reused out of order: a copy with another key) take keys
	// between the kept ones
	order := make([]reloadSlot, 1, len(p.segs)+8)
	order[0] = reloadSlot{g: banner, keep: true}
	if banner != cur.ents.at(0).sg {
		banner.key = cur.ents.at(0).sg.key
	}
	for j, sp := range p.segs {
		if k := int(plans[j]); k >= 0 {
			order = append(order, reloadSlot{g: cur.ents.at(k).sg, r: [2]int32{int32(sp.r0), int32(sp.r1)}, keep: p.keep[j], fix: !p.keep[j]})
			continue
		}
		for _, g := range madeSegs[j] {
			order = append(order, reloadSlot{g: g, r: [2]int32{int32(g.r0), int32(g.r1)}})
		}
	}
	// with files waiting past MaxFiles, a full build gives the places in
	// the document's order: a patch keeps the order of the files, or is
	// refused
	if (waiting || s.mb.Full()) && !s.sameLive(order, o.MaxFiles) {
		b.refuse("files moved past the cap's boundary")
		return res, false
	}
	// keys: kept ones ascend (their order is from's); the rest evenly
	// between them
	for a := 0; a < len(order); {
		if order[a].keep {
			a++
			continue
		}
		z := a
		for z < len(order) && !order[z].keep {
			z++
		}
		lo := order[a-1].g.key
		hi := ^uint64(0)
		if z < len(order) {
			hi = order[z].g.key
		}
		step := (hi - lo) / uint64(z-a+1)
		if step == 0 {
			b.refuse("no keys left between two segments")
			return res, false
		}
		for i := a; i < z; i++ {
			g := order[i].g
			if order[i].fix {
				c := *g // the same rows: a copy that names them by another key
				g = &c
				order[i].g = g
			}
			g.key = lo + step*uint64(i-a+1)
		}
		a = z
	}
	// the snapshot
	ns := &Snapshot{Doc: doc, base: cur.base, ids: cur.ids, cons: cur.cons, lapsed: lapsed, kept: kept, files: cur.files, foldedChanged: cur.foldedChanged, keepRemoved: cur.keepRemoved}
	for _, it := range gone { // a folded file gone from the review: its fold with it (the caller's keepFolds)
		if t := it.Header.Title; ns.files.has(t) && len(doc.FileContents(t)) == 0 {
			ns.files = ns.files.with(t, false)
		}
	}
	if ns.ids == nil {
		ns.ids = newPmap[uint64, *seg](hashID)
	}
	if ns.cons == nil {
		ns.cons = newPmap[reviewdoc.ContentID, *seg](func(c reviewdoc.ContentID) uint64 { return hashContent(c) })
	}
	es := make([]ent, len(order))
	var ids []uint64
	var idSegs []*seg
	var cons []reviewdoc.ContentID
	var conSegs []*seg
	n := 0
	for i, o := range order {
		g := o.g
		es[i] = ent{sg: g, start: n, r0: int(o.r[0]), r1: int(o.r[1])}
		n += g.len()
		ns.count(g, 1)
		for _, st := range g.reviewed {
			if ns.reviewedLive == nil {
				ns.reviewedLive = map[reviewdoc.Section][]*itemState{}
			}
			ns.reviewedLive[st.it.Section()] = append(ns.reviewedLive[st.it.Section()], st)
		}
		ns.liveItems = append(ns.liveItems, g.live...)
		if o.keep && g.st != b.out {
			continue
		}
		for j := g.lo; j < g.hi; j++ {
			ids, idSegs = append(ids, uint64(g.st.items[j].ID)), append(idSegs, g)
		}
		for _, c := range g.contents {
			cons, conSegs = append(cons, c), append(conSegs, g)
		}
		work.Add(work.Items, g.len())
	}
	ns.n = n
	ns.ents = entsOf(es)
	var goneSegs []*seg
	for k, e := range cur.ents.all() {
		if k == 0 {
			if e.sg != banner { // the banner made again
				goneSegs = append(goneSegs, e.sg)
			}
		} else if !reused[k] {
			goneSegs = append(goneSegs, e.sg)
		}
	}
	ns.ids, ns.cons = dropSegs(ns.ids, ns.cons, goneSegs)
	ns.ids, ns.cons = ns.ids.setAll(ids, idSegs), ns.cons.setAll(cons, conSegs)
	// a full build would leave a ghost where the reader is (leaveGhost): it
	// makes it
	if s.readerMoved(cur, ns, o.Reader, has) {
		s.refusal = "the reader's item moved or went"
		b.abandon()
		return res, false
	}
	// what was taken out
	var repl []segRepl
	for k := range cur.ents.all() {
		if !reused[k] && k > 0 || k == 0 && banner != cur.ents.at(0).sg {
			repl = append(repl, segRepl{k0: k, k1: k + 1})
		}
	}
	for c, v := range slots {
		s.slots[c] = v
	}
	s.mu.Lock()
	for _, it := range gone {
		if !has(it.Content) {
			delete(s.slots, it.Content)
			res.Gone = append(res.Gone, it.Content)
			s.warm.Delete(it.Content)
			delete(s.readerCtx, it.Content)
		}
	}
	s.mu.Unlock()
	s.changed = changed
	s.baseGone = o.BaseGone
	res.Made = made
	s.finishPatch(b, cur, ns, repl)
	var segs []*seg // the segments made (repl here has only those taken out)
	for _, x := range order {
		if x.g.st == b.out {
			segs = append(segs, x.g)
		}
	}
	s.refoldHeads(o, segs)
	return res, true
}

// refoldHeads makes again, after a patch, the file heads of the files of
// the segments it made (segs) that are in segments taken as they were:
// each says every item of the file folded or not (R114) and ticked or not
// (fileMark). Refold's work: the items of those files.
func (s *Source) refoldHeads(o Options, segs []*seg) {
	var remade []reviewdoc.ContentID
	for _, g := range segs {
		for j := g.lo; j < g.hi; j++ {
			if st := g.st.state[j]; st != nil && (g.st.items[j].ID == st.card || st.fileOnly && j == st.fileHeadAt) {
				remade = append(remade, st.it.Content)
			}
		}
	}
	if len(remade) > 0 {
		s.refold(o, remade)
	}
}

// reloadSlot is a segment in a reload's new order: reused and kept in
// order (keep), reused out of order (fix: shown by a copy with another
// key), or made.
type reloadSlot struct {
	g    *seg
	r    [2]int32
	keep bool
	fix  bool
}

// sameLive reports whether a full build of order (a reload's segments)
// would make live the files the last build made live, with files waiting
// past the cap: the first max files its segments place (Builder.File's
// rule: in order, each once, those with unsaved edits not counted). A word
// a segment; the set it keeps is the source's, cleared each time (no
// allocation once grown).
func (s *Source) sameLive(order []reloadSlot, max int) bool {
	if s.liveSeen == nil {
		s.liveSeen = map[string]bool{}
	}
	seen := s.liveSeen
	clear(seen)
	mod := map[string]bool{}
	if s.Modified != nil {
		for _, n := range s.Modified() {
			mod[n] = true
		}
	}
	work.Add(work.Items, len(order)/64)
	live := 0
	for _, sl := range order {
		for _, n := range sl.g.counts {
			if seen[n] {
				continue
			}
			seen[n] = true
			if mod[n] || s.Modified == nil && s.mb.Open(n) != nil && s.mb.Open(n).Modified() {
				if s.mb.OverPlaced(n) != (live >= max) {
					return false // live, and past the cap by its place or not as the last build said
				}
				continue
			}
			if live < max {
				if !s.mb.LivePlaced(n) {
					return false
				}
				live++
			} else if s.mb.LivePlaced(n) {
				return false
			}
		}
	}
	return true
}

// readerMoved is leaveGhost's question of a reload's patch: whether the
// item of row reader in cur changed (has says the new document has its
// content) and is not, in ns, at its place between the items around it
// that ns still has; or went. Only the items next to it are gone over.
func (s *Source) readerMoved(cur, ns *Snapshot, reader view.ItemID, has func(reviewdoc.ContentID) bool) bool {
	st, rs := cur.stateAt(reader), cur.slotOf(reader)
	if st == nil || rs == "" || st.slot != rs || has(st.it.Content) {
		return false
	}
	card := func(sl string) view.ItemID { return view.ItemID(s.ids.ID("item|" + sl)) }
	pos := func(sl string) (int, bool) {
		i, ok := ns.Index(card(sl))
		if !ok {
			return 0, false
		}
		sto, j := ns.at(i)
		x := sto.state[j]
		return i, x != nil && x.slot == sl && sto.items[j].ID == x.card
	}
	k, j, ok := cur.loc(st.card)
	if !ok {
		return true
	}
	// the nearest item before it, and after it, that ns still has
	near := func(step int) string {
		kk, jj := k, j+step
		for kk >= 0 && kk < cur.ents.len() {
			g := cur.ents.at(kk).sg
			for ; jj >= g.lo && jj < g.hi; jj += step {
				x := g.st.state[jj]
				if x == nil || g.st.items[jj].ID != x.card || x.slot == rs {
					continue
				}
				if _, in := pos(x.slot); in {
					return x.slot
				}
			}
			kk += step
			if kk >= 0 && kk < cur.ents.len() {
				if step > 0 {
					jj = cur.ents.at(kk).sg.lo
				} else {
					jj = cur.ents.at(kk).sg.hi - 1
				}
			}
		}
		return ""
	}
	pred, succ := near(-1), near(1)
	if pred == "" && succ == "" {
		return false
	}
	p, taken := pos(rs)
	if !taken {
		return true
	}
	if pred != "" {
		if q, _ := pos(pred); q >= p {
			return true
		}
	}
	if succ != "" {
		if q, _ := pos(succ); q <= p {
			return true
		}
	}
	return false
}

// rowsAt makes segment j of p's new document.
func (b *builder) rowsAt(p *Reload, j int) ([]*seg, bool) {
	sp := p.segs[j]
	// the runs of the section before it, from to's own cut (the entries of
	// the shown composite are from's)
	b.lastTitle = ""
	for r := sp.r0 - 1; r >= 0; r-- {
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
	b.fileRun = map[string]int{}
	if sp.kind == segFile {
		run := sp.run
		if !sp.fhead {
			run++ // its head was counted already
		}
		b.fileRun[sp.title] = run
	}
	from := len(b.out.segs)
	b.seg = nil
	for r := sp.r0; r < sp.r1; r++ {
		if b.overBudget() { // a row is never cut (rows)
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

var _ = slices.Contains[[]int]
