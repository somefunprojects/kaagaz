package buffer

import (
	"testing"

	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/text/rope"
)

// Promise: "A write that comes through the editor from an agent, built on an
// older revision, is refused with a clear error and never merged silently."
//
// When a human edits the prefix (or suffix) of an identifier and an agent
// built on an older revision restates the whole identifier to change its other
// half, refine trims the agent's replacement to the changed half. wordConflicts
// checks `f.Start <= st.Start || f.End >= st.End` instead of whether the seam
// lies strictly inside the stated range, so it skips the conflict whenever the
// human's edit begins at st.Start (or ends at st.End), silently merging both
// edits into a word neither actor wrote.
func TestZZNeonStaleRestatedWordConflictAtStatedEdge(t *testing.T) {
	cases := []struct {
		name            string
		base            string
		humanStart      int
		humanEnd        int
		humanText       string
		agentStart      int
		agentEnd        int
		agentText       string
		wantHumanResult string
	}{
		{
			name:            "human edits prefix, agent restates whole word to edit suffix",
			base:            "x = foobar + 1\n",
			humanStart:      4,
			humanEnd:        7,
			humanText:       "qux",
			agentStart:      4,
			agentEnd:        10,
			agentText:       "fooBAZ",
			wantHumanResult: "x = quxbar + 1\n",
		},
		{
			name:            "human edits suffix, agent restates whole word to edit prefix",
			base:            "x = foobar + 1\n",
			humanStart:      7,
			humanEnd:        10,
			humanText:       "qux",
			agentStart:      4,
			agentEnd:        10,
			agentText:       "FOObar",
			wantHumanResult: "x = fooqux + 1\n",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			b := New(rope.FromString(tc.base), Options{})

			hcs, err := change.New(len(tc.base), change.Replace{Start: tc.humanStart, End: tc.humanEnd, Text: tc.humanText})
			if err != nil {
				t.Fatal(err)
			}
			if _, err := b.Apply(Tx{Actor: 1, Base: 0, Changes: hcs}); err != nil {
				t.Fatal(err)
			}

			acs, err := change.New(len(tc.base), change.Replace{Start: tc.agentStart, End: tc.agentEnd, Text: tc.agentText})
			if err != nil {
				t.Fatal(err)
			}
			res, err := b.Apply(Tx{Actor: 2, Base: 0, Changes: acs})
			if err != nil {
				t.Fatal(err)
			}

			got := b.Snapshot().Text().String()
			if len(res.Conflicts) == 0 {
				t.Fatalf("stale agent edit was silently merged inside one word: got %q, want conflict leaving %q", got, tc.wantHumanResult)
			}
			if got != tc.wantHumanResult {
				t.Fatalf("buffer changed despite conflict: got %q, want %q", got, tc.wantHumanResult)
			}
		})
	}
}
