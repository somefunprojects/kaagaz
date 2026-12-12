package buffer

import (
	"cmp"
	"fmt"
	"math/rand/v2"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/text/marker"
	"github.com/somefunprojects/kaagaz/text/rope"
)

// Round 4 reviewer (rev4-dead-e): attacks on the per-snapshot QueryMarkers
// cache (f0372207). The reference answer is the pre-cache one: every stamp
// mapped one entry at a time through the log (mapMark), filtered, sorted.

func zzDeadE4RBrute(s *Snapshot, layer marker.Layer, start, end int) []marker.Mark {
	if end < start {
		return nil
	}
	var out []marker.Mark
	for rev, mk := range s.markers.Stamps() {
		if mk.Layer != layer {
			continue
		}
		if mk = s.mapMark(mk, Rev(rev)); mk.Start <= end && mk.End >= start {
			out = append(out, mk)
		}
	}
	slices.SortFunc(out, func(a, b marker.Mark) int { return cmp.Or(cmp.Compare(a.Start, b.Start), cmp.Compare(a.ID, b.ID)) })
	return out
}

func zzDeadE4RQuery(s *Snapshot, layer marker.Layer, start, end int) []marker.Mark {
	var out []marker.Mark
	for mk := range s.QueryMarkers(layer, start, end) {
		out = append(out, mk)
	}
	return out
}

func zzDeadE4RCheck(t *testing.T, what string, s *Snapshot, layer marker.Layer, start, end int) {
	t.Helper()
	got, want := zzDeadE4RQuery(s, layer, start, end), zzDeadE4RBrute(s, layer, start, end)
	if !slices.Equal(got, want) {
		t.Fatalf("%s: rev %d layer %d [%d,%d]: QueryMarkers %d marks, mapped stamps %d\n got  %v\n want %v",
			what, s.Rev(), layer, start, end, len(got), len(want), head(got), head(want))
	}
}

func head(ms []marker.Mark) []marker.Mark { return ms[:min(len(ms), 6)] }

func zzDeadE4REdit(t *testing.T, b *Buffer, r *rand.Rand) {
	t.Helper()
	s := b.Snapshot()
	n := s.Text().Len()
	a := r.IntN(n + 1)
	e := min(n, a+r.IntN(12))
	if r.IntN(3) == 0 {
		e = a
	}
	txt := strings.Repeat("x", r.IntN(9))
	if r.IntN(5) == 0 {
		txt += "\n"
	}
	cs, err := change.New(n, change.Replace{Start: a, End: e, Text: txt})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := b.Apply(Tx{Actor: 1, Base: s.Rev(), Changes: cs}); err != nil {
		t.Fatal(err)
	}
}

// TestZZDeadE4RQueryCacheMatchesMappedStamps: a random session of edits,
// marker adds and removes on three layers (one always empty), with
// re-stamps (every restampEvery entries), querying the head and older
// snapshots kept from before later edits, struct copies of a queried
// snapshot, and ranges at 0, at the text's end and past it. Every answer
// must equal the stamps mapped one by one.
func TestZZDeadE4RQueryCacheMatchesMappedStamps(t *testing.T) {
	r := rand.New(rand.NewPCG(4, 4))
	line := "func f() { return 1 }\n"
	b := New(rope.FromString(strings.Repeat(line, 400)), Options{})
	var ids []marker.ID
	add := func() {
		n := b.Snapshot().Text().Len()
		a := r.IntN(n + 1)
		e := min(n, a+r.IntN(40))
		if r.IntN(4) == 0 {
			e = a
		}
		mk, err := b.AddMarker(marker.Spec{Start: a, End: e, Layer: marker.Layer(1 + r.IntN(2)), Stick: marker.Stickiness(r.IntN(4)), OnDelete: marker.Collapse})
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, mk.ID)
	}
	for range 300 {
		add()
	}
	var kept []*Snapshot
	ranges := func(s *Snapshot) [][2]int {
		n := s.Text().Len()
		a := r.IntN(n + 1)
		return [][2]int{{0, 0}, {n, n}, {0, n}, {n + 5, n + 9}, {-5, -1}, {a, min(n, a+30)}, {a, a}, {5, 3}}
	}
	steps := 2600
	if testing.Short() {
		steps = 2200 // still crosses two re-stamps
	}
	for i := range steps {
		zzDeadE4REdit(t, b, r)
		switch r.IntN(10) {
		case 0:
			add()
		case 1:
			if len(ids) > 0 {
				k := r.IntN(len(ids))
				b.RemoveMarker(ids[k])
				ids = slices.Delete(ids, k, k+1)
			}
		}
		if i%7 != 0 {
			continue
		}
		s := b.Snapshot()
		for _, layer := range []marker.Layer{1, 2, 3} {
			for _, rg := range ranges(s) {
				zzDeadE4RCheck(t, "head", s, layer, rg[0], rg[1])
			}
		}
		c := *s // a copy shares the kept lists; it is the same snapshot
		zzDeadE4RCheck(t, "copy", &c, 1, 0, c.Text().Len())
		if i%50 == 0 {
			kept = append(kept, s)
		}
		// Old snapshots, queried after later edits, adds, removes and
		// re-stamps, answer as of themselves.
		if len(kept) > 0 {
			o := kept[r.IntN(len(kept))]
			for _, layer := range []marker.Layer{1, 2, 3} {
				zzDeadE4RCheck(t, "kept", o, layer, 0, o.Text().Len())
			}
		}
	}
	// SnapshotAt and At rebuild snapshots without markers or a kept list.
	s := b.Snapshot()
	for _, rev := range []Rev{s.Rev() / 2, s.Rev() - 1} {
		o, err := b.SnapshotAt(rev)
		if err != nil {
			t.Fatal(err)
		}
		zzDeadE4RCheck(t, "SnapshotAt", o, 1, 0, o.Text().Len())
	}
}

// TestZZDeadE4RQueryCacheRace: one snapshot (and struct copies of it) is
// queried from many goroutines at once, on several layers, while the
// writer keeps editing and adding/removing markers and a re-stamp runs.
// Run with -race.
func TestZZDeadE4RQueryCacheRace(t *testing.T) {
	line := strings.Repeat("abcdefghij", 6) + "\n"
	b := New(rope.FromString(strings.Repeat(line, 3100)), Options{})
	var ids []marker.ID
	for i := range 3000 {
		mk, err := b.AddMarker(marker.Spec{Start: i * len(line), End: i*len(line) + 10, Layer: marker.Layer(1 + i%3), OnDelete: marker.Collapse})
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, mk.ID)
	}
	r := rand.New(rand.NewPCG(9, 9))
	for range restampEvery - 1 {
		zzDeadE4REdit(t, b, r)
	}
	s := b.Snapshot()
	want := map[marker.Layer][]marker.Mark{}
	for _, l := range []marker.Layer{1, 2, 3, 4} {
		want[l] = zzDeadE4RBrute(s, l, 0, s.Text().Len())
	}
	var wg sync.WaitGroup
	errs := make(chan string, 64)
	for g := range 16 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			snap := s
			if g%2 == 1 {
				c := *s
				snap = &c
			}
			for k := range 4 {
				l := marker.Layer(1 + (g+k)%4)
				if got := zzDeadE4RQuery(snap, l, 0, snap.Text().Len()); !slices.Equal(got, want[l]) {
					errs <- fmt.Sprintf("goroutine %d layer %d: %d marks, want %d", g, l, len(got), len(want[l]))
				}
			}
		}()
	}
	// The writer, meanwhile: edits (crossing a re-stamp), adds, removes,
	// and queries of the heads it makes.
	wg.Add(1)
	go func() {
		defer wg.Done()
		wr := rand.New(rand.NewPCG(1, 2))
		for i := range 40 {
			zzDeadE4REdit(t, b, wr)
			if i%5 == 0 {
				b.RemoveMarker(ids[i])
				b.AddMarker(marker.Spec{Start: i, End: i + 3, Layer: 2})
			}
			h := b.Snapshot()
			zzDeadE4RQuery(h, 2, 0, h.Text().Len())
		}
	}()
	wg.Wait()
	close(errs)
	for e := range errs {
		t.Error(e)
	}
}

// TestZZDeadE4RQueryCacheMemory: a long session that queries the head
// after every edit (3 000 markers, a 5 MB file) must not keep the kept
// lists of the snapshots it has left behind: the retained heap with
// queries must be within 2 MB of the same session without them.
func TestZZDeadE4RQueryCacheMemory(t *testing.T) {
	if testing.Short() {
		t.Skip("5 MB file, thousands of edits")
	}
	run := func(query bool) uint64 {
		line := strings.Repeat("abcdefghij", 8) + "\n"
		b := New(rope.FromString(strings.Repeat(line, 5<<20/len(line))), Options{})
		for i := range 3000 {
			b.AddMarker(marker.Spec{Start: i * 1700, End: i*1700 + 30, Layer: marker.Layer(1 + i%2)})
		}
		r := rand.New(rand.NewPCG(3, 3))
		for range 3000 {
			zzDeadE4REdit(t, b, r)
			if query {
				s := b.Snapshot()
				for range s.QueryMarkers(1, 0, 10) {
				}
				for range s.QueryMarkers(2, 0, 10) {
				}
			}
		}
		runtime.GC()
		runtime.GC()
		var ms runtime.MemStats
		runtime.ReadMemStats(&ms)
		runtime.KeepAlive(b)
		return ms.HeapAlloc
	}
	without := run(false)
	with := run(true)
	if with > without+2<<20 {
		t.Fatalf("retained heap with queries %d MB, without %d MB", with>>20, without>>20)
	}
	t.Logf("retained heap: with queries %.1f MB, without %.1f MB", float64(with)/(1<<20), float64(without)/(1<<20))
}

// TestZZDeadE4RFirstQueryCost: every edit publishes a snapshot with an
// empty kept list, so the first query after each keystroke pays the whole
// sweep. With 3 000 markers 1 023 entries behind it must stay well under
// a frame (4 ms here, a quarter of 16 ms), median of 15 fresh snapshots.
func TestZZDeadE4RFirstQueryCost(t *testing.T) {
	line := strings.Repeat("abcdefghij", 6) + "\n"
	b := New(rope.FromString(strings.Repeat(line, 3100)), Options{})
	for i := range 3000 {
		b.AddMarker(marker.Spec{Start: i * len(line), End: i*len(line) + 10, Layer: 5})
	}
	r := rand.New(rand.NewPCG(5, 5))
	for range restampEvery - 16 {
		zzDeadE4REdit(t, b, r)
	}
	var ds []float64
	for range 15 {
		zzDeadE4REdit(t, b, r)
		s := b.Snapshot()
		t0 := nowNanos()
		for range s.QueryMarkers(5, 100, 200) {
		}
		ds = append(ds, float64(nowNanos()-t0)/1e6)
	}
	slices.Sort(ds)
	if ds[7] > 4 {
		t.Fatalf("first query per snapshot: median %.2f ms (all %v)", ds[7], ds)
	}
	t.Logf("first query per snapshot: median %.2f ms", ds[7])
}

func nowNanos() int64 { return time.Now().UnixNano() }
