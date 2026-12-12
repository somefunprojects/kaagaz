package gounits

import (
	"fmt"
	"strings"
	"testing"
	"unicode/utf8"
)

// A grouped declaration whose first name is clipped before " … N names"
// produces a doubled ellipsis ("… … N names").
func TestZZNeonPlaceLongFirstNameDoubleEllipsis(t *testing.T) {
	long60 := strings.Repeat("LongIdentifierName12", 3) // 60 runes
	got := Place([]string{"const " + long60 + ",Second"})
	if strings.Contains(got, "… …") {
		t.Errorf("Place produced doubled ellipsis: %q", got)
	}
}

// When a unit has 2+ declarations and the first is a grouped declaration whose
// Place is near MaxPlace, Place clips the first segment to MaxPlace-6 and
// chops through " … N names" (e.g. "… 70… +1"). Also, >=10000 omitted decls
// overflows MaxPlace because len(" +0000") is hardcoded.
func TestZZNeonPlaceMultiDeclManglesCountAndOverflows(t *testing.T) {
	names := make([]string, 70)
	names[0] = "CmdToggleSomething"
	for i := 1; i < len(names); i++ {
		names[i] = fmt.Sprintf("CmdName%02d", i)
	}
	got := Place([]string{"const " + strings.Join(names, ","), "func Helper"})
	if !strings.Contains(got, "70 names") {
		t.Errorf("Place mangled grouped count on 2-decl unit: %q", got)
	}

	many := make([]string, 10001)
	many[0] = "func VeryLongFunctionNameHere1234" // 33 runes -> clipped to 30, + " +10000" (7) = 37 > 36
	for i := 1; i < len(many); i++ {
		many[i] = fmt.Sprintf("func f%d", i)
	}
	gotMany := Place(many)
	if n := utf8.RuneCountInString(gotMany); n > MaxPlace {
		t.Errorf("Place(%d keys) = %q (%d runes), exceeds MaxPlace (%d)", len(many), gotMany, n, MaxPlace)
	}
}
