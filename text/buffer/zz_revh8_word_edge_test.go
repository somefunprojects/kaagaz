package buffer

import (
	"testing"

	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/text/rope"
)

// Review of h8, item 2: a human edit that reaches into a restated range
// and touches the trimmed change inside one word conflicts, also from the
// range's edge; only edits wholly outside are exempt.
func TestZZRevH8WordRuleEdges(t *testing.T) {
	type ed = revh8Ed
	cases := []revh8Case{
		// trimmed to an insertion "X" at 3 ("foo|bar")
		{"agent inserts mid-word, human rewrites prefix from edge", "foobar", ed{0, 3, "qux"}, []ed{{0, 6, "fooXbar"}}, true},
		{"agent inserts mid-word, human rewrites suffix to edge", "foobar", ed{3, 6, "qux"}, []ed{{0, 6, "fooXbar"}}, true},
		{"agent inserts mid-word, human inserts there too", "foobar", ed{3, 3, "Y"}, []ed{{0, 6, "fooXbar"}}, true},
		// trimmed to two hunks, F and R; the human's edit between them
		{"two hunks, human between", "foobar", ed{1, 5, "OOBA"}, []ed{{0, 6, "FoobaR"}}, true},
		// two stated ranges; the human touches the second's hunk from its edge
		{"second stated range, human from its edge", "ab foobar", ed{3, 6, "qux"}, []ed{{0, 2, "AB"}, {3, 9, "fooBAZ"}}, true},
		// a human edit that starts outside and ends inside the stated word
		{"human from outside into the word", "x = foobar", ed{2, 7, "= q"}, []ed{{4, 10, "fooBAZ"}}, true},
		// Cyrillic and a combining mark at the seam
		{"cyrillic prefix at edge", "привет мир", ed{0, 6, "ПРИ"}, []ed{{0, 12, "приВЕТ"}}, true},
		{"combining mark at the seam", "café x", ed{0, 4, "CAFE"}, []ed{{0, 6, "cafê"}}, true},
		// adjacent words: the human's word is outside the stated one
		{"adjacent word, seam at space", "foo bar", ed{0, 3, "qux"}, []ed{{4, 7, "BAZ"}}, false},
		{"adjacent word touching the stated edge, no space", "foo_bar baz", ed{0, 3, "qux"}, []ed{{3, 11, "_bar BAZ"}}, false},
	}
	revh8Run(t, cases)
}

// Two edits inside one restated word that do not touch: the agent restates
// the word "foobar" to change "bar"; the human rewrites "fo" (from the
// stated edge, or from outside it). The merge makes "qoBAZ", a word
// neither wrote, with no conflict: the rule asks for a touching seam. The
// promise says an edit reaching into a restated range conflicts; only
// wholly-outside edits (and, by DECISIONS, edits elsewhere in a large
// stated range that do not meet the change's word) are exempt.
func TestZZRevH8SameWordNotTouching(t *testing.T) {
	revh8Run(t, []revh8Case{
		{"from the stated edge", "x = foobar", revh8Ed{4, 6, "q"}, []revh8Ed{{4, 10, "fooBAZ"}}, true},
		{"from outside the stated range", "x = foobar", revh8Ed{2, 6, "= q"}, []revh8Ed{{4, 10, "fooBAZ"}}, true},
		{"suffix side", "x = foobar", revh8Ed{8, 10, "Z"}, []revh8Ed{{4, 10, "FOObar"}}, true},
	})
}

type revh8Ed struct {
	s, e int
	t    string
}

type revh8Case struct {
	name     string
	base     string
	human    revh8Ed
	agent    []revh8Ed
	conflict bool
}

func revh8Run(t *testing.T, cases []revh8Case) {
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			b := New(rope.FromString(tc.base), Options{})
			hcs, err := change.New(len(tc.base), change.Replace{Start: tc.human.s, End: tc.human.e, Text: tc.human.t})
			if err != nil {
				t.Fatal(err)
			}
			if _, err := b.Apply(Tx{Actor: 1, Changes: hcs}); err != nil {
				t.Fatal(err)
			}
			var reps []change.Replace
			for _, a := range tc.agent {
				reps = append(reps, change.Replace{Start: a.s, End: a.e, Text: a.t})
			}
			acs, err := change.New(len(tc.base), reps...)
			if err != nil {
				t.Fatal(err)
			}
			res, err := b.Apply(Tx{Actor: 2, Base: 0, Changes: acs})
			if err != nil {
				t.Fatal(err)
			}
			if got := len(res.Conflicts) > 0; got != tc.conflict {
				t.Fatalf("conflict %v, want %v; text %q", got, tc.conflict, b.Snapshot().Text().String())
			}
		})
	}
}
