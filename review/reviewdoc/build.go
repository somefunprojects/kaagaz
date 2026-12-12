package reviewdoc

import (
	"bytes"
	"cmp"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/somefunprojects/kaagaz/review/changeset"
	"github.com/somefunprojects/kaagaz/review/claim"
	"github.com/somefunprojects/kaagaz/review/gounits"
	"github.com/somefunprojects/kaagaz/review/ledger"
	"github.com/somefunprojects/kaagaz/review/wsfacts"
)

// Options configure Build. The zero value shows everything expanded in
// ranked order.
type Options struct {
	// Lens, if not nil, reorders the ranked items (the reader's own
	// order). Build keeps sections together whatever it returns, and Check
	// fails if it drops, adds or repeats an item. It must not modify the
	// items.
	Lens func(ranked []*Item) []*Item
	// LensReadsNoMarks says Lens reads nothing a mark changes (an item's
	// State, Mark or Lapsed): its order is the same whatever the marks, so
	// a mark settles item by item (frame.local) as without a lens (ByCalls).
	LensReadsNoMarks bool
	// Collapse, if not nil, says which items to fold into placeholders.
	// Consecutive collapsed items of a section share one placeholder. A
	// collapsed item is not shown, so it cannot be marked (P5). Filters
	// by tag go here: func(it *Item) bool { return it.HasTag(TagTest) }.
	Collapse func(*Item) bool

	// Task and Summary are the task the agent was given and the agent's own
	// summary of what it did, as text; "" when not given. With either,
	// every item says whether it is in the stated task or outside it
	// (approximate, Item.Task), and a file not added to git that the text
	// names is not called forgotten.
	Task, Summary string

	// Facts are the workspace facts (review/wsfacts.Gather): what the index
	// tracks, uncommitted work, unpushed commits. Nil: not gathered, and the
	// document says nothing about them. They only promote.
	Facts *wsfacts.Facts

	// Analyses, if not nil, are the Go analyses gounits.SplitWith made of
	// this ledger's change set in the same load: the build takes each
	// file's instead of parsing it again, and ends the sharing (Done) when
	// its items are studied. A session never keeps it for a later build.
	Analyses *gounits.Analyses

	// CarryFromStore, when true on Open, carries matching marks from the
	// store's most recently written other scope (via RecentScopeStore) so
	// ticks survive a reopen after the merge base moved (R25a).
	CarryFromStore bool
}

// Row is one row of a document: a *BannerRow, *BaseRow, *WorkspaceRow,
// *NoticeRow, *SectionHeader, *ItemRow, *Placeholder, *LapsedRow or
// *IgnoredRow. No row shows an item other than in full but a Placeholder,
// which the reader asks for (Options.Collapse); nothing else collapses
// anything (rulings R37, R81).
type Row interface{ isRow() }

// BannerRow is the first row of a document whose run-time check failed
// (ruling R81): some change is not in exactly one item with its bytes, or
// the change set is not the difference of the two trees. Its first line is
// claim.NotCovered; Problems says what, behind More. Nothing is blocked.
type BannerRow struct {
	Problems []string
}

// BaseRow is the first row of every document (after the banner, if any):
// the base the change set was compared with, where that base came from, the
// target, and so what the document can claim (rulings R22.2, R23). It
// shows the change set's own Rev values; nothing is inferred. With a base
// from the repository it says that the review holds only as far as the
// repository is honest, and names any name resolved through refs.
type BaseRow struct {
	Base, Target changeset.Rev
	// Dir is the working tree the change set was loaded from.
	Dir string
	// Unclaimed counts the .git units below the top that a repository base
	// cannot hold, so are not compared.
	Unclaimed int
}

// Claim returns the row's claim (review/claim).
func (r *BaseRow) Claim() claim.Claim {
	return claim.Claim{Base: r.Base, Target: r.Target, Dir: r.Dir, Unclaimed: r.Unclaimed}
}

// WorkspaceRow states the facts about the working tree as a whole (ruling
// R25), right after the base row, when Options.Facts was given: work left
// uncommitted, commits not pushed to the upstream (or no upstream at all),
// and what could not be learned. They are facts of the tree, not of any
// item, so they are not per hunk.
type WorkspaceRow struct{ Facts *wsfacts.Facts }

// NoticeRow shows what the change set says a reviewer must know: its
// warnings, and that it is torn.
type NoticeRow struct {
	Torn     bool
	Warnings []string
}

// SectionHeader starts the rows of one section (ruling R114): its label
// (Section.String) is the row. Atoms and Reviewed count all of the
// section's items, collapsed or not, and Items those of them counted
// toward Progress.Total (not the .git internals row, not a row not
// examined); Files counts their files, Added and
// Removed the lines they add and remove (Doc.FileLines, summed), and
// TestLines the files with an item whose existing test lines changed or
// were removed (SignalTestLines): what a pane that hides the section says
// of it; NotExamined its rows not examined (the section is not done while
// any is). A section with no items has none.
type SectionHeader struct {
	Section                Section
	Items, Atoms, Reviewed int
	NotExamined            int
	Files, Added, Removed  int
	TestLines              int
}

// ItemRow shows one item, expanded.
type ItemRow struct{ Item *Item }

// Placeholder stands for collapsed items of one section, which it counts.
type Placeholder struct {
	Section Section
	Items   []*Item
	// Count is the number of items shown to the reader, Atoms the number
	// of ledger atoms behind them, Reviewed how many items are reviewed,
	// Lapsed how many are lapsed (State Lapsed).
	Count, Atoms, Reviewed, Lapsed int
}

// IgnoredRow is the document's last row when the change set left out
// ignored paths (changeset.ChangeSet.Ignored): one line that counts them,
// grouped by the topmost ignored folder (claim.IgnoredNotShown). It is
// never an item and holds nothing to mark; opened (More), it lists its
// groups.
type IgnoredRow struct {
	// Count is the number of paths left out (a folder left out whole is
	// one).
	Count  int
	Groups []claim.IgnoredGroup
	// AsOf is when the load named them (changeset.ChangeSet.IgnoredAsOf).
	AsOf time.Time
	// Alone: the document has no item. The pane then keeps the line behind
	// More, so that an empty review is one line, "No changes yet." (R77).
	Alone bool
	// RulesChanged: git's local ignore files changed since the base
	// (changeset.ChangeSet.LocalRulesChanged).
	RulesChanged bool
}

// LapsedRow lists the lapsed marks that are shown on no item: nothing is
// at their place any more, or everything there has been reviewed.
type LapsedRow struct {
	Marks []Mark
	Count int
}

func (*BannerRow) isRow()     {}
func (*WorkspaceRow) isRow()  {}
func (*BaseRow) isRow()       {}
func (*NoticeRow) isRow()     {}
func (*SectionHeader) isRow() {}
func (*ItemRow) isRow()       {}
func (*Placeholder) isRow()   {}
func (*IgnoredRow) isRow()    {}
func (*LapsedRow) isRow()     {}

// Doc is a review document, with the result of its coverage check. It
// must not be modified after Build.
type Doc struct {
	// Scope is the scope of the document's marks.
	Scope  string
	Ledger *ledger.Ledger
	// Items are all items, in presentation order.
	Items []*Item
	Rows  []Row
	// Marks are the stored marks of the scope, one per content id, in
	// content id order (of several stored with one content id, the first
	// the store returned).
	Marks []Mark
	// Orphans are the lapsed marks shown on no item (the LapsedRow's).
	Orphans []Mark
	// Task, Summary and Facts are Options' (what the careless-agent rules
	// read).
	Task, Summary string
	Facts         *wsfacts.Facts
	coverErr      error
	expanded      map[ContentID]bool
	// index is Item's map when fr is not local (a lens's items); nil
	// otherwise.
	index map[ContentID]*Item
	// places finds the items near a place: the items of the build that
	// made fr (their places never change; the item of a seq in this
	// document is bySeq's).
	places *placeIndex
	// fr is the index of the build this document is of (assemble); a
	// document a mark made (Session.local) shares it. bySeq is this
	// document's item of each ledger position.
	fr    *frame
	bySeq []*Item
	// prog is Progress, counted at build and kept by each mark (counted).
	prog    Progress
	applies int
	counted bool
	// gen is the document's number, since what marks changed since its
	// ancestors (since.go).
	gen   uint64
	since []sinceStep
}

// frame is what one build of a document (assemble) knows of its items
// that no mark changes: where each item is in Items and Rows, by its
// ledger position (Item.seq). A mark of one item replaces that item's
// entries (Session.local) without reading the others'. It lives from a
// build to the next build or reload (never across a reload: a reload is a
// build).
type frame struct {
	// built are the items of the build, by seq: their content, paths and
	// places, never their state, are read through them.
	built []*Item
	pos   []int // seq: index in Items
	row   []int // seq: index in Rows of its ItemRow
	// section: index in Rows of each section's header.
	section map[Section]int
	// lines: per file (Header.Title), the lines its items add and remove
	// (Doc.FileLines).
	lines map[string][2]int
	// files: per file (Header.Title), its items' content ids, in the order
	// shown (Doc.FileContents)
	files map[string][]ContentID
	// spans: per target file (Item.NewPath), the non-empty line hunks of its
	// items (when the file has at least two items), for O(log K) neighbour
	// context bounding (Doc.NeighbourSpans, Doc.HasNeighbourBetween).
	spans map[string]*fileTargetSpans
	// baseRems: per target file (Item.NewPath), the removed base byte spans of
	// its items (when the file has at least two items), sorted by Start, for
	// O(log K) suppression of repeated deleted-neighbour rows
	// (Doc.OtherRemovedCovers).
	baseRems map[string][]baseRemSpan
	// sizes: per section, its items and files (Doc.SectionSize)
	sizes map[Section][2]int
	// content: the seq of the item with each content id.
	content map[ContentID]int
	// local: a mark may be applied to this build's documents item by item:
	// no collapsing and no lens that reads the marks, every item there, one
	// item per content id, every item in one row.
	local bool
	opt   Options
}

// Build projects ledger l and the stored marks into a document, and checks
// its coverage. It returns an error only when no document can be built at
// all; a document whose coverage check failed is returned, with a banner.
func Build(l *ledger.Ledger, marks []Mark, o Options) (*Doc, error) {
	if l == nil || l.ChangeSet == nil {
		return nil, errors.New("reviewdoc: no ledger")
	}
	scope, err := Scope(l.ChangeSet)
	if err != nil {
		return nil, err
	}
	items, err := derive(l, scope, o)
	if err != nil {
		return nil, err
	}
	o.Analyses = nil // one load's, used up by derive; no document keeps it
	return assemble(l, scope, items, marks, o), nil
}

// assemble builds the document from freshly derived items (in ledger
// order, as derive returns them), which it takes: their state is set here.
func assemble(l *ledger.Ledger, scope string, items []*Item, marks []Mark, o Options) *Doc {
	return assembleClean(l, scope, items, cleanMarks(marks, scope), o)
}

// assembleClean is assemble with marks as cleanMarks returns them. The
// marks on what is now ignored are dropped here (dropIgnoredMarks), so
// every document, rebuilt or local, holds none.
func assembleClean(l *ledger.Ledger, scope string, items []*Item, marks []Mark, o Options) *Doc {
	d := &Doc{Scope: scope, Ledger: l, Marks: dropIgnoredMarks(marks, l.ChangeSet.Ignored),
		Task: o.Task, Summary: o.Summary, Facts: o.Facts, gen: docGen.Add(1)}
	built := slices.Clone(items)

	r := resolve(items, d.Marks)
	for _, it := range items {
		it.State, it.Mark, it.Lapsed = r.state[it], r.mark[it], r.lapsed[it]
	}
	d.Orphans = r.listed
	d.places = r.index

	rank(items)
	if o.Lens != nil {
		items = o.Lens(slices.Clone(items))
		// Sections stay together and in order, whatever the lens did.
		items = slices.Clone(items)
		slices.SortStableFunc(items, func(a, b *Item) int {
			if a == nil || b == nil {
				return 0
			}
			return cmp.Compare(a.Section(), b.Section())
		})
	}
	d.Items = items
	lines := make(map[string][2]int) // per file (Header.Title): the lines its items add and remove
	for _, it := range built {
		if it != nil {
			a, r := it.ChangedLines()
			n := lines[it.Header.Title]
			lines[it.Header.Title] = [2]int{n[0] + a, n[1] + r}
		}
	}
	rows := func() []Row {
		rows := layout(l.ChangeSet, items, d.Orphans, o.Collapse, lines)
		if o.Facts != nil {
			rows = slices.Insert(rows, 1, Row(&WorkspaceRow{Facts: o.Facts}))
		}
		return rows
	}
	d.Rows = rows()

	spans, baseRems := buildTargetSpans(built)
	fr := &frame{built: built, content: make(map[ContentID]int, len(items)), opt: o,
		local: (o.Lens == nil || o.LensReadsNoMarks) && o.Collapse == nil, lines: lines, files: make(map[string][]ContentID),
		spans: spans, baseRems: baseRems}
	for _, it := range items {
		if it != nil {
			fr.files[it.Header.Title] = append(fr.files[it.Header.Title], it.Content)
		}
	}
	for i, it := range built {
		if it == nil || it.seq != i {
			fr.local = false // not derive's
			break
		}
	}
	d.fr = fr
	fr.sizes = make(map[Section][2]int, len(Sections))
	for _, row := range d.Rows {
		if h, ok := row.(*SectionHeader); ok {
			fr.sizes[h.Section] = [2]int{h.Items, h.Files}
		}
	}
	for _, it := range items {
		if it != nil {
			fr.content[it.Content] = it.seq
		}
	}
	if !fr.local {
		// what a lens returned is what Item finds
		d.index = make(map[ContentID]*Item, len(items))
		for _, it := range items {
			if it != nil {
				d.index[it.Content] = it
			}
		}
	}
	d.expanded = make(map[ContentID]bool, len(items))
	for _, row := range d.Rows {
		if row, ok := row.(*ItemRow); ok && row.Item != nil {
			d.expanded[row.Item.Content] = true
		}
	}
	if d.coverErr = coverage(d); d.coverErr != nil {
		d.Rows = append([]Row{&BannerRow{Problems: problems(d.coverErr)}}, rows()...)
	}
	if fr.local {
		fr.indexRows(d)
	}
	d.bySeq = built
	d.prog, d.applies = countProgress(d)
	d.counted = true
	return d
}

// indexRows records where each item and section header is in d's rows, or
// clears local when an item is not in exactly one row.
func (fr *frame) indexRows(d *Doc) {
	n := len(fr.built)
	if len(fr.content) != n || len(d.Items) != n {
		fr.local = false // two items with one content id, or a lost item
		return
	}
	fr.pos, fr.row, fr.section = make([]int, n), make([]int, n), map[Section]int{}
	for i := range fr.row {
		fr.row[i] = -1
	}
	for i, it := range d.Items {
		fr.pos[it.seq] = i
	}
	for i, r := range d.Rows {
		switch r := r.(type) {
		case *ItemRow:
			if r.Item == nil || fr.row[r.Item.seq] >= 0 {
				fr.local = false
				return
			}
			fr.row[r.Item.seq] = i
		case *SectionHeader:
			fr.section[r.Section] = i
		}
	}
	for _, r := range fr.row {
		if r < 0 {
			fr.local = false
			return
		}
	}
}

// layout builds the rows for items in presentation order; lines is the
// lines each file adds and removes (frame.lines).
func layout(cs *changeset.ChangeSet, items []*Item, listed []Mark, collapse func(*Item) bool, lines map[string][2]int) []Row {
	rows := []Row{&BaseRow{Base: cs.Base, Target: cs.Target, Dir: cs.Dir, Unclaimed: len(cs.Unclaimed)}}
	if cs.Torn || len(cs.Warnings) > 0 {
		rows = append(rows, &NoticeRow{Torn: cs.Torn, Warnings: cs.Warnings})
	}
	type count struct{ items, atoms, reviewed, files, added, removed, testLines, notExamined int }
	perSection := make(map[Section]count)
	seen := make(map[string]bool) // a file is in one section (Item.Section)
	testLines := make(map[string]bool)
	for _, it := range items {
		if it == nil {
			continue
		}
		c := perSection[it.Section()]
		if counted(it) { // "N of M reviewed": M is what counts toward Total
			c.items++
		} else if it.Unmarkable == claim.NotExamined {
			c.notExamined++
		}
		c.atoms += len(it.Atoms)
		if it.State == Reviewed {
			c.reviewed++
		}
		if t := it.Header.Title; !seen[t] {
			seen[t] = true
			c.files++
			c.added += lines[t][0]
			c.removed += lines[t][1]
		}
		if t := it.Header.Title; !testLines[t] && slices.ContainsFunc(it.Reasons, func(r Reason) bool { return r.Signal == SignalTestLines }) {
			testLines[t] = true
			c.testLines++
		}
		perSection[it.Section()] = c
	}
	var head *SectionHeader
	var ph *Placeholder
	for _, it := range items {
		if it == nil {
			continue // Check reports it
		}
		if sec := it.Section(); head == nil || head.Section != sec {
			c := perSection[sec]
			head = &SectionHeader{Section: sec, Items: c.items, Atoms: c.atoms, Reviewed: c.reviewed, Files: c.files, Added: c.added, Removed: c.removed, TestLines: c.testLines, NotExamined: c.notExamined}
			rows = append(rows, head)
			ph = nil
		}
		if collapse != nil && collapse(it) {
			if ph == nil {
				ph = &Placeholder{Section: head.Section}
				rows = append(rows, ph)
			}
			ph.Items = append(ph.Items, it)
			ph.Count++
			ph.Atoms += len(it.Atoms)
			if it.State == Reviewed {
				ph.Reviewed++
			}
			if it.State == Lapsed { // as a section counts them (ui's section head)
				ph.Lapsed++
			}
			continue
		}
		ph = nil
		rows = append(rows, &ItemRow{Item: it})
	}
	rows = withLapsedRow(rows, listed)
	if len(cs.Ignored) > 0 || cs.LocalRulesChanged {
		rows = append(rows, &IgnoredRow{Count: len(cs.Ignored), Groups: IgnoredGroups(cs.Ignored), AsOf: cs.IgnoredAsOf, Alone: len(items) == 0, RulesChanged: cs.LocalRulesChanged})
	}
	return rows
}

func problems(err error) []string {
	var out []string
	if j, ok := err.(interface{ Unwrap() []error }); ok {
		for _, e := range j.Unwrap() {
			out = append(out, e.Error())
		}
		return out
	}
	return []string{err.Error()}
}

// Covered is the result of the coverage check (coverage): nil when every
// change is in exactly one item with its bytes.
func (d *Doc) Covered() error { return d.coverErr }

// Complete reports whether the coverage check passed. What that is worth
// depends on the base's source (BaseRow): with a base from the repository,
// the document is complete only as far as the repository is honest.
func (d *Doc) Complete() bool { return d.coverErr == nil }

// Progress returns the review's progress, counted from its items.
func (d *Doc) Progress() Progress {
	if d.counted {
		return d.prog
	}
	return progressOf(d)
}

// Item returns the item with the given content id.
func (d *Doc) Item(c ContentID) (*Item, bool) {
	if d.index != nil {
		it, ok := d.index[c]
		return it, ok
	}
	if d.fr == nil {
		return nil, false
	}
	seq, ok := d.fr.content[c]
	if !ok {
		return nil, false
	}
	return d.bySeq[seq], true
}

// Shown reports whether the item with content id c is in an item row of
// the document: expanded, with its text in the row. An item folded into a
// placeholder is not shown.
func (d *Doc) Shown(c ContentID) bool { return d.expanded[c] }

// Progress is how far a review is. Items and marks are counted apart, and
// each count adds up:
//
//	Total  == Reviewed + Unreviewed + LapsedItems + Unmarkable   (items)
//	Lapsed == LapsedOnItems + LapsedListed                       (marks)
//
// Items of repository internals (.git, ruling B-a) are not reviewed
// content: they are counted in Internals and are not part of Total; nor
// are untracked nested repositories and stray .git folders, counted in
// NotExamined. The items are Total + Internals + NotExamined.
type Progress struct {
	// Complete is false when the coverage check failed: the numbers then
	// describe a document that may be missing changes.
	Complete bool
	// Items, by state.
	Reviewed, Unreviewed, LapsedItems, Unmarkable int
	Total                                         int
	// Internals is the number of items of repository internals (.git):
	// shown, never marked, not in Total (claim.Internals).
	Internals int
	// NotExamined is the number of untracked nested repositories and of
	// .git folders git does not take for repositories: shown, never
	// marked, not in Total (claim.NotExamined).
	NotExamined int
	// Lapsed is the number of stored marks that apply to no item:
	// LapsedOnItems of them are shown on the LapsedItems (and on
	// unmarkable items), LapsedListed in the lapsed row.
	Lapsed, LapsedOnItems, LapsedListed int
	// Torn: the working tree changed while it was read.
	Torn bool
	// Stale: the shown state is known or feared stale since the load (the
	// head's "changed since loaded" or "not checked", set by the pane): not
	// done. A look under way ("checking for changes…") is not stale: a
	// look runs every 2 s and Done must not flicker for a poller.
	Stale bool
}

// Done reports whether every item is reviewed in a complete document of a
// change set that is not torn, with no row not examined (claim.NotExamined:
// when unsure, not done), and not Stale. An empty change set is done, vacuously.
// Lapsed marks in the lapsed row do not prevent it: nothing unreviewed is
// at their place.
func (p Progress) Done() bool {
	return p.Complete && !p.Torn && !p.Stale && p.NotExamined == 0 && p.Reviewed == p.Total
}

func (p Progress) String() string {
	s := fmt.Sprintf("%d of %d items reviewed", p.Reviewed, p.Total)
	if p.Unmarkable > 0 {
		s += fmt.Sprintf(" (%d cannot be marked)", p.Unmarkable)
	}
	if p.Complete && p.Total == 0 && p.Lapsed == 0 {
		s = "nothing to review" // what is outside the count, and a torn read, still said
	}
	if p.Internals > 0 {
		s += fmt.Sprintf("; %d .git changed (%s)", p.Internals, claim.Internals)
	}
	if p.NotExamined > 0 {
		s += "; " + claim.NotExaminedCount(p.NotExamined)
	}
	if !p.Complete || p.Total > 0 || p.Lapsed > 0 {
		s += fmt.Sprintf("; %d lapsed marks", p.Lapsed)
	}
	if p.Lapsed > 0 {
		s += fmt.Sprintf(" (%d on %d unreviewed items, %d listed)", p.LapsedOnItems, p.LapsedItems, p.LapsedListed)
	}
	if p.Torn {
		s += "; the working tree changed while it was read"
	}
	if !p.Complete {
		return claim.NotCovered + " (" + s + ")"
	}
	return s
}

// IgnoredGroups groups the ignored paths of a change set for its one line:
// folders left out whole and folders with paths left out one by one
// first (largest first; a folder left out whole counts as largest, its
// size unknown), then by name; files outside any ignored folder last.
func IgnoredGroups(paths []changeset.IgnoredPath) []claim.IgnoredGroup {
	at := map[string]int{}
	var out []claim.IgnoredGroup
	loose := claim.IgnoredGroup{}
	for _, p := range paths {
		if p.Group == "" {
			loose.Files++
			continue
		}
		i, ok := at[p.Group]
		if !ok {
			i = len(out)
			at[p.Group] = i
			out = append(out, claim.IgnoredGroup{Name: p.Group})
		}
		switch g := &out[i]; {
		case p.Path == p.Group:
			g.Whole = true
		case strings.HasSuffix(p.Path, "/"):
			g.Folders++
		default:
			g.Files++
		}
	}
	slices.SortFunc(out, func(a, b claim.IgnoredGroup) int {
		ua, ub := a.Whole || a.Folders > 0, b.Whole || b.Folders > 0
		switch {
		case ua != ub:
			if ua {
				return -1
			}
			return 1
		case a.Files != b.Files:
			return b.Files - a.Files
		}
		return strings.Compare(a.Name, b.Name)
	})
	if loose.Files > 0 {
		out = append(out, loose)
	}
	return out
}

// dropIgnoredMarks leaves out the marks recorded on what is now ignored (an
// ignored item of an earlier editor, or a path the change set left out as
// ignored): they lapse quietly, shown nowhere and not counted. The store
// keeps them.
func dropIgnoredMarks(marks []Mark, ignored []changeset.IgnoredPath) []Mark {
	files, dirs := map[string]bool{}, map[string]bool{}
	for _, p := range ignored {
		if strings.HasSuffix(p.Path, "/") {
			dirs[p.Path] = true
		} else {
			files[p.Path] = true
		}
	}
	gone := func(p string) bool {
		if p == "" {
			return false
		}
		if files[p] || dirs[p] {
			return true
		}
		for i := strings.IndexByte(p, '/'); i >= 0 && i < len(p)-1; {
			if dirs[p[:i+1]] {
				return true
			}
			j := strings.IndexByte(p[i+1:], '/')
			if j < 0 {
				break
			}
			i += 1 + j
		}
		return false
	}
	out := marks[:0:0]
	for _, m := range marks {
		at := m.Place.NewPath
		if at == "" {
			at = m.Place.OldPath
		}
		if m.Place.Kind == changeset.KindIgnored || gone(at) {
			continue
		}
		out = append(out, m)
	}
	return out
}

// lapsedRowAt is the index where withLapsedRow puts the lapsed marks' row:
// past every row but a last LapsedRow and a last IgnoredRow.
func lapsedRowAt(rows []Row) int {
	n := len(rows)
	if n > 0 {
		if _, ok := rows[n-1].(*IgnoredRow); ok {
			n--
		}
	}
	if n > 0 {
		if _, ok := rows[n-1].(*LapsedRow); ok {
			n--
		}
	}
	return n
}

// withLapsedRow is rows with its lapsed row (the last row, or the one
// before a last IgnoredRow) replaced by one listing listed, or removed
// when listed is empty: the ignored line stays the document's last row.
func withLapsedRow(rows []Row, listed []Mark) []Row {
	var tail []Row
	if n := len(rows); n > 0 {
		if _, ok := rows[n-1].(*IgnoredRow); ok {
			tail, rows = []Row{rows[n-1]}, rows[:n-1]
		}
	}
	if n := len(rows); n > 0 {
		if _, ok := rows[n-1].(*LapsedRow); ok {
			rows = rows[:n-1]
		}
	}
	if len(listed) > 0 {
		rows = append(rows, &LapsedRow{Marks: listed, Count: len(listed)})
	}
	return append(rows, tail...)
}

// FileLines is the lines the items of the file titled title add and
// remove, all of them, whatever lane or section run they are in (R114: a
// file's header says +N -M).
func (d *Doc) FileLines(title string) (added, removed int) {
	if d == nil || d.fr == nil {
		return 0, 0
	}
	n := d.fr.lines[title]
	return n[0], n[1]
}

// SectionSize is how many items and files section sec has (its
// SectionHeader's counts, which no mark changes): worked out once a build.
func (d *Doc) SectionSize(sec Section) (items, files int) {
	if d == nil || d.fr == nil {
		return 0, 0
	}
	n := d.fr.sizes[sec]
	return n[0], n[1]
}

// FileContents is the content ids of the items of the file titled title,
// every run of it, in the order shown: worked out once a build, shared by
// the documents its marks make.
func (d *Doc) FileContents(title string) []ContentID {
	if d == nil || d.fr == nil {
		return nil
	}
	return d.fr.files[title]
}

// TargetSpan is one non-empty line hunk of an item in its target file:
// 0-based inclusive target lines [First, Last] and target byte range
// [Off, Off+Len). Pure deletions (len(Part.New) == 0) own no target lines
// and produce no span.
type TargetSpan struct {
	First, Last int
	Off, Len    int
	Content     ContentID
}

type targetSpanBound struct {
	span TargetSpan
	ok   bool
}

type fileTargetSpans struct {
	byStart []TargetSpan         // sorted by (First, Last, Off, Len, Content)
	prefMax [][2]targetSpanBound // top 2 distinct-item max Last over byStart[0..i]
	byEnd   []TargetSpan         // sorted by (Last, First, Off, Len, Content)
	suffMin [][2]targetSpanBound // top 2 distinct-item min First over byEnd[i..]
}

func cmpTargetSpanStart(a, b TargetSpan) int {
	if c := cmp.Compare(a.First, b.First); c != 0 {
		return c
	}
	if c := cmp.Compare(a.Last, b.Last); c != 0 {
		return c
	}
	if c := cmp.Compare(a.Off, b.Off); c != 0 {
		return c
	}
	if c := cmp.Compare(a.Len, b.Len); c != 0 {
		return c
	}
	return bytes.Compare(a.Content[:], b.Content[:])
}

func cmpTargetSpanEnd(a, b TargetSpan) int {
	if c := cmp.Compare(a.Last, b.Last); c != 0 {
		return c
	}
	if c := cmp.Compare(a.First, b.First); c != 0 {
		return c
	}
	if c := cmp.Compare(a.Off, b.Off); c != 0 {
		return c
	}
	if c := cmp.Compare(a.Len, b.Len); c != 0 {
		return c
	}
	return bytes.Compare(a.Content[:], b.Content[:])
}

// baseRemSpan is one removed base byte span [Start, End) belonging to item
// Content in a multi-item target file. Pure is true when the part is a pure
// deletion (len(New) == 0, len(Old) > 0).
type baseRemSpan struct {
	Start, End int
	Content    ContentID
	Pure       bool
}

func cmpBaseRemSpan(a, b baseRemSpan) int {
	if c := cmp.Compare(a.Start, b.Start); c != 0 {
		return c
	}
	if c := cmp.Compare(a.End, b.End); c != 0 {
		return c
	}
	return bytes.Compare(a.Content[:], b.Content[:])
}

// buildTargetSpans indexes the non-empty target line hunks and removed base
// byte spans of every file with at least two items, once per build off the UI
// goroutine. Pure deletions (len(pt.New) == 0) own no target lines and are
// omitted from target spans so their anchor line stays available as context to
// neighbouring items, while baseRems records them so neighbouring excerpts do
// not repeat their removed rows.
func buildTargetSpans(built []*Item) (map[string]*fileTargetSpans, map[string][]baseRemSpan) {
	counts := make(map[string]int)
	for _, it := range built {
		if it != nil && it.NewPath != "" {
			counts[it.NewPath]++
		}
	}
	var perFile map[string][]TargetSpan
	var remPerFile map[string][]baseRemSpan
	for _, it := range built {
		if it == nil || it.NewPath == "" || counts[it.NewPath] < 2 {
			continue
		}
		for e := range it.Excerpts {
			for p := range it.Excerpts[e].Parts {
				pt := &it.Excerpts[e].Parts[p]
				if !pt.Lines {
					continue
				}
				if len(pt.Old) > 0 {
					if remPerFile == nil {
						remPerFile = make(map[string][]baseRemSpan)
					}
					remPerFile[it.NewPath] = append(remPerFile[it.NewPath], baseRemSpan{
						Start:   pt.BaseOff,
						End:     pt.BaseOff + len(pt.Old),
						Content: it.Content,
						Pure:    len(pt.New) == 0,
					})
				}
				if len(pt.New) == 0 {
					continue
				}
				n := lineCount(pt.New)
				if n <= 0 {
					continue
				}
				if perFile == nil {
					perFile = make(map[string][]TargetSpan)
				}
				perFile[it.NewPath] = append(perFile[it.NewPath], TargetSpan{
					First:   pt.TargetLine,
					Last:    pt.TargetLine + n - 1,
					Off:     pt.TargetOff,
					Len:     len(pt.New),
					Content: it.Content,
				})
			}
		}
	}
	var out map[string]*fileTargetSpans
	if len(perFile) > 0 {
		out = make(map[string]*fileTargetSpans, len(perFile))
		for path, all := range perFile {
			out[path] = indexTargetSpans(all)
		}
	}
	for _, rs := range remPerFile {
		slices.SortFunc(rs, cmpBaseRemSpan)
	}
	return out, remPerFile
}

func indexTargetSpans(all []TargetSpan) *fileTargetSpans {
	n := len(all)
	byStart := slices.Clone(all)
	slices.SortFunc(byStart, cmpTargetSpanStart)
	prefMax := make([][2]targetSpanBound, n)
	var cur [2]targetSpanBound
	for i, sp := range byStart {
		if !cur[0].ok || sp.Last > cur[0].span.Last {
			if cur[0].ok && cur[0].span.Content != sp.Content {
				cur[1] = cur[0]
			}
			cur[0] = targetSpanBound{span: sp, ok: true}
		} else if cur[0].span.Content != sp.Content && (!cur[1].ok || sp.Last > cur[1].span.Last) {
			cur[1] = targetSpanBound{span: sp, ok: true}
		}
		prefMax[i] = cur
	}
	byEnd := all
	slices.SortFunc(byEnd, cmpTargetSpanEnd)
	suffMin := make([][2]targetSpanBound, n)
	cur = [2]targetSpanBound{}
	for i := n - 1; i >= 0; i-- {
		sp := byEnd[i]
		if !cur[0].ok || sp.First < cur[0].span.First {
			if cur[0].ok && cur[0].span.Content != sp.Content {
				cur[1] = cur[0]
			}
			cur[0] = targetSpanBound{span: sp, ok: true}
		} else if cur[0].span.Content != sp.Content && (!cur[1].ok || sp.First < cur[1].span.First) {
			cur[1] = targetSpanBound{span: sp, ok: true}
		}
		suffMin[i] = cur
	}
	return &fileTargetSpans{byStart: byStart, prefMax: prefMax, byEnd: byEnd, suffMin: suffMin}
}

func (fs *fileTargetSpans) prevBefore(line int, self ContentID) (TargetSpan, bool) {
	if fs == nil || len(fs.byStart) == 0 {
		return TargetSpan{}, false
	}
	k := sort.Search(len(fs.byStart), func(i int) bool { return fs.byStart[i].First >= line })
	if k == 0 {
		return TargetSpan{}, false
	}
	p := fs.prefMax[k-1]
	if p[0].ok && p[0].span.Content != self {
		return p[0].span, true
	}
	if p[1].ok {
		return p[1].span, true
	}
	return TargetSpan{}, false
}

func (fs *fileTargetSpans) nextAtOrAfter(line int, self ContentID) (TargetSpan, bool) {
	if fs == nil || len(fs.byEnd) == 0 {
		return TargetSpan{}, false
	}
	k := sort.Search(len(fs.byEnd), func(i int) bool { return fs.byEnd[i].Last >= line })
	if k >= len(fs.byEnd) {
		return TargetSpan{}, false
	}
	p := fs.suffMin[k]
	if p[0].ok && p[0].span.Content != self {
		return p[0].span, true
	}
	if p[1].ok {
		return p[1].span, true
	}
	return TargetSpan{}, false
}

// NeighbourSpans returns, for target file path and 0-based inclusive target
// line range [lo, hi] belonging to item self, the nearest non-empty target
// spans of other items before lo (maximizing Last) and at or after hi
// (minimizing First), in O(log K).
func (d *Doc) NeighbourSpans(path string, lo, hi int, self ContentID) (prev TargetSpan, hasPrev bool, next TargetSpan, hasNext bool) {
	if d == nil || d.fr == nil || len(d.fr.spans) == 0 {
		return TargetSpan{}, false, TargetSpan{}, false
	}
	fs := d.fr.spans[path]
	if fs == nil {
		return TargetSpan{}, false, TargetSpan{}, false
	}
	prev, hasPrev = fs.prevBefore(lo, self)
	next, hasNext = fs.nextAtOrAfter(hi, self)
	return prev, hasPrev, next, hasNext
}

// HasNeighbourBetween reports whether another item has a non-empty target line
// span between target lines from and to in path. When fromEmpty is true (the
// preceding part is a pure deletion anchored on line from), a neighbour span
// covering line from itself counts as between them.
func (d *Doc) HasNeighbourBetween(path string, from, to int, fromEmpty bool, self ContentID) bool {
	if (!fromEmpty && to <= from+1) || (fromEmpty && to <= from) {
		return false
	}
	if d == nil || d.fr == nil || len(d.fr.spans) == 0 {
		return false
	}
	fs := d.fr.spans[path]
	if fs == nil {
		return false
	}
	prev, ok := fs.prevBefore(to, self)
	return ok && (prev.Last > from || (fromEmpty && prev.Last >= from))
}

// OtherRemovedCovers reports whether raw base byte span [start, end) of target
// file path is tiled exactly by whole removed hunks of other items
// (Content != self) in d, each starting at the previous end and ending at or
// before end. When pureOnly is true, only pure-deletion parts
// (len(New)==0, len(Old)>0) count. O(log K + covering parts).
func (d *Doc) OtherRemovedCovers(path string, start, end int, self ContentID, pureOnly bool) bool {
	if d == nil || d.fr == nil || start >= end {
		return false
	}
	rems := d.fr.baseRems[path]
	if len(rems) == 0 {
		return false
	}
	i := sort.Search(len(rems), func(i int) bool { return rems[i].Start >= start })
	covered := start
	for ; i < len(rems) && rems[i].Start < end; i++ {
		sp := rems[i]
		if sp.Content == self || (pureOnly && !sp.Pure) {
			continue
		}
		if sp.Start != covered || sp.End > end {
			return false
		}
		covered = sp.End
		if covered == end {
			return true
		}
	}
	return covered == end
}
