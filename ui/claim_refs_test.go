package ui

import (
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/internal/display"
	"github.com/somefunprojects/kaagaz/review/claim"
)

// R23: with no snapshot and no review shown yet, the claim of the
// configured base says when that base is a name resolved through refs.
func TestClaimOfConfiguredBaseSaysViaRefs(t *testing.T) {
	for _, tc := range []struct {
		base string
		via  bool
	}{
		{"HEAD", true},
		{"main", true},
		{"0123456789abcdef0123456789abcdef01234567", false},
		{strings.Repeat("ab", 32), false},
		{"0123456789ABCDEF0123456789ABCDEF01234567", true}, // not an id as git writes one: a name
	} {
		w := &Workspace{cfg: Config{Base: tc.base}}
		lines := strings.Join(w.claimLines(), "\n")
		if got := strings.Contains(lines, " · "+tc.base) || strings.Contains(lines, "base "+tc.base+" ·"); got != tc.via { // the name as given (editor speak, 2026-12-01)
			t.Errorf("base %q: says via refs %v, want %v: %q", tc.base, got, tc.via, lines)
		}
		long := string(claim.LongForm(w.claim(), display.SafeLine).Base)
		if got := strings.Contains(long, "spec="+tc.base); got != tc.via {
			t.Errorf("base %q: long form names spec %v, want %v: %q", tc.base, got, tc.via, long)
		}
	}
}
