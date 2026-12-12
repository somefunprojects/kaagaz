package workspace

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/review/gitobj"
)

// Attack 1 & 2 (Promise 4): listings starve behind later stats once pw.open
// reaches walkOpenDirs. On a tree where a deep chain a/a/.../a has later
// sibling directories z* with files at upper levels and every stat hangs
// (dead mount, no artificial readdir delays), the serial walk reaches the
// leaf and gives up in 1*IOTimeout. In the parallel walk, 7 workers fill
// walkOpenDirs with z* directories while 1 worker descends a/a/...; pick()
// then refuses to pick the earlier a/ listing while pw.stats is non-empty,
// forcing all 8 workers to hang for a full IOTimeout on later z* stats
// before freeing descriptors — repeating every few levels.
func TestZZPwalk3ListingsStarvedBehindLaterHungStats(t *testing.T) {
	dir := gitRepo(t)
	put(t, filepath.Join(dir, ".git", "info", "exclude"), "*.ign\n")
	cur := dir
	const depth = 36
	const siblings = 40
	for level := 0; level < depth; level++ {
		for j := 0; j < siblings; j++ {
			put(t, filepath.Join(cur, fmt.Sprintf("z%02d", j), "f.txt"), "z\n")
		}
		cur = filepath.Join(cur, "a")
		for k := 0; k < 20; k++ {
			put(t, filepath.Join(cur, fmt.Sprintf("pad%02d.ign", k)), "")
		}
	}
	put(t, filepath.Join(cur, "leaf.txt"), "leaf\n")

	withWalk(t, 8, 64)
	w := openWS(t, dir)
	refreshed(t, w)

	old := gitobj.IOTimeout
	gitobj.IOTimeout = 60 * time.Millisecond
	t.Cleanup(func() { gitobj.IOTimeout = old })
	limit := gitobj.IOTimeout

	release := make(chan struct{})
	var once sync.Once
	t.Cleanup(func() { once.Do(func() { close(release) }) })

	var hangs atomic.Int32
	hooks(t, func(op, rel string) {
		if op == "stat" {
			hangs.Add(1)
			<-release
		}
	}, nil)

	took := map[int]time.Duration{}
	for _, n := range []int{1, 8} {
		walkWorkers = n
		hangs.Store(0)
		start := time.Now()
		_, err := w.Refresh(context.Background())
		took[n] = time.Since(start)
		if !errors.Is(err, gitobj.ErrTimeout) {
			t.Fatalf("workers %d: Refresh: %v, want ErrTimeout", n, err)
		}
		t.Logf("workers %d: took %v (%d hung stats)", n, took[n], hangs.Load())
	}
	if took[8] > 3*limit {
		t.Fatalf("dead-mount stat hang on deep+wide tree: serial %v, parallel %v (limit %v)", took[1], took[8], limit)
	}
}

// Attack 1 & 2 (Promise 4): stats starve behind later listings whenever
// pw.open < walkOpenDirs because pick() unconditionally picks pw.lists
// before pw.stats without comparing walk order. When root's stat hangs
// (1*IOTimeout in the serial walk) and later subtrees b00..b15 consist of
// slow directories with no stat jobs (so pw.open stays well below
// walkOpenDirs), all 8 workers walk the entire b00..b15 subtree before
// starting root's earlier stat job.
func TestZZPwalk3StatsStarvedBehindLaterListings(t *testing.T) {
	dir := gitRepo(t)
	put(t, filepath.Join(dir, "0.txt"), "root\n")
	for branch := 0; branch < 16; branch++ {
		p := filepath.Join(dir, fmt.Sprintf("b%02d", branch))
		for level := 0; level < 16; level++ {
			p = filepath.Join(p, fmt.Sprintf("l%02d", level))
			if err := os.MkdirAll(p, 0o755); err != nil {
				t.Fatal(err)
			}
		}
	}

	withWalk(t, 8, 64)
	w := openWS(t, dir)
	refreshed(t, w)

	old := gitobj.IOTimeout
	gitobj.IOTimeout = 60 * time.Millisecond
	t.Cleanup(func() { gitobj.IOTimeout = old })
	limit := gitobj.IOTimeout

	release := make(chan struct{})
	var once sync.Once
	t.Cleanup(func() { once.Do(func() { close(release) }) })

	var bListed atomic.Int32
	hooks(t, func(op, rel string) {
		if op == "stat" && rel == "0.txt" {
			<-release
			return
		}
		if op == "readdir" && strings.HasPrefix(rel, "b") {
			bListed.Add(1)
			time.Sleep(25 * time.Millisecond) // well under IOTimeout (60 ms)
		}
	}, nil)

	took := map[int]time.Duration{}
	for _, n := range []int{1, 8} {
		walkWorkers = n
		bListed.Store(0)
		start := time.Now()
		_, err := w.Refresh(context.Background())
		took[n] = time.Since(start)
		if !errors.Is(err, gitobj.ErrTimeout) {
			t.Fatalf("workers %d: Refresh: %v, want ErrTimeout", n, err)
		}
		t.Logf("workers %d: took %v (%d b/ listings ran)", n, took[n], bListed.Load())
	}
	if took[8] > 3*limit {
		t.Fatalf("root stat hang with slow later listings: serial %v, parallel %v (limit %v, %d b/ listings)", took[1], took[8], limit, bListed.Load())
	}
}
