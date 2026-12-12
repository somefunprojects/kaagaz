package claim

import (
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/review/changeset"
)

// R117 B piece 1 deleted the session snapshot; the long form of a
// repository base still tells the person that one would compare the nested
// .git units it leaves out. No base can now.
func TestZZR117bsnapLongFormNamesNoSnapshot(t *testing.T) {
	c := Claim{Base: changeset.Rev{Spec: "HEAD", ID: strings.Repeat("a", 40), Tree: strings.Repeat("b", 40), ByName: true, Source: changeset.SourceRepository},
		Dir: "/w", Unclaimed: 1, UnclaimedNames: []string{"sub/.git"}}
	for _, line := range LongForm(c, func(s string) string { return s }).Lines() {
		if strings.Contains(line, "snapshot") {
			t.Errorf("the long form names a base that no longer exists: %q", line)
		}
	}
}
