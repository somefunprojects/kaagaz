package changeset_test

// r117bChanges names the R117 B piece 3a tests of a change the front
// ruled (FRONT'S RULINGS, 2026-12-06): each asserts the behaviour after
// git's list replaces the walk and is skipped by name (namedChange) until
// piece 3b lands it. 3b deletes a line when its commit turns the test
// green; every line must be gone before the walk is.
var r117bChanges = map[string]string{}
