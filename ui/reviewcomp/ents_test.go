package reviewcomp

import (
	"math/rand/v2"
	"runtime"
	"slices"
	"testing"
)

// flatEnts is a list as a plain slice, the reference entList must match.
func flatEnts(l *entList) []ent {
	var out []ent
	for k, e := range l.all() {
		if k != len(out) {
			panic("all: indices out of order")
		}
		out = append(out, e)
	}
	return out
}

func entSeg(n int) *seg { return &seg{lo: 0, hi: n} }

// checkEnts checks l against want: entries, starts, search, and the
// chunks' sizes (every chunk chunkMin..chunkMax but for a list of one).
func checkEnts(t *testing.T, l *entList, want []ent) {
	t.Helper()
	if l.len() != len(want) {
		t.Fatalf("len %d, want %d", l.len(), len(want))
	}
	got := flatEnts(l)
	start := 0
	for k := range want {
		if got[k].sg != want[k].sg || got[k].r0 != want[k].r0 {
			t.Fatalf("entry %d: got seg %p r0 %d, want %p r0 %d", k, got[k].sg, got[k].r0, want[k].sg, want[k].r0)
		}
		if got[k].start != start || l.at(k).start != start {
			t.Fatalf("entry %d: start %d (at %d), want %d", k, got[k].start, l.at(k).start, start)
		}
		if l.at(k).sg != want[k].sg {
			t.Fatalf("at(%d) differs from all()", k)
		}
		for i := start; i < start+want[k].sg.len(); i++ {
			if c := l.search(func(e ent) bool { return e.start+e.sg.len() > i }); c != k {
				t.Fatalf("item %d: entry %d, want %d", i, c, k)
			}
		}
		start += want[k].sg.len()
	}
	if c := l.search(func(e ent) bool { return false }); c != len(want) {
		t.Fatalf("search of none: %d, want %d", c, len(want))
	}
	if len(l.tail) == 0 && len(l.chunks) > 1 {
		for c, ch := range l.chunks {
			if len(ch.e) < chunkMin || len(ch.e) > chunkMax {
				t.Fatalf("chunk %d of %d holds %d entries", c, len(l.chunks), len(ch.e))
			}
		}
	}
}

func TestEntListSpliceMatchesFlat(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2))
	for round := range 300 {
		var l entList
		var want []ent
		n := r.IntN(400)
		start := 0
		for i := range n {
			g := entSeg(1 + r.IntN(4))
			e := ent{sg: g, start: start, r0: i}
			start += g.len()
			l.push(e)
			want = append(want, e)
		}
		checkEnts(t, &l, want)
		for step := range 20 {
			// replacements in order, apart, some of nothing
			var repl []segRepl
			k := 0
			for k <= len(want) && r.IntN(3) > 0 {
				k0 := k + r.IntN(max(1, min(80, len(want)-k+1)))
				if k0 > len(want) {
					break
				}
				k1 := min(len(want), k0+r.IntN(70))
				var segs []*seg
				for range r.IntN(70) {
					g := entSeg(r.IntN(4)) // a segment of no items too
					g.r0 = 1000 + r.IntN(1000)
					segs = append(segs, g)
				}
				repl = append(repl, segRepl{k0: k0, k1: k1, segs: segs})
				k = k1 + 1
			}
			before := flatEnts(&l)
			nl := l.spliced(repl)
			if !slices.Equal(flatEnts(&l), before) {
				t.Fatalf("round %d step %d: the list spliced changed", round, step)
			}
			var w []ent
			k = 0
			for _, rp := range repl {
				w = append(w, want[k:rp.k0]...)
				for _, g := range rp.segs {
					w = append(w, ent{sg: g, r0: g.r0})
				}
				k = rp.k1
			}
			w = append(w, want[k:]...)
			checkEnts(t, &nl, w)
			l, want = nl, w
			// starts as shown, for the next round's reference
			for i, e := range flatEnts(&l) {
				want[i].start = e.start
			}
		}
	}
}

// A splice of one entry among many shares the chunks it does not touch:
// its allocation does not grow with the entries (R102).
func TestEntListSpliceSharesChunks(t *testing.T) {
	alloc := func(n int) uint64 {
		var l entList
		for i := range n {
			l.push(ent{sg: entSeg(1), start: i, r0: i})
		}
		repl := []segRepl{{k0: n / 2, k1: n/2 + 1, segs: []*seg{entSeg(1)}}}
		var m0, m1 runtime.MemStats
		runtime.ReadMemStats(&m0)
		_ = l.spliced(repl)
		runtime.ReadMemStats(&m1)
		return m1.TotalAlloc - m0.TotalAlloc
	}
	lo, hi := alloc(1000), alloc(4000)
	t.Logf("a splice of 1 entry: %d B of 1000 entries, %d B of 4000", lo, hi)
	if hi > lo+(4000-1000)/chunkMin*48 { // a chunk's header (40 B) a chunk of entries, no more

		t.Fatalf("a splice of 1 entry among 4000 allocated %d B (1000: %d B)", hi, lo)
	}
}
