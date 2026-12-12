package changeset

// testGit is git's listing for this package's internal tests: Options.Git
// as the review's callers set it (review/gitsource.Git). gitsource imports
// this package, so an internal test cannot name it; the external test
// package sets it (zz_gitroute_ext_test.go) before any test runs. Test
// code only: production keeps starting no program (R9, TestNoExec).
var testGit GitList

// SetTestGit is for zz_gitroute_ext_test.go alone.
func SetTestGit(g GitList) { testGit = g }
