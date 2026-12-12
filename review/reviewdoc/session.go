package reviewdoc

import (
	"bytes"
	"errors"
	"fmt"
	"maps"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/somefunprojects/kaagaz/review/gounits"
	"github.com/somefunprojects/kaagaz/review/ledger"
	"github.com/somefunprojects/kaagaz/review/wsfacts"
)

// Errors of Session.Mark, Unmark and Dismiss.
var (
	// ErrNotShown: the current document does not show an item with that
	// content id (there is none, or it is collapsed), so the reader
	// cannot have been looking at it.
	ErrNotShown = errors.New("reviewdoc: no item with that content is shown")
	// ErrUnmarkable: the item's content is unknown.
	ErrUnmarkable = errors.New("reviewdoc: the item cannot be marked")
	// ErrNotLapsed: Dismiss was asked to remove a mark that still applies
	// (use Unmark) or that is not stored.
	ErrNotLapsed = errors.New("reviewdoc: no lapsed mark with that content")
)

// Session is a review in progress: a ledger, a mark store and the document
// built from both. It is safe for concurrent use; Doc returns immutable
// documents.
//
// A build (Open, Reload, ReloadWith, SetOptions) derives every item: the
// expensive part, done without the session's lock, so Doc and a mark never
// wait for it; a mark made meanwhile is recorded on the document shown and
// carried into the new one when it is in. A mark settles only the items
// its marks decide (local) and never reads the store.
type Session struct {
	// build is held by one build at a time, while it derives. No mark and
	// no Doc takes it.
	build sync.Mutex
	// mu guards the fields below, held for work in memory only.
	mu    sync.Mutex
	store Store
	opt   Options
	l     *ledger.Ledger
	doc   atomic.Pointer[Doc]
	// pm indexes doc's marks by path (pathMarks): from each build to the
	// next.
	pm *pathMarks
	// gen counts the changes of stored marks the session made; while builds
	// run (builds > 0), log keeps them, for a build to carry in the ones
	// made after it read the store.
	gen    uint64
	builds int
	log    []markChange
	// carriedFrom is the prior scope carried from on initial Open ("" if none).
	carriedFrom string
	// Now stamps marks. Tests replace it.
	now func() time.Time
}

// CarriedFrom returns the prior scope that Open carried marks from when the
// base moved while the editor was closed, or "" if no reopen carry occurred.
func (s *Session) CarriedFrom() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.carriedFrom
}

// markChange is one change of a stored mark the session made: put (a
// mark) or removed (nil).
type markChange struct {
	gen     uint64
	scope   string
	content ContentID
	put     *Mark
}

// Open builds the document of ledger l with the marks store holds.
func Open(store Store, l *ledger.Ledger, o Options) (*Session, error) {
	if store == nil {
		return nil, errors.New("reviewdoc: no mark store")
	}
	s := &Session{store: store, opt: o, l: l, now: time.Now}
	s.build.Lock()
	defer s.build.Unlock()
	if err := s.rebuild(l, o); err != nil {
		return nil, err
	}
	return s, nil
}

// rebuild reads the marks of l's scope from the store and builds the
// document of l and o again, without holding s.mu but at its ends; with
// it in, l and o are the session's. The caller holds s.build. On error
// nothing changes.
func (s *Session) rebuild(l *ledger.Ledger, o Options) error {
	if l == nil || l.ChangeSet == nil {
		return errors.New("reviewdoc: no ledger")
	}
	scope, err := Scope(l.ChangeSet)
	if err != nil {
		return err
	}
	s.mu.Lock()
	since := s.gen
	s.builds++
	var prevScope string
	wasNil := false
	if prev := s.doc.Load(); prev != nil {
		prevScope = prev.Scope
	} else {
		wasNil = true
	}
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		if s.builds--; s.builds == 0 {
			s.log = nil
		}
		s.mu.Unlock()
	}()
	marks, err := s.store.Marks(scope)
	if err != nil {
		return fmt.Errorf("reviewdoc: reading marks: %w", err)
	}
	if prevScope == "" && o.CarryFromStore {
		if rs, ok := s.store.(RecentScopeStore); ok {
			if last, rerr := rs.RecentScope(); rerr == nil && last != "" && last != scope {
				prevScope = last
			}
		}
	}
	items, err := derive(l, scope, o)
	if err != nil {
		return err
	}
	var oldToNew map[ContentID]*Item
	reopenCarriedFrom := ""
	if prevScope != "" && prevScope != scope {
		prevMarks, err := s.store.Marks(prevScope)
		if err != nil {
			return fmt.Errorf("reviewdoc: reading previous marks: %w", err)
		}
		var carried []Mark
		carried, oldToNew = carryMarks(prevScope, scope, prevMarks, marks, items, s.now().UTC().Truncate(time.Second))
		if len(carried) > 0 {
			if err := s.putMarks(carried); err != nil {
				return fmt.Errorf("reviewdoc: carrying marks: %w", err)
			}
			marks = append(marks, carried...)
			if wasNil {
				reopenCarriedFrom = prevScope
			}
		}
	}
	o.Analyses = nil // one load's, used up by derive; no document keeps it
	d := assemble(l, scope, items, marks, o)
	s.mu.Lock()
	defer s.mu.Unlock()
	// The marks made since the store was read: they may be in what it
	// returned already; putting and removing them again is the same.
	ch := map[ContentID]*Mark{}
	for _, c := range s.log {
		if c.gen <= since {
			continue
		}
		switch {
		case c.scope == scope:
			ch[c.content] = c.put
		case prevScope != "" && prevScope != scope && c.scope == prevScope:
			it := oldToNew[c.content]
			if it == nil || it.Unmarkable != "" {
				continue
			}
			if c.put != nil {
				if !c.put.FromFold() && c.put.Old == it.Old && c.put.New == it.New {
					cm := *c.put
					cm.Scope = scope
					cm.Content = it.Content
					cm.At = s.now().UTC().Truncate(time.Second)
					if s.store.Put(cm) == nil {
						ch[it.Content] = &cm
					}
				}
			} else if findMark(d.Marks, it.Content) != nil || ch[it.Content] != nil {
				if s.store.Delete(scope, it.Content) == nil {
					ch[it.Content] = nil
				}
			}
		}
	}
	pm := indexMarks(d.Marks)
	if len(ch) > 0 {
		d, pm = changed(d, pm, ch)
	}
	s.l, s.opt, s.pm = l, o, pm
	if reopenCarriedFrom != "" {
		s.carriedFrom = reopenCarriedFrom
	}
	s.doc.Store(d)
	return nil
}

// carryMarks finds marks from prevScope whose Content (computed in prevScope),
// Old and New digests all match an item of the new scope, and returns copies
// re-keyed to newScope (skipping items already marked in newScope, unmarkable
// items, and folded marks). oldToNew maps each markable new item's prevScope
// ContentID to that item for replaying concurrent marks made during rebuild.
func carryMarks(prevScope, newScope string, prevMarks, newMarks []Mark, items []*Item, at time.Time) ([]Mark, map[ContentID]*Item) {
	prevClean := cleanMarks(prevMarks, prevScope)
	prevByContent := make(map[ContentID]Mark, len(prevClean))
	for _, m := range prevClean {
		prevByContent[m.Content] = m
	}
	haveNew := make(map[ContentID]bool, len(newMarks))
	for _, m := range cleanMarks(newMarks, newScope) {
		haveNew[m.Content] = true
	}
	oldToNew := make(map[ContentID]*Item, len(items))
	var carried []Mark
	for _, it := range items {
		if it.Unmarkable != "" {
			continue
		}
		oldCID, _, _ := hashContent(prevScope, it.OldPath, it.NewPath, it.Excerpts)
		oldToNew[oldCID] = it
		m, ok := prevByContent[oldCID]
		if !ok || m.FromFold() || m.Old != it.Old || m.New != it.New {
			continue
		}
		if haveNew[it.Content] {
			continue
		}
		cm := m
		cm.Scope = newScope
		cm.Content = it.Content
		cm.At = at
		carried = append(carried, cm)
	}
	return carried, oldToNew
}

func (s *Session) putMarks(ms []Mark) error {
	if b, ok := s.store.(BatchStore); ok && len(ms) > 1 {
		return b.PutAll(ms)
	}
	for _, m := range ms {
		if err := s.store.Put(m); err != nil {
			return err
		}
	}
	return nil
}

// changed is d with the stored marks ch changed (put, or removed: nil),
// and the index of its marks; pm (d's) becomes the new document's.
func changed(d *Doc, pm *pathMarks, ch map[ContentID]*Mark) (*Doc, *pathMarks) {
	was := make(map[ContentID]*Mark, len(ch))
	for c := range ch {
		was[c] = findMark(d.Marks, c)
	}
	marks := withChanges(d.Marks, ch)
	if !d.fr.local {
		nd := rebuilt(d, marks, d.fr.opt)
		return nd, indexMarks(nd.Marks)
	}
	for _, m := range was {
		if m != nil {
			pm.remove(m)
		}
	}
	for c := range ch {
		if m := findMark(marks, c); m != nil {
			pm.add(m)
		}
	}
	return local(d, marks, pm, was), pm
}

// apply records changes of stored marks the store has taken (puts, then
// the removals dels) in the session's document. The caller holds s.mu.
func (s *Session) apply(puts []Mark, dels []ContentID) {
	d := s.doc.Load()
	ch := map[ContentID]*Mark{}
	note := func(c ContentID, m *Mark) {
		ch[c] = m
		s.gen++
		if s.builds > 0 {
			s.log = append(s.log, markChange{gen: s.gen, scope: d.Scope, content: c, put: m})
		}
	}
	for i := range puts {
		if m := puts[i]; m.Scope == d.Scope {
			note(m.Content, &m)
		}
	}
	for _, c := range dels {
		note(c, nil)
	}
	if len(ch) == 0 {
		return
	}
	nd, pm := changed(d, s.pm, ch)
	s.pm = pm
	s.doc.Store(nd)
}

// Doc returns the current document. It never waits for a build.
func (s *Session) Doc() *Doc { return s.doc.Load() }

// Mark records the reader's mark (a tick) of the item whose content id is
// c, as they saw it (P5). It fails with ErrNotShown unless the current
// document shows that item expanded, every byte of it, in an item row: an
// item collapsed into a placeholder was not shown and cannot be marked.
// A mark is never refused for what the screen did or did not show (rulings
// R55, R115).
//
// Lapsed marks at the item's place are superseded and removed once every
// other item at their place is reviewed. Marking a reviewed item again
// changes nothing else.
func (s *Session) Mark(c ContentID) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	d := s.doc.Load()
	if err := markable(d, c); err != nil {
		return err
	}
	it, _ := d.Item(c)
	var ms []Mark
	if it.State != Reviewed {
		ms = append(ms, newMark(d, it, s.now()))
	}
	_, err := s.record(d, ms, map[*Item]bool{it: true})
	return err
}

// markable fails as Mark does unless document d shows item c expanded and
// c can be marked. A failed coverage check refuses nothing (ruling R55).
func markable(d *Doc, c ContentID) error {
	it, ok := d.Item(c)
	if !ok {
		return ErrNotShown
	}
	if !d.Shown(c) {
		return fmt.Errorf("%w: it is collapsed", ErrNotShown)
	}
	if it.Unmarkable != "" {
		return fmt.Errorf("%w: %s", ErrUnmarkable, it.Unmarkable)
	}
	return nil
}

func newMark(d *Doc, it *Item, at time.Time) Mark {
	return Mark{Scope: d.Scope, Content: it.Content, Old: it.Old, New: it.New,
		Place: it.place(), Title: it.Header.Title, At: at.UTC().Truncate(time.Second)}
}

// MarkAll records the person's marks of many items (content ids cs) as one
// action (ruling R55(2)), each as Mark would; an item marked already keeps
// its mark. It stops at the first item that cannot be marked (err, as Mark
// fails), recording the marks before it. An item named twice is marked
// once. n counts the marks the store took, also when err is not nil. One
// store write, one pass over the lapsed marks and one rebuild, whatever the
// number of items.
func (s *Session) MarkAll(cs []ContentID) (n int, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	d := s.doc.Load()
	var ms []Mark
	now := map[*Item]bool{}
	at := s.now()
	for _, c := range cs {
		it, ok := d.Item(c)
		if ok && (it.State == Reviewed || now[it]) {
			continue // marked already, or named earlier: one mark, counted once
		}
		if err = markable(d, c); err != nil {
			break
		}
		ms = append(ms, newMark(d, it, at))
		now[it] = true
	}
	// The count is of the marks the store took, whatever stopped the rest.
	n, werr := s.record(d, ms, now)
	return n, errors.Join(err, werr)
}

// BatchStore is a Store that records many marks in one write. A Store that
// is not one gets them by Put, one at a time.
type BatchStore interface {
	// PutAll records each of ms as Put does.
	PutAll(ms []Mark) error
}

// record writes ms, removes the lapsed marks that the items marked here
// supersede (marked: they are now reviewed) and settles document d (the
// session's) with what the store took. n is how many of ms, from the
// first, the store took: a BatchStore takes all or none; Put one at a time
// stops at the first that fails. The caller holds s.mu.
func (s *Session) record(d *Doc, ms []Mark, marked map[*Item]bool) (n int, err error) {
	if b, ok := s.store.(BatchStore); ok && len(ms) > 1 {
		if err = b.PutAll(ms); err == nil {
			n = len(ms)
		}
	} else {
		for ; n < len(ms); n++ {
			if err = s.store.Put(ms[n]); err != nil {
				break
			}
		}
	}
	if err != nil {
		s.apply(ms[:n], nil)
		return n, fmt.Errorf("reviewdoc: recording the mark: %w", err)
	}
	// A lapsed mark near an item reviewed now is superseded once every item
	// near it is reviewed. Only the marks near an item reviewed now can be.
	// What this call put is never removed by it: a stored mark of the
	// same content id (a lapsed one made on a fold before R37) is replaced
	// by the put, not superseded after it.
	put := make(map[ContentID]bool, len(ms))
	for _, m := range ms {
		put[m.Content] = true
	}
	near := map[ContentID]*Mark{}
	for it := range marked {
		s.pm.near(it.place(), d.Marks, func(m *Mark) {
			if !put[m.Content] {
				near[m.Content] = m
			}
		})
	}
	var dels []ContentID
	for _, c := range slices.SortedFunc(maps.Keys(near), func(a, b ContentID) int { return bytes.Compare(a[:], b[:]) }) {
		m := near[c]
		if other, ok := d.Item(m.Content); ok && other.Mark != nil {
			continue // it applies: not lapsed
		}
		hit, pending := false, false
		d.places.near(m.Place, func(t *Item) {
			other := d.bySeq[t.seq]
			hit = hit || marked[other]
			pending = pending || !marked[other] && other.State != Reviewed
		})
		if !hit || pending {
			continue
		}
		if err := s.store.Delete(d.Scope, m.Content); err != nil {
			s.apply(ms, dels)
			return n, fmt.Errorf("reviewdoc: removing a superseded mark: %w", err)
		}
		dels = append(dels, m.Content)
	}
	s.apply(ms, dels)
	return n, nil
}

// deleteItemMark removes it's mark from the current scope and removes any
// stored marks with matching digests in other scopes so an untick stands
// across base moves and reopens (R25a). The caller holds s.mu.
func (s *Session) deleteItemMark(d *Doc, it *Item) error {
	if err := s.store.Delete(d.Scope, it.Content); err != nil {
		return fmt.Errorf("reviewdoc: removing the mark: %w", err)
	}
	if ds, ok := s.store.(OtherScopeDigestDeleter); ok {
		if err := ds.DeleteOtherScopesByDigest(d.Scope, it.Old, it.New, it.OldPath, it.NewPath); err != nil {
			return fmt.Errorf("reviewdoc: removing the mark: %w", err)
		}
	}
	return nil
}

// Unmark removes the mark of the reviewed item whose content id is c.
func (s *Session) Unmark(c ContentID) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	d := s.doc.Load()
	it, ok := d.Item(c)
	if !ok {
		return ErrNotShown
	}
	if it.State == Reviewed {
		if err := s.deleteItemMark(d, it); err != nil {
			return err
		}
		s.apply(nil, []ContentID{c})
	}
	return nil
}

// UnmarkAll removes the marks of the reviewed items among cs, each as
// Unmark would, as one action: one rebuild whatever the number of items
// (a section's box pressed again, a slice at a time). Items not reviewed,
// not in the document or named twice are passed by. It stops at the first
// mark the store fails to remove; n counts those removed, also then.
func (s *Session) UnmarkAll(cs []ContentID) (n int, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	d := s.doc.Load()
	var dels []ContentID
	seen := make(map[ContentID]bool, len(cs))
	for _, c := range cs {
		it, ok := d.Item(c)
		if !ok || it.State != Reviewed || seen[c] {
			continue
		}
		seen[c] = true
		if err = s.deleteItemMark(d, it); err != nil {
			break
		}
		dels = append(dels, c)
	}
	s.apply(nil, dels)
	return len(dels), err
}

// Dismiss removes the lapsed mark with content id c: the reader has seen
// that what they reviewed is gone or changed.
func (s *Session) Dismiss(c ContentID) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	d := s.doc.Load()
	lapsed := false
	if m := findMark(d.Marks, c); m != nil {
		it, ok := d.Item(c)
		lapsed = !ok || it.Mark == nil
	}
	if !lapsed {
		return ErrNotLapsed
	}
	if err := s.store.Delete(d.Scope, c); err != nil {
		return fmt.Errorf("reviewdoc: removing the mark: %w", err)
	}
	s.apply(nil, []ContentID{c})
	return nil
}

// Reload replaces the ledger (the change set was loaded again) and builds
// the document again from the stored marks: marks whose content is still
// there apply, the others are lapsed (P3, P4). On error the session keeps
// its previous ledger and document. The build runs without the session's
// lock: Doc and marks do not wait for it.
func (s *Session) Reload(l *ledger.Ledger) error {
	s.build.Lock()
	defer s.build.Unlock()
	s.mu.Lock()
	o := s.opt
	s.mu.Unlock()
	return s.rebuild(l, o)
}

// ReloadWith is Reload with the workspace facts read again for the new
// change set (Options.Facts): one build. On error the session keeps its
// previous ledger, facts and document.
func (s *Session) ReloadWith(l *ledger.Ledger, facts *wsfacts.Facts) error {
	s.build.Lock()
	defer s.build.Unlock()
	s.mu.Lock()
	o := s.opt
	s.mu.Unlock()
	o.Facts = facts
	return s.rebuild(l, o)
}

// ReloadShared is ReloadWith for a ledger built from
// gounits.SplitWith(cs, an) in the same load: the build takes each Go
// file's analysis from an instead of parsing it again.
func (s *Session) ReloadShared(l *ledger.Ledger, facts *wsfacts.Facts, an *gounits.Analyses) error {
	s.build.Lock()
	defer s.build.Unlock()
	s.mu.Lock()
	o := s.opt
	s.mu.Unlock()
	o.Facts, o.Analyses = facts, an
	return s.rebuild(l, o)
}

// Relayout rebuilds the document with lens (Options.Lens and
// LensReadsNoMarks), kept for later builds: no store read, so it cannot
// fail; a mark made meanwhile is in it.
func (s *Session) Relayout(lens func(ranked []*Item) []*Item, readsNoMarks bool) {
	s.build.Lock()
	defer s.build.Unlock()
	s.mu.Lock()
	d0, o := s.doc.Load(), s.opt
	s.mu.Unlock()
	o.Lens, o.LensReadsNoMarks = lens, readsNoMarks
	d := rebuilt(d0, d0.Marks, o) // without mu: a mark does not wait for it
	s.mu.Lock()
	defer s.mu.Unlock()
	if cur := s.doc.Load(); cur != d0 {
		d = rebuilt(cur, cur.Marks, o) // a mark came in meanwhile
	}
	s.opt, s.pm = o, indexMarks(d.Marks)
	s.doc.Store(d)
}

// SetOptions changes order and collapsing and builds the document again.
func (s *Session) SetOptions(o Options) error {
	s.build.Lock()
	defer s.build.Unlock()
	s.mu.Lock()
	l := s.l
	s.mu.Unlock()
	return s.rebuild(l, o)
}
