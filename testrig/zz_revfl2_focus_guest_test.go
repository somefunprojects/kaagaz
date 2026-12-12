package testrig

// Reviewer (rev-fl2-focus, 2026-11-21): the macos-guest section after
// 19e371a/2c7a546. Both holes below lean on the guest command's exit
// status alone: the log says the suite crashed, the parser does not see it.

import (
	"strings"
	"testing"
)

// HOLE: the display test binary crashes after the floor's worth of checks
// (a cgo fault in a later AppKit test). go test prints the signal and
// "FAIL<TAB>pkg" (a tab, not the space '^FAIL ' counts) and no "--- FAIL:"
// line; only a non-zero exit status from scripts/macvm run makes it a FAIL.
// A status lost on the way (tart exec, lockf, a wrapper) records PASS.
func TestZZRevfl2FocusDisplayCrashIsFailWhateverTheExitStatus(t *testing.T) {
	display := strings.Repeat("--- PASS: TestX (0.00s)\n", 48) +
		"=== RUN   TestNativeLater\nSIGSEGV: segmentation violation\nsignal: segmentation fault\nFAIL\tgithub.com/x/backend/giosurface\t3.1s\n"
	st, out, rec := revmacGuest(t, strings.Repeat("PASS check\n", 40)+"SELFTEST 0 failure(s)\n", display)
	if st == 0 || passRow.MatchString(rec) {
		t.Errorf("the display suite crashed (FAIL<TAB>package) and the guest section says PASS:\n%s\nrecorded:\n%s", out, rec)
	}
}

// HOLE: selftest's run prints "SELFTEST n failure(s)" in a defer, which
// also runs while a panic unwinds: the log of a self-test that panicked
// mid-way still has the line the parser takes for "it finished".
func TestZZRevfl2FocusSelftestPanicIsFailWhateverTheExitStatus(t *testing.T) {
	selftest := strings.Repeat("PASS check\n", 40) +
		"SELFTEST 0 failure(s)\npanic: runtime error: invalid memory address or nil pointer dereference\n\ngoroutine 1 [running]:\nmain.(*selfTest).run()\n\texit status 2\n"
	display := strings.Repeat("--- PASS: TestX (0.00s)\n", 48) + "PASS\nok  \tgithub.com/x/backend/giosurface\t3.1s\n"
	st, out, rec := revmacGuest(t, selftest, display)
	if st == 0 || passRow.MatchString(rec) {
		t.Errorf("the self-test panicked and the guest section says PASS:\n%s\nrecorded:\n%s", out, rec)
	}
}
