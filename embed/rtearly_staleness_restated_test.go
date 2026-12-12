package embed

// Restated by the manager (Claude Opus 5.5, 2026-12-05) from zz_rtearly_staleness_test.go
// (removed: its third test drove embed's deleted early-build hook). The first two tests are
// unchanged; the third's promise (a disk edit without FileChanged is not served stale on the
// first full answer) is restated against the one pipeline by the round-2 reviewer.

import (
	"context"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/wire"
)

// BIG: acquireEarlyBuild checks only ChangeSet.Moved (which explicitly skips
// .git per R48) and er.dirty (FileChanged). When default-branch merge-base
// moves without touching working-tree files (e.g. main advances to feat HEAD
// after merge/fetch), kgz review text with no file open serves the cached stale
// review against the old base forever instead of recomputing (R25a).
func TestZZRtEarlyStaleAfterDefaultBranchMoves(t *testing.T) {
	root := baseRepo(t)
	m1 := baseGit(t, root, "rev-parse", "HEAD")
	baseGit(t, root, "switch", "-q", "-c", "feat")
	baseWrite(t, root, "a.go", sample+"// feat change\n")
	baseGit(t, root, "commit", "-q", "-am", "feat-1")
	f1 := baseGit(t, root, "rev-parse", "HEAD")

	_, l := serveNoFile(t, Options{Root: root})
	c, err := dial(t, l, "ws-1", answerWait)
	if err != nil {
		t.Fatal(err)
	}

	var first wire.ViewInfo
	waitFor(t, "initial early full review", func() bool {
		v, err := answersWithin(t, "initial early review", func(ctx context.Context) (wire.ViewInfo, error) {
			return c.Show(ctx, wire.ShowRequest{Kind: wire.ShowReview, AsText: true})
		})
		if err != nil {
			t.Fatal(err)
		}
		if strings.HasPrefix(v.Text, "list only, diffs still building:") {
			return false
		}
		first = v
		return true
	})
	if !strings.HasPrefix(first.Text, "base "+m1[:12]) || !strings.Contains(first.Text, "// feat change") {
		t.Fatalf("premise: expected initial review against m1 %s with feat change, got:\n%s", m1[:12], first.Text)
	}

	// Advance main to f1 without touching any working-tree file.
	baseGit(t, root, "branch", "-f", "main", f1)

	var after wire.ViewInfo
	waitFor(t, "early review after main advances", func() bool {
		v, err := answersWithin(t, "review after main advances", func(ctx context.Context) (wire.ViewInfo, error) {
			return c.Show(ctx, wire.ShowRequest{Kind: wire.ShowReview, AsText: true})
		})
		if err != nil {
			t.Fatal(err)
		}
		if strings.HasPrefix(v.Text, "list only, diffs still building:") {
			return false
		}
		after = v
		return true
	})
	if !strings.HasPrefix(after.Text, "base "+f1[:12]) || strings.Contains(after.Text, "// feat change") {
		t.Fatalf("BIG: kgz review text stayed stale on old base %s after main moved to %s:\n%s", m1[:12], f1[:12], after.Text)
	}
}

// BIG: With an explicit named ref Base ("HEAD") and no file open, committing
// working-tree edits leaves working-tree file stats unchanged, so
// ChangeSet.Moved returns "" and kgz review text serves the stale review
// against the old HEAD forever.
func TestZZRtEarlyStaleAfterCommitWithHeadBase(t *testing.T) {
	root := baseRepo(t)
	c1 := baseGit(t, root, "rev-parse", "HEAD")
	baseWrite(t, root, "a.go", sample+"// uncommitted edit\n")

	_, l := serveNoFile(t, Options{Root: root, Base: "HEAD"})
	c, err := dial(t, l, "ws-1", answerWait)
	if err != nil {
		t.Fatal(err)
	}

	var first wire.ViewInfo
	waitFor(t, "initial early review against HEAD", func() bool {
		v, err := answersWithin(t, "initial review", func(ctx context.Context) (wire.ViewInfo, error) {
			return c.Show(ctx, wire.ShowRequest{Kind: wire.ShowReview, AsText: true})
		})
		if err != nil {
			t.Fatal(err)
		}
		if strings.HasPrefix(v.Text, "list only, diffs still building:") {
			return false
		}
		first = v
		return true
	})
	if !strings.HasPrefix(first.Text, "base "+c1[:12]) || !strings.Contains(first.Text, "// uncommitted edit") {
		t.Fatalf("premise: expected initial review against c1 %s, got:\n%s", c1[:12], first.Text)
	}

	// Commit the working-tree edit; working-tree files are untouched.
	baseGit(t, root, "add", "a.go")
	baseGit(t, root, "commit", "-q", "-m", "commit edit")
	c2 := baseGit(t, root, "rev-parse", "HEAD")

	var after wire.ViewInfo
	waitFor(t, "early review after commit", func() bool {
		v, err := answersWithin(t, "review after commit", func(ctx context.Context) (wire.ViewInfo, error) {
			return c.Show(ctx, wire.ShowRequest{Kind: wire.ShowReview, AsText: true})
		})
		if err != nil {
			t.Fatal(err)
		}
		if strings.HasPrefix(v.Text, "list only, diffs still building:") {
			return false
		}
		after = v
		return true
	})
	if !strings.HasPrefix(after.Text, "base "+c2[:12]) || strings.Contains(after.Text, "// uncommitted edit") {
		t.Fatalf("BIG: kgz review text stayed stale on old HEAD %s after commit %s:\n%s", c1[:12], c2[:12], after.Text)
	}
}
