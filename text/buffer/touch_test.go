package buffer

import (
	"fmt"
	"testing"

	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/text/internal/idoracle"
	"github.com/somefunprojects/kaagaz/text/rope"
)

// TestRebaseTouchTable runs every pair of single replacements on a small
// text of unique runes (one already applied, one stale) through Apply and
// checks the outcome against the identity oracle, which knows nothing of
// change.Map: a conflict exactly when the design's rule says so (or a
// coalesced identical deletion), and otherwise every rune where it
// belongs. This covers every row of the truth table in
// text/change/DECISIONS.md item 7, multi-byte runes included.
func TestRebaseTouchTable(t *testing.T) {
	base := "aé😀d€"
	n := len([]rune(base))
	texts := []string{"", "X", "Yü"}
	checked := 0
	for _, lr := range idoracle.Ranges(n) {
		for _, lt := range texts[:2] {
			l := idoracle.Edit{Start: lr[0], End: lr[1], Text: lt}
			if l.Start == l.End && l.Text == "" {
				continue
			}
			for _, xr := range idoracle.Ranges(n) {
				for _, xt := range []string{"", "Yü"} {
					x := idoracle.Edit{Start: xr[0], End: xr[1], Text: xt}
					if x.Start == x.End && x.Text == "" {
						continue
					}
					where := fmt.Sprintf("base %q, l %+v, x %+v", base, l, x)
					b := New(rope.FromString(base), Options{})
					if _, err := b.Apply(Tx{Actor: 1, Changes: runeSet(t, base, l)}); err != nil {
						t.Fatal(err)
					}
					res, err := b.Apply(Tx{Actor: 2, Base: 0, Changes: runeSet(t, base, x)})
					if err != nil {
						t.Fatalf("%s: %v", where, err)
					}
					got := b.Snapshot().Text().String()
					same := l.Start == x.Start && l.End == x.End && l.Text == x.Text && l.End > l.Start
					switch {
					case same:
						if len(res.Coalesced) != 1 || len(res.Conflicts) != 0 || got != idoracle.Apply(base, l) {
							t.Fatalf("%s: identical deletion not coalesced: %+v %q", where, res, got)
						}
					case idoracle.Conflicts(l, x):
						if len(res.Conflicts) != 1 || got != idoracle.Apply(base, l) {
							t.Fatalf("%s: want a conflict, got %+v and %q", where, res.Conflicts, got)
						}
					default:
						if len(res.Conflicts) != 0 {
							t.Fatalf("%s: unexpected conflict %+v", where, res.Conflicts)
						}
						if err := idoracle.Check(base, l, x, got); err != nil {
							t.Fatalf("%s: %v", where, err)
						}
					}
					checked++
				}
			}
		}
	}
	t.Logf("%d pairs checked", checked)
}

func runeSet(t *testing.T, s string, e idoracle.Edit) change.Set {
	t.Helper()
	cs, err := change.New(len(s), change.Replace{Start: idoracle.ByteOffset(s, e.Start), End: idoracle.ByteOffset(s, e.End), Text: e.Text})
	if err != nil {
		t.Fatal(err)
	}
	return cs
}

// TestRebaseRestatedTable is the touch table for stale replacements that
// restate text around their change (an agent rewriting a word, a line or a
// function to change part of it): every stated range and every core inside
// it, against every single newer edit, on a text of unique runes mixing
// word and non-word characters. A newer edit that reaches into the stated
// range (an edge counts; wholly outside it does not) and touches the core inside one word conflicts; elsewhere the
// identity oracle checks placement as for a plain replacement.
func TestRebaseRestatedTable(t *testing.T) {
	base := "ab-cé d"
	br := []rune(base)
	n := len(br)
	checked, word := 0, 0
	for _, lr := range idoracle.Ranges(n) {
		for _, lt := range []string{"", "X"} {
			l := idoracle.Edit{Start: lr[0], End: lr[1], Text: lt}
			if l.Start == l.End && l.Text == "" {
				continue
			}
			for _, sr := range idoracle.Ranges(n) {
				for _, cr := range idoracle.Ranges(n) {
					if cr[0] < sr[0] || cr[1] > sr[1] {
						continue
					}
					for _, ct := range []string{"", "Y"} {
						core := idoracle.Edit{Start: cr[0], End: cr[1], Text: ct}
						if core.Start == core.End && core.Text == "" {
							continue
						}
						stated := idoracle.Edit{Start: sr[0], End: sr[1],
							Text: string(br[sr[0]:cr[0]]) + ct + string(br[cr[1]:sr[1]])}
						where := fmt.Sprintf("l %+v, stated %+v (core %+v)", l, stated, core)
						b := New(rope.FromString(base), Options{})
						if _, err := b.Apply(Tx{Actor: 1, Changes: runeSet(t, base, l)}); err != nil {
							t.Fatal(err)
						}
						res, err := b.Apply(Tx{Actor: 2, Base: 0, Changes: runeSet(t, base, stated)})
						if err != nil {
							t.Fatalf("%s: %v", where, err)
						}
						got := b.Snapshot().Text().String()
						same := l.Start == core.Start && l.End == core.End && l.Text == core.Text && l.End > l.Start
						switch {
						case same:
							if len(res.Coalesced) != 1 || got != idoracle.Apply(base, l) {
								t.Fatalf("%s: identical deletion not coalesced: %+v %q", where, res, got)
							}
						case idoracle.RestatedConflicts(base, l, stated, core):
							if !idoracle.Conflicts(l, core) {
								word++
							}
							if len(res.Conflicts) != 1 || got != idoracle.Apply(base, l) {
								t.Fatalf("%s: want a conflict, got %+v and %q", where, res.Conflicts, got)
							}
						default:
							if len(res.Conflicts) != 0 {
								t.Fatalf("%s: unexpected conflict %+v", where, res.Conflicts)
							}
							if err := idoracle.Check(base, l, core, got); err != nil {
								t.Fatalf("%s: %v", where, err)
							}
						}
						checked++
					}
				}
			}
		}
	}
	t.Logf("%d cases, %d conflicts by the word rule", checked, word)
	if word < 100 {
		t.Fatalf("only %d cases exercise the word rule", word)
	}
}

// TestTrimmedReplacementInsideWord is the view's randomized test's find
// (moved from view/engine_gap_test.go): an agent rewrites "abc" to "ade"
// from an old revision while the human typed X between "a" and "b". The
// change trims to "bc" -> "de", which X only touches; merging would give
// "aXde", a word neither side wrote.
func TestTrimmedReplacementInsideWord(t *testing.T) {
	b := New(rope.FromString("f(abc)"), Options{})
	if _, err := b.Apply(Tx{Actor: 1, Changes: mustSet(t, 6, rp(3, 3, "X"))}); err != nil {
		t.Fatal(err)
	}
	res, err := b.Apply(Tx{Actor: 2, Base: 0, Changes: mustSet(t, 6, rp(2, 5, "ade"))})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Conflicts) != 1 || b.Snapshot().Text().String() != "f(aXbc)" {
		t.Fatalf("conflicts %+v, text %q", res.Conflicts, b.Snapshot().Text().String())
	}
	// Outside the word, the same shape merges: X typed after "(" is at the
	// stated range's edge; a space before "b" is not inside a word.
	b = New(rope.FromString("f(a bc)"), Options{})
	b.Apply(Tx{Actor: 1, Changes: mustSet(t, 7, rp(3, 3, "X"))})
	res, _ = b.Apply(Tx{Actor: 2, Base: 0, Changes: mustSet(t, 7, rp(2, 6, "a de"))})
	if len(res.Conflicts) != 0 || b.Snapshot().Text().String() != "f(aX de)" {
		t.Fatalf("outside a word: conflicts %+v, text %q", res.Conflicts, b.Snapshot().Text().String())
	}
}
