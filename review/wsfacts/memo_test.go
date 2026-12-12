package wsfacts

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/review/changeset"
	"github.com/somefunprojects/kaagaz/review/gitobj"
	"github.com/somefunprojects/kaagaz/review/gitsource"
)

// Facts gathered with the workspace's memo (commits, peeled refs and trees
// by object id, kept across loads) equal facts gathered cold, after every
// kind of change to the refs, the index, HEAD and the object store.
func TestGatherWithMemoEqualsCold(t *testing.T) {
	dir, c0 := pushedRepo(t)
	memo := gitobj.NewMemo()
	ctx := context.Background()
	same := func(what string) {
		t.Helper()
		cs, err := changeset.Load(ctx, dir, c0, "", changeset.Options{Git: gitsource.Git})
		if err != nil {
			t.Fatalf("%s: %v", what, err)
		}
		warm := GatherWith(ctx, cs, "", memo)
		cold := Gather(ctx, cs)
		if !reflect.DeepEqual(warm, cold) {
			t.Fatalf("%s: facts with the memo differ from cold ones\nwarm: %+v\ncold: %+v", what, *warm, *cold)
		}
	}
	same("pushed, memo empty")
	same("pushed, memo full")

	work := sideCommit(t, dir, "w\n")
	git(t, dir, "branch", "work", work)
	same("a local branch no remote has")
	git(t, dir, "tag", "-a", "-m", "t", "tg", work)
	same("an annotated tag on it")
	git(t, dir, "tag", "-f", "-a", "-m", "t2", "tg", c0)
	same("the tag moved to a pushed commit")
	git(t, dir, "branch", "-D", "work")
	same("the branch deleted")

	write(t, dir, "a.txt", "staged\n")
	git(t, dir, "add", "a.txt")
	same("a change staged")
	git(t, dir, "update-index", "--refresh")
	same("index refreshed")
	c1 := commitAll(t, dir, "c1")
	same("committed, HEAD moved")
	git(t, dir, "checkout", "-q", "-b", "other", c0)
	same("switched to another branch at the base")
	git(t, dir, "checkout", "-q", "main")
	git(t, dir, "reset", "-q", "--hard", c0)
	same("reset back: c1 only in the reflog")

	// a branch whose commit is lost from the store (a damaged clone): the
	// memo knows the commit, a cold gather cannot read it
	lost := sideCommit(t, dir, "lost\n")
	git(t, dir, "branch", "lost", lost)
	same("a branch on a loose commit")
	if err := os.Remove(filepath.Join(dir, ".git", "objects", lost[:2], lost[2:])); err != nil {
		t.Fatal(err)
	}
	same("the branch's commit removed from the store")
	git(t, dir, "update-ref", "-d", "refs/heads/lost")
	same("the branch deleted")

	// the commit pruned from the store: what the memo remembers of it must
	// not stand in for an object that is gone
	git(t, dir, "reflog", "expire", "--expire=now", "--all")
	git(t, dir, "gc", "-q", "--prune=now")
	same("unreachable commits pruned, all repacked")
	obj := filepath.Join(dir, ".git", "objects", c1[:2], c1[2:])
	if _, err := os.Stat(obj); err == nil {
		t.Fatalf("fixture: %s still loose after the prune", c1)
	}
}

// Facts gathered after a save (the left work taken from the last load's
// facts) equal facts gathered in full, when only working files changed:
// with work only this clone holds in refs, a reflog and another
// worktree's index, so the replay is exercised.
func TestGatherAfterSaveEqualsFull(t *testing.T) {
	dir, c0 := pushedRepo(t)
	work := sideCommit(t, dir, "w\n")
	git(t, dir, "branch", "work", work)
	wt := filepath.Join(t.TempDir(), "wt")
	git(t, dir, "worktree", "add", "-q", "--detach", wt)
	write(t, wt, "keep.txt", "staged there\n")
	git(t, wt, "add", "keep.txt")
	memo := gitobj.NewMemo()
	ctx := context.Background()
	load := func() *changeset.ChangeSet {
		t.Helper()
		cs, err := changeset.Load(ctx, dir, c0, "", changeset.Options{Git: gitsource.Git})
		if err != nil {
			t.Fatal(err)
		}
		return cs
	}
	prev := GatherWith(ctx, load(), "", memo)
	if len(prev.OnlyHere) == 0 {
		t.Fatalf("fixture: no work only here: %+v", prev.Problems)
	}
	for _, step := range []struct{ what, file, content string }{
		{"a tracked file saved with a change", "a.txt", "saved\n"},
		{"another file saved", "d/in.txt", "in, saved\n"},
		{"the first saved back", "a.txt", "a\n"},
	} {
		write(t, dir, step.file, step.content)
		cs := load()
		got := GatherAfterSave(ctx, cs, "", memo, prev)
		want := Gather(ctx, cs)
		if got == nil || !reflect.DeepEqual(got, want) {
			t.Fatalf("%s: after the save %+v\nfull %+v", step.what, got, want)
		}
		prev = got
	}
	if GatherAfterSave(ctx, load(), "", memo, nil) != nil {
		t.Fatal("no last facts: GatherAfterSave must ask for a full gather")
	}
}

// The left work is replayed only while what it read is the same: a ref
// moved, another worktree's index changed, or an index with no checksum
// (index.skipHash) give nil, and the save loads in full.
func TestGatherAfterSaveRefusesMovedLeftWork(t *testing.T) {
	dir, c0 := pushedRepo(t)
	wt := filepath.Join(t.TempDir(), "wt")
	git(t, dir, "worktree", "add", "-q", "--detach", wt)
	write(t, wt, "keep.txt", "staged there\n")
	git(t, wt, "add", "keep.txt")
	memo := gitobj.NewMemo()
	ctx := context.Background()
	cs, err := changeset.Load(ctx, dir, c0, "", changeset.Options{Git: gitsource.Git})
	if err != nil {
		t.Fatal(err)
	}
	prev := GatherWith(ctx, cs, "", memo)
	if GatherAfterSave(ctx, cs, "", memo, prev) == nil {
		t.Fatal("nothing moved: refused")
	}
	write(t, wt, "more.txt", "staged too\n")
	git(t, wt, "add", "more.txt")
	if f := GatherAfterSave(ctx, cs, "", memo, prev); f != nil {
		t.Fatalf("another worktree's index changed: replayed %q", f.OnlyHere)
	}
	ip := filepath.Join(strings.TrimSpace(git(t, wt, "rev-parse", "--absolute-git-dir")), "index")
	data, err := os.ReadFile(ip)
	if err != nil {
		t.Fatal(err)
	}
	clear(data[len(data)-20:])
	os.WriteFile(ip, data, 0o644)
	prev = GatherWith(ctx, cs, "", memo)
	if f := GatherAfterSave(ctx, cs, "", memo, prev); f != nil {
		t.Fatal("an index with no checksum: replayed")
	}
}
