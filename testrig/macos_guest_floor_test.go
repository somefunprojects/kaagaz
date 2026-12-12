package testrig

import (
	"strings"
	"testing"
)

// The macos-guest section passes a guest run that ran everything (counts
// at the floors), and says NOT RUN, status 1, for one short of a floor.
func TestMacosGuestFloors(t *testing.T) {
	selftest := strings.Repeat("PASS check\n", 40) + "SELFTEST 0 failure(s)\n"
	display := func(n int) string {
		return strings.Repeat("--- PASS: TestX (0.00s)\n", n) + "PASS\nok  \tgithub.com/x/backend/giosurface\t3.1s\n"
	}
	if st, out, rec := revmacGuest(t, selftest, display(48)); st != 0 || !passRow.MatchString(rec) {
		t.Errorf("full counts: status %d, want 0 and a PASS row:\n%s\n%s", st, out, rec)
	}
	st, out, rec := revmacGuest(t, selftest, display(47))
	if st == 0 || passRow.MatchString(rec) || !strings.Contains(rec, "NOT RUN") {
		t.Errorf("display one short: status %d, want non-zero and NOT RUN:\n%s\n%s", st, out, rec)
	}
}
