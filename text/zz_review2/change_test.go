package zz_review2

import (
	"testing"

	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/text/rope"
)

// All pairs of one- and two-replacement sets on a 4-byte text: Map must
// converge (TP1) for both tie orders, agree with the merge model when
// nothing conflicts, and Compose must equal sequential application.
func TestChangeMapComposeExhaustive(t *testing.T) {
	const base = "abcd"
	n := len(base)
	var singles []change.Replace
	for s := 0; s <= n; s++ {
		for e := s; e <= n; e++ {
			for _, txt := range []string{"", "X"} {
				if s == e && txt == "" {
					continue
				}
				singles = append(singles, change.Replace{Start: s, End: e, Text: txt})
			}
		}
	}
	var sets [][]change.Replace
	for _, a := range singles {
		sets = append(sets, []change.Replace{a})
		for _, b := range singles {
			if b.Start > a.End { // separated
				sets = append(sets, []change.Replace{a, b})
			}
		}
	}
	relabel := func(es []change.Replace, c string) []change.Replace {
		out := make([]change.Replace, len(es))
		for i, e := range es {
			out[i] = e
			if e.Text != "" {
				out[i].Text = c + string(rune('0'+i))
			}
		}
		return out
	}
	checked := 0
	for _, le := range sets {
		l := mustSet(t, n, relabel(le, "L")...)
		for _, xe := range sets {
			x := mustSet(t, n, relabel(xe, "x")...)
			for _, before := range []bool{false, true} {
				left := applyStr(applyStr(base, l), x.Map(l, before))
				right := applyStr(applyStr(base, x), l.Map(x, !before))
				if left != right {
					t.Fatalf("no convergence: l=%v x=%v before=%v: %q vs %q", l, x, before, left, right)
				}
			}
			if len(x.Overlaps(l)) == 0 {
				conf := false
				for _, a := range l.Edits() {
					for _, b := range x.Edits() {
						conf = conf || modelConflict(a, b)
					}
				}
				if conf {
					t.Fatalf("Overlaps missed a conflict: l=%v x=%v", l, x)
				}
				got := applyStr(applyStr(base, l), x.Map(l, false))
				if want := modelMerge(base, l.Edits(), x.Edits()); got != want {
					t.Errorf("l=%v x=%v: merged %q, model %q", l, x, got, want)
				}
			}
			// Compose: x2 is any set on l's result; reuse sets that fit.
			mid := applyStr(base, l)
			if len(mid) == n {
				c := l.Compose(x)
				if got, want := applyStr(base, c), applyStr(mid, x); got != want {
					t.Fatalf("compose l=%v then %v: %q, want %q", l, x, got, want)
				}
				_, inv := c.Apply(rope.FromString(base))
				if back := applyStr(applyStr(base, c), inv); back != base {
					t.Fatalf("inverse of %v does not restore: %q", c, back)
				}
			}
			checked++
		}
	}
	t.Logf("%d pairs", checked)
}
