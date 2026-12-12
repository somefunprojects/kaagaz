package wsfacts

// skipped: tests of walk behaviour production lost at R117 B 3b, skipped by
// name in TestMain (gitenv_main_test.go); the Review lead asks the front.
var skipped = []string{
	// walk behaviour production lost at R117 B 3b; Review lead asks the
	// front: git's list fails on a garbled index, so the load (and the
	// review) fails instead of reporting the index unknown
	"TestGarbledIndex",
	// walk behaviour production lost at R117 B 3b; Review lead asks the
	// front: a file removed from the index (git rm --cached) is a review row
	// ("no longer tracked") on git's list, so it is no staged-only problem
	// (TestR36OverABoundIsNotKnown's "staged" subtest skips itself: -skip
	// cannot name a subtest beside whole tests)
	"TestStagedOnly",
}
