package wsfacts

// Adversarial review of M3 as built (ruling R25: an honest but careless
// agent). Class: uncommitted and unpushed work that the facts call clean.
// Real git builds each repository; the package reads it without git.

import (
	"fmt"
	"reflect"
	"strings"
	"testing"
)

// zzM3bSaid is everything the facts say: every exported field, by name.
func zzM3bSaid(f *Facts) string {
	var b strings.Builder
	v := reflect.ValueOf(*f)
	for i := range v.NumField() {
		if sf := v.Type().Field(i); sf.IsExported() {
			fmt.Fprintf(&b, "%s=%v\n", sf.Name, v.Field(i).Interface())
		}
	}
	return b.String()
}

// class: work that is neither committed nor in the working tree, called
// clean. The agent stashes its half-done edit ("git stash", to run the
// tests on a clean tree) and never pops it. The working tree equals HEAD,
// so the review shows no change and the facts are those of a repository
// where nothing happened: "no uncommitted work", nothing unpushed. The
// stash (refs/stash) holds the only copy of the work; the facts must say
// something a clean repository's do not.
func TestZZReviewM3bStashedWorkIsCalledClean(t *testing.T) {
	dir := newRepo(t)
	write(t, dir, "a.go", "package a\n\nfunc A() int { return 1 }\n")
	c0 := commitAll(t, dir, "c0")
	clean := zzM3bSaid(gather(t, dir, c0))
	write(t, dir, "a.go", "package a\n\nfunc A() int { return 2 } // half done\n")
	git(t, dir, "stash")
	if out := git(t, dir, "stash", "list"); out == "" {
		t.Fatal("fixture: no stash")
	}
	f := gather(t, dir, c0)
	if said := zzM3bSaid(f); said == clean {
		t.Errorf("a stash holds the agent's only copy of its work and the facts are those of a clean repository:\n%s", said)
	}
}

// class: commits that no branch holds, called clean. The agent checks out
// a commit by id (HEAD detached), commits its work there, then switches
// back to its branch: git prints a warning the agent does not read. The
// commit is reachable from HEAD's reflog only and git gc will delete it.
// The facts equal those from before the work was done.
func TestZZReviewM3bCommitLeftOnADetachedHeadIsCalledClean(t *testing.T) {
	dir := newRepo(t)
	write(t, dir, "a.go", "package a\n\nfunc A() int { return 1 }\n")
	c0 := commitAll(t, dir, "c0")
	clean := zzM3bSaid(gather(t, dir, c0))
	git(t, dir, "checkout", "-q", "--detach", c0)
	write(t, dir, "a.go", "package a\n\nfunc A() int { return 2 }\n")
	lost := commitAll(t, dir, "the work")
	git(t, dir, "checkout", "-q", "main")
	if out := git(t, dir, "branch", "--contains", lost); out != "" {
		t.Fatalf("fixture: a branch holds the commit: %q", out)
	}
	f := gather(t, dir, c0)
	if said := zzM3bSaid(f); said == clean {
		t.Errorf("commit %.7s (the session's work) is on no branch and the facts are those of a clean repository:\n%s", lost, said)
	}
}

// class: wrong fact, "not ahead" of something that was never pushed. The
// session branch tracks the local main (git worktree add --track, or
// branch.autoSetupMerge=always: remote "."). The agent commits, merges its
// branch into the local main, and pushes nothing; there is not even a
// remote. Ahead is counted against the local branch: 0, UpstreamKnown, no
// Problem, and the review says "branch sess is not ahead of main". Being
// level with a local branch is not being pushed.
func TestZZReviewM3bLevelWithALocalUpstreamIsNotPushed(t *testing.T) {
	dir := newRepo(t)
	write(t, dir, "a.go", "package a\n\nfunc A() int { return 1 }\n")
	c0 := commitAll(t, dir, "c0")
	git(t, dir, "checkout", "-q", "-b", "sess", "--track", "main")
	write(t, dir, "a.go", "package a\n\nfunc A() int { return 2 }\n")
	commitAll(t, dir, "the work")
	git(t, dir, "checkout", "-q", "main")
	git(t, dir, "merge", "-q", "sess")
	git(t, dir, "checkout", "-q", "sess")
	if out := git(t, dir, "remote"); out != "" {
		t.Fatalf("fixture: a remote exists: %q", out)
	}
	f := gather(t, dir, c0)
	if f.UpstreamKnown && f.Ahead == 0 && !f.NoUpstream && len(f.Problems) == 0 {
		t.Errorf("one commit since the base exists in this repository only, and the facts say branch %q is not ahead of %q with nothing unknown (upstream known, ahead 0, no problem)",
			f.Branch, f.Upstream)
	}
}
