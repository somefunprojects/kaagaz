package claim

import (
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/review/changeset"
)

func id(c string, n int) string { return strings.Repeat(c, n) }

func plain(s string) string { return s }

func TestShortNamesTheSourceAndNeverSaysMore(t *testing.T) {
	repo := Claim{Base: changeset.Rev{Spec: "HEAD", ID: id("c", 40), Tree: id("d", 40), ByName: true, Source: changeset.SourceRepository}, Dir: "/w"}
	byID := repo
	byID.Base.ByName, byID.Base.Spec = false, byID.Base.ID
	for _, c := range []struct {
		c    Claim
		want string
	}{
		{repo, "base cccccccccccc · HEAD · " + WorktreeShort},
		{byID, "base cccccccccccc · " + WorktreeShort},
	} {
		if got := Short(c.c, plain); got != c.want {
			t.Errorf("Short = %q, want %q", got, c.want)
		}
	}
	// No proof word of any base (ruling R81).
	for _, c := range []Claim{repo, byID, {}} {
		all := Short(c, plain) + "\n" + strings.Join(LongForm(c, plain).Lines(), "\n") + "\n" + strings.Join(Promises(), "\n")
		if strings.Contains(strings.ToLower(all), "prov") || strings.Contains(all, "complete") {
			t.Errorf("the claim says a proof word:\n%s", all)
		}
	}
}

func TestEveryOutsideValueIsEscaped(t *testing.T) {
	bad := "\x1b]0;x\x07"
	c := Claim{Base: changeset.Rev{Spec: bad, ID: bad, Tree: bad, ByName: true, Source: changeset.SourceRepository},
		Target: changeset.Rev{Spec: bad, ID: bad, Tree: bad, ByName: true, Source: changeset.SourceRepository},
		Dir:    bad, Unclaimed: 2, UnclaimedNames: []string{bad, bad}}
	mark := func(s string) string { return "<" + strings.ReplaceAll(s, "\x1b", "ESC") + ">" }
	for _, s := range append(LongForm(c, mark).Lines(), Short(c, mark)) {
		if strings.Contains(s, "\x1b") {
			t.Errorf("unescaped: %q", s)
		}
	}
}
