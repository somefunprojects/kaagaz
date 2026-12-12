package changeset

// The walk's read seams, for the R117 B piece 3a tests of "changed during
// scan" (r117b_walk_torn_test.go): R117bAfterOpen runs inside every read
// of a regular file (between its open and its read), R117bBeforeOpen
// before every open. Piece 3b points these at the same moments of its own
// read (after git's list, at each file's read) or the tests' setter.
var (
	R117bAfterOpen  = &testHookAfterOpen
	R117bBeforeOpen = &testHookBeforeOpen
)
