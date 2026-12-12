package changeset

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// zz4within runs f and reports whether it returned within d. When it did
// not, f keeps running in its goroutine: the inputs of these tests are sized
// so that it ends by itself within a minute or two instead of spinning until
// the test binary exits.
func zz4within(d time.Duration, f func()) (time.Duration, bool) {
	done := make(chan struct{})
	start := time.Now()
	go func() { f(); close(done) }()
	select {
	case <-done:
		return time.Since(start), true
	case <-time.After(d):
		return d, false
	}
}

// BREAKS THE CLAIM ("never hangs silently"; walk.go: "Nothing here can
// block on what the agent puts in the tree"). The ignore matcher is labels
// only, but it runs on every load, on patterns and names the agent writes,
// and wildmatch backtracks without bound: each "*" tries every split and
// nothing remembers a failed one. A pattern of k stars against a name of n
// equal letters costs about C(n, k) steps. No guard, no deadline, no
// output: dtreview status spins.
//
// The sizes here are small on purpose (the leftover goroutine must end):
// every further star multiplies the time, a file name may have 255 bytes and
// an ignore file 4 MiB.
func TestZZReview4_IgnorePatternBacktracking(t *testing.T) {
	pat := strings.Repeat("*a", zz4Stars) + "*b"
	name := strings.Repeat("a", 60)

	r := newRepoT(t)
	r.write("a.txt", "a\n")
	base := r.commit()
	r.write(".gitignore", pat+"\n")
	r.write(name, "x\n")

	var cs *ChangeSet
	var err error
	d, ok := zz4within(10*time.Second, func() {
		cs, err = Load(context.Background(), r.dir, base, "", Options{Git: testGit})
	})
	if !ok {
		t.Fatalf("Load did not return within %v: one line in .gitignore (%d bytes, %d stars) and one new file with a %d-letter name keep it busy; nothing is printed, no atom says so",
			d, len(pat), zz4Stars, len(name))
	}
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("loaded in %v, %d files", d, len(cs.Files))
}

// zz4Stars: about a minute of matching on this machine (each star multiplies
// the time by about 7); 20 would be years.
const zz4Stars = 8

// BREAKS THE CLAIM ("never hangs silently"). For every nested repository
// (any directory holding a .git entry) Load reads the tree of whatever commit
// that repository's HEAD names, to write a one-line summary (view.go,
// nestedSummary -> nestedTree -> listTree). That commit is the agent's.
// listTree bounds depth (512) and files (8 million), but not work: a tree
// whose two entries are the same subtree, repeated d levels deep, is d+1
// small objects and 2^d directory visits, with no file ever counted. Each
// object read is guarded on its own (20 s) and answers at once; nothing
// bounds their number. With d = 60 the load never ends; it prints nothing.
//
// d is small here so that the leftover goroutine ends.
func TestZZReview4_NestedTreeBombHangs(t *testing.T) {
	r := newRepoT(t)
	r.write("a.txt", "a\n")
	base := r.commit()

	sub := filepath.Join(r.dir, "vendor", "lib")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	zz4git(t, sub, "", "init", "-q", "-b", "main", ".")
	id := zz4git(t, sub, "", "mktree") // the empty tree
	for range zz4BombDepth {
		id = zz4git(t, sub, fmt.Sprintf("040000 tree %s\ta\n040000 tree %s\tb\n", id, id), "mktree")
	}
	commit := zz4git(t, sub, "", "commit-tree", "-m", "bomb", id)
	zz4git(t, sub, "", "update-ref", "HEAD", commit)
	objects := 0
	filepath.Walk(filepath.Join(sub, ".git", "objects"), func(_ string, fi os.FileInfo, err error) error {
		if err == nil && fi.Mode().IsRegular() {
			objects++
		}
		return nil
	})

	// git itself, on the outer tree, is not troubled.
	if _, ok := zz4within(10*time.Second, func() { zz4git(t, r.dir, "", "status", "--porcelain") }); !ok {
		t.Fatal("fixture: git status is slow too")
	}

	var cs *ChangeSet
	var err error
	d, ok := zz4within(10*time.Second, func() {
		cs, err = Load(context.Background(), r.dir, base, "", Options{Git: testGit})
	})
	if !ok {
		t.Fatalf("Load did not return within %v: a nested repository of %d objects whose HEAD tree is %d levels of {a, b -> the same subtree} keeps it reading trees (2^%d visits); nothing is printed, no atom says so",
			d, objects, zz4BombDepth, zz4BombDepth)
	}
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("loaded in %v, %d files", d, len(cs.Files))
}

const zz4BombDepth = 19
