package changeset

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/internal/testgit"
)

func hydGitEnv(t *testing.T) {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
}

// TestHydSparseIndexIgnoredFile checks Claim 1 against a sparse index:
// an untracked gitignored file under a sparse directory is still ignored by git
// and must not appear as a row in the change set.
func TestHydSparseIndexIgnoredFile(t *testing.T) {
	hydGitEnv(t)
	r := newRepoT(t)
	r.write(".gitignore", "*.log\n")
	r.write("a/keep.txt", "a\n")
	r.write("b/keep.txt", "b\n")
	r.commit()

	r.git("sparse-checkout", "init", "--cone", "--sparse-index")
	r.git("sparse-checkout", "set", "a")

	r.write("b/ignored.log", "secret\n")

	st := r.git("status", "--porcelain=v2", "--ignored")
	if !strings.Contains(st, "! b/ignored.log") {
		t.Fatalf("expected git status to report ! b/ignored.log, got:\n%s", st)
	}

	cs := r.load("HEAD")
	if f := file(cs, "b/ignored.log"); f != nil {
		t.Errorf("changeset reported gitignored file b/ignored.log as %v (git status says ignored)", f.Status)
	}
	if !ignoredNamed(cs, "b/ignored.log") {
		t.Errorf("expected b/ignored.log in cs.Ignored, got %+v", cs.Ignored)
	}
}

// TestHydSubmoduleOwnGitignore checks Claim 1 for a registered submodule:
// a file ignored by the submodule's own .gitignore is not reported by git status
// and must not appear as an Added row.
func TestHydSubmoduleOwnGitignore(t *testing.T) {
	hydGitEnv(t)
	subSrc := t.TempDir()
	runG := func(dir string, args ...string) string {
		cmd := testgit.Command(dir, args...)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
		return string(out)
	}
	runG(subSrc, "init", "-q", "-b", "main", ".")
	runG(subSrc, "config", "user.name", "t")
	runG(subSrc, "config", "user.email", "t@example.com")
	if err := os.WriteFile(filepath.Join(subSrc, "sub.txt"), []byte("sub\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(subSrc, ".gitignore"), []byte("*.log\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runG(subSrc, "add", "-A")
	runG(subSrc, "commit", "-q", "-m", "sub")

	r := newRepoT(t)
	r.write("root.txt", "root\n")
	r.commit()
	r.git("-c", "protocol.file.allow=always", "submodule", "add", "-q", subSrc, "sub")
	r.commit()

	r.write("sub/ignored.log", "ignored\n")
	st := r.git("status", "--porcelain=v2", "--ignored")
	if st != "" {
		t.Fatalf("expected clean git status for submodule-ignored file, got:\n%s", st)
	}

	cs := r.load("HEAD")
	if f := file(cs, "sub/ignored.log"); f != nil {
		t.Errorf("changeset reported sub/ignored.log (ignored by sub/.gitignore) as %v", f.Status)
	}
}

// TestHydSplitIndexForceAdded checks Claim 3 with a split index:
// a newly force-added staged file under an ignored folder is reported by git
// and must still get a row.
func TestHydSplitIndexForceAdded(t *testing.T) {
	hydGitEnv(t)
	r := newRepoT(t)
	r.write(".gitignore", "ign/\n")
	r.write("a.txt", "a\n")
	r.commit()

	r.git("update-index", "--split-index")
	r.write("ign/force.txt", "forced\n")
	r.git("add", "-f", "ign/force.txt")

	st := r.git("status", "--porcelain=v2", "--ignored")
	if !strings.Contains(st, "1 A. ") {
		t.Fatalf("expected staged A for ign/force.txt, got:\n%s", st)
	}
	cs, err := Load(context.Background(), r.dir, "HEAD", "", Options{Git: testGit})
	if err != nil {
		t.Fatal(err)
	}
	if f := file(cs, "ign/force.txt"); f == nil {
		t.Errorf("split index: force-added ign/force.txt missing from rows (ignored=%+v, warnings=%v)", cs.Ignored, cs.Warnings)
	}
}
