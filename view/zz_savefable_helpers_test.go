package view

// Independent save review (R42 ladder step 2, 2026-11-21), scope RISK row 2:
// does the person lose typed text while a plain process writes the file,
// and is the quiet note honest. Findings are the failing tests in
// zz_savefable_*_test.go; this file holds what they share.

import (
	"os"
	"strconv"
	"testing"
	"time"
)

// sfSettle sets the merge's settle times for one test.
func sfSettle(t *testing.T, read, cut time.Duration) {
	or, oc := settleRead, settleCut
	settleRead, settleCut = read, cut
	t.Cleanup(func() { settleRead, settleCut = or, oc })
}

func sfEnv(name string, def int) int {
	if n, err := strconv.Atoi(os.Getenv(name)); err == nil && n > 0 {
		return n
	}
	return def
}
