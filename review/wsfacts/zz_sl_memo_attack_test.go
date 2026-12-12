package wsfacts

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/somefunprojects/kaagaz/internal/testgit"
	"github.com/somefunprojects/kaagaz/review/changeset"
	"github.com/somefunprojects/kaagaz/review/gitobj"
	"github.com/somefunprojects/kaagaz/review/gitsource"
)

func execCommandGit(t *testing.T, dir, stdin string, args ...string) []byte {
	t.Helper()
	cmd := testgit.Command(dir, args...)
	cmd.Env = gitEnv()
	if stdin != "" {
		cmd.Stdin = strings.NewReader(stdin)
	}
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("git %v: %v", args, err)
	}
	return out
}

func mustSameGather(t *testing.T, dir, base string, memo *gitobj.Memo, what string) {
	t.Helper()
	ctx := context.Background()
	cs, err := changeset.Load(ctx, dir, base, "", changeset.Options{Git: gitsource.Git})
	if err != nil {
		t.Fatalf("%s: Load: %v", what, err)
	}
	warm := GatherWith(ctx, cs, "", memo)
	cold := Gather(ctx, cs)
	if !reflect.DeepEqual(warm, cold) {
		t.Fatalf("%s: GatherWith(memo) differs from cold Gather\nwarm: %+v\ncold: %+v", what, *warm, *cold)
	}
}

// TestZZSLTagTargetMissing attacks Memo.Peel: an annotated tag whose target
// commit or tree is later pruned/missing while the tag object stays in the
// store. Store.Has(tagID) still returns true, so Memo.Peel returns the old
// peeled target instead of ErrMissing.
func TestZZSLTagTargetMissing(t *testing.T) {
	t.Run("local_tag_to_missing_commit", func(t *testing.T) {
		dir, c0 := pushedRepo(t)
		work := sideCommit(t, dir, "w\n")
		other := sideCommit(t, dir, "other\n")
		git(t, dir, "branch", "work", work)
		git(t, dir, "tag", "-a", "-m", "t", "tg", other)
		mustSameGather(t, dir, c0, gitobj.NewMemo(), "warm")

		memo := gitobj.NewMemo()
		mustSameGather(t, dir, c0, memo, "fill memo")

		// Remove the commit object that the annotated tag points to,
		// keeping the tag object itself in the store.
		if err := os.Remove(filepath.Join(dir, ".git", "objects", other[:2], other[2:])); err != nil {
			t.Fatal(err)
		}
		mustSameGather(t, dir, c0, memo, "annotated tag target commit removed")
	})

	t.Run("remote_tag_to_missing_commit", func(t *testing.T) {
		dir, c0 := pushedRepo(t)
		work := sideCommit(t, dir, "w\n")
		other := sideCommit(t, dir, "remote-only\n")
		git(t, dir, "branch", "work", work)
		git(t, dir, "tag", "-a", "-m", "rt", "rtg", other)
		tagID := git(t, dir, "rev-parse", "refs/tags/rtg")
		git(t, dir, "update-ref", "refs/remotes/origin/rtg", tagID)
		git(t, dir, "tag", "-d", "rtg")

		memo := gitobj.NewMemo()
		mustSameGather(t, dir, c0, memo, "fill memo")

		if err := os.Remove(filepath.Join(dir, ".git", "objects", other[:2], other[2:])); err != nil {
			t.Fatal(err)
		}
		mustSameGather(t, dir, c0, memo, "remote tag target commit removed")
	})
}

// TestZZSLTagToMissingTree checks an annotated tag pointing directly to a
// tree object whose tree is removed after the memo warms.
func TestZZSLTagToMissingTree(t *testing.T) {
	dir, c0 := pushedRepo(t)
	sc := sideCommit(t, dir, "tree-target\n")
	tree := git(t, dir, "rev-parse", sc+"^{tree}")
	// Create an annotated tag pointing directly to the tree object.
	tagObj := fmt.Sprintf("object %s\ntype tree\ntag ttree\ntagger T <t@example.com> 1700000000 +0000\n\ntree tag\n", tree)
	tagPath := filepath.Join(t.TempDir(), "tag.txt")
	os.WriteFile(tagPath, []byte(tagObj), 0o644)
	tagID := git(t, dir, "hash-object", "-t", "tag", "-w", tagPath)
	git(t, dir, "update-ref", "refs/tags/ttree", tagID)
	// Remove the side commit so only the tree + tag remain; also drop reflogs.
	os.RemoveAll(filepath.Join(dir, ".git", "logs"))

	memo := gitobj.NewMemo()
	mustSameGather(t, dir, c0, memo, "fill memo with tree tag")

	if err := os.Remove(filepath.Join(dir, ".git", "objects", tree[:2], tree[2:])); err != nil {
		t.Fatal(err)
	}
	mustSameGather(t, dir, c0, memo, "tag target tree removed")
}

// TestZZSLPackTruncatedAfterHeader checks wsfacts GatherWith vs cold Gather
// when a pack file holding a local branch's commit is truncated past its
// 12-byte header while the base commit stays loose/intact.
func TestZZSLPackTruncatedAfterHeader(t *testing.T) {
	dir, c0 := pushedRepo(t)
	side := sideCommit(t, dir, "packed-side\n")
	git(t, dir, "branch", "side", side)
	// Pack only side (keeping c0 loose) via a second repo's pack-objects.
	packPrefix := filepath.Join(dir, ".git", "objects", "pack", "pack-side")
	cmd := execCommandGit(t, dir, side+"\n", "pack-objects", "--stdout")
	if err := os.WriteFile(packPrefix+".pack", cmd, 0o644); err != nil {
		t.Fatal(err)
	}
	_ = execCommandGit(t, dir, "", "index-pack", packPrefix+".pack")
	if err := os.Remove(filepath.Join(dir, ".git", "objects", side[:2], side[2:])); err != nil {
		t.Fatal(err)
	}

	memo := gitobj.NewMemo()
	mustSameGather(t, dir, c0, memo, "fill memo from pack")

	os.Chmod(packPrefix+".pack", 0o644)
	if err := os.Truncate(packPrefix+".pack", 20); err != nil {
		t.Fatal(err)
	}
	mustSameGather(t, dir, c0, memo, "pack truncated past 12-byte header")
}

// TestZZSLWorkspaceScenarios checks GatherWith vs cold Gather across:
// ref moved, annotated tag retargeted, loose->packed, gc/repack, shallow clone,
// worktree switch, two workspaces in one process, and concurrent GatherWith.
func TestZZSLWorkspaceScenarios(t *testing.T) {
	dir, c0 := pushedRepo(t)
	memo1 := gitobj.NewMemo()
	memo2 := gitobj.NewMemo()

	// Loose object -> later packed
	w1 := sideCommit(t, dir, "w1\n")
	git(t, dir, "branch", "feat", w1)
	mustSameGather(t, dir, c0, memo1, "loose feat")
	git(t, dir, "repack", "-q", "-a", "-d")
	git(t, dir, "prune-packed")
	mustSameGather(t, dir, c0, memo1, "packed feat")

	// Ref moved to new commit
	w2 := sideCommit(t, dir, "w2\n")
	git(t, dir, "branch", "-f", "feat", w2)
	mustSameGather(t, dir, c0, memo1, "ref moved")

	// Annotated tag retargeted (and nested tag)
	git(t, dir, "tag", "-a", "-m", "v1", "v1", w1)
	mustSameGather(t, dir, c0, memo1, "tag v1 on w1")
	git(t, dir, "tag", "-f", "-a", "-m", "v1b", "v1", w2)
	mustSameGather(t, dir, c0, memo1, "tag v1 retargeted to w2")

	// Worktree added and switched to another branch
	wt := filepath.Join(t.TempDir(), "wt")
	git(t, dir, "worktree", "add", "-q", "-b", "wt-b", wt, w1)
	mustSameGather(t, dir, c0, memo1, "worktree added")
	git(t, wt, "switch", "-q", "-c", "wt-c", w2)
	mustSameGather(t, dir, c0, memo1, "worktree switched")
	mustSameGather(t, wt, c0, memo2, "second workspace on worktree")

	// git gc
	git(t, dir, "gc", "-q")
	mustSameGather(t, dir, c0, memo1, "after gc")

	// Shallow clone missing older commits
	remoteDir := newRepo(t)
	write(t, remoteDir, "f.txt", "1\n")
	commitAll(t, remoteDir, "r1")
	write(t, remoteDir, "f.txt", "2\n")
	commitAll(t, remoteDir, "r2")
	write(t, remoteDir, "f.txt", "3\n")
	r3 := commitAll(t, remoteDir, "r3")
	shallowDir := filepath.Join(t.TempDir(), "shallow")
	git(t, t.TempDir(), "clone", "-q", "--depth=1", "file://"+remoteDir, shallowDir)
	shallowMemo := gitobj.NewMemo()
	mustSameGather(t, shallowDir, r3, shallowMemo, "shallow initial")
	write(t, shallowDir, "f.txt", "4\n")
	commitAll(t, shallowDir, "local-4")
	mustSameGather(t, shallowDir, r3, shallowMemo, "shallow local commit")

	// Concurrent GatherWith on one memo
	ctx := context.Background()
	cs, err := changeset.Load(ctx, dir, c0, "", changeset.Options{Git: gitsource.Git})
	if err != nil {
		t.Fatal(err)
	}
	cold := Gather(ctx, cs)
	var wg sync.WaitGroup
	for range 6 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			got := GatherWith(ctx, cs, "", memo1)
			if !reflect.DeepEqual(got, cold) {
				t.Errorf("concurrent GatherWith differed from cold")
			}
		}()
	}
	wg.Wait()
}

// TestZZSLGatherConcurrentAtMemoBound triggers the Memo.mu race when
// GatherWith runs concurrently while Memo hits MemoMax.
func TestZZSLGatherConcurrentAtMemoBound(t *testing.T) {
	dir, c0 := pushedRepo(t)
	w1 := sideCommit(t, dir, "w1\n")
	git(t, dir, "branch", "b1", w1)
	memo := gitobj.NewMemo()
	for i := range gitobj.MemoMax - 2 {
		k := fmt.Sprintf("%040x", i+1)
		memo.PutCommit(k, &gitobj.Commit{Tree: k})
		memo.PutPeel(k, gitobj.Peeled{ID: k, Type: "commit", Commit: &gitobj.Commit{Tree: k}})
	}
	ctx := context.Background()
	cs, err := changeset.Load(ctx, dir, c0, "", changeset.Options{Git: gitsource.Git})
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_ = GatherWith(ctx, cs, "", memo)
		}()
	}
	wg.Wait()
}

var _ = bytes.Equal
var _ = strings.TrimSpace
