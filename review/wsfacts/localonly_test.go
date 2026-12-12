package wsfacts

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// pushedRepo is a repository whose branch main is pushed to a bare remote
// and tracks it.
func pushedRepo(t *testing.T) (dir, c0 string) {
	t.Helper()
	dir = newRepo(t)
	remote := filepath.Join(t.TempDir(), "remote.git")
	git(t, dir, "init", "-q", "--bare", remote)
	write(t, dir, "a.txt", "a\n")
	write(t, dir, "keep.txt", "k\n")
	write(t, dir, "d/in.txt", "i\n")
	c0 = commitAll(t, dir, "c0")
	git(t, dir, "remote", "add", "origin", remote)
	git(t, dir, "push", "-q", "-u", "origin", "main")
	return dir, c0
}

// sideCommit commits on a detached HEAD and comes back to main.
func sideCommit(t *testing.T, dir, content string) string {
	t.Helper()
	git(t, dir, "checkout", "-q", "--detach")
	write(t, dir, "a.txt", content)
	id := commitAll(t, dir, "side "+content)
	git(t, dir, "checkout", "-q", "main")
	return id
}

// TestLocalOnlyRefs: every kind of local ref holding a commit no remote
// has is named; once a remote-tracking ref has the commit, none is.
func TestLocalOnlyRefs(t *testing.T) {
	dir, c0 := pushedRepo(t)
	work := sideCommit(t, dir, "w\n")
	more := sideCommit(t, dir, "x\n")
	// The reflog rule is not what is tested here.
	os.Remove(filepath.Join(dir, ".git", "logs", "HEAD"))
	for _, c := range []struct{ ref, id, name string }{
		{"refs/heads/wip", work, "refs/heads/wip"},
		{"refs/tags/light", work, "refs/tags/light"},
		{"refs/notes/commits", work, "refs/notes/commits"},
		{"refs/worktree/mine", work, "refs/worktree/mine"},
		{"refs/bisect/bad", work, "refs/bisect/bad"},
		{"refs/odd/place", work, "refs/odd/place"},
	} {
		git(t, dir, "update-ref", c.ref, c.id)
		f := gather(t, dir, c0)
		if len(f.Problems) != 1 || !problemWith(f, "1 local refs ("+c.name+") hold 1 commits that neither HEAD nor any remote-tracking ref has") {
			t.Errorf("%s: %q", c.ref, f.Problems)
		}
		git(t, dir, "pack-refs", "--all")
		if f := gather(t, dir, c0); len(f.Problems) != 1 || !problemWith(f, "("+c.name+") hold 1 commits") {
			t.Errorf("%s packed: %q", c.ref, f.Problems)
		}
		git(t, dir, "update-ref", "-d", c.ref)
		noProblems(t, gather(t, dir, c0))
	}
	// An annotated tag is peeled; every ref is counted and named, and a
	// commit two refs name is counted once.
	git(t, dir, "tag", "-a", "-m", "t", "v1", work)
	git(t, dir, "branch", "wip2", more)
	git(t, dir, "branch", "same", more)
	f := gather(t, dir, c0)
	if len(f.Problems) != 1 || !problemWith(f, "3 local refs (refs/heads/same, refs/heads/wip2, refs/tags/v1) hold 2 commits") {
		t.Errorf("tag and branches: %q", f.Problems)
	}
	// A remote-tracking ref that has them: nothing to say. So for the
	// refs of a maintenance prefetch.
	git(t, dir, "update-ref", "refs/remotes/origin/wip", work)
	git(t, dir, "update-ref", "refs/prefetch/remotes/origin/x", more)
	noProblems(t, gather(t, dir, c0))
	// A loose ref wins over the packed one of the same name.
	git(t, dir, "pack-refs", "--all")
	git(t, dir, "update-ref", "refs/remotes/origin/wip", c0)
	if f := gather(t, dir, c0); !problemWith(f, "1 local refs (refs/tags/v1) hold 1 commits") {
		t.Errorf("loose over packed: %q", f.Problems)
	}
	// A local ref to a tree holds no commit.
	git(t, dir, "update-ref", "refs/remotes/origin/wip", work)
	git(t, dir, "update-ref", "refs/tags/tree", git(t, dir, "rev-parse", work+"^{tree}"))
	noProblems(t, gather(t, dir, c0))
}

// TestLocalOnlyNoRemote: without any remote-tracking ref, HEAD's commits
// are the NoUpstream fact and every other local ref HEAD does not reach is
// named; one HEAD reaches is not.
func TestLocalOnlyNoRemote(t *testing.T) {
	dir := newRepo(t)
	write(t, dir, "a.txt", "a\n")
	c0 := commitAll(t, dir, "c0")
	git(t, dir, "branch", "behind")
	write(t, dir, "a.txt", "b\n")
	commitAll(t, dir, "c1")
	f := gather(t, dir, c0)
	noProblems(t, f)
	if !f.NoUpstream || f.Ahead != 1 {
		t.Errorf("none %v ahead %d", f.NoUpstream, f.Ahead)
	}
	sideCommit(t, dir, "w\n")
	git(t, dir, "branch", "wip", "HEAD@{1}")
	if f := gather(t, dir, c0); len(f.Problems) != 1 || !problemWith(f, "1 local refs (refs/heads/wip) hold 1 commits") {
		t.Errorf("no remote: %q", f.Problems)
	}
}

// TestLocalOnlyNotKnown: a bound reached or something unreadable is "not
// known", never silence.
func TestLocalOnlyNotKnown(t *testing.T) {
	dir, c0 := pushedRepo(t)
	for range 6 {
		write(t, dir, "a.txt", "more\n")
		commitAll(t, dir, "more")
	}
	git(t, dir, "push", "-q")
	git(t, dir, "branch", "wip", sideCommit(t, dir, "w\n"))
	t.Run("commits", func(t *testing.T) {
		old := MaxCommits
		MaxCommits = 2
		defer func() { MaxCommits = old }()
		f := gather(t, dir, c0)
		if !problemWith(f, "Whether 1 local refs (refs/heads/wip) hold commits that neither HEAD nor any remote-tracking ref has is not known") || problemWith(f, "only this clone keeps them") {
			t.Errorf("commit bound: %q", f.Problems)
		}
	})
	t.Run("refs", func(t *testing.T) {
		old := MaxRefs
		MaxRefs = 2
		defer func() { MaxRefs = old }()
		if f := gather(t, dir, c0); !problemWith(f, "more than 2 refs") || !problemWith(f, "is not known") {
			t.Errorf("ref bound: %q", f.Problems)
		}
		git(t, dir, "pack-refs", "--all")
		if f := gather(t, dir, c0); !problemWith(f, "more than 2 refs") {
			t.Errorf("ref bound, packed: %q", f.Problems)
		}
	})
	t.Run("missing object", func(t *testing.T) {
		gone := strings.Repeat("12", 20)
		if err := os.WriteFile(filepath.Join(dir, ".git", "refs", "heads", "gone"), []byte(gone+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		defer os.Remove(filepath.Join(dir, ".git", "refs", "heads", "gone"))
		f := gather(t, dir, c0)
		if !problemWith(f, "1 local refs name objects that could not be read (refs/heads/gone)") || !problemWith(f, "(refs/heads/wip) hold 1 commits") {
			t.Errorf("missing object: %q", f.Problems)
		}
	})
	t.Run("unreadable ref", func(t *testing.T) {
		p := filepath.Join(dir, ".git", "refs", "heads", "big")
		if err := os.WriteFile(p, []byte(strings.Repeat("a", 5000)), 0o644); err != nil {
			t.Fatal(err)
		}
		defer os.Remove(p)
		f := gather(t, dir, c0)
		if !problemWith(f, "The refs could not be read in full") || problemWith(f, "only this clone keeps them") {
			t.Errorf("unreadable ref: %q", f.Problems)
		}
	})
}

// TestLocalOnlyOtherWorktree: another worktree's detached HEAD, its own
// refs and its staged work are named from the session's worktree, and the
// main worktree's from a linked one.
func TestLocalOnlyOtherWorktree(t *testing.T) {
	dir, c0 := pushedRepo(t)
	side := filepath.Join(t.TempDir(), "side")
	git(t, dir, "worktree", "add", "-q", "--detach", side)
	noProblems(t, gather(t, dir, c0))
	noProblems(t, gather(t, side, c0))
	write(t, side, "a.txt", "side\n")
	work := commitAll(t, side, "side work")
	if f := gather(t, dir, c0); len(f.Problems) != 1 || !problemWith(f, "1 local refs (HEAD of worktree side) hold 1 commits") {
		t.Errorf("detached HEAD of another worktree: %q", f.Problems)
	}
	git(t, side, "update-ref", "refs/worktree/keep", work)
	git(t, side, "checkout", "-q", c0)
	os.Remove(filepath.Join(dir, ".git", "worktrees", "side", "logs", "HEAD"))
	if f := gather(t, dir, c0); len(f.Problems) != 1 || !problemWith(f, "1 local refs (refs/worktree/keep of worktree side) hold 1 commits") {
		t.Errorf("a ref of another worktree: %q", f.Problems)
	}
	git(t, side, "update-ref", "-d", "refs/worktree/keep")

	// Staged and not committed in the other worktree.
	write(t, side, "new.txt", "n\n")
	git(t, side, "add", "new.txt")
	git(t, side, "rm", "-q", "--cached", "keep.txt")
	if f := gather(t, dir, c0); len(f.Problems) != 1 || !problemWith(f, "2 paths are staged and not committed in worktree side (first: keep.txt, removed from the index)") {
		t.Errorf("staged in another worktree: %q", f.Problems)
	}
	// From the linked worktree, the main one's.
	git(t, side, "reset", "-q", "--hard")
	os.Remove(filepath.Join(side, "new.txt"))
	write(t, dir, "a.txt", "staged in main\n")
	git(t, dir, "add", "a.txt")
	if f := gather(t, side, c0); len(f.Problems) != 1 || !problemWith(f, "1 paths are staged and not committed in the main worktree (first: a.txt, staged with other content)") {
		t.Errorf("staged in the main worktree: %q", f.Problems)
	}
	// An index that is not read is said, not passed over.
	git(t, dir, "update-index", "--split-index")
	if f := gather(t, side, c0); !problemWith(f, "split index") || !problemWith(f, "in the main worktree: whether work is staged there is not known") {
		t.Errorf("split index in the main worktree: %q", f.Problems)
	}
	git(t, dir, "update-index", "--no-split-index")
	old := MaxTreeEntries
	MaxTreeEntries = 1
	defer func() { MaxTreeEntries = old }()
	if f := gather(t, side, c0); !problemWith(f, "The index and HEAD of the main worktree could not be compared in full") {
		t.Errorf("bound: %q", f.Problems)
	}
	MaxTreeEntries = old
	oldW := MaxWorktrees
	MaxWorktrees = 0
	defer func() { MaxWorktrees = oldW }()
	if f := gather(t, side, c0); !problemWith(f, "more than 0 worktrees") {
		t.Errorf("worktree bound: %q", f.Problems)
	}
}

// TestStagedOnly: what the index alone holds is uncommitted and said: a
// path removed from it, one staged and reverted on disk, one added to it
// and deleted on disk, a mode staged. What the working files show too
// (git add of an edit) is uncommitted without a Problem.
func TestStagedOnly(t *testing.T) {
	dir, c0 := pushedRepo(t)
	write(t, dir, "a.txt", "edit\n")
	git(t, dir, "add", "a.txt")
	f := gather(t, dir, c0)
	noProblems(t, f)
	wantUncommitted(t, f, "a.txt")

	write(t, dir, "a.txt", "a\n") // reverted on disk: only the index has the edit
	f = gather(t, dir, c0)
	wantUncommitted(t, f, "a.txt")
	if len(f.Problems) != 1 || !problemWith(f, "1 paths are staged in the index differently from HEAD where the working files show no uncommitted change (first: a.txt, staged with other content)") {
		t.Errorf("staged and reverted: %q", f.Problems)
	}
	git(t, dir, "reset", "-q")

	git(t, dir, "rm", "-q", "--cached", "d/in.txt")
	f = gather(t, dir, c0)
	wantUncommitted(t, f, "d/in.txt")
	if !problemWith(f, "(first: d/in.txt, removed from the index)") {
		t.Errorf("removed from the index: %q", f.Problems)
	}
	if tr, known := f.Tracked("d/in.txt"); tr || !known {
		t.Errorf("Tracked = %v, %v", tr, known)
	}
	git(t, dir, "reset", "-q")

	write(t, dir, "ghost.txt", "g\n")
	git(t, dir, "add", "ghost.txt")
	os.Remove(filepath.Join(dir, "ghost.txt"))
	git(t, dir, "update-index", "--chmod=+x", "keep.txt")
	f = gather(t, dir, c0)
	wantUncommitted(t, f, "ghost.txt", "keep.txt")
	if !problemWith(f, "2 paths are staged") || !problemWith(f, "(first: ghost.txt, added to the index)") {
		t.Errorf("added to the index: %q", f.Problems)
	}

	// Past the bound it is not known, and said.
	old := MaxTreeEntries
	MaxTreeEntries = 1
	defer func() { MaxTreeEntries = old }()
	if f := gather(t, dir, c0); !problemWith(f, "The index and HEAD's tree could not be compared in full") {
		t.Errorf("bound: %q", f.Problems)
	}
}

// TestUpstreamIsLocal: an upstream counts as pushed only when it is a
// remote-tracking ref, whatever the remote is called.
func TestUpstreamIsLocal(t *testing.T) {
	dir, c0 := pushedRepo(t)
	write(t, dir, "a.txt", "b\n")
	commitAll(t, dir, "c1")
	// Remote "." naming a remote-tracking ref (git writes this when it
	// cannot tell which remote the ref belongs to): counted against it.
	git(t, dir, "config", "branch.main.remote", ".")
	git(t, dir, "config", "branch.main.merge", "refs/remotes/origin/main")
	f := gather(t, dir, c0)
	noProblems(t, f)
	if f.NoUpstream || !f.UpstreamKnown || f.Ahead != 1 || f.Upstream != "origin/main" || f.UpstreamID != c0 {
		t.Errorf("remote-tracking through \".\": none %v known %v ahead %d upstream %q", f.NoUpstream, f.UpstreamKnown, f.Ahead, f.Upstream)
	}
	// A refspec that maps the remote's branches onto local branches.
	git(t, dir, "config", "branch.main.remote", "origin")
	git(t, dir, "config", "branch.main.merge", "refs/heads/main")
	git(t, dir, "config", "remote.origin.fetch", "+refs/heads/*:refs/heads/*")
	f = gather(t, dir, c0)
	if !f.NoUpstream || f.UpstreamID != "" || !problemWith(f, "is the local branch refs/heads/main, not a remote-tracking ref") {
		t.Errorf("mirror refspec: none %v id %q problems %q", f.NoUpstream, f.UpstreamID, f.Problems)
	}
}
