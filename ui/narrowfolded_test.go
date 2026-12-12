package ui

import (
	"slices"
	"testing"

	"github.com/somefunprojects/kaagaz/review/claim"
)

// With nothing folded the forms are those of before.
func TestNarrowHeaderZeroFoldedUnchanged(t *testing.T) {
	moved := claim.ChangedReload("R")
	for _, tc := range []struct {
		counts, rest string
		want         []string
	}{
		{claim.Marks(0, 2, 0, 0), moved, []string{
			"2 open · " + moved + " · +1", "2 open · " + moved + " · +1", "2 open · " + moved + " · +1", moved + " · +2"}},
		{claim.Marks(1, 0, 1, 0), claim.NotExaminedCount(1), []string{
			"1 reviewed · 1 not markable · not done: 1 not examined · +1", "1 reviewed · 1 not markable · not done: 1 not examined · +1",
			"1 not markable · not done: 1 not examined · +2", "1 not markable · not done: 1 not examined · +2"}},
		{claim.Marks(0, 2, 0, 0), "", []string{"2 open · +1", "2 open · +1", "2 open · +1"}},
	} {
		cov := tc.counts
		if tc.rest != "" {
			cov += " · " + tc.rest
		}
		if got, _ := coverageForms(cov, tc.counts); !slices.Equal(got, tc.want) {
			t.Errorf("coverageForms(%q) = %q, want %q", cov, got, tc.want)
		}
	}
}
