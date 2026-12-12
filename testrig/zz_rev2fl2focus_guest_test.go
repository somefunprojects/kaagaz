package testrig

// Reviewer (rev2-fl2-focus, 2026-11-21): the macos-guest section after
// 29844b9. The completion line is required, but what it says is not read.

import (
	"strings"
	"testing"
)

// HOLE: "SELFTEST 2 failure(s)" is the self-test's own count of its FAILs,
// yet the parser only checks that the line is there and counts FAIL lines
// at the start of a line. When the FAIL lines do not start a line (stderr
// interleaved mid-line through the guest's 2>&1 stream: a Fyne log write
// cut by the check's own output) and the exit status is lost on the way
// (the premise of 29844b9: "a status lost on the way never makes a PASS"),
// the run is recorded PASS although the self-test said it failed twice.
func TestZZRev2fl2FocusSelftestCompletionCountIsRead(t *testing.T) {
	selftest := strings.Repeat("PASS check\n", 40) +
		"2026/11/21 12:00:00 Fyne error: Failed to set focusFAIL zz late tap         the entry did not get its tap\n" +
		"2026/11/21 12:00:01 Fyne error: Failed to set focusFAIL zz2 quick click     the view kept the keyboard\n" +
		"SELFTEST 2 failure(s)\n"
	display := strings.Repeat("--- PASS: TestX (0.00s)\n", 48) + "PASS\nok  \tgithub.com/x/backend/giosurface\t3.1s\n"
	st, out, rec := revmacGuest(t, selftest, display)
	if st == 0 || passRow.MatchString(rec) {
		t.Errorf("the self-test's completion line says 2 failures and the guest section says PASS:\n%s\nrecorded:\n%s", out, rec)
	}
}
