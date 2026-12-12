package wsfacts

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/internal/testgit"
)

func problemWith(f *Facts, s string) bool {
	for _, p := range f.Problems {
		if strings.Contains(p, s) {
			return true
		}
	}
	return false
}

// TestStashCounted: the stash's entries are counted; popping them all
// leaves no Problem.
func TestStashCounted(t *testing.T) {
	dir := newRepo(t)
	write(t, dir, "a.txt", "a\n")
	c0 := commitAll(t, dir, "c0")
	for _, s := range []string{"b\n", "c\n"} {
		write(t, dir, "a.txt", s)
		git(t, dir, "stash")
	}
	if f := gather(t, dir, c0); !problemWith(f, "2 stash entries") {
		t.Errorf("two stashes: %q", f.Problems)
	}
	git(t, dir, "stash", "clear")
	f := gather(t, dir, c0)
	noProblems(t, f)
}

// TestUnheldInWorktree: in a linked worktree the stash is read from the
// common directory and HEAD's reflog from the worktree's own; refs packed,
// a tag and another worktree's detached HEAD hold commits: those are not
// "on no ref", and, no remote having them, they are named as held by this
// clone only (ruling R36).
func TestUnheldInWorktree(t *testing.T) {
	dir := newRepo(t)
	write(t, dir, "a.txt", "a\n")
	c0 := commitAll(t, dir, "c0")
	wt := filepath.Join(t.TempDir(), "wt")
	git(t, dir, "worktree", "add", "-q", "-b", "sess", wt)
	// A commit a tag holds, one another worktree's HEAD holds: not lost.
	git(t, wt, "checkout", "-q", "--detach")
	write(t, wt, "a.txt", "tagged\n")
	tagged := commitAll(t, wt, "tagged")
	git(t, wt, "tag", "-a", "-m", "t", "v1", tagged)
	git(t, dir, "checkout", "-q", "--detach", c0)
	write(t, dir, "a.txt", "main wt\n")
	commitAll(t, dir, "held by the main worktree's HEAD")
	git(t, wt, "checkout", "-q", "sess")
	git(t, dir, "pack-refs", "--all")
	f := gather(t, wt, c0)
	if len(f.Problems) != 1 || !problemWith(f, "2 local refs (HEAD of the main worktree, refs/tags/v1) hold 2 commits") {
		t.Errorf("held by a tag and another worktree's HEAD: %q", f.Problems)
	}

	git(t, wt, "checkout", "-q", "--detach")
	write(t, wt, "a.txt", "lost\n")
	lost := commitAll(t, wt, "lost")
	git(t, wt, "checkout", "-q", "sess")
	write(t, wt, "a.txt", "stashed\n")
	git(t, wt, "stash")
	f = gather(t, wt, c0)
	if !problemWith(f, "1 stash entries") || !problemWith(f, "1 commits (newest "+lost[:12]+") are on no ref and no remote has them: only the reflog of HEAD names them") {
		t.Errorf("worktree: %q", f.Problems)
	}
	// From the main worktree it is the other worktree's reflog that names
	// the lost commit: the same class, said with whose reflog it is.
	if f := gather(t, dir, c0); !problemWith(f, "1 commits (newest "+lost[:12]+") are on no ref and no remote has them: only the reflog of HEAD of worktree wt names them") {
		t.Errorf("main worktree: %q", f.Problems)
	}
}

// TestUnheldAmend: an amended commit is left on no ref and is said; a
// commit HEAD was on before the base is not.
func TestUnheldAmend(t *testing.T) {
	dir := newRepo(t)
	write(t, dir, "a.txt", "a\n")
	c0 := commitAll(t, dir, "c0")
	git(t, dir, "commit", "-q", "--amend", "-m", "c0 again")
	c1 := git(t, dir, "rev-parse", "HEAD")
	if f := gather(t, dir, c1); !problemWith(f, "1 commits (newest "+c0[:12]+") are on no ref") {
		t.Errorf("amend: %q", f.Problems)
	}
	// A base committed after the reflog entries: none is looked at.
	write(t, dir, "a.txt", "b\n")
	git(t, dir, "add", "-A")
	cmdEnvDate(t, dir, "2026-02-01T00:00:00Z", "commit", "-q", "-m", "later")
	later := git(t, dir, "rev-parse", "HEAD")
	f := gather(t, dir, later)
	noProblems(t, f)
}

// TestUnheldBound: past MaxCommits the walk says "not known", never clean.
func TestUnheldBound(t *testing.T) {
	dir := newRepo(t)
	write(t, dir, "a.txt", "a\n")
	c0 := commitAll(t, dir, "c0")
	for range 5 {
		commitAll(t, dir, "more")
	}
	git(t, dir, "checkout", "-q", "--detach", c0)
	commitAll(t, dir, "lost")
	git(t, dir, "checkout", "-q", "main")
	old := MaxCommits
	MaxCommits = 3
	defer func() { MaxCommits = old }()
	f := gather(t, dir, c0)
	if !problemWith(f, "Whether the commits the reflog of HEAD names are on a ref or a remote is not known (more than 3 commits to walk)") || problemWith(f, "are on no ref and no remote has them") {
		t.Errorf("bound: %q", f.Problems)
	}
}

// cmdEnvDate runs git with both dates set to date.
func cmdEnvDate(t *testing.T, dir, date string, args ...string) {
	t.Helper()
	full := append([]string{"-c", "user.name=T", "-c", "user.email=t@example.com", "-c", "commit.gpgsign=false"}, args...)
	cmd := testgit.Command(dir, full...)
	cmd.Env = append(gitEnv(), "GIT_AUTHOR_DATE="+date, "GIT_COMMITTER_DATE="+date)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %s: %v\n%s", strings.Join(args, " "), err, out)
	}
}
