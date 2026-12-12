package gitlist

import (
	"context"
	"testing"
)

// SMALL: nearestBase passes every existing ref in rest to one `git merge-base --all`
// call without filtering out non-commits. If any candidate in rest (such as
// refs/remotes/origin/master) points to a blob, tree, or annotated tag to a
// non-commit, merge-base exits 128 and nearestBase silently drops all other
// valid candidates (including a nearer local main), falling back to stale origin/main.
func TestZZRev1NearestNonCommitPoisonsOtherCandidates(t *testing.T) {
	for _, kind := range []string{"blob", "tree", "annotated-tag-to-blob"} {
		t.Run(kind, func(t *testing.T) {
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

			var nonCommit string
			switch kind {
			case "blob":
				nonCommit = mbGit(t, dir, "rev-parse", "HEAD:a.go")
			case "tree":
				nonCommit = mbGit(t, dir, "rev-parse", "HEAD^{tree}")
			case "annotated-tag-to-blob":
				blob := mbGit(t, dir, "rev-parse", "HEAD:a.go")
				mbGit(t, dir, "tag", "-a", "-m", "blob tag", "btag", blob)
				nonCommit = mbGit(t, dir, "rev-parse", "refs/tags/btag")
			}
			mbGit(t, dir, "update-ref", "refs/remotes/origin/master", nonCommit)

			res, err := DefaultBase(context.Background(), dir, Options{})
			if err != nil {
				t.Fatalf("DefaultBase: %v", err)
			}
			if res.ID != l || res.Kind != BaseMergeBase || res.Spec() != "merge base with main" {
				t.Fatalf("non-commit %s in origin/master poisoned local main: got %+v (%q), want %s merge base with main", kind, res, res.Spec(), l)
			}
		})
	}
}
