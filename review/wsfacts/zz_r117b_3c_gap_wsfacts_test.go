package wsfacts

// R117 B 3c gap evidence: the walk-path tests TestStagedOnly,
// TestR36OverABoundIsNotKnown/staged and TestBaseBeforeHead, run through
// the production load (git's list: Options.Git = gitsource.Git, BaseBlobs
// gitguard.Blobs, as ui/review.go loadReviewSpec does) and Gather. Each
// asserts the walk's promise.

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/somefunprojects/kaagaz/review/changeset"
	"github.com/somefunprojects/kaagaz/review/gitguard"
	"github.com/somefunprojects/kaagaz/review/gitsource"
)

// gatherProd loads as the review does in production and gathers.
func wsfactsGapGather(t *testing.T, dir, base string) (*changeset.ChangeSet, *Facts) {
	t.Helper()
	cs, err := changeset.Load(context.Background(), dir, base, "", changeset.Options{BaseBlobs: gitguard.Blobs, Git: gitsource.Git})
	if err != nil {
		t.Fatalf("changeset.Load: %v", err)
	}
	return cs, Gather(context.Background(), cs)
}

func wsfactsGapRows(cs *changeset.ChangeSet) []string {
	var out []string
	for _, fc := range cs.Files {
		out = append(out, fc.Status.String()+" "+fc.Path())
	}
	return out
}

// noLongerTracked reports whether cs lists p as a row labelled "no longer
// tracked" (fromgit.go finishListed).
func wsfactsGapNoLonger(cs *changeset.ChangeSet, p string) bool {
	for _, fc := range cs.Files {
		if fc.Path() == p && slices.Contains(fc.Labels, "no longer tracked") {
			return true
		}
	}
	return false
}

// git rm --cached d/in.txt: the file is still on disk, equal to HEAD and
// the base; only the index lost it. The walk said "(first: d/in.txt,
// removed from the index)" in Problems. Through git's list the person is
// told by a row instead ("worktree-only d/in.txt", labelled "no longer
// tracked": a commit would delete it), and d/in.txt is uncommitted: the
// promise holds in substance, so this test passes (the old test's
// sentence is a wording of the walk, not a gap).
func TestZZR117b3cGapWsfactsRemovedFromIndex(t *testing.T) {
	dir, c0 := pushedRepo(t)
	git(t, dir, "rm", "-q", "--cached", "d/in.txt")
	cs, f := wsfactsGapGather(t, dir, c0)
	t.Logf("rows %q; uncommitted %q; problems %q", wsfactsGapRows(cs), f.Uncommitted, f.Problems)
	wantUncommitted(t, f, "d/in.txt")
	if !problemWith(f, "(first: d/in.txt, removed from the index)") && !wsfactsGapNoLonger(cs, "d/in.txt") {
		t.Errorf("removed from the index said nowhere: rows %q problems %q", wsfactsGapRows(cs), f.Problems)
	}
	if tr, known := f.Tracked("d/in.txt"); tr || !known {
		t.Errorf("Tracked(d/in.txt) = %v, %v; want false, true", tr, known)
	}
}

// The R36 "staged" fixture: a.txt staged with other content and the disk
// equal to HEAD; d/in.txt removed from the index. The walk said "2 paths
// are staged ..."; through git's list it says 1 (a.txt) and d/in.txt is
// a "no longer tracked" row. Both are told: this test passes.
func TestZZR117b3cGapWsfactsStagedTwoPaths(t *testing.T) {
	dir, c0 := pushedRepo(t)
	write(t, dir, "a.txt", "more\n")
	commitAll(t, dir, "more")
	write(t, dir, "a.txt", "staged\n")
	git(t, dir, "add", "a.txt")
	write(t, dir, "a.txt", "more\n")
	git(t, dir, "rm", "-q", "--cached", "d/in.txt")
	cs, f := wsfactsGapGather(t, dir, c0)
	t.Logf("rows %q; uncommitted %q; problems %q", wsfactsGapRows(cs), f.Uncommitted, f.Problems)
	wantUncommitted(t, f, "a.txt", "d/in.txt")
	two := problemWith(f, "2 paths are staged in the index differently from HEAD")
	one := problemWith(f, "1 paths are staged in the index differently from HEAD where the working files show no uncommitted change (first: a.txt, staged with other content)")
	if !two && !(one && wsfactsGapNoLonger(cs, "d/in.txt")) {
		t.Errorf("staged-only paths not all told: rows %q problems %q", wsfactsGapRows(cs), f.Problems)
	}
}

// TestBaseBeforeHead's fixture: dir/y.txt deleted in the agent's commit
// and restored on disk only (equal to the base). It is uncommitted work:
// HEAD lacks it, the disk has it (untracked). Through git's list it is a
// "no longer tracked" row, whose working side wsfacts reads as absent
// (KindSpecial), and it is left out of UNCOMMITTED: fails today.
func TestZZR117b3cGapWsfactsRestoredInWorkingTreeOnly(t *testing.T) {
	dir := newRepo(t)
	write(t, dir, "a.txt", "a0\n")
	write(t, dir, "b.txt", "b0\n")
	write(t, dir, "dir/x.txt", "x0\n")
	write(t, dir, "dir/y.txt", "y0\n")
	base := commitAll(t, dir, "base")
	write(t, dir, "a.txt", "a1\n")
	write(t, dir, "c.txt", "c1\n")
	write(t, dir, "dir/x.txt", "x1\n")
	os.Remove(filepath.Join(dir, "dir/y.txt"))
	commitAll(t, dir, "agent work")
	write(t, dir, "b.txt", "b1\n")
	write(t, dir, "a.txt", "a0\n")
	write(t, dir, "dir/y.txt", "y0\n")
	cs, f := wsfactsGapGather(t, dir, base)
	t.Logf("rows %q; uncommitted %q; problems %q", wsfactsGapRows(cs), f.Uncommitted, f.Problems)
	if fc := wsfactsGapFile(cs, "dir/y.txt"); fc != nil {
		t.Logf("dir/y.txt row: %v labels %q changes %+v", fc.Status, fc.Labels, fc.Changes)
	}
	noProblems(t, f)
	wantUncommitted(t, f, "a.txt", "b.txt", "dir/y.txt")
}

func wsfactsGapFile(cs *changeset.ChangeSet, p string) *changeset.FileChange {
	for _, fc := range cs.Files {
		if fc.Path() == p {
			return fc
		}
	}
	return nil
}
