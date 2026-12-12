package gitlist

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// limitScales is for a test that gives git a short limit so that one call
// (slow, e.g. "git update-index") is cut, while ordinary real git calls run
// under the same limit. try runs with 700 ms; it creates a fresh rig, has
// its fake git touch mark when it reaches the slow call, and passes the
// error of each call under test to held before asserting anything; held
// says false when the premise failed (a Timeout on another call) and try
// then returns at once. A try that returns with mark absent and nothing
// failed is also a failed premise (the slow call never ran). A failed premise
// runs try again with the limit doubled, up to 5.6 s; past that the test
// fails "premise:". A try whose premise held fails or passes at once.
func limitScales(t *testing.T, slow string, try func(limit time.Duration, mark string, held func(error) bool)) {
	t.Helper()
	const tries = 4
	limit := 700 * time.Millisecond
	for i := 1; ; i, limit = i+1, limit*2 {
		mark := filepath.Join(t.TempDir(), "reached")
		premise := ""
		try(limit, mark, func(err error) bool {
			var e *Error
			if errors.As(err, &e) && e.Kind == Timeout && e.Call != slow {
				premise = err.Error()
			}
			return premise == ""
		})
		if t.Failed() {
			return
		}
		if _, err := os.Stat(mark); premise == "" && err != nil {
			premise = slow + " never ran"
		}
		if premise == "" {
			return
		}
		if i == tries {
			t.Fatalf("premise: %s (limit %v, try %d of %d)", premise, limit, i, tries)
		}
		t.Logf("premise failed at limit %v (%s); trying again with %v", limit, premise, limit*2)
	}
}
