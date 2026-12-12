package ui

import (
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

// During a slow first load, CheckDisk on paths that can never be in the
// review (outside the repository, git-ignored) still sets rv.again, so the
// first load is read twice. A storm of such calls must cost no extra load.
func TestZZCDK2FirstLoadIgnoredPathsCostNoReload(t *testing.T) {
	for _, tc := range []struct {
		name string
		path func(r *checkDiskRig, outside string) string
	}{
		{"outside_repo", func(_ *checkDiskRig, outside string) string { return outside }},
		{"git_ignored", func(r *checkDiskRig, _ string) string { return filepath.Join(r.root, "build", "out.txt") }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			entered, release := make(chan struct{}), make(chan struct{})
			var once sync.Once
			released := false
			prev := testHookTreeRead
			testHookTreeRead = func() {
				once.Do(func() {
					close(entered)
					select {
					case <-release:
					case <-time.After(20 * time.Second):
					}
				})
			}
			t.Cleanup(func() {
				testHookTreeRead = prev
				if !released {
					close(release)
				}
			})
			outside := filepath.Join(t.TempDir(), "elsewhere.go")
			if err := os.WriteFile(outside, []byte("package x\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			st := newCheckDiskGateStore("", false)
			r := newCheckDiskRig(t,
				map[string]string{".gitignore": "build/\n", "a.go": "package main\n\nfunc A() int { return 1 }\n"},
				map[string]string{"a.go": "package main\n\nfunc A() int { return 2 }\n", "build/out.txt": "x\n"},
				st)
			r.pumpUntilChan("first load held", entered)
			if r.w.rv.load != nil || !r.w.rv.loading {
				t.Fatal("premise: the first load is in flight")
			}
			p := tc.path(r, outside)
			for range 50 {
				r.w.CheckDisk(p)
			}
			r.pumpUntil("checks drained", func() bool {
				r.w.mu.Lock()
				defer r.w.mu.Unlock()
				return r.w.checks == 0
			})
			released = true
			close(release)
			settled := func() bool {
				return r.w.ReviewLoads() > 0 && !r.w.Busy() && !r.w.rv.loading && !r.w.codeBuilding() && !r.w.rv.again && !r.w.reviewDirty.Load()
			}
			r.pumpUntil("first load landed and settled", settled)
			for range 5 {
				r.frame()
			}
			r.pumpUntil("settled again", settled)
			if n := r.w.ReviewLoads(); n != 1 {
				t.Fatalf("CheckDisk storm on %s during the first load cost %d loads, want 1", tc.name, n)
			}
		})
	}
}
