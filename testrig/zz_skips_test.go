package testrig

import (
	"flag"
	"os"
	"testing"

	"github.com/somefunprojects/kaagaz/internal/testgit"
)

// skipped lists byte-identical reviewer scenarios (zzrev-*) retired by a ruling.
var skipped = []string{
	// Retired by R110 (cmd-Z undoes on the first press, always; replaces R94 and R60, R60a-e).
	// zzrev-togglecomment-review.txt presses cmd-z twice expecting one undo (show-first).
	"TestScenarios/zzrev-togglecomment-review",
	// written limit, banner names the last reload (fallback, review r2 BIG).
	"TestZZR117bsnapLoopDemoWithoutAddedWaitIdle",
}

func TestMain(m *testing.M) {
	testgit.ClearInherited()
	flag.Parse()
	if f := flag.Lookup("test.skip"); f != nil {
		v := f.Value.String()
		for _, name := range skipped {
			if v != "" {
				v += "|"
			}
			v += "^" + name + "$"
		}
		_ = f.Value.Set(v)
	}
	os.Exit(m.Run())
}
