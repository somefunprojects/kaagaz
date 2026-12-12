package changeset_test

import (
	"github.com/somefunprojects/kaagaz/review/changeset"
	"github.com/somefunprojects/kaagaz/review/gitsource"
)

// The internal tests' route to git's listing (zz_gitroute_test.go).
func init() { changeset.SetTestGit(gitsource.Git) }
