package gitlist

import (
	"context"
	"path/filepath"
	"testing"
)

// R25a as amended: off the default branch the base is, among the candidates,
// the merge base that descends from all the others; diverged, the first.
func TestZZNearestBase(t *testing.T) {
	commit := func(t *testing.T, dir, name string) string {
		t.Helper()
		mbWrite(t, dir, name+".go", "package a\n\nvar X = \""+name+"\"\n")
		mbGit(t, dir, "add", ".")
		mbGit(t, dir, "commit", "-q", "-m", name)
		return mbGit(t, dir, "rev-parse", "HEAD")
	}
	base := func(t *testing.T, dir string, req ResolveBaseRequest) DefaultBaseResult {
		t.Helper()
		res, err := ResolveBase(context.Background(), dir, req, Options{})
		if err != nil {
			t.Fatal(err)
		}
		return res
	}
	want := func(t *testing.T, res DefaultBaseResult, id string, kind BaseKind, spec string) {
		t.Helper()
		if res.ID != id || res.Kind != kind || res.Spec() != spec {
			t.Fatalf("got %+v (Spec %q), want %s %v %q", res, res.Spec(), id, kind, spec)
		}
	}

	t.Run("local main ahead of origin/main", func(t *testing.T) {
		dir, m1 := mbInitRepo(t, "main")
		mbGit(t, dir, "update-ref", "refs/remotes/origin/main", m1)
		l := commit(t, dir, "unpushed")
		mbGit(t, dir, "switch", "-q", "-c", "feat")
		commit(t, dir, "feat")
		want(t, base(t, dir, ResolveBaseRequest{}), l, BaseMergeBase, "merge base with main")
	})
	t.Run("local main behind origin/main", func(t *testing.T) {
		dir, m1 := mbInitRepo(t, "main")
		o := commit(t, dir, "fetched")
		mbGit(t, dir, "update-ref", "refs/remotes/origin/main", o)
		mbGit(t, dir, "switch", "-q", "-c", "feat")
		commit(t, dir, "feat")
		mbGit(t, dir, "branch", "-f", "main", m1)
		want(t, base(t, dir, ResolveBaseRequest{}), o, BaseMergeBase, "merge base with origin/main")
	})
	t.Run("no local main", func(t *testing.T) {
		dir, m1 := mbInitRepo(t, "main")
		mbGit(t, dir, "update-ref", "refs/remotes/origin/main", m1)
		mbGit(t, dir, "switch", "-q", "-c", "feat")
		commit(t, dir, "feat")
		mbGit(t, dir, "branch", "-D", "main")
		want(t, base(t, dir, ResolveBaseRequest{}), m1, BaseMergeBase, "merge base with origin/main")
	})
	t.Run("only origin/master", func(t *testing.T) {
		dir, m1 := mbInitRepo(t, "trunk")
		mbGit(t, dir, "update-ref", "refs/remotes/origin/master", m1)
		mbGit(t, dir, "switch", "-q", "-c", "feat")
		commit(t, dir, "feat")
		want(t, base(t, dir, ResolveBaseRequest{}), m1, BaseMergeBase, "merge base with origin/master")
	})
	t.Run("cut from a release branch", func(t *testing.T) {
		// main: m1 - m2; release/1 from m1 with r1; feat from r1. Both mains
		// meet feat at m1, so the base is m1, as today, and the review shows
		// the release commit too.
		dir, m1 := mbInitRepo(t, "main")
		mbGit(t, dir, "switch", "-q", "-c", "release/1")
		commit(t, dir, "r1")
		mbGit(t, dir, "switch", "-q", "main")
		m2 := commit(t, dir, "m2")
		mbGit(t, dir, "update-ref", "refs/remotes/origin/main", m2)
		mbGit(t, dir, "switch", "-q", "-c", "feat", "release/1")
		commit(t, dir, "feat")
		want(t, base(t, dir, ResolveBaseRequest{}), m1, BaseMergeBase, "merge base with origin/main")
	})
	t.Run("diverged mains, feat from local main", func(t *testing.T) {
		dir, m1 := mbInitRepo(t, "main")
		l := commit(t, dir, "local")
		mbGit(t, dir, "switch", "-q", "--detach", m1)
		o := commit(t, dir, "remote")
		mbGit(t, dir, "update-ref", "refs/remotes/origin/main", o)
		mbGit(t, dir, "switch", "-q", "-c", "feat", "main")
		commit(t, dir, "feat")
		want(t, base(t, dir, ResolveBaseRequest{}), l, BaseMergeBase, "merge base with main")
	})
	t.Run("diverged merge bases: first stays", func(t *testing.T) {
		// feat holds both mains' tips: neither merge base descends from the
		// other, so the base is origin/main's, as today, and the header says so.
		dir, m1 := mbInitRepo(t, "main")
		commit(t, dir, "local")
		mbGit(t, dir, "switch", "-q", "--detach", m1)
		o := commit(t, dir, "remote")
		mbGit(t, dir, "update-ref", "refs/remotes/origin/main", o)
		mbGit(t, dir, "switch", "-q", "-c", "feat", "main")
		mbGit(t, dir, "merge", "-q", "--no-edit", o)
		commit(t, dir, "feat")
		want(t, base(t, dir, ResolveBaseRequest{}), o, BaseMergeBase, "merge base with origin/main")
	})
	t.Run("tie: origin/HEAD's target first", func(t *testing.T) {
		dir, m1 := mbInitRepo(t, "main")
		mbGit(t, dir, "update-ref", "refs/remotes/origin/main", m1)
		mbGit(t, dir, "update-ref", "refs/remotes/origin/develop", m1)
		mbGit(t, dir, "symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/develop")
		mbGit(t, dir, "switch", "-q", "-c", "feat")
		commit(t, dir, "feat")
		want(t, base(t, dir, ResolveBaseRequest{}), m1, BaseMergeBase, "merge base with origin/develop")
	})
	t.Run("three candidates", func(t *testing.T) {
		// origin/HEAD names origin/develop (first); the nearest of three is
		// named by the candidate that holds it.
		for _, nearest := range []string{"main", "origin/main"} {
			dir, m1 := mbInitRepo(t, "main")
			mbGit(t, dir, "update-ref", "refs/remotes/origin/develop", m1)
			mbGit(t, dir, "symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/develop")
			mbGit(t, dir, "update-ref", "refs/remotes/origin/main", m1)
			n := commit(t, dir, "ahead")
			if nearest == "origin/main" {
				mbGit(t, dir, "update-ref", "refs/remotes/origin/main", n)
			}
			mbGit(t, dir, "switch", "-q", "-c", "feat")
			commit(t, dir, "feat")
			if nearest == "origin/main" {
				mbGit(t, dir, "branch", "-f", "main", m1)
			}
			want(t, base(t, dir, ResolveBaseRequest{}), n, BaseMergeBase, "merge base with "+nearest)
		}
	})
	t.Run("origin/HEAD to a missing ref", func(t *testing.T) {
		dir, m1 := mbInitRepo(t, "main")
		mbGit(t, dir, "update-ref", "refs/remotes/origin/main", m1)
		mbGit(t, dir, "symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/gone")
		l := commit(t, dir, "unpushed")
		mbGit(t, dir, "switch", "-q", "-c", "feat")
		commit(t, dir, "feat")
		want(t, base(t, dir, ResolveBaseRequest{}), l, BaseMergeBase, "merge base with main")
	})
	t.Run("HEAD on main with an upstream", func(t *testing.T) {
		dir, m1 := mbInitRepo(t, "main")
		mbGit(t, dir, "remote", "add", "origin", dir)
		mbGit(t, dir, "update-ref", "refs/remotes/origin/main", m1)
		mbGit(t, dir, "branch", "--set-upstream-to=origin/main", "main")
		commit(t, dir, "unpushed")
		want(t, base(t, dir, ResolveBaseRequest{}), m1, BaseMergeBase, "merge base with origin/main")
	})
	t.Run("host base older than local main's merge base", func(t *testing.T) {
		dir, m1 := mbInitRepo(t, "main")
		mbGit(t, dir, "update-ref", "refs/remotes/origin/main", m1)
		commit(t, dir, "unpushed")
		mbGit(t, dir, "switch", "-q", "-c", "feat")
		commit(t, dir, "feat")
		res := base(t, dir, ResolveBaseRequest{HostBase: m1})
		if res.ID != m1 || res.Kind != BaseHost || res.Spec() != m1 {
			t.Fatalf("host base changed: %+v", res)
		}
	})
	t.Run("shallow clone", func(t *testing.T) {
		src, _ := mbInitRepo(t, "main")
		commit(t, src, "m2")
		dir := filepath.Join(t.TempDir(), "c")
		mbGit(t, filepath.Dir(dir), "clone", "-q", "--depth", "1", "file://"+src, dir)
		tip := mbGit(t, dir, "rev-parse", "HEAD")
		mbGit(t, dir, "switch", "-q", "-c", "feat")
		commit(t, dir, "feat")
		want(t, base(t, dir, ResolveBaseRequest{}), tip, BaseMergeBase, "merge base with origin/main")
	})
}
