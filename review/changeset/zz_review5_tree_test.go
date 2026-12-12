package changeset

// Review 5. Promise broken: "a subtree ... that is missing ... is a
// KindUnreadable change at its path: shown" (DECISIONS, "What a failed read
// becomes"); nothing on disk or in the base is left without an entry.
// Repro: the base holds a/ and b/ with the same content (one tree object);
// delete that tree object and `rm -r b`: the change set names a/ only.
// Cause: listTree's `empty` memo records a tree whose read FAILED as "holds
// no file", so every later directory with the same tree id is listed as
// empty, with no problem. Severity: under-report inside a red result (a/ is
// still an unreadable atom, so the exit status stays 1), not a false green.

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestZZReview5_SecondDirectoryWithTheSameMissingTreeIsSilent(t *testing.T) {
	dir := t.TempDir()
	zz4git(t, dir, "", "init", "-q", "-b", "main", ".")
	for _, d := range []string{"a", "b"} {
		os.MkdirAll(filepath.Join(dir, d), 0o755)
		if err := os.WriteFile(filepath.Join(dir, d, "x.txt"), []byte("hello\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	os.WriteFile(filepath.Join(dir, "top.txt"), []byte("top\n"), 0o644)
	zz4git(t, dir, "", "add", "-A")
	zz4git(t, dir, "", "commit", "-q", "-m", "c")
	base := zz4git(t, dir, "", "rev-parse", "HEAD")
	tree := zz4git(t, dir, "", "rev-parse", "HEAD:a")
	if other := zz4git(t, dir, "", "rev-parse", "HEAD:b"); other != tree {
		t.Fatalf("fixture: a/ and b/ are different trees")
	}

	// The agent: one tree object gone (or never fetched: a partial clone),
	// and b/ deleted from disk.
	if err := os.Remove(filepath.Join(dir, ".git", "objects", tree[:2], tree[2:])); err != nil {
		t.Fatalf("fixture: the tree is not loose: %v", err)
	}
	if err := os.RemoveAll(filepath.Join(dir, "b")); err != nil {
		t.Fatal(err)
	}

	cs, err := Load(context.Background(), dir, base, "", Options{Git: testGit})
	if err != nil {
		t.Fatal(err)
	}
	if !zz4mentions(cs, "a/") {
		t.Fatalf("fixture: a/ is not reported:\n%s", dump(cs))
	}
	if !zz4mentions(cs, "b/") && !zz4mentions(cs, "b/x.txt") {
		t.Errorf("the base holds b/x.txt (its tree cannot be read), b/ is gone from disk, and the change set says nothing about b/ at all:\n%s", dump(cs))
	}
}
