package reviewdoc

import (
	"errors"
	"fmt"
	"math/rand/v2"
	"path/filepath"
	"slices"
	"testing"
)

// randOptions returns a random order (any permutation: Build keeps lanes
// together) and a random set of collapsed items.
func randOptions(r *rand.Rand) Options {
	var o Options
	seed := r.Uint64()
	if r.IntN(3) > 0 {
		o.Lens = func(in []*Item) []*Item {
			rr := rand.New(rand.NewPCG(seed, 7))
			rr.Shuffle(len(in), func(i, j int) { in[i], in[j] = in[j], in[i] })
			return in
		}
	}
	switch r.IntN(4) {
	case 0:
		o.Collapse = func(it *Item) bool { return it.State == Reviewed }
	case 1:
		o.Collapse = func(it *Item) bool { return it.Content[0]&byte(1+seed%7) != 0 }
	case 2:
		o.Collapse = func(*Item) bool { return true }
	}
	return o
}

// count recounts a document's progress by hand, from its rows.
func recount(d *Doc) (items, atoms, reviewed int) {
	for _, row := range d.Rows {
		var its []*Item
		switch row := row.(type) {
		case *ItemRow:
			its = []*Item{row.Item}
		case *Placeholder:
			its = row.Items
		}
		for _, it := range its {
			items++
			atoms += len(it.Atoms)
			if it.State == Reviewed {
				reviewed++
			}
		}
	}
	return
}

// TestModelCheckHolds: for random change sets, marks, orders and collapses
// the run-time check passes, every byte of the change set is in exactly
// one row, and the progress shown is the recount; and a row holding items
// removed or repeated (a change in no item, or in two) always fails the
// check (ruling R81).
func TestModelCheckHolds(t *testing.T) {
	for seed := range uint64(seeds()) {
		r := rand.New(rand.NewPCG(seed, 99))
		base := randTree(r)
		target := base.clone()
		for range 1 + r.IntN(6) {
			mutate(r, target)
		}
		cs := synth(t, "base1", base, target)
		if r.IntN(3) == 0 {
			cs.Warnings = []string{"w"}
		}
		l := build(t, cs)
		store := NewMemStore()
		s, err := Open(store, l, Options{})
		if err != nil {
			t.Fatal(err)
		}
		for step := range 8 {
			if err := s.SetOptions(randOptions(r)); err != nil {
				t.Fatal(err)
			}
			d := s.Doc()
			if !d.Complete() {
				err := d.Covered()
				t.Fatalf("seed %d step %d: %v", seed, step, err)
			}
			items, atoms, reviewed := recount(d)
			p := d.Progress()
			if items != len(l.Units) || atoms != len(l.Atoms) || reviewed != p.Reviewed || p.Total != items {
				t.Fatalf("seed %d: rows hold %d items %d atoms %d reviewed; ledger %d units %d atoms; progress %+v",
					seed, items, atoms, reviewed, len(l.Units), len(l.Atoms), p)
			}
			// Every changed byte of the change set is in the rows, once.
			var rowOld, rowNew, csOld, csNew int
			for _, it := range d.Items {
				for _, e := range it.Excerpts {
					for _, pt := range e.Parts {
						rowOld += len(pt.Old)
						rowNew += len(pt.New)
					}
				}
			}
			for _, c := range cs.Changes() {
				csOld += len(c.Old)
				csNew += len(c.New)
				for _, h := range c.Hunks {
					csOld += len(h.Old)
					csNew += len(h.New)
				}
			}
			if rowOld != csOld || rowNew != csNew {
				t.Fatalf("seed %d: bytes %d/%d, change set %d/%d", seed, rowOld, rowNew, csOld, csNew)
			}
			if len(d.Items) > 0 {
				it := d.Items[r.IntN(len(d.Items))]
				if r.IntN(2) == 0 {
					err = s.Mark(it.Content)
					// Only what is shown can be marked.
					if !d.Shown(it.Content) {
						if !errors.Is(err, ErrNotShown) {
							t.Fatalf("seed %d: Mark of a collapsed item: %v", seed, err)
						}
						err = nil
					}
				} else {
					err = s.Unmark(it.Content)
				}
				if err != nil {
					t.Fatal(err)
				}
			}
		}
		// Damage: remove, repeat or move one row holding items.
		d := s.Doc()
		var holders []int
		for i, row := range d.Rows {
			switch row.(type) {
			case *ItemRow, *Placeholder:
				holders = append(holders, i)
			}
		}
		if len(holders) == 0 {
			continue
		}
		i := holders[r.IntN(len(holders))]
		if r.IntN(2) == 0 {
			d.Rows = slices.Delete(slices.Clone(d.Rows), i, i+1)
		} else {
			d.Rows = slices.Insert(slices.Clone(d.Rows), i, d.Rows[i])
		}
		if err := coverage(d); err == nil {
			t.Fatalf("seed %d: damage to row %d not detected", seed, i)
		}
	}
}

// TestModelMarksOnlyWhatWasSeen: while the change set keeps changing and
// the reader marks, unmarks, reorders and collapses, (1) an item is
// reviewed only if exactly its content was marked by the reader, (2) a
// reload alone never loses a review of content that is still there, (3) no
// stored mark vanishes or is ignored: each reviews an item or is counted
// lapsed, (4) a content id from an earlier document cannot be marked once
// its content is gone.
func TestModelMarksOnlyWhatWasSeen(t *testing.T) {
	for seed := range uint64(seeds()) {
		r := rand.New(rand.NewPCG(seed, 5))
		base := randTree(r)
		target := base.clone()
		mutate(r, target)
		var store Store = NewMemStore()
		if seed%4 == 0 {
			store = flushed(t, NewFileStore(filepath.Join(t.TempDir(), "marks.json")))
		}
		s, err := Open(store, build(t, synth(t, "base1", base, target)), Options{})
		if err != nil {
			t.Fatal(err)
		}
		seen := map[string]bool{} // every content the reader ever marked
		var stale []ContentID     // ids of items of earlier documents
		check := func(when string) *Doc {
			d := s.Doc()
			if !d.Complete() {
				err := d.Covered()
				t.Fatalf("seed %d %s: %v", seed, when, err)
			}
			for _, it := range d.Items {
				if it.State == Reviewed && !seen[shownKey(d.Scope, it)] {
					t.Fatalf("seed %d %s: %s is reviewed, but the reader never marked this content:\n%s",
						seed, when, it.Header.Title, Text(it.Lines()))
				}
			}
			marks, err := store.Marks(d.Scope)
			if err != nil {
				t.Fatal(err)
			}
			p := d.Progress()
			if len(marks) != p.Reviewed+p.Lapsed {
				t.Fatalf("seed %d %s: %d marks stored, %d reviewed + %d lapsed", seed, when, len(marks), p.Reviewed, p.Lapsed)
			}
			shown := 0
			for _, it := range d.Items {
				shown += len(it.Lapsed)
			}
			if p.Lapsed > 0 && shown+len(d.Orphans) < p.Lapsed {
				t.Fatalf("seed %d %s: %d lapsed marks, only %d shown", seed, when, p.Lapsed, shown+len(d.Orphans))
			}
			return d
		}
		d := check("open")
		for step := range 25 {
			when := fmt.Sprintf("step %d", step)
			switch r.IntN(6) {
			case 0, 1: // mark something shown
				if len(d.Items) == 0 {
					break
				}
				it := d.Items[r.IntN(len(d.Items))]
				err := s.Mark(it.Content)
				if !d.Shown(it.Content) {
					// Collapsed: the reader did not see it.
					if !errors.Is(err, ErrNotShown) {
						t.Fatalf("seed %d %s: Mark of a collapsed item: %v", seed, when, err)
					}
					break
				}
				if err != nil {
					t.Fatal(err)
				}
				seen[shownKey(d.Scope, it)] = true
			case 2: // unmark
				if len(d.Items) == 0 {
					break
				}
				if err := s.Unmark(d.Items[r.IntN(len(d.Items))].Content); err != nil {
					t.Fatal(err)
				}
			case 3: // reorder, collapse
				if err := s.SetOptions(randOptions(r)); err != nil {
					t.Fatal(err)
				}
			case 4: // try to mark by an old id
				if len(stale) == 0 {
					break
				}
				id := stale[r.IntN(len(stale))]
				if _, shown := d.Item(id); shown {
					break
				}
				before, _ := store.Marks(d.Scope)
				if err := s.Mark(id); !errors.Is(err, ErrNotShown) {
					t.Fatalf("seed %d %s: Mark of content not shown: %v", seed, when, err)
				}
				after, _ := store.Marks(d.Scope)
				if len(before) != len(after) {
					t.Fatalf("seed %d %s: a refused mark changed the store", seed, when)
				}
			default: // the agent edits again (sometimes back to the base)
				reviewed := map[string]bool{}
				for _, it := range d.Items {
					stale = append(stale, it.Content)
					if it.State == Reviewed {
						reviewed[shownKey(d.Scope, it)] = true
					}
				}
				if r.IntN(5) == 0 {
					target = base.clone()
				}
				mutate(r, target)
				if err := s.Reload(build(t, synth(t, "base1", base, target))); err != nil {
					t.Fatal(err)
				}
				for _, it := range s.Doc().Items {
					if reviewed[shownKey(d.Scope, it)] && it.State != Reviewed {
						t.Fatalf("seed %d %s: %s was reviewed, is unchanged, and is now %v", seed, when, it.Header.Title, it.State)
					}
				}
			}
			d = check(when)
		}
	}
}
