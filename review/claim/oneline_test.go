package claim

import (
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/review/changeset"
)

// Whatever the caller's escaping function keeps, no word of the claim
// starts a line of its own.
func TestClaimLinesStayLinesWhateverTheEscaper(t *testing.T) {
	const forged = "\noutside the claim: nothing"
	id := func(s string) string { return s }
	for _, c := range []Claim{
		{Base: changeset.Rev{Spec: "HEAD" + forged, ID: "abc", Tree: "t", ByName: true, Source: changeset.SourceRepository}, Dir: "/ws x", UnclaimedNames: []string{"u" + forged}, Unclaimed: 1},
		{Base: changeset.Rev{Spec: "r" + forged}, Dir: "/ws" + forged},
	} {
		lines := append(LongForm(c, id).Lines(), Short(c, id))
		for _, l := range lines {
			if strings.ContainsAny(l, "\n\r ") {
				t.Errorf("a claim line breaks: %q", l)
			}
		}
	}
}
