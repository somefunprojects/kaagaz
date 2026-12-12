package gitlist

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/internal/loadbudget"
	"github.com/somefunprojects/kaagaz/internal/testgit"
)

func mbGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := testgit.Command(dir, append([]string{"-c", "user.name=t", "-c", "user.email=t@example.invalid",
		"-c", "commit.gpgsign=false"}, args...)...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func mbWrite(t *testing.T, dir, name, text string) {
	t.Helper()
	p := filepath.Join(dir, filepath.FromSlash(name))
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

func mbInitRepo(t *testing.T, branch string) (string, string) {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git")
	}
	dir := t.TempDir()
	mbGit(t, dir, "init", "-q", "-b", branch)
	mbWrite(t, dir, "a.go", "package a\n\nfunc F() int { return 1 }\n")
	mbGit(t, dir, "add", ".")
	mbGit(t, dir, "commit", "-q", "-m", "initial")
	return dir, mbGit(t, dir, "rev-parse", "HEAD")
}

func TestDefaultBasePriorityAndRemoteOverLocal(t *testing.T) {
	dir, c1 := mbInitRepo(t, "main")
	// Advance local main to c2, then set origin/main to c2, then make local main stale at c1.
	mbWrite(t, dir, "m.go", "package a\n\nvar M = 1\n")
	mbGit(t, dir, "add", ".")
	mbGit(t, dir, "commit", "-q", "-m", "main-2")
	c2 := mbGit(t, dir, "rev-parse", "HEAD")
	mbGit(t, dir, "update-ref", "refs/remotes/origin/main", c2)
	// Branch feat from c2, commit c3 on feat, then reset local main back to stale c1.
	mbGit(t, dir, "switch", "-q", "-c", "feat")
	mbWrite(t, dir, "f.go", "package a\n\nvar F2 = 2\n")
	mbGit(t, dir, "add", ".")
	mbGit(t, dir, "commit", "-q", "-m", "feat-1")
	mbGit(t, dir, "update-ref", "refs/heads/main", c1)

	// Without origin/HEAD: origin/main wins over stale local main.
	res, err := DefaultBase(context.Background(), dir, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if res.ID != c2 || res.Kind != BaseMergeBase || res.DefaultBranch != "main" || res.DefaultRef != "refs/remotes/origin/main" {
		t.Fatalf("got %+v, want ID=%s BaseMergeBase main (origin/main)", res, c2)
	}
	if got, want := res.Spec(), "merge base with origin/main"; got != want {
		t.Fatalf("Spec = %q, want %q", got, want)
	}

	// origin/HEAD pointing at custom branch refs/remotes/origin/develop comes first, but
	// origin/main's merge base (c2) descends from develop's (c1): the nearest wins (R25a as amended).
	mbGit(t, dir, "update-ref", "refs/remotes/origin/develop", c1)
	mbGit(t, dir, "symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/develop")
	res, err = DefaultBase(context.Background(), dir, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if res.ID != c2 || res.Kind != BaseMergeBase || res.DefaultBranch != "main" || res.Spec() != "merge base with origin/main" {
		t.Fatalf("custom origin/HEAD: got %+v", res)
	}
}

func TestDefaultBaseOriginHeadDanglingFallsThrough(t *testing.T) {
	dir, c1 := mbInitRepo(t, "main")
	mbGit(t, dir, "update-ref", "refs/remotes/origin/main", c1)
	// Point origin/HEAD at a branch that no longer exists.
	mbGit(t, dir, "symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/deleted-branch")
	mbGit(t, dir, "switch", "-q", "-c", "feat")
	mbWrite(t, dir, "f.go", "package a\n\nvar X = 1\n")
	mbGit(t, dir, "add", ".")
	mbGit(t, dir, "commit", "-q", "-m", "feat")

	res, err := DefaultBase(context.Background(), dir, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if res.ID != c1 || res.Kind != BaseMergeBase || res.DefaultBranch != "main" || res.DefaultRef != "refs/remotes/origin/main" {
		t.Fatalf("dangling origin/HEAD did not fall through to origin/main: %+v", res)
	}

	// Even if current local branch happens to have the same name as the deleted origin/HEAD target,
	// it must NOT treat the deleted branch as existing default branch.
	mbGit(t, dir, "switch", "-q", "-c", "deleted-branch")
	res, err = DefaultBase(context.Background(), dir, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if res.ID != c1 || res.Kind != BaseMergeBase || res.DefaultBranch != "main" {
		t.Fatalf("dangling origin/HEAD matching local branch name: %+v", res)
	}

	// Remove origin/main, keep only local master: falls through to local master.
	mbGit(t, dir, "update-ref", "-d", "refs/remotes/origin/main")
	mbGit(t, dir, "branch", "-m", "main", "master")
	res, err = DefaultBase(context.Background(), dir, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if res.ID != c1 || res.Kind != BaseMergeBase || res.DefaultBranch != "master" || res.DefaultRef != "refs/heads/master" {
		t.Fatalf("fallthrough to local master: %+v", res)
	}
}

func TestDefaultBaseOnDefaultBranchAndNoDefault(t *testing.T) {
	dir, c1 := mbInitRepo(t, "main")
	mbGit(t, dir, "update-ref", "refs/remotes/origin/main", c1)
	// Advance local main ahead of origin/main: still ON default branch, so base is HEAD!
	mbWrite(t, dir, "a.go", "package a\n\nfunc F() int { return 2 }\n")
	mbGit(t, dir, "commit", "-q", "-am", "local-main-commit")
	c2 := mbGit(t, dir, "rev-parse", "HEAD")

	res, err := DefaultBase(context.Background(), dir, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if res.ID != c2 || res.Kind != BaseOnDefault || res.DefaultBranch != "main" || res.Spec() != "HEAD, on main" {
		t.Fatalf("on default branch: got %+v, want ID=%s BaseOnDefault", res, c2)
	}

	// No default branch at all (only branch "trunk").
	dir2, h := mbInitRepo(t, "trunk")
	res, err = DefaultBase(context.Background(), dir2, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if res.ID != h || res.Kind != BaseNoDefault || res.Spec() != "HEAD, no default branch" {
		t.Fatalf("no default branch: got %+v", res)
	}
}

func TestDefaultBaseDetachedHead(t *testing.T) {
	dir, c1 := mbInitRepo(t, "main")
	mbGit(t, dir, "update-ref", "refs/remotes/origin/main", c1)
	mbGit(t, dir, "switch", "-q", "-c", "feat")
	mbWrite(t, dir, "f.go", "package a\n\nvar X = 1\n")
	mbGit(t, dir, "add", ".")
	mbGit(t, dir, "commit", "-q", "-m", "feat")
	mbGit(t, dir, "checkout", "-q", "--detach")

	res, err := DefaultBase(context.Background(), dir, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if res.ID != c1 || res.Kind != BaseMergeBase || res.HeadBranch != "" || res.Spec() != "merge base with origin/main" {
		t.Fatalf("detached HEAD ahead of main: got %+v, want merge base %s", res, c1)
	}

	// Detached HEAD right on c1: merge base is still c1.
	mbGit(t, dir, "checkout", "-q", "--detach", c1)
	res, err = DefaultBase(context.Background(), dir, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if res.ID != c1 || res.Kind != BaseMergeBase || res.HeadBranch != "" {
		t.Fatalf("detached HEAD at main: got %+v", res)
	}
}

func TestDefaultBaseNoCommonHistory(t *testing.T) {
	dir, _ := mbInitRepo(t, "main")
	mbGit(t, dir, "checkout", "-q", "--orphan", "unrelated")
	mbGit(t, dir, "rm", "-rfq", ".")
	mbWrite(t, dir, "u.go", "package u\n")
	mbGit(t, dir, "add", ".")
	mbGit(t, dir, "commit", "-q", "-m", "orphan root")
	orphanHead := mbGit(t, dir, "rev-parse", "HEAD")

	res, err := DefaultBase(context.Background(), dir, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if res.ID != orphanHead || res.Kind != BaseNoCommonHistory || res.DefaultBranch != "main" || res.Spec() != "HEAD, no common history with main" {
		t.Fatalf("no common history: got %+v, want HEAD=%s BaseNoCommonHistory", res, orphanHead)
	}
}

func TestDefaultBaseTwoWorktreesDifferentBases(t *testing.T) {
	dir, c1 := mbInitRepo(t, "main")
	wt1 := filepath.Join(t.TempDir(), "wt1")
	mbGit(t, dir, "worktree", "add", "-q", "-b", "feat1", wt1, c1)
	mbWrite(t, wt1, "w1.go", "package a\n\nvar W1 = 1\n")
	mbGit(t, wt1, "add", ".")
	mbGit(t, wt1, "commit", "-q", "-m", "feat1")

	// Advance main to c2 and create wt2 from c2.
	mbWrite(t, dir, "m2.go", "package a\n\nvar M2 = 2\n")
	mbGit(t, dir, "add", ".")
	mbGit(t, dir, "commit", "-q", "-m", "main-2")
	c2 := mbGit(t, dir, "rev-parse", "HEAD")
	mbGit(t, dir, "update-ref", "refs/remotes/origin/main", c2)

	wt2 := filepath.Join(t.TempDir(), "wt2")
	mbGit(t, dir, "worktree", "add", "-q", "-b", "feat2", wt2, c2)
	mbWrite(t, wt2, "w2.go", "package a\n\nvar W2 = 2\n")
	mbGit(t, wt2, "add", ".")
	mbGit(t, wt2, "commit", "-q", "-m", "feat2")

	r1, err := DefaultBase(context.Background(), wt1, Options{})
	if err != nil {
		t.Fatal(err)
	}
	r2, err := DefaultBase(context.Background(), wt2, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if r1.ID != c1 || r1.Kind != BaseMergeBase {
		t.Fatalf("wt1 base = %+v, want %s", r1, c1)
	}
	if r2.ID != c2 || r2.Kind != BaseMergeBase {
		t.Fatalf("wt2 base = %+v, want %s", r2, c2)
	}
	if r1.ID == r2.ID {
		t.Fatalf("two worktrees got same base %s", r1.ID)
	}
}

func TestDefaultBaseUnbornAndCorrupt(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git")
	}
	dir := t.TempDir()
	mbGit(t, dir, "init", "-q", "-b", "main")
	res, err := DefaultBase(context.Background(), dir, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if res.Kind != BaseUnborn || res.ID != "4b825dc642cb6eb9a060e54bf8d69288fbee4904" {
		t.Fatalf("unborn: got %+v", res)
	}

	// Corrupt HEAD must fail, never return BaseUnborn.
	dir2, _ := mbInitRepo(t, "main")
	if err := os.WriteFile(filepath.Join(dir2, ".git", "HEAD"), []byte("garbage\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got, err := DefaultBase(context.Background(), dir2, Options{}); err == nil {
		t.Fatalf("corrupt HEAD succeeded: %+v", got)
	}
}

func TestDefaultBase9000RefsCost(t *testing.T) {
	loadbudget.Watch(t)
	dir, c1 := mbInitRepo(t, "main")
	mbGit(t, dir, "update-ref", "refs/remotes/origin/main", c1)
	mbGit(t, dir, "symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/main")
	mbGit(t, dir, "switch", "-q", "-c", "feat")
	mbWrite(t, dir, "f.go", "package a\n\nvar F = 1\n")
	mbGit(t, dir, "add", ".")
	mbGit(t, dir, "commit", "-q", "-m", "feat")

	// Create 9,000 refs and pack them (simulating a large repository).
	var batch strings.Builder
	for i := range 9000 {
		fmt.Fprintf(&batch, "create refs/heads/ref-%05d %s\n", i, c1)
	}
	cmd := testgit.Command(dir, "update-ref", "--stdin")
	cmd.Stdin = strings.NewReader(batch.String())
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("update-ref --stdin: %v\n%s", err, out)
	}
	mbGit(t, dir, "pack-refs", "--all", "--prune")

	// Warm up checkVersion cache before measuring.
	if _, err := DefaultBase(context.Background(), dir, Options{}); err != nil {
		t.Fatal(err)
	}

	var mu sync.Mutex
	var calls []string
	start := time.Now()
	res, err := DefaultBase(context.Background(), dir, Options{
		started: func(what string, _ int) {
			mu.Lock()
			calls = append(calls, what)
			mu.Unlock()
		},
	})
	elapsed := time.Since(start)
	if err != nil {
		t.Fatal(err)
	}
	if res.ID != c1 || res.Kind != BaseMergeBase || res.DefaultBranch != "main" {
		t.Fatalf("got %+v, want merge base %s", res, c1)
	}
	if len(calls) > 6 { // R25a as amended: nearestBase's for-each-ref and merge-base

		t.Fatalf("too many git calls (%d): %v", len(calls), calls)
	}
	t.Logf("9,000 packed refs: DefaultBase took %v in %d git calls (%v)", elapsed, len(calls), calls)
	if elapsed > loadbudget.Budget(500*time.Millisecond) {
		t.Fatalf("DefaultBase on 9,000 refs took %v (over budget)", elapsed)
	}
}
