package comments

import (
	"testing"

	"github.com/somefunprojects/kaagaz/text/rope"
)

// PlaceLines counts whole-line occurrences only.
func TestPlaceLines(t *testing.T) {
	cases := []struct {
		before     string
		start, end int
		after      string
		ok         bool
		wantStart  int
		reason     OrphanReason
	}{
		{"a\nx = 1\nb\n", 2, 8, "a\nmax = 1\nb\n", false, 0, ReasonQuoteNotFound},
		{"a\nx = 1\nb\n", 2, 8, "max = 1\nx = 1\n", true, 8, ReasonNone},
		{"a\nkey", 2, 5, "a\nmonkey\n", false, 0, ReasonQuoteNotFound},
		{"a\nkey", 2, 5, "key\nz", true, 0, ReasonNone},
		{"a\nx\n", 2, 4, "x\nx\n", false, 0, ReasonQuoteAmbiguous},
	}
	for _, c := range cases {
		an, err := MakeAnchor(rope.FromString(c.before), c.start, c.end, 0)
		if err != nil {
			t.Fatal(err)
		}
		an.Prefix, an.Suffix = "", ""
		s, _, reason, ok := PlaceLines(c.after, an)
		if ok != c.ok || reason != c.reason || (ok && s != c.wantStart) {
			t.Errorf("%q in %q: got %d %v %v", an.Quote, c.after, s, reason, ok)
		}
	}
}
