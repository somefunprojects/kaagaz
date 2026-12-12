package comments

import (
	"os"
	"os/exec"
	"slices"
	"testing"

	"github.com/somefunprojects/kaagaz/internal/testgit"
)

// TestCommentsTestsWriteNothingIntoSourceTree runs representative disk-backed
// comments tests and verifies that neither the package directory listing nor
// `git status --porcelain --ignored -- .` changes (no .kaagaz, .doctalk, or
// other state folder written into the source tree).
// Must stay sequential (no t.Parallel): subtests call t.Setenv and this test checks cwd.
func TestCommentsTestsWriteNothingIntoSourceTree(t *testing.T) {
	readNames := func() []string {
		t.Helper()
		es, err := os.ReadDir(".")
		if err != nil {
			t.Fatalf("ReadDir(.): %v", err)
		}
		names := make([]string, len(es))
		for i, e := range es {
			names[i] = e.Name()
		}
		slices.Sort(names)
		return names
	}

	haveGit := false
	if _, err := exec.LookPath("git"); err == nil {
		if out, err := testgit.Command(".", "rev-parse", "--is-inside-work-tree").Output(); err == nil && string(out) == "true\n" {
			haveGit = true
		}
	}
	gitStatus := func() string {
		t.Helper()
		out, err := testgit.Command(".", "--no-optional-locks", "status", "--porcelain", "--ignored", "--", ".").CombinedOutput()
		if err != nil {
			t.Fatalf("git status --porcelain --ignored -- .: %v\n%s", err, out)
		}
		return string(out)
	}

	beforeNames := readNames()
	var beforeStatus string
	if haveGit {
		beforeStatus = gitStatus()
	}

	t.Run("FileJournal", TestFileJournal)
	t.Run("Compact", TestCompact)
	t.Run("RenameSidecar_PerUser", TestRenameSidecar_PerUserMigratesCommentsAndDrafts)
	t.Run("RenameSidecar_InWorkspace", TestRenameSidecar_InWorkspaceMigratesCommentsAndDrafts)
	t.Run("Canonical", TestCanonical)
	t.Run("R102JournalWrites", TestR102JournalWritesAreSeenAndAllowed)

	afterNames := readNames()
	if !slices.Equal(beforeNames, afterNames) {
		t.Fatalf("comments package directory changed during tests:\nbefore: %v\nafter:  %v", beforeNames, afterNames)
	}
	if haveGit {
		if afterStatus := gitStatus(); afterStatus != beforeStatus {
			t.Fatalf("git status --porcelain --ignored -- . changed during tests:\nbefore:\n%s\nafter:\n%s", beforeStatus, afterStatus)
		}
	}
}
