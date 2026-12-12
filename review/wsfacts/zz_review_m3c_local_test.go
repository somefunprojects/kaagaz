package wsfacts

// Third adversarial review of M3 (ruling R25: an honest but careless
// agent). Class, again: work that only this clone holds, and the facts are
// those of a repository where nothing happened. Round 2 found the stash, a
// commit on no ref and a local upstream; the fix listed those three. These
// are their siblings: the work is held by a ref (so "no ref holds it" is
// false), but by one that was never pushed, or it is a change to the index
// alone. Real git builds each repository; the package reads it without git.

import (
	"path/filepath"
	"testing"
)

// zzM3cPushed is a repository whose branch main is pushed to a bare remote
// and tracks it, with one committed file. It returns the directory and the
// base commit.
func zzM3cPushed(t *testing.T) (dir, c0 string) {
	t.Helper()
	dir = newRepo(t)
	remote := filepath.Join(t.TempDir(), "remote.git")
	git(t, dir, "init", "-q", "--bare", remote)
	write(t, dir, "a.go", "package a\n\nfunc A() int { return 1 }\n")
	write(t, dir, "keep.go", "package a\n\nfunc Keep() int { return 1 }\n")
	c0 = commitAll(t, dir, "c0")
	git(t, dir, "remote", "add", "origin", remote)
	git(t, dir, "push", "-q", "-u", "origin", "main")
	return dir, c0
}

// class: unpushed commits called clean because HEAD is on another, pushed
// branch. The agent makes a branch for its work ("git checkout -b wip"),
// commits there, and switches back to main to run something (or the harness
// puts the worktree back on main). main is level with origin/main: "ahead
// 0", upstream known, no problem. The commit is on refs/heads/wip, which no
// remote has: the round-2 rule ("commits HEAD's reflog names that no ref
// holds") is satisfied by the very branch that was never pushed. The facts
// must say something a clean repository's do not.
func TestZZReviewM3cCommitOnAnUnpushedBranchBesideAPushedOne(t *testing.T) {
	dir, c0 := zzM3cPushed(t)
	clean := zzM3bSaid(gather(t, dir, c0))
	git(t, dir, "checkout", "-q", "-b", "wip")
	write(t, dir, "a.go", "package a\n\nfunc A() int { return 2 }\n")
	work := commitAll(t, dir, "the work")
	git(t, dir, "checkout", "-q", "main")
	if out := git(t, dir, "branch", "-r", "--contains", work); out != "" {
		t.Fatalf("fixture: a remote branch holds the commit: %q", out)
	}
	if out := git(t, dir, "log", "--oneline", "--branches", "--not", "--remotes"); out == "" {
		t.Fatal("fixture: git sees no unpushed commit")
	}
	f := gather(t, dir, c0)
	if said := zzM3bSaid(f); said == clean {
		t.Errorf("commit %.7s (the session's work, which HEAD was on) is on branch wip only, never pushed, and the facts are those of a clean repository:\n%s", work, said)
	}
}

// The same with a local tag in place of the branch: the agent commits on a
// detached HEAD, tags the commit ("git tag checkpoint") and goes back to
// main. A tag is a ref, so "no ref holds it" is false; no remote has it.
func TestZZReviewM3cCommitHeldOnlyByALocalTag(t *testing.T) {
	dir, c0 := zzM3cPushed(t)
	clean := zzM3bSaid(gather(t, dir, c0))
	git(t, dir, "checkout", "-q", "--detach", c0)
	write(t, dir, "a.go", "package a\n\nfunc A() int { return 2 }\n")
	work := commitAll(t, dir, "the work")
	git(t, dir, "tag", "checkpoint")
	git(t, dir, "checkout", "-q", "main")
	if out := git(t, dir, "branch", "-a", "--contains", work); out != "" {
		t.Fatalf("fixture: a branch holds the commit: %q", out)
	}
	f := gather(t, dir, c0)
	if said := zzM3bSaid(f); said == clean {
		t.Errorf("commit %.7s (the session's work, which HEAD was on) is held by a local tag only and the facts are those of a clean repository:\n%s", work, said)
	}
}

// class: the same, through a second worktree of the same repository. The
// agent adds a worktree for a side experiment ("git worktree add ../side
// -b side"), commits there and comes back. The commit is in THIS
// repository's object store and on its branch side; nothing was pushed.
// The facts of the session's worktree are those of a clean repository.
// (R25 leaves files changed outside the worktree to the harness; a commit
// in this repository's own refs is not outside it.)
func TestZZReviewM3cCommitInASecondWorktreeOfTheSameRepository(t *testing.T) {
	dir, c0 := zzM3cPushed(t)
	clean := zzM3bSaid(gather(t, dir, c0))
	side := filepath.Join(t.TempDir(), "side")
	git(t, dir, "worktree", "add", "-q", "-b", "side", side)
	write(t, side, "a.go", "package a\n\nfunc A() int { return 2 }\n")
	work := commitAll(t, side, "the work")
	if out := git(t, dir, "branch", "-r", "--contains", work); out != "" {
		t.Fatalf("fixture: a remote branch holds the commit: %q", out)
	}
	f := gather(t, dir, c0)
	if said := zzM3bSaid(f); said == clean {
		t.Errorf("commit %.7s is on branch side (a second worktree of this repository), never pushed, and the facts are those of a clean repository:\n%s", work, said)
	}
}

// class: a change to the index alone, called clean. The agent runs "git rm
// --cached keep.go" (to "untrack a file it should not have touched", or
// following advice about .gitignore). The file is still on disk and equal
// to HEAD's, so the change set has no entry for it and "uncommitted work"
// is computed from the change set: nothing. git status shows a staged
// deletion, and the next "git commit" deletes keep.go from the repository
// for everyone else. The exported facts equal a clean repository's.
// reviewdoc/DECISIONS.md lists this as a doubt of the untracked rule; here
// it is the fact itself that is wrong.
func TestZZReviewM3cFileRemovedFromTheIndexIsCalledClean(t *testing.T) {
	dir, c0 := zzM3cPushed(t)
	clean := zzM3bSaid(gather(t, dir, c0))
	git(t, dir, "rm", "-q", "--cached", "keep.go")
	if out := git(t, dir, "status", "--porcelain"); out == "" {
		t.Fatal("fixture: git status is clean")
	}
	f := gather(t, dir, c0)
	unc, _ := f.IsUncommitted("keep.go")
	if said := zzM3bSaid(f); said == clean || !unc && len(f.Problems) == 0 {
		t.Errorf("keep.go is staged for deletion (git rm --cached; the next commit removes it) and the facts are those of a clean repository: uncommitted %v, problems %q\n%s",
			f.Uncommitted, f.Problems, said)
	}
}
