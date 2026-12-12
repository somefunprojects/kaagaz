//go:build race

package index_test

// raceEnabled: the race detector drops sync.Pool items at random, so
// regexp allocates a matcher per call; allocation bounds on regexp skip.
const raceEnabled = true
