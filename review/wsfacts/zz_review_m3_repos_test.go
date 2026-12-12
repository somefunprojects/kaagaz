package wsfacts

// Review of M3 (commit 05b00f7), ruling R25: on an unusual repository the
// facts must be honest or say "cannot tell" (a Problem, the Known flag
// false), never a confident wrong answer such as "nothing unpushed". git is
// the fixture builder and the oracle here; the package never runs it.

import (
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/internal/testgit"
)

// zzM3GitCount is git's own count of commits in HEAD not in rev.
func zzM3GitCount(t *testing.T, dir, rev string) int {
	t.Helper()
	n, err := strconv.Atoi(git(t, dir, "rev-list", "--count", rev+"..HEAD"))
	if err != nil {
		t.Fatal(err)
	}
	return n
}

// zzM3Honest fails when the facts state an ahead count (UpstreamKnown) that
// differs from git's, or state a HEAD other than git's.
func zzM3Honest(t *testing.T, f *Facts, dir string, wantAhead int) {
	t.Helper()
	head := git(t, dir, "rev-parse", "HEAD")
	if f.Head != "" && f.Head != head {
		t.Errorf("Head = %s, git says %s", f.Head, head)
	}
	if f.UpstreamKnown && f.Ahead != wantAhead {
		t.Errorf("confident wrong answer: UpstreamKnown with Ahead %d (upstream %q, branch %q, head %q, no upstream %v); git counts %d; problems %q",
			f.Ahead, f.Upstream, f.Branch, f.Head, f.NoUpstream, wantAhead, f.Problems)
	}
	if !f.UpstreamKnown && len(f.Problems) == 0 {
		t.Errorf("ahead unknown and no Problem says so")
	}
}

// class: confident wrong answer on an unusual repository (reftable ref
// storage, git >= 2.45: `git init --ref-format=reftable`). HEAD holds
// "ref: refs/heads/.invalid" and the refs live in .git/reftable, which the
// ref reader does not read. Taking that for an unborn branch gives "no
// commits, nothing ahead" while two commits exist only here.
func TestZZReviewM3ReftableIsNotUnborn(t *testing.T) {
	if out, err := testgit.Command("", "init", "-q", "--ref-format=reftable", filepath.Join(t.TempDir(), "probe")).CombinedOutput(); err != nil {
		t.Skipf("git cannot make a reftable repository: %v %s", err, out)
	}
	dir := newRepo(t, "--ref-format=reftable")
	write(t, dir, "a.txt", "a\n")
	c0 := commitAll(t, dir, "c0")
	write(t, dir, "a.txt", "b\n")
	commitAll(t, dir, "c1")
	write(t, dir, "a.txt", "c\n")
	commitAll(t, dir, "c2")
	f := gather(t, dir, c0)
	zzM3Honest(t, f, dir, zzM3GitCount(t, dir, c0))
	if f.Branch != "" && f.Branch != "main" {
		t.Errorf("Branch = %q, git says main", f.Branch)
	}
	// Nothing is uncommitted: a fact that says every file is uncommitted
	// (HEAD's tree taken as empty) is also wrong.
	if f.UncommittedKnown && len(f.Uncommitted) > 0 {
		t.Errorf("Uncommitted = %q; git status is clean", f.Uncommitted)
	}
}

// class: confident wrong answer (custom fetch refspec). The remote's
// branches are tracked under refs/remotes/mirror/; a leftover
// refs/remotes/origin/main (from before the refspec changed) points at
// HEAD. git's @{u} follows the refspec and counts one unpushed commit; the
// facts must not say "not ahead".
func TestZZReviewM3CustomRefspecNotBelievedBlindly(t *testing.T) {
	dir := newRepo(t)
	remote := filepath.Join(t.TempDir(), "remote.git")
	git(t, dir, "init", "-q", "--bare", remote)
	write(t, dir, "a.txt", "a\n")
	c0 := commitAll(t, dir, "c0")
	git(t, dir, "remote", "add", "origin", remote)
	git(t, dir, "config", "remote.origin.fetch", "+refs/heads/*:refs/remotes/mirror/*")
	git(t, dir, "push", "-q", "-u", "origin", "main")
	write(t, dir, "a.txt", "b\n")
	commitAll(t, dir, "c1 (not pushed)")
	git(t, dir, "update-ref", "refs/remotes/origin/main", "HEAD") // leftover
	if u := git(t, dir, "rev-parse", "--symbolic-full-name", "@{u}"); u != "refs/remotes/mirror/main" {
		t.Fatalf("fixture: @{u} = %s", u)
	}
	f := gather(t, dir, c0)
	zzM3Honest(t, f, dir, zzM3GitCount(t, dir, "@{u}"))
}

// Held (passes): refs only in packed-refs, a detached HEAD, and a branch
// whose upstream ref is packed.
func TestZZReviewM3PackedRefsOnly(t *testing.T) {
	dir := newRepo(t)
	remote := filepath.Join(t.TempDir(), "remote.git")
	git(t, dir, "init", "-q", "--bare", remote)
	write(t, dir, "a.txt", "a\n")
	c0 := commitAll(t, dir, "c0")
	git(t, dir, "remote", "add", "origin", remote)
	git(t, dir, "push", "-q", "-u", "origin", "main")
	write(t, dir, "a.txt", "b\n")
	commitAll(t, dir, "c1")
	git(t, dir, "pack-refs", "--all", "--prune")
	if out := git(t, dir, "for-each-ref", "--format=%(refname)"); !strings.Contains(out, "refs/remotes/origin/main") {
		t.Fatalf("fixture: refs %s", out)
	}
	f := gather(t, dir, c0)
	if !f.UpstreamKnown || f.Branch != "main" {
		t.Errorf("packed refs: known %v branch %q problems %q", f.UpstreamKnown, f.Branch, f.Problems)
	}
	zzM3Honest(t, f, dir, zzM3GitCount(t, dir, "@{u}"))

	git(t, dir, "checkout", "-q", "--detach")
	f = gather(t, dir, c0)
	if !f.Detached || f.Branch != "" {
		t.Errorf("detached: %v branch %q", f.Detached, f.Branch)
	}
	zzM3Honest(t, f, dir, zzM3GitCount(t, dir, c0))
}

// Held (passes): a worktree whose .git is a gitfile pointing at a
// submodule-style git directory (no commondir file).
func TestZZReviewM3GitfileWorktree(t *testing.T) {
	dir := newRepo(t)
	write(t, dir, "a.txt", "a\n")
	c0 := commitAll(t, dir, "c0")
	write(t, dir, "a.txt", "b\n")
	commitAll(t, dir, "c1")
	moved := filepath.Join(t.TempDir(), "moved.git")
	git(t, dir, "init", "-q", "--separate-git-dir", moved)
	f := gather(t, dir, c0)
	zzM3Honest(t, f, dir, zzM3GitCount(t, dir, c0))
	if f.Head == "" || !f.IndexKnown {
		t.Errorf("gitfile: head %q index %v problems %q", f.Head, f.IndexKnown, f.Problems)
	}
}
