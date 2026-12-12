package main

// Reviewer rev-lookup-b: the "answered by" line must not claim more (or
// other) than happened.

import (
	"fmt"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/wire"
)

// A refs answer whose not-covered list does not fit a frame reaches dt
// with the first 200 paths and a note giving the true count
// (wire.fitLookup). dt's footer counts the list it got, so it says
// "200 files not covered" when 60000 were not: the one line an agent reads
// for what the answer covers states a wrong number.
func TestZZRevLookupBFooterCountsNotCoveredAfterFrameCut(t *testing.T) {
	const n = 60000
	res := goplsAnswer()
	res.NotCovered = n // b-cut (R49b): a count on the wire, no list to cut
	ed := &lookupEditor{Hub: wire.NewHub(nil), res: res}
	env, dir := serveFake(t, ed)
	code, out, errs := runDt(env, dir, "refs", "Control")
	if code != exitOK {
		t.Fatalf("exit %d: %s", code, errs)
	}
	lines := strings.Split(strings.TrimRight(out, "\n"), "\n")
	foot := lines[len(lines)-1]
	if !strings.HasPrefix(foot, "answered by gopls") {
		t.Fatalf("no footer: %q", out)
	}
	if strings.Contains(foot, "200 files not covered") || !strings.Contains(foot, fmt.Sprint(n)) {
		t.Fatalf("footer states the wrong not-covered count (want %d): %q", n, foot)
	}
}
