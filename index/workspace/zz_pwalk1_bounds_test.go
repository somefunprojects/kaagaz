//go:build unix

package workspace

import (
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
)

// Promise 3: open directories are bounded at walkOpenDirs plus one chain.
// In pwalk.work, pw.over is cleared before drainPlan runs; when another worker
// holds pw.plan (matching .gitignore patterns across a directory's entries),
// drainPlan's TryLock fails and the other workers keep popping pw.lists past
// walkOpenDirs into pw.planQ with their directory descriptors held open.
func TestZZPwalk1OpenDirsBoundViolatedDuringPlan(t *testing.T) {
	dir := gitRepo(t)

	// One directory whose planDir takes several milliseconds of real ignore-rule
	// matching (no artificial sleep in planDir).
	var pat strings.Builder
	for i := 0; i < 200; i++ {
		fmt.Fprintf(&pat, "/*/*file*%02d*nomatch\n", i%50)
	}
	put(t, filepath.Join(dir, "a000", ".gitignore"), pat.String())
	for i := 0; i < 800; i++ {
		put(t, filepath.Join(dir, "a000", fmt.Sprintf("a000_file_%04d_src_component.go", i)), "package a\n")
	}

	// Wide siblings at depth 1: with walkOpenDirs=4 and max depth 1, at most
	// 4 + 1 = 5 directories should be open at once.
	for i := 0; i < 250; i++ {
		put(t, filepath.Join(dir, fmt.Sprintf("d%03d", i), "f.txt"), "x\n")
	}

	const bound = 4
	withWalk(t, 8, bound)
	w := openWS(t, dir)
	base := openFDs(t)
	var mu sync.Mutex
	most := 0
	var seen atomic.Int32
	hooks(t, func(op, rel string) {
		if op != "readdir" {
			return
		}
		// Sample periodically so the hook itself does not throttle listJob.
		if seen.Add(1)%16 != 0 {
			return
		}
		n := openFDs(t) - base
		mu.Lock()
		most = max(most, n)
		mu.Unlock()
	}, nil)

	refreshed(t, w)

	// Promised bound: walkOpenDirs (4) + one chain of depth 1 (1) + root (1) +
	// up to 3 temp descriptors per worker (3*8) + safety margin.
	if limit := bound + 1 + 1 + 3*8 + 4; most > limit {
		t.Fatalf("%d descriptors open at once on depth-1 tree with walkOpenDirs=%d (want at most %d)", most, bound, limit)
	}
	t.Logf("most=%d", most)
}
