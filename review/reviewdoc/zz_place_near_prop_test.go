package reviewdoc

// Property: both indexes of places (placeIndex over items, mark.go;
// pathMarks over marks, local.go) find exactly what a brute-force
// Place.near finds.
//
// Places come in three shapes: hunks only (KindHunk with a range), meta
// only (a textless kind, no range; for a mark or a query sometimes a stray
// Start/End, which Place.near ignores), and hybrid (a textless Kind with a
// range, half of them starting at 0: a deleted text file, R117b). A mark or
// a query may also be KindHunk without hunks (hand-made or corrupt). Paths
// are drawn for each side from three plus "", so renames (old != new), old
// only, new only, both empty, the same path on both sides, and one thing
// reached through both of a query's buckets all occur. Some trials have no
// items. The index of marks starts from a non-empty slice through
// indexMarks (as Session.Open, Reload and changed build it) on about half
// the trials, from indexMarks(nil) and add on the rest. Between queries the
// marks change by put, replace (remove the old place, then add the new one
// under the same content id, as Session.changed does) and remove.
//
// Checked at each query: placeIndex.near yields the oracle's items, each
// once, and returns the exact examined count; pathMarks.near yields the
// oracle's marks in content id order, each once. After every change of
// the marks the index's own state is checked against the live marks (no
// removed content id or stale place in a bucket, no empty bucket kept, no
// live mark missing, and a built bucket's meta, hunks and spans equal to
// its set), since pathMarks.near filters a stale index's extra answers out.
//
// The oracle calls nothing of the code under test but Place.near (item.go):
// it reads the places the generator made (never Item.place, which
// newPlaceIndex uses), loops over every item and every live mark, and
// counts examined from its definition (each item in a bucket of q's
// non-empty paths, in the part q reads: the meta part for a query without
// hunks, else the hunk items whose closed range [Start, End] meets q's).
// Besides that it uses the standard library only (maps, slices, bytes).
// Item.place is checked against the generated place once per item, as a
// premise of the generator, not as part of the oracle.
//
// The generator counts what it made and the test fails if any case in the
// list at the end did not occur, under -short too.

import (
	"bytes"
	"fmt"
	"maps"
	"math/rand"
	"slices"
	"testing"

	"github.com/somefunprojects/kaagaz/review/changeset"
)

var propPaths = []string{"", "a.go", "b.go", "c.go"}

type propShape int

const (
	propHunks  propShape = iota // KindHunk with a range
	propMeta                    // textless kind, no range
	propHybrid                  // textless kind with a range
)

var propMetaKinds = []changeset.Kind{changeset.KindAdd, changeset.KindDelete, changeset.KindMode, changeset.KindRename}

// propCounts is what the generator and the change steps made in one run.
type propCounts map[string]int

func (c propCounts) place(role string, p Place, sh propShape) {
	c[role+" "+[]string{"hunks-only", "meta-only", "hybrid"}[sh]]++
	switch {
	case p.OldPath != "" && p.NewPath != "" && p.OldPath != p.NewPath:
		c[role+" renamed"]++
	case p.OldPath != "" && p.NewPath == p.OldPath:
		c[role+" same path both sides"]++
	case p.OldPath != "":
		c[role+" old path only"]++
	case p.NewPath != "":
		c[role+" new path only"]++
	default:
		c[role+" both paths empty"]++
	}
	if p.Hunks && p.Start == p.End {
		c[role+" point range"]++
	}
	if p.Hunks && p.Kind == changeset.KindRename {
		c[role+" rename with hunks"]++
	}
	if !p.Hunks && p.Kind == changeset.KindHunk {
		c[role+" hunk kind without hunks"]++
	}
	if sh == propHybrid && p.Start == 0 {
		c[role+" hybrid at 0"]++
	}
	if sh == propMeta && (p.Start != 0 || p.End != 0) {
		c[role+" meta with a stray range"]++
	}
}

// propPlace draws a place; stray lets a meta place carry a Start/End (a
// stored mark or a query may; an item's place never does) and a meta
// place be KindHunk without hunks (a hand-made or corrupt mark, or a query
// at one).
func propPlace(rng *rand.Rand, stray bool) (Place, propShape) {
	p := Place{OldPath: propPaths[rng.Intn(4)], NewPath: propPaths[rng.Intn(4)]}
	rangeOf := func() (int, int) {
		s := rng.Intn(64)
		return s, s + rng.Intn(4)*rng.Intn(12) // often empty, sometimes wide
	}
	sh := propShape(rng.Intn(3))
	switch sh {
	case propHunks:
		p.Kind, p.Hunks = changeset.KindHunk, true
		p.Start, p.End = rangeOf()
	case propMeta:
		p.Kind = propMetaKinds[rng.Intn(len(propMetaKinds))]
		if stray && rng.Intn(5) == 0 {
			p.Kind = changeset.KindHunk
		}
		if stray && rng.Intn(4) == 0 {
			p.Start, p.End = rangeOf()
		}
	case propHybrid:
		p.Kind, p.Hunks = propMetaKinds[rng.Intn(len(propMetaKinds))], true
		p.Start, p.End = rangeOf()
		if rng.Intn(2) == 0 {
			p.Start = 0
		}
	}
	return p, sh
}

// propItem is an item meant to have place p.
func propItem(p Place, seq int) *Item {
	it := &Item{OldPath: p.OldPath, NewPath: p.NewPath, seq: seq}
	e := Excerpt{Kind: p.Kind}
	if p.Hunks {
		e.Parts = []Part{{Lines: true, BaseOff: p.Start, Old: make([]byte, p.End-p.Start)}}
	}
	it.Excerpts = []Excerpt{e}
	it.Content[0], it.Content[1] = byte(seq>>8), byte(seq)
	return it
}

// propReads is the oracle's examined rule: whether an item at p, in a
// bucket of q, is read by a query at q.
func propReads(p, q Place) bool {
	if p.Hunks != q.Hunks {
		return false
	}
	return !q.Hunks || p.Start <= q.End && q.Start <= p.End
}

func byContentID(a, b ContentID) int { return bytes.Compare(a[:], b[:]) }

// propNearCase counts, for p found near q (or not), the cases a matching
// rule may get wrong at the edges: a range touching q's at one end, a
// range one byte off q's, and a place differing from q only in Kind.
func (c propCounts) nearCase(role string, p, q Place, near bool) {
	samePath := (p.OldPath != "" && p.OldPath == q.OldPath) || (p.NewPath != "" && p.NewPath == q.NewPath)
	if !samePath || p.Hunks != q.Hunks {
		return
	}
	meets := !p.Hunks || p.Start <= q.End && q.Start <= p.End
	switch {
	case near && p.Hunks && (p.Start == q.End || p.End == q.Start):
		c[role+" found touching at a boundary"]++
	case !near && p.Kind == q.Kind && p.Hunks && (p.End+1 == q.Start || q.End+1 == p.Start):
		c[role+" one byte off, not found"]++
	case !near && p.Kind != q.Kind && meets:
		c[role+" differing only in kind, not found"]++
	}
	if near && !p.Hunks && p.Kind == changeset.KindHunk {
		c[role+" hunk kind without hunks found"]++
	}
}

// propCheckMarkIndex holds pm's own state to the live marks: every bucket
// non-empty, every content id in it live with the place and path the
// bucket says, every live mark in the bucket of each of its non-empty
// paths, and a built bucket's meta, hunks and spans exactly its set.
func propCheckMarkIndex(t *testing.T, where string, pm *pathMarks, live map[ContentID]Mark) {
	t.Helper()
	sides := []struct {
		name string
		at   map[string]*markBucket
		path func(Place) string
	}{
		{"old", pm.old, func(p Place) string { return p.OldPath }},
		{"new", pm.new, func(p Place) string { return p.NewPath }},
	}
	for _, sd := range sides {
		for path, b := range sd.at {
			if len(b.set) == 0 {
				t.Fatalf("%s: the %s bucket of %q is kept empty", where, sd.name, path)
			}
			for c, p := range b.set {
				m, ok := live[c]
				switch {
				case !ok:
					t.Fatalf("%s: the %s bucket of %q holds %s, which is not a live mark", where, sd.name, path, c)
				case m.Place != p:
					t.Fatalf("%s: the %s bucket of %q holds %s at %+v, the live mark is at %+v", where, sd.name, path, c, p, m.Place)
				case sd.path(p) != path:
					t.Fatalf("%s: the %s bucket of %q holds %s, whose %s path is %q", where, sd.name, path, c, sd.name, sd.path(p))
				}
			}
			if !b.built {
				continue
			}
			var meta, hunks []ContentID
			for c, p := range b.set {
				if p.Hunks {
					hunks = append(hunks, c)
				} else {
					meta = append(meta, c)
				}
			}
			slices.SortFunc(meta, byContentID)
			slices.SortFunc(hunks, byContentID)
			gotMeta := slices.SortedFunc(slices.Values(b.meta), byContentID)
			gotHunks := slices.SortedFunc(slices.Values(b.hunks), byContentID)
			if !slices.Equal(gotMeta, meta) || !slices.Equal(gotHunks, hunks) {
				t.Fatalf("%s: the built %s bucket of %q is stale: meta %v hunks %v, its set has meta %v hunks %v", where, sd.name, path, gotMeta, gotHunks, meta, hunks)
			}
			if b.ranges == nil || len(b.ranges.start) != len(b.hunks) || len(b.ranges.end) != len(b.hunks) {
				t.Fatalf("%s: the built %s bucket of %q has spans not of its %d hunks", where, sd.name, path, len(b.hunks))
			}
			for i, c := range b.hunks {
				if p := b.set[c]; b.ranges.start[i] != p.Start || b.ranges.end[i] != p.End {
					t.Fatalf("%s: the built %s bucket of %q has span %d [%d, %d] for %s at [%d, %d]", where, sd.name, path, i, b.ranges.start[i], b.ranges.end[i], c, p.Start, p.End)
				}
			}
		}
	}
	for c, m := range live {
		for _, sd := range sides {
			if path := sd.path(m.Place); path != "" {
				if b := sd.at[path]; b == nil {
					t.Fatalf("%s: live mark %s has no %s bucket at %q", where, c, sd.name, path)
				} else if _, ok := b.set[c]; !ok {
					t.Fatalf("%s: live mark %s is missing from the %s bucket of %q", where, c, sd.name, path)
				}
			}
		}
	}
}

// propBuiltBucket reports whether m lands in a bucket that is built and
// non-empty (an add then makes a range index already read stale).
func propBuiltBucket(pm *pathMarks, m Place) bool {
	for _, b := range []*markBucket{pm.old[m.OldPath], pm.new[m.NewPath]} {
		if b != nil && b.built && len(b.set) > 0 {
			return true
		}
	}
	return false
}

func propIDs(cs []ContentID) []string {
	out := make([]string, len(cs))
	for i, c := range cs {
		out[i] = c.String()
	}
	return out
}

func TestZZPlaceNearProperty(t *testing.T) {
	rng := rand.New(rand.NewSource(20261215))
	trials, queries := 400, 200
	if testing.Short() {
		trials = 120
	}
	seen := propCounts{}
	for trial := 0; trial < trials; trial++ {
		n := 1 + rng.Intn(60)
		switch trial % 10 {
		case 0:
			n = 300
		case 5:
			n = 0
			seen["trial with 0 items"]++
		}
		// items, with the places the oracle reads
		items := make([]*Item, n)
		places := make([]Place, n)
		for i := range items {
			p, sh := propPlace(rng, false)
			seen.place("item", p, sh)
			places[i], items[i] = p, propItem(p, i)
			if got := items[i].place(); got != p {
				t.Fatalf("premise: item %d has place %+v, generated %+v", i, got, p)
			}
		}
		ix := newPlaceIndex(items)

		// marks: live is the oracle's copy
		live := map[ContentID]Mark{}
		nextID := 0
		newPlace := func(role string) Place {
			p, sh := propPlace(rng, true)
			seen.place(role, p, sh)
			return p
		}
		newMark := func() Mark {
			var m Mark
			m.Content[0], m.Content[1], m.Content[2] = 0xAA, byte(nextID>>8), byte(nextID)
			nextID++
			m.Place = newPlace("mark")
			return m
		}
		initial := make([]Mark, n)
		for i := range initial {
			initial[i] = newMark()
			live[initial[i].Content] = initial[i]
		}
		var pm *pathMarks
		if n > 0 && rng.Intn(2) == 0 {
			pm = indexMarks(slices.Clone(initial))
			seen["index from indexMarks of marks"]++
		} else {
			pm = indexMarks(nil)
			for i := range initial {
				pm.add(&initial[i])
			}
			seen["index from indexMarks(nil) and add"]++
		}
		propCheckMarkIndex(t, "after the first index", pm, live)
		for qi := 0; qi < queries; qi++ {
			// change the marks now and then, as Session.changed does
			changedMarks := true
			switch r := rng.Intn(6); {
			case r == 0:
				m := newMark()
				if propBuiltBucket(pm, m.Place) {
					seen["add into a built bucket"]++
				}
				live[m.Content] = m
				pm.add(&m)
			case r <= 2 && len(live) > 0:
				ids := slices.SortedFunc(maps.Keys(live), byContentID)
				c := ids[rng.Intn(len(ids))]
				old := live[c]
				pm.remove(&old)
				if r == 1 { // replaced: same content id, new place
					m := old
					m.Place = newPlace("mark")
					live[c] = m
					pm.add(&m)
					seen["replace"]++
				} else {
					delete(live, c)
					seen["remove"]++
				}
			default:
				changedMarks = false
			}
			if changedMarks {
				propCheckMarkIndex(t, fmt.Sprintf("trial %d before query %d", trial, qi), pm, live)
			}
			var q Place
			switch k := rng.Intn(4); {
			case k == 0 && n > 0: // a stored item's own place
				q = places[rng.Intn(n)]
				seen["query from an item's place"]++
			default:
				var sh propShape
				q, sh = propPlace(rng, true)
				seen.place("query", q, sh)
			}

			// placeIndex against brute force, as a set, each once
			var got []int
			examined := ix.near(q, func(it *Item) { got = append(got, it.seq) })
			var want []int
			wantExamined := 0
			for i, p := range places {
				seen.nearCase("item", p, q, p.near(q))
				if p.near(q) {
					want = append(want, i)
					if p.OldPath != "" && p.OldPath == q.OldPath && p.NewPath != "" && p.NewPath == q.NewPath {
						seen["item found through both buckets"]++
					}
				}
				if propReads(p, q) && q.OldPath != "" && p.OldPath == q.OldPath {
					wantExamined++
				}
				if propReads(p, q) && q.NewPath != "" && p.NewPath == q.NewPath {
					wantExamined++
				}
			}
			slices.Sort(got)
			if !slices.Equal(got, want) {
				t.Fatalf("trial %d query %d %+v: placeIndex.near found items %v, Place.near finds %v", trial, qi, q, got, want)
			}
			if examined != wantExamined {
				t.Fatalf("trial %d query %d %+v: placeIndex.near examined %d, want %d", trial, qi, q, examined, wantExamined)
			}

			// pathMarks against brute force, in content id order
			marks := slices.SortedFunc(maps.Values(live), func(a, b Mark) int { return byContentID(a.Content, b.Content) })
			var gotM, wantM []ContentID
			pm.near(q, marks, func(m *Mark) { gotM = append(gotM, m.Content) })
			for _, m := range marks {
				seen.nearCase("mark", m.Place, q, m.Place.near(q))
				if m.Place.near(q) {
					wantM = append(wantM, m.Content)
					if m.Place.OldPath != "" && m.Place.OldPath == q.OldPath && m.Place.NewPath != "" && m.Place.NewPath == q.NewPath {
						seen["mark found through both buckets"]++
					}
				}
			}
			if !slices.Equal(gotM, wantM) {
				t.Fatalf("trial %d query %d %+v: pathMarks.near found %d marks %v, Place.near finds %d %v", trial, qi, q, len(gotM), propIDs(gotM), len(wantM), propIDs(wantM))
			}
		}
	}

	// the generator made every case it claims
	var need []string
	for _, role := range []string{"item", "mark", "query"} {
		for _, what := range []string{"hunks-only", "meta-only", "hybrid", "hybrid at 0", "renamed",
			"old path only", "new path only", "both paths empty", "same path both sides",
			"point range", "rename with hunks"} {
			need = append(need, role+" "+what)
		}
	}
	for _, role := range []string{"item", "mark"} {
		for _, what := range []string{"found touching at a boundary", "one byte off, not found",
			"differing only in kind, not found"} {
			need = append(need, role+" "+what)
		}
	}
	need = append(need, "mark meta with a stray range", "query meta with a stray range",
		"mark hunk kind without hunks", "query hunk kind without hunks", "mark hunk kind without hunks found",
		"item found through both buckets", "mark found through both buckets",
		"replace", "remove", "add into a built bucket", "query from an item's place",
		"trial with 0 items", "index from indexMarks of marks", "index from indexMarks(nil) and add")
	for _, k := range need {
		if seen[k] == 0 {
			t.Errorf("the generator never made: %s", k)
		}
	}
	t.Logf("made: %v", seen)
}
