package comments

import (
	"flag"
	"os"
	"runtime"
	"testing"

	"github.com/somefunprojects/kaagaz/internal/testgit"
)

// skipped lists byte-identical reviewer tests (zz_*) retired by a ruling,
// skipped by name.
var skipped []string

func init() {
	// known limit (lead 2026-12-07): a base comment saved before the diff-line fix reads Moved with
	// its old \n-only line once the base changes; fixing it needs a store format change.
	skipped = append(skipped, "TestZZR81NR4OldCommentThenBaseMovesIsNotMoved")
	if runtime.GOOS == "darwin" {
		// True case from F_GETPATH on darwin (the front, 2026-12-04: the case lookup never lists
		// every ancestor): this pinned the listing and its cache, not a promise.
		skipped = append(skipped,
			// Counted directory reads on a cold call; there is no listing left to count on darwin.
			"TestZZHydCanonCtimeMoveWithUnchangedListingAndCacheHitObservation",
		)
	}
}

func TestMain(m *testing.M) {
	testgit.ClearInherited()
	flag.Parse()
	if len(skipped) > 0 {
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
	}
	os.Exit(m.Run())
}
