package reviewdoc

import (
	"bytes"
	"cmp"
	"slices"
	"sync"
	"time"
)

// Mark records that a reader marked an item reviewed. It binds to content:
// Content, Old and New are the item's, as shown when it was marked.
type Mark struct {
	// Scope is the base the item was a change of (see Scope).
	Scope   string
	Content ContentID
	// Old and New are the digests of the old and new bytes shown.
	Old, New Digest
	// Place and Title say where the item was, to show the mark as lapsed
	// if its content is gone. They never decide whether the mark applies.
	Place Place
	Title string
	At    time.Time
	// Repeat is the content id of the exemplar when the mark was recorded
	// for a folded member of a repeat row, before ruling R37 (zero
	// otherwise): the reader saw the exemplar's text and this item's
	// values, not this item's bytes. Nothing folds and nothing sets it
	// now. Since a mark is taken only from bytes shown, such a mark never
	// applies (FromFold): it is lapsed, and said so once on its item,
	// which is unreviewed again. The exemplar's own mark (shown, Repeat
	// zero) stands.
	Repeat ContentID
}

// Store holds marks. The editor's client owns it, out of reach of the
// machine under review; this package only reads and writes through it.
// Implementations must be safe for concurrent use.
type Store interface {
	// Marks returns every mark recorded for scope.
	Marks(scope string) ([]Mark, error)
	// Put records m, replacing a mark with the same scope and content.
	Put(m Mark) error
	// Delete removes the mark with the given scope and content. Removing
	// a mark that is not there is not an error.
	Delete(scope string, content ContentID) error
}

// RecentScopeStore is an optional Store capability that returns the scope
// whose marks were written most recently (by Mark.At), or "" when no marks
// exist. Used on Open to carry marks across a reopen after a base move (R25a)
// with zero new stored fields.
type RecentScopeStore interface {
	RecentScope() (string, error)
}

// OtherScopeDigestDeleter is an optional Store capability that removes every
// stored non-fold mark in scopes other than exceptScope whose Old and New
// digests (and paths, when present on the mark) match. Used by Unmark and
// UnmarkAll so an untick is durable across base moves and reopens (R25a).
type OtherScopeDigestDeleter interface {
	DeleteOtherScopesByDigest(exceptScope string, old, new Digest, oldPath, newPath string) error
}

func recentScope(marks []Mark) string {
	var bestScope string
	var bestAt time.Time
	for _, m := range marks {
		if m.Scope == "" || m.FromFold() {
			continue
		}
		if bestScope == "" || !m.At.Before(bestAt) {
			bestScope, bestAt = m.Scope, m.At
		}
	}
	return bestScope
}

// Behind is a Store that writes behind its callers (FileStore): a change
// returns at once, and the disk is written later, off the caller's thread.
type Behind interface {
	Store
	// Flush waits, at most wait, until every change made so far is
	// written, and says what is not (ErrMarksNotWritten).
	Flush(wait time.Duration) error
	// Failure is a write's failure, once per run of failing writes; nil
	// otherwise. It does no I/O.
	Failure() error
	// OnFailure calls fn (it must not block) when a run of failing writes
	// begins, so the failure is said without waiting for a key; stop ends
	// it.
	OnFailure(fn func()) (stop func())
}

// FlushWait bounds the wait for the marks at Close and Sleep: a disk that
// does not answer does not hold them longer; what is not written is said.
const FlushWait = time.Second

// MemStore is a Store in memory.
type MemStore struct {
	mu    sync.Mutex
	marks []Mark
}

// NewMemStore returns an empty store.
func NewMemStore() *MemStore { return &MemStore{} }

func (s *MemStore) Marks(scope string) ([]Mark, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []Mark
	for _, m := range s.marks {
		if m.Scope == scope {
			out = append(out, m)
		}
	}
	return out, nil
}

// RecentScope returns the scope whose marks were written most recently.
func (s *MemStore) RecentScope() (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return recentScope(s.marks), nil
}

func (s *MemStore) Put(m Mark) error { return s.PutAll([]Mark{m}) }

// PutAll records each of ms as Put does (BatchStore).
func (s *MemStore) PutAll(ms []Mark) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.marks = putMarks(s.marks, ms)
	return nil
}

func (s *MemStore) Delete(scope string, content ContentID) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.marks = deleteMark(s.marks, scope, content)
	return nil
}

// DeleteOtherScopesByDigest removes matching non-fold marks in every scope
// other than exceptScope (OtherScopeDigestDeleter).
func (s *MemStore) DeleteOtherScopesByDigest(exceptScope string, old, new Digest, oldPath, newPath string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.marks = deleteOtherScopesByDigest(s.marks, exceptScope, old, new, oldPath, newPath)
	return nil
}

// putMarks puts each of ms into marks in place of the first mark with its
// scope and content, or at the end: one pass, however many there are.
func putMarks(marks, ms []Mark) []Mark {
	if len(ms) <= 4 { // one mark: a scan, no index built
	next:
		for _, m := range ms {
			for i := range marks {
				if marks[i].Content == m.Content && marks[i].Scope == m.Scope {
					marks[i] = m
					continue next
				}
			}
			marks = append(marks, m)
		}
		return marks
	}
	key := func(m Mark) string { return string(m.Content[:]) + m.Scope } // the id has a fixed length
	at := make(map[string]int, len(marks))
	for i := len(marks) - 1; i >= 0; i-- {
		at[key(marks[i])] = i
	}
	for _, m := range ms {
		k := key(m)
		if i, ok := at[k]; ok {
			marks[i] = m
			continue
		}
		at[k] = len(marks)
		marks = append(marks, m)
	}
	return marks
}

func deleteMark(marks []Mark, scope string, content ContentID) []Mark {
	return slices.DeleteFunc(marks, func(m Mark) bool { return m.Scope == scope && m.Content == content })
}

func deleteOtherScopesByDigest(marks []Mark, exceptScope string, old, new Digest, oldPath, newPath string) []Mark {
	return slices.DeleteFunc(marks, func(m Mark) bool {
		if m.Scope == exceptScope || m.FromFold() || m.Old != old || m.New != new {
			return false
		}
		if m.Place.OldPath != "" || m.Place.NewPath != "" {
			return m.Place.OldPath == oldPath && m.Place.NewPath == newPath
		}
		return true
	})
}

// FromFold reports whether m was recorded while its item was folded under
// another item's text (before ruling R37): its own bytes were never shown,
// so it applies to no item. The exemplar's mark was never one: it was
// taken on the exemplar's own row, with Repeat zero.
func (m *Mark) FromFold() bool { return m.Repeat != (ContentID{}) }

// cleanMarks returns the marks of scope, one per content id, in content id
// order, so that everything derived from them is deterministic. Of several
// marks with one content id the first is kept.
func cleanMarks(marks []Mark, scope string) []Mark {
	out := make([]Mark, 0, len(marks))
	seen := make(map[ContentID]bool)
	for _, m := range marks {
		if m.Scope != scope || seen[m.Content] {
			continue
		}
		seen[m.Content] = true
		out = append(out, m)
	}
	slices.SortFunc(out, func(a, b Mark) int { return bytes.Compare(a.Content[:], b.Content[:]) })
	return out
}

// The state machine of a stored mark m of the document's scope and the
// items, decided here and nowhere else:
//
//	m applies to item i   i.Content == m.Content, the side digests are
//	                      equal, i can be marked, and m was not recorded
//	                      while i was folded (FromFold). Then i is
//	                      Reviewed.
//	                      At most one item has a given content id.
//	m is lapsed           it applies to no item. It is near item i when
//	                      Place.near holds for their places.
//	  flagging            m is near at least one item that is not marked:
//	                      it is in Item.Lapsed of each such item, whose
//	                      state is then Lapsed (Unmarkable stays so).
//	  listed              m is near no such item (nothing is near, or
//	                      everything near has been marked): it is in the
//	                      LapsedRow.
//
// Every stored mark is in exactly one of: applies, flagging, listed. A
// lapsed mark leaves the store by Session.Dismiss, or by a mark of an item
// it is near once every other item near it is reviewed.

// placeIndex finds the items near a place without comparing every pair.
type placeIndex struct {
	byOld, byNew map[string]*placeBucket
}

type placeBucket struct {
	meta  []*Item // items without line hunks
	hunks []*Item // items with line hunks, by Place.Start
	// ranges indexes the hunks' base ranges (spans).
	ranges *spans
	places map[*Item]Place
}

func newPlaceIndex(items []*Item) *placeIndex {
	ix := &placeIndex{byOld: map[string]*placeBucket{}, byNew: map[string]*placeBucket{}}
	add := func(m map[string]*placeBucket, path string, it *Item, p Place) {
		if path == "" {
			return
		}
		b := m[path]
		if b == nil {
			b = &placeBucket{places: map[*Item]Place{}}
			m[path] = b
		}
		b.places[it] = p
		if p.Hunks {
			b.hunks = append(b.hunks, it)
		} else {
			b.meta = append(b.meta, it)
		}
	}
	for _, it := range items {
		p := it.place()
		add(ix.byOld, p.OldPath, it, p)
		add(ix.byNew, p.NewPath, it, p)
	}
	for _, m := range []map[string]*placeBucket{ix.byOld, ix.byNew} {
		for _, b := range m {
			slices.SortStableFunc(b.hunks, func(x, y *Item) int { return cmp.Compare(b.places[x].Start, b.places[y].Start) })
			starts, ends := make([]int, len(b.hunks)), make([]int, len(b.hunks))
			for i, it := range b.hunks {
				starts[i], ends[i] = b.places[it].Start, b.places[it].End
			}
			b.ranges = newSpans(starts, ends)
		}
	}
	return ix
}

// near calls yield for every item near p, each once, and returns how many
// items it examined to find them (tests count this to prove the search
// does not read every item).
func (ix *placeIndex) near(p Place, yield func(*Item)) (examined int) {
	var first *placeBucket
	for n, b := range []*placeBucket{ix.byOld[p.OldPath], ix.byNew[p.NewPath]} {
		if b == nil || (n == 0 && p.OldPath == "") || (n == 1 && p.NewPath == "") {
			continue
		}
		visit := func(it *Item) {
			examined++
			// An item in both buckets is reported from the first only.
			if first != nil && first != b {
				if _, dup := first.places[it]; dup {
					return
				}
			}
			if p.near(b.places[it]) {
				yield(it)
			}
		}
		if !p.Hunks {
			for _, it := range b.meta {
				visit(it)
			}
		} else {
			// Items starting at or before p.End, back to where no earlier
			// item can still reach p.Start.
			// the items whose base range overlaps p's (spans: bounded by
			// the answer, whatever the ranges)
			b.ranges.overlap(p.Start, p.End, func(i int) { visit(b.hunks[i]) })
		}
		if first == nil {
			first = b
		}
	}
	return examined
}

// resolved is what the marks of a scope mean for a list of items.
type resolved struct {
	state  map[*Item]State
	mark   map[*Item]*Mark
	lapsed map[*Item][]Mark
	// listed are the lapsed marks near no unreviewed item.
	listed []Mark
	// lapsedMarks counts marks that apply to no item; flagging those of
	// them shown on items.
	lapsedMarks, flagging int
	index                 *placeIndex
	// examined is the number of items the near searches read, summed over
	// the lapsed marks; tests count it instead of timing resolve.
	examined int
}

// resolve decides, for marks as cleanMarks returns them, which item each
// applies to and where each lapsed one is shown. It writes nothing.
func resolve(items []*Item, marks []Mark) resolved {
	r := resolved{state: map[*Item]State{}, mark: map[*Item]*Mark{}, lapsed: map[*Item][]Mark{}}
	byContent := make(map[ContentID]*Item, len(items))
	for _, it := range items {
		byContent[it.Content] = it
	}
	var lapsed []*Mark
	for i := range marks {
		m := &marks[i]
		if it := byContent[m.Content]; it != nil && it.Unmarkable == "" && m.Old == it.Old && m.New == it.New && !m.FromFold() {
			r.state[it] = Reviewed
			r.mark[it] = m
			continue
		}
		lapsed = append(lapsed, m)
	}
	r.lapsedMarks = len(lapsed)
	r.index = newPlaceIndex(items)
	for _, m := range lapsed {
		flagged := false
		r.examined += r.index.near(m.Place, func(it *Item) {
			if r.state[it] != Reviewed {
				r.lapsed[it] = append(r.lapsed[it], *m)
				flagged = true
			}
		})
		if flagged {
			r.flagging++
		} else {
			r.listed = append(r.listed, *m)
		}
	}
	for _, it := range items {
		switch {
		case it.Unmarkable != "":
			r.state[it] = Unmarkable
		case r.state[it] == Reviewed:
		case len(r.lapsed[it]) > 0:
			r.state[it] = Lapsed
		default:
			r.state[it] = Unreviewed
		}
	}
	return r
}
