package comments

import "testing"

// DECISIONS.md 6: "Add takes the revision of the selection ... So an agent
// typing in the same buffer cannot shift a comment off the text it was made
// on." Brief, promise (1): "never guesses an anchor: exact unique
// quote/context or orphaned visibly". types.go: "Quote is the commented text."
//
// The human selects text at revision R and writes a comment. Before Add runs,
// an agent deletes or replaces exactly that text. Add then resolves the
// selection to an empty range and stores a point comment: status Current, no
// quote, no trace of the text the human was looking at. Nothing is refused
// and nothing is shown as orphaned; the batch later tells the agent
// <code_as_commented point="true"/>.
func TestReview1_AddOnTextAnAgentJustRemovedLosesTheQuoteSilently(t *testing.T) {
	for _, tc := range []struct{ name, with string }{
		{"agent deleted the selected text", ""},
		{"agent replaced the selected text", "BETA!"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := must(OpenBook(&MemJournal{}, testOptions()))(t)
			buf := newBuf("alpha\nbeta\ngamma\n")
			must(b.Attach("a.go", buf))(t)
			seen := sel(buf, 6, 10) // the human selects "beta"
			edit(t, buf, 6, 10, tc.with)

			v, err := b.Add("a.go", seen, "why is this called beta?", Human)
			if err != nil {
				return // refusing is honest
			}
			if v.Status == Orphaned || v.Anchor.Quote == "beta" {
				return // keeping the quote, or saying the place is lost, is honest
			}
			t.Fatalf("comment made on %q was stored as status=%s quote=%q len=%d at [%d,%d) of %q",
				"beta", v.Status, v.Anchor.Quote, v.Anchor.QuoteLen, v.Start, v.End, str(buf))
		})
	}
}
