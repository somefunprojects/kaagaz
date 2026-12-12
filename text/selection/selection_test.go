package selection

import (
	"math/rand/v2"
	"slices"
	"testing"

	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/text/rope"
)

func TestForeignBias(t *testing.T) {
	ins := func(pos int, text string) change.Set {
		cs, err := change.New(10, change.Replace{Start: pos, End: pos, Text: text})
		if err != nil {
			t.Fatal(err)
		}
		return cs
	}
	cases := []struct {
		name string
		in   Range
		cs   change.Set
		want Range
	}{
		{"caret stays before insertion", Caret(4), ins(4, "agent"), Caret(4)},
		{"caret shifts after earlier insertion", Caret(4), ins(2, "ab"), Caret(6)},
		{"range does not grow at start", Range{2, 5}, ins(2, "xx"), Range{4, 7}},
		{"range does not grow at end", Range{2, 5}, ins(5, "xx"), Range{2, 5}},
		{"backward range keeps direction", Range{5, 2}, ins(5, "xx"), Range{5, 2}},
		{"range grows inside", Range{2, 5}, ins(3, "xx"), Range{2, 7}},
	}
	for _, c := range cases {
		s, err := New(0, c.in)
		if err != nil {
			t.Fatal(err)
		}
		if got := s.Map(c.cs).Main(); got != c.want {
			t.Errorf("%s: got %+v, want %+v", c.name, got, c.want)
		}
	}
	// Replaced text: the range collapses before the new text.
	cs, _ := change.New(10, change.Replace{Start: 2, End: 5, Text: "new"})
	s, _ := New(0, Range{2, 5})
	if got := s.Map(cs).Main(); got != Caret(2) {
		t.Errorf("replaced selection: got %+v, want caret at 2", got)
	}
}

func TestNormalize(t *testing.T) {
	s, err := New(2, Range{8, 9}, Range{0, 3}, Range{2, 5}, Caret(5), Caret(12))
	if err != nil {
		t.Fatal(err)
	}
	want := []Range{{0, 5}, {8, 9}, Caret(12)}
	if got := s.Ranges(); !slices.Equal(got, want) {
		t.Fatalf("got %+v, want %+v", got, want)
	}
	if s.Main() != (Range{0, 5}) {
		t.Fatalf("main %+v, want the merged range", s.Main())
	}
	if _, err := New(0); err == nil {
		t.Error("New with no ranges succeeded")
	}
	if _, err := New(1, Caret(0)); err == nil {
		t.Error("New with a bad main index succeeded")
	}
	if _, err := New(0, Range{-1, 0}); err == nil {
		t.Error("New with a negative offset succeeded")
	}
	var zero Set
	if !slices.Equal(zero.Ranges(), []Range{Caret(0)}) || zero.Main() != Caret(0) {
		t.Error("zero Set is not a caret at 0")
	}
}

// TestMapModel checks Map against mapping each end independently by the
// stated rule, then checks normal form.
func TestMapModel(t *testing.T) {
	r := rand.New(rand.NewPCG(5, 6))
	for range 20000 {
		n := 1 + r.IntN(30)
		var ranges []Range
		for range 1 + r.IntN(4) {
			a, h := r.IntN(n+1), r.IntN(n+1)
			if r.IntN(3) == 0 {
				h = a
			}
			ranges = append(ranges, Range{a, h})
		}
		s, err := New(r.IntN(len(ranges)), ranges...)
		if err != nil {
			t.Fatal(err)
		}
		start := r.IntN(n + 1)
		end := start + r.IntN(n-start+1)
		cs, _ := change.New(n, change.Replace{Start: start, End: end, Text: "ab"[:r.IntN(3)]})
		got := s.Map(cs)

		var want []Range
		for _, rg := range s.Ranges() {
			if rg.Empty() {
				p, _ := cs.MapPos(rg.Head, rope.Left, change.Simple)
				want = append(want, Caret(p))
				continue
			}
			from, _ := cs.MapPos(rg.From(), rope.Right, change.Simple)
			to, _ := cs.MapPos(rg.To(), rope.Left, change.Simple)
			from = min(from, to)
			if rg.Head < rg.Anchor {
				want = append(want, Range{to, from})
			} else {
				want = append(want, Range{from, to})
			}
		}
		wantSet := normalize(want, s.MainIndex(), s.FirstIndex())
		if !slices.Equal(got.Ranges(), wantSet.Ranges()) || got.MainIndex() != wantSet.MainIndex() {
			t.Fatalf("Map(%+v, %v) = %+v, want %+v", s.Ranges(), cs, got.Ranges(), wantSet.Ranges())
		}
		rs := got.Ranges()
		for i := 1; i < len(rs); i++ {
			if rs[i].From() < rs[i-1].To() || rs[i].Empty() && rs[i].From() <= rs[i-1].To() {
				t.Fatalf("not normalised: %+v", rs)
			}
		}
		if p := got.MainIndex(); p < 0 || p >= len(rs) {
			t.Fatalf("main %d out of range for %+v", p, rs)
		}
	}
}
