package changeset_test

import (
	"os/exec"
	"testing"
)

// needGit skips only when git is missing: small repositories are fast and
// run under -short (ruling R30); the slow tests say so themselves.
func needGit(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not found")
	}
}
