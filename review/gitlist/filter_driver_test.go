package gitlist

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

// Companion to review/changeset/zz_review3_claim_test.go: a filter driver whose
// name contains "=" cannot be emptied with `-c filter.<name>.clean=`. DefaultBase
// (which replaced TakeSnapshot as the default session base step) must not run
// commands configured by the repository.
func TestDefaultBaseFilterDriverNameWithEquals(t *testing.T) {
	dir, _ := mbInitRepo(t, "main")
	marker := filepath.Join(t.TempDir(), "ran")
	cmd := "touch " + marker + "; cat"
	mbWrite(t, dir, ".gitattributes", "* filter=x=y\n")
	mbWrite(t, dir, "a.txt", "a\n")
	mbGit(t, dir, "add", ".")
	mbGit(t, dir, "commit", "-q", "-m", "attrs")
	mbGit(t, dir, "config", "filter.x=y.clean", cmd)
	mbGit(t, dir, "config", "filter.x=y.smudge", cmd)
	mbWrite(t, dir, "a.txt", "changed\n")
	mbWrite(t, dir, "b.txt", "new\n")

	if _, err := DefaultBase(context.Background(), dir, Options{}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(marker); err == nil {
		t.Fatal("DefaultBase ran a command named by the repository's configuration (filter driver named x=y)")
	}
}
