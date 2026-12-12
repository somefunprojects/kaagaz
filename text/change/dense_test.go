package change

import (
	"math/rand/v2"
	"slices"
	"sort"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/somefunprojects/kaagaz/text/rope"
)

// Every rune is unique (3-byte CJK), so identity can be tracked through
// edits. Offsets are multiples of 3.
type uniq struct{ next rune }

func (u *uniq) str(n int) string {
	var b strings.Builder
	for range n {
		b.WriteRune(0x4E00 + u.next)
		u.next++
	}
	return b.String()
}

// dense generator: lots of touching edits, equal-offset inserts, deletes
// covering where the other side inserts.
func denseEdits(rng source, u *uniq, nRunes int) []Replace {
	var out []Replace
	p := 0
	for p <= nRunes {
		switch rng.IntN(6) {
		case 0: // pure insert, maybe several at one offset
			for range 1 + rng.IntN(2) {
				out = append(out, Replace{3 * p, 3 * p, u.str(1 + rng.IntN(2))})
			}
		case 1, 2: // replace/delete a range, possibly touching the previous
			q := min(nRunes, p+1+rng.IntN(4))
			if q > p {
				t := ""
				if rng.IntN(2) == 0 {
					t = u.str(rng.IntN(3))
				}
				out = append(out, Replace{3 * p, 3 * q, t})
				p = q
				continue
			}
		}
		p += rng.IntN(3)
		if rng.IntN(3) == 0 {
			p++
		}
	}
	return out
}

func mustNew(t testing.TB, n int, es []Replace) Set {
	s, err := New(n, es...)
	if err != nil {
		t.Fatalf("New: %v %v", err, es)
	}
	return s
}

// modelMerge: independent spec of the merged text of two concurrent sets.
// Groups = connected components of closed intervals [Start,End] of both.
// Inside a group all original bytes go; texts are concatenated ordered by
// (Start, side priority, order within set).
func modelMerge(doc string, a, o Set, aFirst bool) string {
	type ev struct {
		e    Replace
		side int // 0 first on ties
		idx  int
	}
	var evs []ev
	for i, e := range a.edits {
		s := 1
		if aFirst {
			s = 0
		}
		evs = append(evs, ev{e, s, i})
	}
	for i, e := range o.edits {
		s := 0
		if aFirst {
			s = 1
		}
		evs = append(evs, ev{e, s, i})
	}
	sort.SliceStable(evs, func(i, j int) bool {
		x, y := evs[i], evs[j]
		if x.e.Start != y.e.Start {
			return x.e.Start < y.e.Start
		}
		if x.e.End != y.e.End {
			return x.e.End < y.e.End
		}
		if x.side != y.side {
			return x.side < y.side
		}
		return x.idx < y.idx
	})
	var b strings.Builder
	pos := 0
	for i := 0; i < len(evs); {
		g0, g1 := evs[i].e.Start, evs[i].e.End
		j := i
		var txt strings.Builder
		for j < len(evs) && evs[j].e.Start <= g1 {
			g1 = max(g1, evs[j].e.End)
			txt.WriteString(evs[j].e.Text)
			j++
		}
		b.WriteString(doc[pos:g0])
		b.WriteString(txt.String())
		pos = g1
		i = j
	}
	b.WriteString(doc[pos:])
	return b.String()
}

func TestDenseLaws(t *testing.T) {
	rng := rand.New(rand.NewPCG(uint64(1), 2))
	for iter := 0; iter < 30000; iter++ {
		checkDense(t, rng)
	}
}

func FuzzDenseLaws(f *testing.F) {
	f.Add([]byte{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16, 17, 18, 19, 20})
	f.Fuzz(func(t *testing.T, data []byte) {
		src := bytesSource(data)
		checkDense(t, &src)
	})
}

func checkDense(t *testing.T, rng source) {
	{
		u := &uniq{}
		n := rng.IntN(12)
		doc := u.str(n)
		a := mustNew(t, len(doc), denseEdits(rng, u, n))
		o := mustNew(t, len(doc), denseEdits(rng, u, n))

		// Map convergence and independent ordering model.
		for _, before := range []bool{false, true} {
			am, om := a.Map(o, before), o.Map(a, !before)
			x := apply(apply(doc, o), am)
			y := apply(apply(doc, a), om)
			if x != y {
				t.Fatalf("diverge before=%v doc=%q a=%v o=%v", before, doc, a, o)
			}
			if want := modelMerge(doc, a, o, before); x != want {
				t.Fatalf("Map order before=%v: got %q want %q\na=%v\no=%v", before, x, want, a, o)
			}
			// CM law: a∘map(o,a) ≡ o∘map(a,o,true)
			if apply(doc, a.Compose(om)) != apply(doc, o.Compose(am)) {
				t.Fatal("compose-map law")
			}
		}

		// Compose associativity (as canonical sets).
		mid := apply(doc, a)
		b := mustNew(t, len(mid), denseEdits(rng, u, utf8.RuneCountInString(mid)))
		mid2 := apply(mid, b)
		c := mustNew(t, len(mid2), denseEdits(rng, u, utf8.RuneCountInString(mid2)))
		l, r := a.Compose(b).Compose(c), a.Compose(b.Compose(c))
		if !equal(l, r) {
			t.Fatalf("compose not associative:\n%v\n%v\na=%v b=%v c=%v", l, r, a, b, c)
		}
		if apply(doc, l) != apply(mid2, c) {
			t.Fatal("C1")
		}
		// Inverse round trip, and inverse composes to identity effect.
		res, inv := a.Apply(rope.FromString(doc))
		if back, _ := inv.Apply(res); back.String() != doc {
			t.Fatal("inverse")
		}
		if apply(doc, a.Compose(inv)) != doc {
			t.Fatal("a∘inv")
		}

		// MapPos vs Apply: identity of runes outside regions; inserted text
		// between Left and Right inside.
		out := apply(doc, a)
		for p := 0; p <= len(doc); p += 3 {
			lo, _ := a.MapPos(p, rope.Left, Simple)
			hi, _ := a.MapPos(p, rope.Right, Simple)
			if in := inRegion(a, p); in {
				found := false
				for _, e := range a.edits {
					if e.Start <= p && p <= e.End {
						found = out[lo:hi] == e.Text
					}
				}
				if !found {
					t.Fatalf("region text mismatch p=%d a=%v", p, a)
				}
			} else {
				if lo != hi {
					t.Fatal("lo!=hi outside")
				}
				if p < len(doc) && out[lo:lo+3] != doc[p:p+3] {
					t.Fatalf("identity lost at %d", p)
				}
			}
		}
		// MapSorted == MapPos for every position/bias.
		var ps []int
		var bs []rope.Bias
		for p := 0; p <= len(doc); p += 3 {
			ps = append(ps, p, p)
			bs = append(bs, rope.Left, rope.Right)
		}
		want := make([]int, len(ps))
		for i := range ps {
			want[i], _ = a.MapPos(ps[i], bs[i], Simple)
		}
		a.MapSorted(ps, bs)
		if !slices.Equal(ps, want) {
			t.Fatal("MapSorted")
		}
	}
}
