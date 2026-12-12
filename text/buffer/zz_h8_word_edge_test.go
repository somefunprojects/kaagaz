package buffer

import (
	"testing"

	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/text/rope"
)

// Attacks on the stated-range word rule at the stated range's edges (h8):
// non-ASCII words, whole-word boundaries, insertions at the edge, an edit
// that runs past the edge, and a word the human empties. Edits that do not
// touch the trimmed change ("hé" vs "lo" in "héllo") merge as before.
func TestZZH8WordRuleAtStatedEdges(t *testing.T) {
	type ed struct {
		s, e int
		t    string
	}
	cases := []struct {
		name     string
		base     string
		human    ed
		agent    ed
		conflict bool
		want     string // buffer text after the agent's tx
	}{
		// "héllo wörld": h=0 é=1..3 llo=3..6 ' '=6 w=7 ö=8..10 rld=10..13
		{"non-ASCII prefix at edge", "héllo wörld", ed{0, 3, "HÉ"}, ed{0, 6, "héLLO"}, true, "HÉllo wörld"},
		{"non-ASCII suffix at edge", "héllo wörld", ed{10, 13, "RLD"}, ed{7, 13, "WÖrld"}, true, "héllo wöRLD"},
		{"edit runs past edge into word", "x foobar", ed{1, 5, "Q"}, ed{2, 8, "fooBAZ"}, true, "xQbar"},
		{"insertion at stated start", "x foobar", ed{2, 2, "Z"}, ed{2, 8, "fooBAZ"}, false, "x ZfooBAZ"},
		{"insertion at stated end", "x foobar", ed{8, 8, "Z"}, ed{2, 8, "FOObar"}, false, "x FOObarZ"},
		{"whole word at edge, seam at space", "foo bar", ed{0, 3, "qux"}, ed{0, 7, "foo BAZ"}, false, "qux BAZ"},
		{"human deletes edge word up to space", "foo bar", ed{0, 4, ""}, ed{0, 7, "foo BAZ"}, false, "BAZ"},
		// The seam is after "a", at a word's end: plain touching, merged.
		{"empty word: delete one-letter word at edge", "a b", ed{0, 1, ""}, ed{0, 1, "aY"}, false, "Y b"},
		{"empty word: seam inside one-letter-gone word", "ab c", ed{0, 1, ""}, ed{0, 2, "aB"}, true, "b c"},
		{"empty word: one-letter word, other side", "a b", ed{0, 1, ""}, ed{0, 3, "a B"}, false, " B"},
	}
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
			acs, err := change.New(len(tc.base), change.Replace{Start: tc.agent.s, End: tc.agent.e, Text: tc.agent.t})
			if err != nil {
				t.Fatal(err)
			}
			res, err := b.Apply(Tx{Actor: 2, Base: 0, Changes: acs})
			if err != nil {
				t.Fatal(err)
			}
			got := b.Snapshot().Text().String()
			if (len(res.Conflicts) > 0) != tc.conflict || got != tc.want {
				t.Fatalf("conflicts %d (want %v), text %q (want %q)", len(res.Conflicts), tc.conflict, got, tc.want)
			}
		})
	}
}
