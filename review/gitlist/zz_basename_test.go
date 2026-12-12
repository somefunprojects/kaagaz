package gitlist

import (
	"context"
	"testing"
)

// The header names the base's ref as it is: a remote branch with its remote
// ("origin/main", "upstream/main", "origin/feature/x"), a local one bare.
func TestZZBaseNameRefAsItIs(t *testing.T) {
	spec := func(t *testing.T, dir string) string {
		t.Helper()
		res, err := DefaultBase(context.Background(), dir, Options{})
		if err != nil {
			t.Fatal(err)
		}
		if res.Kind != BaseMergeBase {
			t.Fatalf("kind %v, want merge base: %+v", res.Kind, res)
		}
		return res.Spec()
	}
	feat := func(t *testing.T, dir string) {
		t.Helper()
		mbGit(t, dir, "switch", "-q", "-c", "feat")
		mbWrite(t, dir, "f.go", "package a\n\nvar F = 1\n")
		mbGit(t, dir, "add", ".")
		mbGit(t, dir, "commit", "-q", "-m", "feat")
	}
	t.Run("origin/main", func(t *testing.T) {
		dir, c1 := mbInitRepo(t, "main")
		mbGit(t, dir, "update-ref", "refs/remotes/origin/main", c1)
		feat(t, dir)
		if got, want := spec(t, dir), "merge base with origin/main"; got != want {
			t.Fatalf("Spec = %q, want %q", got, want)
		}
	})
	t.Run("local main", func(t *testing.T) {
		dir, _ := mbInitRepo(t, "main")
		feat(t, dir)
		if got, want := spec(t, dir), "merge base with main"; got != want {
			t.Fatalf("Spec = %q, want %q", got, want)
		}
	})
	t.Run("origin/feature/x", func(t *testing.T) {
		dir, c1 := mbInitRepo(t, "main")
		mbGit(t, dir, "update-ref", "refs/remotes/origin/feature/x", c1)
		mbGit(t, dir, "symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/feature/x")
		feat(t, dir)
		if got, want := spec(t, dir), "merge base with origin/feature/x"; got != want {
			t.Fatalf("Spec = %q, want %q", got, want)
		}
	})
	t.Run("detached", func(t *testing.T) {
		dir, c1 := mbInitRepo(t, "main")
		mbGit(t, dir, "update-ref", "refs/remotes/origin/main", c1)
		feat(t, dir)
		mbGit(t, dir, "switch", "-q", "--detach", "HEAD")
		if got, want := spec(t, dir), "merge base with origin/main"; got != want {
			t.Fatalf("Spec = %q, want %q", got, want)
		}
	})
	t.Run("upstream remote on main", func(t *testing.T) {
		// HEAD on main whose upstream is refs/remotes/upstream/main: the
		// merge base is with the upstream, and the header says which.
		dir, c1 := mbInitRepo(t, "main")
		mbGit(t, dir, "remote", "add", "upstream", dir)
		mbGit(t, dir, "update-ref", "refs/remotes/upstream/main", c1)
		mbGit(t, dir, "config", "branch.main.remote", "upstream")
		mbGit(t, dir, "config", "branch.main.merge", "refs/heads/main")
		mbWrite(t, dir, "g.go", "package a\n\nvar G = 1\n")
		mbGit(t, dir, "add", ".")
		mbGit(t, dir, "commit", "-q", "-m", "unpushed")
		res, err := DefaultBase(context.Background(), dir, Options{})
		if err != nil {
			t.Fatal(err)
		}
		if res.ID != c1 || res.Kind != BaseMergeBase {
			t.Fatalf("got %+v, want merge base %s", res, c1)
		}
		if got, want := res.Spec(), "merge base with upstream/main"; got != want {
			t.Fatalf("Spec = %q, want %q", got, want)
		}
	})
}
