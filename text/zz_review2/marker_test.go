package zz_review2

import (
	"math/rand/v2"
	"sync"
	"testing"

	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/text/marker"
	"github.com/somefunprojects/kaagaz/text/rope"
)

// Expected placement at the edges of a replaced range, stated by hand.
func TestMarkerEdgeTable(t *testing.T) {
	// text 0123456789, replace [3,6) with "XY" -> 012XY6789
	cs := mustSet(t, 10, change.Replace{Start: 3, End: 6, Text: "XY"})
	ins := mustSet(t, 10, change.Replace{Start: 3, End: 3, Text: "XY"})
	type tc struct {
		name   string
		cs     change.Set
		s, e   int
		st     marker.Stickiness
		od     marker.OnDelete
		ws, we int
		dead   bool
	}
	for _, c := range []tc{
		{"ends at deleted start, never", cs, 1, 3, marker.NeverGrows, marker.Shrink, 1, 3, false},
		{"ends at deleted start, always", cs, 1, 3, marker.AlwaysGrows, marker.Shrink, 1, 5, false},
		{"starts at deleted end, never", cs, 6, 8, marker.NeverGrows, marker.Shrink, 5, 7, false},
		{"starts at deleted end, always", cs, 6, 8, marker.AlwaysGrows, marker.Shrink, 3, 7, false},
		{"exactly covers, never, shrink", cs, 3, 6, marker.NeverGrows, marker.Shrink, 3, 3, false},
		{"exactly covers, always, shrink", cs, 3, 6, marker.AlwaysGrows, marker.Shrink, 3, 5, false},
		{"exactly covers, collapse", cs, 3, 6, marker.AlwaysGrows, marker.Collapse, 3, 3, true},
		{"empty at insert, never", ins, 3, 3, marker.NeverGrows, marker.Shrink, 3, 3, false},
		{"empty at insert, always", ins, 3, 3, marker.AlwaysGrows, marker.Shrink, 3, 5, false},
		{"empty at insert, after", ins, 3, 3, marker.GrowsAfter, marker.Shrink, 5, 5, false},
		{"empty at insert, before", ins, 3, 3, marker.GrowsBefore, marker.Shrink, 3, 3, false},
		{"insert at start, before", ins, 3, 5, marker.GrowsBefore, marker.Shrink, 3, 7, false},
		{"insert at start, after", ins, 3, 5, marker.GrowsAfter, marker.Shrink, 5, 7, false},
		{"insert at end, after", ins, 1, 3, marker.GrowsAfter, marker.Shrink, 1, 5, false},
		{"insert at end, before", ins, 1, 3, marker.GrowsBefore, marker.Shrink, 1, 3, false},
	} {
		var set marker.Set
		_, mk, err := set.Add(marker.Spec{Start: c.s, End: c.e, Stick: c.st, OnDelete: c.od}, 0)
		if err != nil {
			t.Fatal(err)
		}
		got := mk.Map(c.cs)
		if got.ID != mk.ID || got.Start != c.ws || got.End != c.we || got.Deleted != c.dead {
			t.Errorf("%s: got %+v, want [%d,%d] deleted=%v", c.name, got, c.ws, c.we, c.dead)
		}
	}
}

// Buffer markers under concurrent edits, adds, removes and lookups, across
// several re-stamps (every 4096 entries). At the end every marker the
// model still has must be found by ID where a replay of the log puts it.
func TestBufferMarkersConcurrentRestamp(t *testing.T) {
	b := buffer.New(rope.FromString("0123456789"), buffer.Options{})
	type added struct {
		mk  marker.Mark
		rev buffer.Rev
	}
	var mu sync.Mutex
	var all []added
	removed := map[marker.ID]bool{}
	var wg sync.WaitGroup
	for g := range 3 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			r := rand.New(rand.NewPCG(uint64(g), 11))
			for range 5000 {
				s := b.Snapshot()
				n := s.Text().Len()
				st := r.IntN(n + 1)
				en := st
				if n > 40 && r.IntN(2) == 0 {
					en = st + r.IntN(min(3, n-st)+1)
				}
				b.Apply(buffer.Tx{Actor: buffer.ActorID(g + 1), Base: s.Rev(),
					Changes: mustSet(t, n, change.Replace{Start: st, End: en, Text: "ab"[:r.IntN(3)]})})
			}
		}()
	}
	wg.Add(1)
	go func() {
		defer wg.Done()
		r := rand.New(rand.NewPCG(77, 11))
		for i := range 3000 {
			s := b.Snapshot()
			n := s.Text().Len()
			st := r.IntN(n + 1)
			en := st + r.IntN(min(4, n-st)+1)
			// AddMarker validates against the head, which may have moved: errors are fine.
			before := b.Snapshot().Rev()
			mk, err := b.AddMarker(marker.Spec{Start: st, End: en, Stick: marker.Stickiness(r.IntN(4)), OnDelete: []marker.OnDelete{marker.Shrink, marker.Collapse}[r.IntN(2)]})
			after := b.Snapshot().Rev()
			if err == nil && before == after {
				mu.Lock()
				all = append(all, added{mk, before})
				mu.Unlock()
			} else if err == nil {
				b.RemoveMarker(mk.ID) // revision unknown to the test: drop it
			}
			if i%7 == 0 {
				mu.Lock()
				if len(all) > 0 {
					a := all[r.IntN(len(all))]
					if !removed[a.mk.ID] {
						removed[a.mk.ID] = true
						mu.Unlock()
						b.RemoveMarker(a.mk.ID)
						continue
					}
				}
				mu.Unlock()
			}
			if len(all) > 0 {
				b.Snapshot().Marker(all[r.IntN(len(all))].mk.ID)
			}
		}
	}()
	wg.Wait()
	s := b.Snapshot()
	t.Logf("head %d, %d markers tracked, %d in set", s.Rev(), len(all), s.Markers().Len())
	live := 0
	for _, a := range all {
		want, ok := a.mk, !removed[a.mk.ID]
		if ok {
			for e := range s.Entries(a.rev) {
				want = want.Map(e.Changes)
			}
		}
		got, found := s.Marker(a.mk.ID)
		if found != ok || ok && got != want {
			t.Fatalf("marker %d added at rev %d: Snapshot.Marker = %+v, %v; replay says %+v, %v", a.mk.ID, a.rev, got, found, want, ok)
		}
		if ok {
			live++
		}
	}
	if live != s.Markers().Len() {
		t.Errorf("%d live markers by replay, set has %d", live, s.Markers().Len())
	}
}
