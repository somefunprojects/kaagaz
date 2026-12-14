package reviewcomp

import (
	"slices"
	"sort"
	"sync"

	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/ui/mbuf"
)

// driftSet keeps which live excerpts of one index (a snapshot's lives,
// shared by every snapshot that shows the same ones) are drifted now, so
// that the counts a section's row and the progress line read each frame
// (sectionNow, ReviewedDrifted) cost what is drifted, not every reviewed
// item (R102: 2 500 reviewed items in one file once cost 43 ms a frame
// after one keystroke).
//
// An excerpt's drift is a function of the bytes of its window alone: its
// focuses, the text the review read before, between and after them
// (shown.holds), and whether that window starts or ends the file. An edit
// that meets no window changes no drift. So per file the excerpts are kept
// in the order of their focuses, and an edit re-checks only those whose
// window it meets: two binary searches per replacement of the edit, plus a
// check of each excerpt it meets.
//
// The other changes of drift without an edit: a build that binds an excerpt
// again reads the file's text as the review read it anew (setShown), and
// says so (recheck). Growing or zooming an excerpt changes no drift
// (Source.Grow).
type driftSet struct {
	ix *mbuf.Index[*excerpt]

	mu      sync.Mutex
	built   bool
	files   []*driftFile
	of      map[*excerpt]*driftFile
	drifted map[*excerpt]bool
	pending []*excerpt // shown again since the last sync (recheck)
}

// driftFile is the live excerpts of one buffer, by their first focus's
// start. ordered: by their last focus's end too, as they were when the set
// was made (positions only move together, so they stay so); an edit of a
// file that is not re-checks all of its excerpts. loose: excerpts whose
// focuses could not be read, re-checked at every edit.
type driftFile struct {
	buf     *buffer.Buffer
	rev     buffer.Rev
	xs      []*excerpt
	loose   []*excerpt
	ordered bool
	// slack: the longest text read before the first focus or after the
	// last, of any excerpt of the file, plus one (a window's reach past
	// its focuses)
	slack int
}

func newDriftSet(ix *mbuf.Index[*excerpt]) *driftSet { return &driftSet{ix: ix} }

// setLives makes ix the snapshot's live excerpts, with prev's drift set
// when prev shows the same ones.
func (s *Snapshot) setLives(ix *mbuf.Index[*excerpt], prev *Snapshot) {
	s.lives = ix
	if prev != nil && prev.lives == ix && prev.drift != nil {
		s.drift = prev.drift
		return
	}
	s.drift = newDriftSet(ix)
}

// recheck asks for excerpt e's drift to be read again at the next sync:
// what it is checked against changed (setShown).
func (d *driftSet) recheck(e *excerpt) {
	if d == nil {
		return
	}
	d.mu.Lock()
	if d.built {
		d.pending = append(d.pending, e)
	}
	d.mu.Unlock()
}

// sync brings the set up to the buffers' text now. Under d.mu.
func (d *driftSet) sync() {
	if !d.built {
		d.build()
		return
	}
	for _, e := range d.pending {
		if f := d.of[e]; f != nil {
			e.mu.Lock()
			f.slack = max(f.slack, len(e.shown.pre)+1, len(e.shown.post)+1)
			e.mu.Unlock()
			d.check(e)
		}
	}
	d.pending = d.pending[:0]
	for _, f := range d.files {
		d.catchUp(f)
	}
}

// build reads every excerpt of the index once: its place and its drift.
func (d *driftSet) build() {
	d.built = true
	d.of = map[*excerpt]*driftFile{}
	d.drifted = map[*excerpt]bool{}
	byBuf := map[*buffer.Buffer]*driftFile{}
	type placed struct {
		e    *excerpt
		s, z int
	}
	at := map[*driftFile][]placed{}
	snaps := map[*driftFile]*buffer.Snapshot{} // one per file: every place read at its rev
	for _, e := range d.ix.All() {
		if !e.mutable() {
			continue
		}
		buf := e.X.Buf
		f := byBuf[buf]
		if f == nil {
			snap := buf.Snapshot()
			f = &driftFile{buf: buf, rev: snap.Rev(), ordered: true}
			byBuf[buf] = f
			snaps[f] = snap
			d.files = append(d.files, f)
		}
		d.of[e] = f
		e.mu.Lock()
		f.slack = max(f.slack, len(e.shown.pre)+1, len(e.shown.post)+1)
		e.mu.Unlock()
		if s, z, ok := e.span(snaps[f]); ok {
			at[f] = append(at[f], placed{e, s, z})
		} else {
			f.loose = append(f.loose, e)
		}
	}
	for _, f := range d.files {
		ps := at[f]
		slices.SortStableFunc(ps, func(a, b placed) int { return a.s - b.s })
		for k, p := range ps {
			f.xs = append(f.xs, p.e)
			if k > 0 && p.z < ps[k-1].z {
				f.ordered = false
			}
		}
		// the place was read at rev or later: an edit after rev is
		// re-checked at the next sync, whatever it met
		for _, e := range f.xs {
			d.check(e)
		}
		for _, e := range f.loose {
			d.check(e)
		}
	}
}

// span is the start of the excerpt's first focus and the end of its last,
// in snap.
func (e *excerpt) span(snap *buffer.Snapshot) (s, z int, ok bool) {
	fs, ok := e.X.Focuses(snap)
	if !ok || len(fs) == 0 {
		return 0, 0, false
	}
	s, z = fs[0].Start, fs[0].End
	for _, f := range fs[1:] {
		s, z = min(s, f.Start), max(z, f.End)
	}
	return s, z, true
}

// check reads e's drift now and keeps it.
func (d *driftSet) check(e *excerpt) {
	if e.drifted() {
		d.drifted[e] = true
	} else {
		delete(d.drifted, e)
	}
}

// catchUp re-checks the excerpts of f that the edits since f.rev met.
func (d *driftSet) catchUp(f *driftFile) {
	snap := f.buf.Snapshot()
	if snap.Rev() == f.rev {
		return
	}
	cs, err := snap.ChangesSince(f.rev)
	f.rev = snap.Rev()
	for _, e := range f.loose {
		d.check(e)
	}
	all := func() {
		for _, e := range f.xs {
			d.check(e)
		}
	}
	if err != nil || !f.ordered {
		all()
		return
	}
	shift := 0
	for _, r := range cs.Edits() {
		// the replacement's place in snap: [a, b], ends included (an
		// insert at a window's edge meets it)
		a := r.Start + shift
		b := a + len(r.Text)
		shift += len(r.Text) - (r.End - r.Start)
		bad := false
		// the first excerpt whose last focus ends at a-slack or after, and
		// the first whose first focus starts after b+slack
		lo := sort.Search(len(f.xs), func(k int) bool {
			_, z, ok := f.xs[k].span(snap)
			bad = bad || !ok
			return ok && z+f.slack >= a
		})
		hi := sort.Search(len(f.xs), func(k int) bool {
			s, _, ok := f.xs[k].span(snap)
			bad = bad || !ok
			return ok && s-f.slack > b
		})
		if bad {
			all()
			return
		}
		for _, e := range f.xs[lo:max(lo, hi)] {
			d.check(e)
		}
	}
}

// reviewedDrifted counts, per section of s (all: of every section), the
// reviewed items of s with a live excerpt that drifted. ok false: s keeps
// no set (a snapshot with no live excerpts yet).
func (s *Snapshot) reviewedDriftedIn(ln reviewdoc.Section, all bool) (n int, ok bool) {
	d := s.drift
	if d == nil {
		return 0, false
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	d.sync()
	for e := range d.drifted {
		st := s.stateOf(e.cid)
		if st == nil || st.it.State != reviewdoc.Reviewed || (!all && st.it.Section() != ln) {
			continue
		}
		// an item once, at its first drifted excerpt
		if k := slices.IndexFunc(st.lives, func(x *excerpt) bool { return d.drifted[x] }); k >= 0 && st.lives[k] == e {
			n++
		}
	}
	return n, true
}

// DriftedItems is the items shown in s with a live excerpt drifted now,
// whatever their state (an item may repeat): O(drifted excerpts).
func (s *Snapshot) DriftedItems() (out []reviewdoc.ContentID) {
	if d := s.drift; d != nil {
		d.mu.Lock()
		defer d.mu.Unlock()
		d.sync()
		for e := range d.drifted {
			if s.stateOf(e.cid) != nil {
				out = append(out, e.cid)
			}
		}
	}
	return out
}
