package marker

import (
	"math/rand/v2"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/text/change"
)

// edgeSet builds a multi-hunk change whose replacements start and end
// exactly at marker ends (and at 0 and the text end) most of the time.
func edgeSet(r *rand.Rand, n int, pts []int) change.Set {
	pick := func(lo int) int {
		if r.IntN(4) > 0 && len(pts) > 0 {
			for range 8 {
				if p := pts[r.IntN(len(pts))]; p >= lo && p <= n {
					return p
				}
			}
		}
		switch r.IntN(4) {
		case 0:
			return max(lo, 0)
		case 1:
			return n
		}
		return lo + r.IntN(n-lo+1)
	}
	var edits []change.Replace
	pos := 0
	for range 1 + r.IntN(6) {
		if pos > n {
			break
		}
		s := pick(pos)
		e := s
		switch r.IntN(4) {
		case 0: // pure insert
		case 1: // long deletion spanning many markers
			e = min(n, s+r.IntN(n-s+1))
		default:
			e = pick(s)
		}
		text := strings.Repeat("é", r.IntN(3)) + strings.Repeat("y", r.IntN(3))
		if r.IntN(5) == 0 {
			text = ""
		}
		edits = append(edits, change.Replace{Start: s, End: e, Text: text})
		pos = e + 1
	}
	cs, err := change.New(n, edits...)
	if err != nil {
		panic(err)
	}
	return cs
}

// TestZZDeadE2SweepEqualsMapAtEdges: like TestSweepEqualsMap, but every
// change aims at marker ends (current positions, from the Map oracle),
// markers are dense, nested and zero-width, at 0 and at the end, in
// several stamp groups, with stale stamps reaching far back.
func TestZZDeadE2SweepEqualsMapAtEdges(t *testing.T) {
	seeds := 400
	if testing.Short() {
		seeds = 150
	}
	for seed := range uint64(seeds) {
		r := rand.New(rand.NewPCG(seed, 0xdead2))
		n := 5 + r.IntN(60)
		var s Set
		var log []change.Set
		type want struct {
			rev uint64
			mk  Mark
		}
		var all []want
		now := map[ID]Mark{}
		for step := range 80 {
			if r.IntN(4) == 0 || step == 0 {
				for range 1 + r.IntN(25) {
					sp := randomSpec(r, n)
					switch r.IntN(5) {
					case 0:
						sp.Start, sp.End = 0, 0
					case 1:
						sp.Start, sp.End = n, n
					case 2:
						sp.Start, sp.End = 0, n
					}
					var mk Mark
					s, mk, _ = s.Add(sp, uint64(len(log)))
					all = append(all, want{uint64(len(log)), mk})
					now[mk.ID] = mk
				}
			}
			var pts []int
			for _, m := range now {
				pts = append(pts, m.Start, m.End)
			}
			cs := edgeSet(r, n, pts)
			log = append(log, cs)
			for id, m := range now {
				now[id] = m.Map(cs)
			}
			n = cs.LenAfter()
			// restamp part-way sometimes, so groups have different revs
			if r.IntN(10) == 0 {
				s = s.Restamp(uint64(len(log)), func(i uint64) change.Set { return log[i] })
			}
		}
		rs := s.Restamp(uint64(len(log)), func(i uint64) change.Set { return log[i] })
		for _, w := range all {
			mk := w.mk
			for _, cs := range log[w.rev:] {
				mk = mk.Map(cs)
			}
			rev, got, ok := rs.Stamp(mk.ID)
			if !ok || rev != uint64(len(log)) || got != mk {
				t.Fatalf("seed %d: marker %d stamped at %d: sweep %+v (rev %d), Map %+v", seed, mk.ID, w.rev, got, rev, mk)
			}
		}
	}
}

// TestZZDeadE2SweepHugeShift: 3 000 markers over a 5 MB text, one group,
// a thousand changes each with a big insertion or deletion at the front:
// every end shifts by megabytes; sweep must equal Map.
func TestZZDeadE2SweepHugeShift(t *testing.T) {
	const m, size = 3000, 5 << 20
	r := rand.New(rand.NewPCG(1, 2))
	var s Set
	var mks []Mark
	for range m {
		a, b := r.IntN(size), r.IntN(size)
		sp := Spec{Start: min(a, b), End: max(a, b), Stick: Stickiness(r.IntN(4)), OnDelete: OnDelete(r.IntN(2))}
		var mk Mark
		s, mk, _ = s.Add(sp, 0)
		mks = append(mks, mk)
	}
	big := strings.Repeat("z", 1<<20)
	n := size
	var log []change.Set
	for i := range 1000 {
		var cs change.Set
		if i%2 == 0 {
			cs, _ = change.New(n, change.Replace{Start: 0, End: 0, Text: big}, change.Replace{Start: n / 2, End: n/2 + 100, Text: "q"})
		} else {
			cs, _ = change.New(n, change.Replace{Start: 1, End: 1 << 20, Text: ""}, change.Replace{Start: n - 5, End: n, Text: "é"})
		}
		log = append(log, cs)
		n = cs.LenAfter()
	}
	rs := s.Restamp(uint64(len(log)), func(i uint64) change.Set { return log[i] })
	for _, mk := range mks {
		for _, cs := range log {
			mk = mk.Map(cs)
		}
		if _, got, _ := rs.Stamp(mk.ID); got != mk {
			t.Fatalf("marker %d: sweep %+v, Map %+v", mk.ID, got, mk)
		}
	}
}
