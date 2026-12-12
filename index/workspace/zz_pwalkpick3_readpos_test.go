package workspace

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/review/gitobj"
)

// Attack 1 & 2 (stale j.d.pos() in firstLocked): when a stat job starts
// reading z.txt without yielding (because a/ was already picked by another
// worker while the stat job read 0.txt, leaving pw.lists empty), d.part
// stays nil and j.d.pos() remains d.rel ("" for root, "a" for level 1, ...),
// which is earlier than a/a/... in walk order even though the worker is hung
// reading z.txt (after a/a/...). Once pw.open reaches walkOpenDirs (64),
// firstLocked("a/.../a", nil) returns false because of those hung reads,
// pick() refuses the earlier listing and hands the free worker a later
// yielded stat job whose read also hangs — repeating every ~64 levels
// instead of giving up in ~1*IOTimeout as the serial walk does.
func TestZZPwalkPick3HungReadsPastOpenBoundStarveListings(t *testing.T) {
	dir := gitRepo(t)
	const depth = 150
	cur := dir
	var changed []string
	for level := 0; level < depth; level++ {
		if level < 8 {
			f0 := filepath.Join(cur, "0.txt")
			changed = append(changed, f0)
			put(t, f0, "0\n")
		}
		fz := filepath.Join(cur, "z.txt")
		changed = append(changed, fz)
		put(t, fz, "z\n")
		cur = filepath.Join(cur, "a")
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
	var hung atomic.Int32
	hooks(t, func(op, rel string) {
		if op == "read" && strings.HasSuffix(rel, "z.txt") {
			hung.Add(1)
			<-release
		}
	}, nil)

	took := map[int]time.Duration{}
	for round, n := range []int{1, 8} {
		for _, p := range changed {
			put(t, p, fmt.Sprintf("v %d %d\n", round, n))
		}
		walkWorkers = n
		hung.Store(0)
		start := time.Now()
		_, err := w.Refresh(context.Background())
		took[n] = time.Since(start)
		if !errors.Is(err, gitobj.ErrTimeout) {
			t.Fatalf("workers %d: Refresh: %v, want ErrTimeout", n, err)
		}
		t.Logf("workers %d: took %v (%d hung reads)", n, took[n], hung.Load())
	}
	if took[8] > 3*limit {
		t.Fatalf("hung reads on a chain %d deep (past walkOpenDirs=64): serial %v, parallel %v (limit %v)", depth, took[1], took[8], limit)
	}
}

// Attack 2 (stale j.d.pos() in stopLocked): root has 0.txt (before a/),
// a/f.txt (whose stat hangs), and z0.txt/z1.txt (after a/). While root's
// stat job reads 0.txt, another worker picks a/ and hangs on stat("a/f.txt"),
// leaving pw.lists and pw.stats empty. Root's stat job then proceeds to
// z0.txt (slow read under IOTimeout) and z1.txt (hung read) without
// yielding, so j.d.pos() stays "" instead of "z1.txt". When a/f.txt times
// out and calls stopLocked("a"), walkBefore("a", "") is false, so z1.txt's
// hung read is not abandoned and Refresh waits for z1.txt's own IOTimeout
// past a/'s give-up.
func TestZZPwalkPick3EarlierGiveUpDoesNotAbandonHungRead(t *testing.T) {
	dir := gitRepo(t)
	f0 := filepath.Join(dir, "0.txt")
	put(t, f0, "0\n")
	put(t, filepath.Join(dir, "a", "f.txt"), "a\n")
	z0 := filepath.Join(dir, "z0.txt")
	z1 := filepath.Join(dir, "z1.txt")
	put(t, z0, "z0\n")
	put(t, z1, "z1\n")

	withWalk(t, 8, 64)
	w := openWS(t, dir)
	refreshed(t, w)

	old := gitobj.IOTimeout
	gitobj.IOTimeout = 120 * time.Millisecond
	t.Cleanup(func() { gitobj.IOTimeout = old })
	limit := gitobj.IOTimeout
	release := make(chan struct{})
	var once sync.Once
	t.Cleanup(func() { once.Do(func() { close(release) }) })

	var aStatStarted chan struct{}
	var aOnce sync.Once
	hooks(t, func(op, rel string) {
		switch {
		case op == "stat" && rel == "a/f.txt":
			if walkWorkers > 1 {
				aOnce.Do(func() { close(aStatStarted) })
			}
			<-release
		case op == "read" && rel == "0.txt":
			if walkWorkers > 1 {
				<-aStatStarted // guarantees a/ is already running so pw.lists is empty at z0.txt
			}
		case op == "read" && rel == "z0.txt":
			time.Sleep(100 * time.Millisecond) // slow read under IOTimeout
		case op == "read" && rel == "z1.txt":
			<-release // starts at ~100 ms, just before a/f.txt times out at ~120 ms
		}
	}, nil)

	took := map[int]time.Duration{}
	for round, n := range []int{1, 8} {
		put(t, f0, fmt.Sprintf("0 %d %d\n", round, n))
		put(t, z0, fmt.Sprintf("z0 %d %d\n", round, n))
		put(t, z1, fmt.Sprintf("z1 %d %d\n", round, n))
		aStatStarted = make(chan struct{})
		aOnce = sync.Once{}
		walkWorkers = n
		start := time.Now()
		_, err := w.Refresh(context.Background())
		took[n] = time.Since(start)
		if !errors.Is(err, gitobj.ErrTimeout) {
			t.Fatalf("workers %d: Refresh: %v, want ErrTimeout", n, err)
		}
		t.Logf("workers %d: took %v (limit %v)", n, took[n], limit)
	}
	if took[8] > 3*limit/2 {
		t.Fatalf("earlier give-up at a/f.txt failed to abandon later hung read z1.txt: serial %v, parallel %v (limit %v)", took[1], took[8], limit)
	}
}
