package change

import (
	"errors"
	"fmt"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/somefunprojects/kaagaz/text/rope"
)

const lawRounds = 20_000

// checkLaws checks C1-C3 and the Map, Overlaps and MapSorted properties on
// one random document and three random changes.
func checkLaws(t testing.TB, rng source) {
	t.Helper()
	doc := randText(rng, 12)
	a, b := randSet(t, rng, doc), randSet(t, rng, doc) // two changes to doc
	mid := apply(doc, a)
	c := randSet(t, rng, mid) // a change after a
	for _, s := range []Set{a, b, c} {
		checkCanonical(t, s)
	}

	// C1: compose is sequential application; the inverse undoes (checked
	// in applyRope); the rope Apply agrees with the model.
	ac := a.Compose(c)
	checkCanonical(t, ac)
	want := apply(mid, c)
	if got := apply(doc, ac); got != want {
		t.Fatalf("C1: apply(a∘c) = %q, want %q\ndoc %q\na %v\nc %v\na∘c %v", got, want, doc, a, c, ac)
	}
	if got := applyRope(t, doc, ac); got != want {
		t.Fatalf("rope Apply(a∘c) = %q, want %q", got, want)
	}
	if got := applyRope(t, doc, a); got != mid {
		t.Fatalf("rope Apply(a) = %q, want %q", got, mid)
	}

	// C2: both orders of transformation converge.
	for _, before := range []bool{false, true} {
		ba, ab := b.Map(a, before), a.Map(b, !before)
		checkCanonical(t, ba)
		checkCanonical(t, ab)
		x, y := apply(apply(doc, a), ba), apply(apply(doc, b), ab)
		if x != y {
			t.Fatalf("C2 (before=%v): a then b' = %q, b then a' = %q\ndoc %q\na %v\nb %v\nb' %v\na' %v", before, x, y, doc, a, b, ba, ab)
		}
		if x != apply(doc, a.Compose(ba)) {
			t.Fatalf("C2: a∘b' differs from applying a then b'")
		}
	}
	// Without conflicts or insertions competing for one offset, mapping is
	// just taking the union of the replacements.
	if len(a.Overlaps(b)) == 0 && !sharesStart(a, b) {
		union, err := New(len(doc), slices.Concat(a.edits, b.edits)...)
		if err != nil {
			t.Fatalf("union of non-conflicting sets: %v", err)
		}
		if got, want := apply(apply(doc, a), b.Map(a, false)), apply(doc, union); got != want {
			t.Fatalf("non-conflicting map = %q, union = %q\na %v\nb %v", got, want, a, b)
		}
	}

	// C3: mapping through a∘c equals mapping through a then c outside the
	// replacements of a∘c, and lands in the same inserted text inside one
	// (exact equality there is impossible; see DECISIONS.md). MapPos is
	// monotone, and the tracking modes match their definition.
	del := deletedBytes(a)
	prev := [2]int{}
	for p := 0; p <= len(doc); p++ {
		lo, _ := ac.MapPos(p, rope.Left, Simple)
		hi, _ := ac.MapPos(p, rope.Right, Simple)
		inside := inRegion(ac, p)
		for bi, bias := range []rope.Bias{rope.Left, rope.Right} {
			m, ok := a.MapPos(p, bias, Simple)
			if !ok {
				t.Fatalf("Simple MapPos reported a deletion")
			}
			step, _ := c.MapPos(m, bias, Simple)
			if got, _ := ac.MapPos(p, bias, Simple); !inside && got != step || inside && (step < lo || step > hi) {
				t.Fatalf("C3: (a∘c).MapPos(%d, %v) = %d, c(a(p)) = %d\na %v\nc %v\na∘c %v", p, bias, got, step, a, c, ac)
			}
			if p > 0 && m < prev[bi] {
				t.Fatalf("MapPos not monotone at %d", p)
			}
			prev[bi] = m
			for _, mode := range []MapMode{TrackDel, TrackBefore, TrackAfter} {
				mm, ok := a.MapPos(p, bias, mode)
				if mm != m || ok != modelTracks(del, p, mode) {
					t.Fatalf("MapPos(%d, %v, mode %d) = %d %v, want %d %v\na %v", p, bias, mode, mm, ok, m, modelTracks(del, p, mode), a)
				}
			}
		}
		if lo > hi {
			t.Fatalf("(a∘c).MapPos(%d): Left %d > Right %d", p, lo, hi)
		}
	}

	// MapSorted agrees with MapPos.
	pos := make([]int, 1+rng.IntN(8))
	bias := make([]rope.Bias, len(pos))
	for i := range pos {
		pos[i], bias[i] = rng.IntN(len(doc)+1), rope.Bias(rng.IntN(2))
	}
	slices.Sort(pos)
	want2 := make([]int, len(pos))
	for i, p := range pos {
		want2[i], _ = a.MapPos(p, bias[i], Simple)
	}
	a.MapSorted(pos, bias)
	if !slices.Equal(pos, want2) {
		t.Fatalf("MapSorted = %v, want %v", pos, want2)
	}

	// Overlaps agrees with a scan of all pairs by the byte-level definition.
	var brute []Overlap
	for i, e := range a.edits {
		for j, f := range b.edits {
			if modelConflict(e, f) {
				brute = append(brute, Overlap{i, j})
			}
		}
	}
	if got := a.Overlaps(b); !slices.Equal(got, brute) {
		t.Fatalf("Overlaps = %v, want %v\na %v\nb %v", got, brute, a, b)
	}
}

// modelConflict is the conflict rule of the design (§4.9) stated on bytes,
// independently of the implementation: the two delete a common byte, or
// one is an insertion at an offset whose bytes on both sides the other
// deletes.
func modelConflict(e, f Replace) bool {
	deletes := func(r Replace, i int) bool { return r.Start <= i && i < r.End }
	for i := e.Start; i < e.End; i++ {
		if deletes(f, i) {
			return true
		}
	}
	insideOf := func(ins, r Replace) bool {
		return ins.Start == ins.End && deletes(r, ins.Start-1) && deletes(r, ins.Start)
	}
	return insideOf(e, f) || insideOf(f, e)
}

// inRegion reports whether p lies in [Start, End] of a replacement of s.
func inRegion(s Set, p int) bool {
	for _, e := range s.edits {
		if e.Start <= p && p <= e.End {
			return true
		}
	}
	return false
}

func sharesStart(a, b Set) bool {
	for _, e := range a.edits {
		for _, f := range b.edits {
			if e.Start == f.Start {
				return true
			}
		}
	}
	return false
}

func TestLaws(t *testing.T) {
	rng := newRand(t)
	for range lawRounds {
		checkLaws(t, rng)
	}
}

// TestCanonicalUnique is C4: rewriting a set's replacements in an
// equivalent way (splitting one into touching pieces, adding no-ops,
// reordering) gives the same canonical set.
func TestCanonicalUnique(t *testing.T) {
	rng := newRand(t)
	for range lawRounds {
		doc := randText(rng, 12)
		s := randSet(t, rng, doc)
		var variant []Replace
		for _, e := range s.edits {
			if rng.IntN(2) == 0 {
				variant = append(variant, e)
				continue
			}
			// Split at a boundary of the deleted range and of the text.
			cut := e.Start + rng.IntN(e.End-e.Start+1)
			for cut < len(doc) && cut > e.Start && !isBoundary(doc, cut) {
				cut--
			}
			tb := boundaries(e.Text)
			tc := tb[rng.IntN(len(tb))]
			variant = append(variant, Replace{e.Start, cut, e.Text[:tc]}, Replace{cut, e.End, e.Text[tc:]})
		}
		for range rng.IntN(3) {
			p := rng.IntN(len(doc) + 1)
			variant = append(variant, Replace{p, p, ""})
		}
		// Shuffle, keeping pieces at the same (Start, End) in order: New
		// keeps their order, which is part of their meaning.
		rank := map[[2]int]int{}
		for _, e := range variant {
			rank[[2]int{e.Start, e.End}] = rng.IntN(1000)
		}
		slices.SortStableFunc(variant, func(x, y Replace) int {
			return rank[[2]int{x.Start, x.End}] - rank[[2]int{y.Start, y.End}]
		})
		got, err := New(len(doc), variant...)
		if err != nil {
			t.Fatalf("New(variant): %v", err)
		}
		if !equal(got, s) {
			t.Fatalf("C4: variant %v gives %v, want %v", variant, got, s)
		}
		if again, _ := New(s.lenBefore, s.edits...); !equal(again, s) {
			t.Fatalf("New is not idempotent on %v", s)
		}
	}
}

// TestCanonicalExhaustive is the converse of C4 on a small domain: every
// pair of sets with the same observable behaviour (result on a text of
// distinct bytes, and MapPos for every position, bias and mode) has the
// same canonical form.
func TestCanonicalExhaustive(t *testing.T) {
	const doc = "ABC"
	var single []Replace
	for s := 0; s <= len(doc); s++ {
		for e := s; e <= len(doc); e++ {
			for _, text := range []string{"", "x", "y"} {
				single = append(single, Replace{s, e, text})
			}
		}
	}
	canon := map[string]Set{}
	try := func(edits ...Replace) {
		s, err := New(len(doc), edits...)
		if err != nil {
			return
		}
		sig := apply(doc, s)
		for p := 0; p <= len(doc); p++ {
			for _, b := range []rope.Bias{rope.Left, rope.Right} {
				for _, m := range []MapMode{Simple, TrackDel, TrackBefore, TrackAfter} {
					to, ok := s.MapPos(p, b, m)
					sig += fmt.Sprintf("|%d%v", to, ok)
				}
			}
		}
		if prev, seen := canon[sig]; seen && !equal(prev, s) {
			t.Fatalf("same behaviour, different canonical forms: %v and %v", prev, s)
		}
		canon[sig] = s
	}
	for _, x := range single {
		try(x)
		for _, y := range single {
			try(x, y)
			for _, z := range single {
				try(x, y, z)
			}
		}
	}
	t.Logf("%d distinct behaviours", len(canon))
}

func isBoundary(s string, i int) bool { return i == len(s) || s[i]&0xC0 != 0x80 }

func equal(a, b Set) bool {
	return a.lenBefore == b.lenBefore && a.lenAfter == b.lenAfter && slices.Equal(a.edits, b.edits)
}

func TestNewErrors(t *testing.T) {
	for _, tc := range []struct {
		n     int
		edits []Replace
		err   error
	}{
		{-1, nil, ErrRange},
		{5, []Replace{{3, 2, ""}}, ErrRange},
		{5, []Replace{{4, 6, ""}}, ErrRange},
		{5, []Replace{{-1, 0, ""}}, ErrRange},
		{5, []Replace{{0, 3, "x"}, {2, 4, "y"}}, ErrOverlap},
		{5, []Replace{{0, 3, "x"}, {1, 1, "y"}}, ErrOverlap},
		{5, []Replace{{1, 3, "x"}, {1, 3, "y"}}, ErrOverlap},
		{5, []Replace{{1, 3, "\xff"}}, ErrInvalidText},
		{5, []Replace{{1, 1, "a\xc3"}}, ErrInvalidText},
	} {
		if _, err := New(tc.n, tc.edits...); !errors.Is(err, tc.err) {
			t.Errorf("New(%d, %v) error = %v, want %v", tc.n, tc.edits, err, tc.err)
		}
	}
}

func TestNewMergesTouching(t *testing.T) {
	s, err := New(6, Replace{4, 6, "d"}, Replace{2, 2, "b"}, Replace{2, 4, "c"}, Replace{0, 0, "a"}, Replace{2, 2, ""})
	if err != nil {
		t.Fatal(err)
	}
	want := []Replace{{0, 0, "a"}, {2, 6, "bcd"}}
	if !slices.Equal(s.Edits(), want) || s.LenAfter() != 6 {
		t.Fatalf("New = %v", s)
	}
}

func TestMapOrdersInsertions(t *testing.T) {
	doc := "xy"
	a, _ := New(2, Replace{1, 1, "A"})
	b, _ := New(2, Replace{1, 1, "B"})
	r, _ := New(2, Replace{1, 2, "R"}) // starts where a and b insert
	e, _ := New(2, Replace{2, 2, "E"}) // inserts where r ends
	for _, tc := range []struct {
		s, over Set
		before  bool
		want    string
	}{
		{b, a, false, "xABy"}, // b after a
		{b, a, true, "xBAy"},  // b before a
		// An insertion at the start of a replaced range goes before the
		// replacement's text, whatever before says.
		{r, a, false, "xAR"},
		{r, a, true, "xAR"},
		{a, r, false, "xAR"},
		{a, r, true, "xAR"},
		// At its end, after it.
		{e, r, false, "xRE"},
		{e, r, true, "xRE"},
		{r, e, false, "xRE"},
		{r, e, true, "xRE"},
	} {
		if got := apply(apply(doc, tc.over), tc.s.Map(tc.over, tc.before)); got != tc.want {
			t.Errorf("%v mapped over %v (before=%v) gives %q, want %q", tc.s, tc.over, tc.before, got, tc.want)
		}
	}
}

// TestComposeMapPosLimit pins the counterexample in DECISIONS.md: inside
// a replacement of a composition, step-by-step mapping can land at
// different points of the inserted text, which one replacement cannot
// express.
func TestComposeMapPosLimit(t *testing.T) {
	a, _ := New(10, Replace{5, 9, "PQ"})
	b, _ := New(8, Replace{2, 6, "Z"})
	ab := a.Compose(b)
	if got := ab.String(); got != `10→5 [2,9)"ZQ"` {
		t.Fatalf("a∘b = %s", got)
	}
	step := func(p int) int {
		m, _ := a.MapPos(p, rope.Right, Simple)
		m, _ = b.MapPos(m, rope.Right, Simple)
		return m
	}
	composed, _ := ab.MapPos(3, rope.Right, Simple)
	if step(3) != 3 || step(7) != 4 || composed != 4 {
		t.Fatalf("step(3)=%d step(7)=%d composed(3)=%d", step(3), step(7), composed)
	}
}

func TestCheck(t *testing.T) {
	doc := rope.FromString("aé😀b") // é: bytes 1-2, 😀: bytes 3-6
	for _, tc := range []struct {
		n    int
		e    Replace
		fits bool
	}{
		{8, Replace{1, 3, "e"}, true},
		{8, Replace{2, 2, "x"}, false}, // inside é
		{8, Replace{3, 5, ""}, false},  // ends inside 😀
		{8, Replace{7, 8, ""}, true},
		{7, Replace{0, 0, "x"}, false}, // wrong length
	} {
		s, err := New(tc.n, tc.e)
		if err != nil {
			t.Fatal(err)
		}
		if err := s.Check(doc); (err == nil) != tc.fits || err != nil && !errors.Is(err, ErrMismatch) {
			t.Errorf("Check(%v) = %v, want fits=%v", tc.e, err, tc.fits)
		}
	}
}

// TestMapRange checks the range contract: each end maps as MapPos maps it,
// except that crossed ends collapse to the earlier one.
func TestMapRange(t *testing.T) {
	// A marker exactly covering replaced text, not growing at either end.
	s, _ := New(10, Replace{2, 5, "xyzw"})
	if from, to, c := s.MapRange(2, 5, rope.Right, rope.Left); from != 2 || to != 2 || !c {
		t.Fatalf("covering range = [%d, %d] collapsed=%v, want [2, 2] true", from, to, c)
	}
	if from, to, c := s.MapRange(2, 5, rope.Left, rope.Right); from != 2 || to != 6 || c {
		t.Fatalf("growing range = [%d, %d] collapsed=%v, want [2, 6] false", from, to, c)
	}
	rng := newRand(t)
	for range lawRounds {
		doc := randText(rng, 12)
		a := randSet(t, rng, doc)
		start := rng.IntN(len(doc) + 1)
		end := start + rng.IntN(len(doc)-start+1)
		sb, eb := rope.Bias(rng.IntN(2)), rope.Bias(rng.IntN(2))
		ms, _ := a.MapPos(start, sb, Simple)
		me, _ := a.MapPos(end, eb, Simple)
		from, to, c := a.MapRange(start, end, sb, eb)
		switch {
		case from > to:
			t.Fatalf("MapRange returned inverted [%d, %d]", from, to)
		case c != (ms > me):
			t.Fatalf("collapsed = %v for ends %d, %d", c, ms, me)
		case !c && (from != ms || to != me), c && (from != me || to != me):
			t.Fatalf("MapRange(%d, %d) = [%d, %d], ends map to %d, %d\na %v", start, end, from, to, ms, me, a)
		}
	}
}

func TestMapPosSemantics(t *testing.T) {
	// "0123456789": replace [2,4) with "xy", insert "z" at 7.
	s, _ := New(10, Replace{2, 4, "xy"}, Replace{7, 7, "z"})
	for _, tc := range []struct {
		pos  int
		b    rope.Bias
		mode MapMode
		want int
		ok   bool
	}{
		{1, rope.Right, Simple, 1, true},
		{2, rope.Left, Simple, 2, true},    // start of a replacement, before its text
		{2, rope.Right, Simple, 4, true},   // ... or after it
		{3, rope.Left, TrackDel, 2, false}, // inside the deleted range
		{4, rope.Left, TrackBefore, 2, false},
		{4, rope.Left, TrackAfter, 2, true},
		{2, rope.Left, TrackAfter, 2, false},
		{7, rope.Left, Simple, 7, true}, // insertion point
		{7, rope.Right, TrackDel, 8, true},
		{10, rope.Left, Simple, 11, true},
	} {
		got, ok := s.MapPos(tc.pos, tc.b, tc.mode)
		if got != tc.want || ok != tc.ok {
			t.Errorf("MapPos(%d, %v, %d) = %d %v, want %d %v", tc.pos, tc.b, tc.mode, got, ok, tc.want, tc.ok)
		}
	}
}

func TestTrim(t *testing.T) {
	rng := newRand(t)
	for range lawRounds {
		doc := randText(rng, 12)
		// Rewrite random ranges with text that shares a prefix/suffix with
		// what it replaces, as a whole-file diff would.
		var edits []Replace
		bs := boundaries(doc)
		for i := 0; i+1 < len(bs); i += 1 + rng.IntN(4) {
			j := min(i+rng.IntN(4), len(bs)-1)
			old := doc[bs[i]:bs[j]]
			half := len(old) / 2
			for half > 0 && !isBoundary(old, half) {
				half--
			}
			edits = append(edits, Replace{bs[i], bs[j], old[:half] + randText(rng, 1) + old[half:]})
			i = j
		}
		s, err := New(len(doc), edits...)
		if err != nil {
			t.Fatal(err)
		}
		r := rope.FromString(doc)
		tr := s.Trim(r)
		checkCanonical(t, tr)
		if apply(doc, tr) != apply(doc, s) {
			t.Fatalf("Trim changed the result: %v → %v", s, tr)
		}
		for _, e := range tr.edits {
			old := doc[e.Start:e.End]
			if commonPrefix(old, e.Text) > 0 || commonSuffix(old, e.Text) > 0 || old == e.Text {
				t.Fatalf("Trim left a common prefix or suffix in %v of %q", tr, doc)
			}
		}
		if again := tr.Trim(r); !equal(again, tr) {
			t.Fatalf("Trim not idempotent")
		}
	}
}

func TestEdgeCases(t *testing.T) {
	var empty Set
	if !empty.IsEmpty() || empty.LenAfter() != 0 {
		t.Fatal("zero Set")
	}
	ins, _ := New(0, Replace{0, 0, "abc"})
	if got := empty.Compose(ins); !equal(got, ins) {
		t.Fatalf("empty∘ins = %v", got)
	}
	if got := ins.Map(empty, false); !equal(got, ins) {
		t.Fatalf("ins mapped over empty = %v", got)
	}
	r, inv := ins.Apply(rope.Rope{})
	if r.String() != "abc" || inv.String() != `3→0 [0,3)""` {
		t.Fatalf("Apply = %q, inverse %v", r, inv)
	}
	mustPanic(t, func() { ins.Compose(ins) })
	mustPanic(t, func() { ins.MapPos(1, rope.Left, Simple) })
	mustPanic(t, func() { ins.Apply(rope.FromString("x")) })
	mustPanic(t, func() { ins.MapSorted([]int{0}, nil) })
}

func mustPanic(t *testing.T, f func()) {
	t.Helper()
	defer func() {
		if recover() == nil {
			t.Error("no panic")
		}
	}()
	f()
}

func Example() {
	doc := rope.FromString("hello world")
	// A human capitalises "hello" while an agent, from the same revision,
	// replaces "world".
	human, _ := New(doc.Len(), Replace{0, 1, "H"})
	agent, _ := New(doc.Len(), Replace{6, 11, "rope"})
	fmt.Println(human.Overlaps(agent)) // no conflict
	afterHuman, _ := human.Apply(doc)
	rebased := agent.Map(human, false) // the agent's edit, after the human's
	result, _ := rebased.Apply(afterHuman)
	fmt.Println(result)
	// Output:
	// []
	// Hello rope
}

// TestTrimWith checks that trimming with an inverse equals trimming with
// the document, for single sets and for compositions of many, including
// multi-byte runes whose common prefix must back off to a rune boundary;
// and that a set that is not an inverse panics.
func TestTrimWith(t *testing.T) {
	r := rand.New(rand.NewPCG(7, 8))
	alpha := []string{"a", "b", "é", "è", "😀", "😁", "\n"}
	for iter := 0; iter < 20000; iter++ {
		var sb strings.Builder
		for range r.IntN(10) {
			sb.WriteString(alpha[r.IntN(len(alpha))])
		}
		doc := sb.String()
		var fwd, inv Set
		cur := doc
		for k := range 1 + r.IntN(4) {
			var edits []Replace
			pos := 0
			for range 1 + r.IntN(2) {
				if pos > len(cur) {
					break
				}
				s := pos + r.IntN(len(cur)-pos+1)
				for s < len(cur) && !utf8.RuneStart(cur[s]) {
					s++
				}
				e := s
				for range r.IntN(3) {
					if e < len(cur) {
						_, n := utf8.DecodeRuneInString(cur[e:])
						e += n
					}
				}
				var tb strings.Builder
				for range r.IntN(3) {
					tb.WriteString(alpha[r.IntN(len(alpha))])
				}
				edits = append(edits, Replace{s, e, tb.String()})
				pos = e + 1
			}
			cs := mustNew(t, len(cur), edits)
			next, ci := cs.Apply(rope.FromString(cur))
			if k == 0 {
				fwd, inv = cs, ci
			} else {
				fwd, inv = fwd.Compose(cs), ci.Compose(inv)
			}
			cur = next.String()
		}
		if got, want := fwd.TrimWith(inv), fwd.Trim(rope.FromString(doc)); got.String() != want.String() {
			t.Fatalf("doc %q: TrimWith %v, Trim %v", doc, got, want)
		}
	}
	defer func() {
		if recover() == nil {
			t.Error("TrimWith of a non-inverse did not panic")
		}
	}()
	a, _ := New(3, Replace{0, 1, "x"})
	b, _ := New(3, Replace{1, 2, "y"})
	a.TrimWith(b)
}

func TestCommonAffixRuneBoundary(t *testing.T) {
	// "é" and "è" share their first byte; the prefix must back off.
	if n := commonPrefix("éa", "èa"); n != 0 {
		t.Errorf("commonPrefix = %d", n)
	}
	if n := commonSuffix("aé", "aè"); n != 0 {
		t.Errorf("commonSuffix of differing last runes = %d", n)
	}
	if n := commonSuffix("é", "è"); n != 0 {
		t.Errorf("commonSuffix = %d", n)
	}
	if n := commonPrefix("😀x", "😀y"); n != 4 {
		t.Errorf("commonPrefix = %d", n)
	}
}
