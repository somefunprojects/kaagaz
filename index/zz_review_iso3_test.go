package index_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/index"
	"github.com/somefunprojects/kaagaz/index/internal/fixture"
	"github.com/somefunprojects/kaagaz/index/workspace"
)

// TestZZReviewIso3WorktreeMidRemoval: a linked worktree of THIS repository
// nested in the tree (.claude/worktrees/a, registered in
// main/.git/worktrees/a) is being removed. Both `git worktree remove` and
// `rm -rf` delete the worktree's .git file near the start and its files
// after: measured here with git 2.54 on APFS, a 6000-file worktree had no
// .git but still had its sources for ~93% of the removal (31585 of 34080
// polls; same for rm -rf). The boundary is "a directory holding a .git
// now" and nothing else, so a Refresh of the enclosing worktree in that
// window walks into the dying worktree and takes its files into this
// worktree's manifest: Text, Definitions and References answer with the
// other worktree's paths, lines and its differently edited symbol, with no
// Changed and no note. The snapshot keeps those bytes, so it goes on
// answering from them after the removal has finished (the fence calls a
// vanished directory "gone", which is not a move).
//
// The repository's own registry (main/.git/worktrees/a/gitdir) still names
// .claude/worktrees/a/.git as a worktree the whole time: git removes the
// admin directory last, and rm -rf never removes it. The walk never reads
// it. Why it matters: agents remove worktrees all day; a query refreshed
// during a removal shows another agent's branch as this worktree's code.
func TestZZReviewIso3WorktreeMidRemoval(t *testing.T) {
	tmp := t.TempDir()
	main := filepath.Join(tmp, "main")
	fixture.MainRepo(t, main)
	wt := filepath.Join(main, ".claude", "worktrees", "a")
	fixture.LinkedWorktree(t, main, wt, "a")
	fixture.Write(t, main, map[string]string{
		"pkg/x.go": "package pkg\n\nfunc Iso3Sym() int { return 1 }\n",
	})
	fixture.Write(t, wt, map[string]string{
		"pkg/x.go": "package pkg\n\nfunc Iso3Sym() string { return \"other branch\" }\n",
	})
	fixture.Age(t, main)

	// Guard: with the worktree whole, nothing of it is answered.
	s := snap(t, main)
	r, err := index.Text(context.Background(), s, index.Query{Pattern: "Iso3Sym"})
	if err != nil {
		t.Fatal(err)
	}
	if len(r.Hits) != 1 || r.Hits[0].Path != "pkg/x.go" {
		t.Fatalf("guard: hits %+v, want only pkg/x.go", r.Hits)
	}

	// The removal's first step: the .git file is gone, the files are not,
	// the registry still names the worktree.
	if err := os.Remove(filepath.Join(wt, ".git")); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(main, ".git", "worktrees", "a", "gitdir")); err != nil {
		t.Fatalf("fixture: registry entry missing: %v", err)
	}
	s = snap(t, main)

	check := func(when, name string, r *index.Result, err error) {
		t.Helper()
		if err != nil {
			t.Fatalf("%s %s: %v", when, name, err)
		}
		total := 0
		for _, n := range r.Counts {
			total += n
		}
		for _, h := range r.Hits {
			if strings.HasPrefix(h.Path, ".claude/worktrees/a/") {
				t.Errorf("%s %s: hit %s:%d %q from a registered worktree of this repository; changed=%v counts=%d notes=%q",
					when, name, h.Path, h.Line, h.Text, r.Changed, total, r.Notes)
			}
		}
	}
	all := func(when string) {
		t.Helper()
		r, err := index.Text(context.Background(), s, index.Query{Pattern: "Iso3Sym"})
		check(when, "Text", r, err)
		r, err = index.Definitions(context.Background(), s, "Iso3Sym")
		check(when, "Definitions", r, err)
	}
	all("mid-removal")

	// The removal finishes. The same snapshot still answers from the
	// removed worktree's bytes.
	if err := os.RemoveAll(wt); err != nil {
		t.Fatal(err)
	}
	all("after removal, same snapshot")
}

// TestZZReviewIso3RootLostGit: the workspace is a linked worktree nested in
// the main checkout. Its own .git file goes (the first step of its removal,
// see above, or a careless rm). The directory is no longer a worktree
// root: its files are now part of the enclosing worktree. The enclosing
// workspace notices (Fence.Moved, "no longer holds a .git"); this one does
// not: openRoot compares device and inode only, so the old snapshot
// answers as before and Refresh goes on reading and returning snapshots
// under an ID (Root, GitDir, Common) that names no worktree. Small: the
// bytes are from under the same directory, but "a workspace is exactly one
// worktree root" no longer holds and nothing says so, and for the window
// both this workspace and the enclosing one claim the same files.
func TestZZReviewIso3RootLostGit(t *testing.T) {
	tmp := t.TempDir()
	main := filepath.Join(tmp, "main")
	fixture.MainRepo(t, main)
	wt := filepath.Join(main, ".claude", "worktrees", "a")
	fixture.LinkedWorktree(t, main, wt, "a")
	fixture.Write(t, wt, map[string]string{"pkg/x.go": "package pkg\n\nfunc Iso3Root() {}\n"})
	fixture.Age(t, main)

	w, err := workspace.Open(context.Background(), wt)
	if err != nil {
		t.Fatal(err)
	}
	s, err := w.Refresh(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(wt, ".git")); err != nil {
		t.Fatal(err)
	}

	r, err := index.Text(context.Background(), s, index.Query{Pattern: "Iso3Root"})
	if err != nil {
		t.Fatal(err)
	}
	if !r.Changed || len(r.Hits) != 0 {
		t.Errorf("old snapshot after the root lost its .git: changed=%v hits=%d, want Changed and no hits", r.Changed, len(r.Hits))
	}
	if err := s.Verify(); !errors.Is(err, workspace.ErrWorkspaceChanged) {
		t.Errorf("Verify after the root lost its .git: %v, want ErrWorkspaceChanged", err)
	}
	if s2, err := w.Refresh(context.Background()); !errors.Is(err, workspace.ErrWorkspaceChanged) {
		n := 0
		if s2 != nil {
			n = len(s2.Files)
		}
		t.Errorf("Refresh after the root lost its .git: err=%v, %d files, want ErrWorkspaceChanged", err, n)
	}
}
