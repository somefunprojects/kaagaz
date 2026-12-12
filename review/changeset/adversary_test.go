package changeset_test

import (
	"github.com/somefunprojects/kaagaz/internal/testgit"
)

// cleanEnv is the environment without inherited GIT_* variables.
func cleanEnv() []string { return testgit.Env() }
