package gitlist

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/internal/testgit"
)

// BIG: nearestBase runs `git for-each-ref` with non-existent candidate names
// (e.g. refs/heads/master), which git treats as prefix patterns. When a repo
// has ~2,000+ refs under refs/heads/master/... (or refs/remotes/origin/master/...),
// for-each-ref emits >64 KiB, readAllCapped fails with "output longer than
// expected", and DefaultBase errors instead of returning a base.
func TestZZRev1NearestSubrefsOverflowCap(t *testing.T) {
	dir, m1 := mbInitRepo(t, "main")
	mbGit(t, dir, "update-ref", "refs/remotes/origin/main", m1)
	mbWrite(t, dir, "local.go", "package a\n\nvar L = 1\n")
	mbGit(t, dir, "add", ".")
	mbGit(t, dir, "commit", "-q", "-m", "unpushed")
	l := mbGit(t, dir, "rev-parse", "HEAD")
	mbGit(t, dir, "switch", "-q", "-c", "feat")
	mbWrite(t, dir, "feat.go", "package a\n\nvar F = 1\n")
	mbGit(t, dir, "add", ".")
	mbGit(t, dir, "commit", "-q", "-m", "feat")

	// No refs/heads/master branch, but 2,500 refs under refs/heads/master/...
	var batch strings.Builder
	for i := range 2500 {
		fmt.Fprintf(&batch, "create refs/heads/master/topic-%05d %s\n", i, m1)
	}
	cmd := testgit.Command(dir, "update-ref", "--stdin")
	cmd.Stdin = strings.NewReader(batch.String())
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("update-ref --stdin: %v\n%s", err, out)
	}
	mbGit(t, dir, "pack-refs", "--all", "--prune")

	res, err := DefaultBase(context.Background(), dir, Options{})
	if err != nil {
		t.Fatalf("DefaultBase failed with sub-refs under refs/heads/master/: %v", err)
	}
	if res.ID != l || res.Kind != BaseMergeBase || res.Spec() != "merge base with main" {
		t.Fatalf("got %+v (%q), want %s merge base with main", res, res.Spec(), l)
	}
}
