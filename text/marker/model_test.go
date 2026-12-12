package marker

import (
	"fmt"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/text/rope"
)

// naivePos maps pos through edits (canonical, sorted) by the closed-region
// rule, written out independently of change.MapPos. It returns the mapped
// position and the index of the replacement holding pos, or -1.
func naivePos(edits []change.Replace, pos int, b rope.Bias) (int, int) {
	delta := 0
	for i, e := range edits {
		if pos < e.Start {
			break
		}
		if pos <= e.End {
			if b == rope.Left {
				return e.Start + delta, i
			}
			return e.Start + delta + len(e.Text), i
		}
		delta += len(e.Text) - (e.End - e.Start)
	}
	return pos + delta, -1
}

// naiveMap is the model of Mark.Map.
func naiveMap(m Mark, cs change.Set) Mark {
	edits := cs.Edits()
	sb, eb := m.Stick.Biases()
	from, ri := naivePos(edits, m.Start, sb)
	to, rj := naivePos(edits, m.End, eb)
	cov := false
	if ri >= 0 && ri == rj {
		e := edits[ri]
		cov = m.Start < m.End || e.Start < m.Start && m.Start < e.End
	}
	if cov && m.OnDelete == Collapse {
		p, _ := naivePos(edits, m.Start, rope.Left)
		m.Start, m.End, m.Deleted = p, p, true
		return m
	}
	if from > to {
		from = to
	}
	m.Start, m.End = from, to
	return m
}

// randomSet returns a random change to a text of n bytes, biased towards
// small edits near earlier ones so that markers get hit.
func randomSet(r *rand.Rand, n int) change.Set {
	k := 1 + r.IntN(3)
	var edits []change.Replace
	pos := 0
	for range k {
		if pos > n {
			break
		}
		start := pos + r.IntN(n-pos+1)
		end := start
		if r.IntN(2) == 0 {
			end = min(n, start+r.IntN(6))
		}
		text := strings.Repeat("x", r.IntN(4))
		edits = append(edits, change.Replace{Start: start, End: end, Text: text})
		pos = end + 1
	}
	cs, err := change.New(n, edits...)
	if err != nil {
		panic(err)
	}
	return cs
}

func randomSpec(r *rand.Rand, n int) Spec {
	a, b := r.IntN(n+1), r.IntN(n+1)
	if r.IntN(3) == 0 {
		b = a
	}
	return Spec{
		Start: min(a, b), End: max(a, b),
		Layer:    Layer(r.IntN(3)),
		Stick:    Stickiness(r.IntN(4)),
		OnDelete: OnDelete(r.IntN(2)),
		Data:     r.Uint64(),
	}
}

type markerModel struct {
	n     int
	live  map[ID]Mark
	stamp map[ID]int // index into log at which the marker was added
	log   []change.Set
}

// TestModel checks M1: after random adds, removes and changes, Mark.Map
// agrees with an independent model, and each marker's stamp mapped change
// by change through the log is where the model has it.
func TestModel(t *testing.T) {
	seeds := 300
	if testing.Short() {
		seeds = 30
	}
	for seed := range seeds {
		t.Run(fmt.Sprint(seed), func(t *testing.T) { runModel(t, uint64(seed), 300) })
	}
}

func runModel(t *testing.T, seed uint64, steps int) {
	r := rand.New(rand.NewPCG(seed, 7))
	var s Set
	md := markerModel{n: 20 + r.IntN(40), live: map[ID]Mark{}, stamp: map[ID]int{}}
	for step := range steps {
		switch op := r.IntN(10); {
		case op < 4:
			spec := randomSpec(r, md.n)
			var mk Mark
			var err error
			s, mk, err = s.Add(spec, uint64(len(md.log)))
			if err != nil {
				t.Fatalf("seed %d step %d: Add(%+v): %v", seed, step, spec, err)
			}
			md.live[mk.ID] = mk
			md.stamp[mk.ID] = len(md.log)
		case op < 5 && len(md.live) > 0:
			ids := mapKeys(md.live)
			id := ids[r.IntN(len(ids))]
			var ok bool
			if s, ok = s.Remove(id); !ok {
				t.Fatalf("seed %d step %d: Remove(%d) found nothing", seed, step, id)
			}
			if _, ok = s.Remove(id); ok {
				t.Fatalf("seed %d step %d: Remove(%d) twice", seed, step, id)
			}
			delete(md.live, id)
		case op < 6 && len(md.live) > 0:
			// Re-stamp at the current revision, as the buffer does.
			rev := uint64(len(md.log))
			s = s.Restamp(rev, func(i uint64) change.Set { return md.log[i] })
			for id := range md.live {
				md.stamp[id] = int(rev)
			}
		default:
			cs := randomSet(r, md.n)
			for id, mk := range md.live {
				want := naiveMap(mk, cs)
				if got := mk.Map(cs); got != want {
					t.Fatalf("seed %d step %d: Mark.Map(%+v, %v) = %+v; model %+v", seed, step, mk, cs, got, want)
				}
				md.live[id] = want
			}
			md.log = append(md.log, cs)
			md.n = cs.LenAfter()
		}
		md.check(t, s, fmt.Sprintf("seed %d step %d", seed, step))
	}
}

func mapKeys(m map[ID]Mark) []ID {
	ids := make([]ID, 0, len(m))
	for id := range m {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	return ids
}

func (md *markerModel) check(t *testing.T, s Set, where string) {
	t.Helper()
	if s.Len() != len(md.live) {
		t.Fatalf("%s: Len = %d, model %d", where, s.Len(), len(md.live))
	}
	// M1: each stamp, mapped change by change, is where the marker is.
	for id, mk := range md.live {
		rev, st, ok := s.Stamp(id)
		if !ok || int(rev) != md.stamp[id] {
			t.Fatalf("%s: Stamp(%d) = %d,%v; want rev %d", where, id, rev, ok, md.stamp[id])
		}
		for _, cs := range md.log[rev:] {
			st = st.Map(cs)
		}
		if st != mk {
			t.Fatalf("%s: marker %d: stamp mapped to %+v; model %+v", where, id, st, mk)
		}
	}
}

// TestPersistence checks that Add, Remove and Restamp leave the receiver
// unchanged.
func TestPersistence(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2))
	var s Set
	type frozen struct {
		s    Set
		want []stamp
	}
	var olds []frozen
	all := func(s Set) []stamp {
		var out []stamp
		for id := range s.next + 1 {
			if rev, mk, ok := s.Stamp(id); ok {
				out = append(out, stamp{rev, mk})
			}
		}
		return out
	}
	for i := range 500 {
		switch r.IntN(3) {
		case 0:
			s, _, _ = s.Add(randomSpec(r, 50), uint64(i))
		case 1:
			s, _ = s.Remove(ID(r.IntN(int(s.next) + 1)))
		default:
			s = s.WithStamps(s.Restamp(0, nil))
		}
		olds = append(olds, frozen{s, all(s)})
	}
	for i, f := range olds {
		if got := all(f.s); !slices.Equal(got, f.want) {
			t.Fatalf("snapshot %d changed", i)
		}
	}
}

func TestSpecErrors(t *testing.T) {
	var s Set
	for _, spec := range []Spec{
		{Start: -1, End: 0},
		{Start: 3, End: 2},
		{Stick: 4},
		{OnDelete: 2},
	} {
		if _, _, err := s.Add(spec, 0); err == nil {
			t.Errorf("Add(%+v) succeeded", spec)
		}
	}
}

// TestSweepEqualsMap checks Restamp's sweep against Mark.Map applied
// marker by marker: many markers (dense, nested, empty, at replacement
// edges) in several stamp groups, through long logs of multi-replacement
// changes.
func TestSweepEqualsMap(t *testing.T) {
	for seed := range uint64(200) {
		r := rand.New(rand.NewPCG(seed, 99))
		n := 30 + r.IntN(200)
		var s Set
		var log []change.Set
		type want struct {
			rev uint64
			mk  Mark
		}
		var all []want
		for step := range 150 {
			if r.IntN(5) == 0 || step < 3 {
				for range 1 + r.IntN(40) {
					sp := randomSpec(r, n)
					var mk Mark
					s, mk, _ = s.Add(sp, uint64(len(log)))
					all = append(all, want{uint64(len(log)), mk})
				}
			}
			cs := randomSet(r, n)
			log = append(log, cs)
			n = cs.LenAfter()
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

// TestWithStampsMerges checks that a re-stamp survives markers added and
// removed after it was taken.
func TestWithStampsMerges(t *testing.T) {
	var s Set
	var ids []ID
	for i := range 10 {
		var mk Mark
		s, mk, _ = s.Add(Spec{Start: i, End: i + 1}, 0)
		ids = append(ids, mk.ID)
	}
	cs, _ := change.New(20, change.Replace{Start: 0, End: 0, Text: "xx"})
	fresh := s.Restamp(1, func(uint64) change.Set { return cs })
	s, _ = s.Remove(ids[3])
	s, added, _ := s.Add(Spec{Start: 5, End: 5}, 1)
	m := s.WithStamps(fresh)
	if m.Len() != 10 {
		t.Fatalf("Len %d", m.Len())
	}
	if _, _, ok := m.Stamp(ids[3]); ok {
		t.Fatal("removed marker came back")
	}
	if rev, mk, ok := m.Stamp(added.ID); !ok || rev != 1 || mk != added {
		t.Fatalf("added marker: %d %+v %v", rev, mk, ok)
	}
	for _, id := range ids {
		if id == ids[3] {
			continue
		}
		if rev, mk, _ := m.Stamp(id); rev != 1 || mk.Start != int(id-1)+2 {
			t.Fatalf("marker %d not re-stamped: rev %d %+v", id, rev, mk)
		}
	}
}
