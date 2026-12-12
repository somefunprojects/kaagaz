package front

// Review finding (hover plumbing r2, lookup/front, P3):
// P3 promises "Nothing grows with the size of the tree."
// queryNow calls fr.asIs TWICE per hover (before and after cl.Hover). Each
// fr.asIs call calls unfed(snap) (sorting snap.IgnoredPaths()), allocates a
// new cur map over every entry in snap.Files, and runs diff(f.root, f.sent, cur)
// under f.mu across every Go-relevant file in the repository. Both CPU time
// and memory allocations per hover therefore grow linearly with the size of
// the tree.

import (
	"context"
	"fmt"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/index/workspace"
)

func TestZZHover2CostScalesWithTreeSize(t *testing.T) {
	_, root, fr, h := readyHover(t)
	baseSnap := snapOf(t, filepath.Join(root, "a.go"))

	makeSnap := func(extra int) *workspace.Snapshot {
		files := make(map[string]workspace.Blob, len(baseSnap.Files)+extra)
		for k, v := range baseSnap.Files {
			files[k] = v
		}
		for i := range extra {
			var b workspace.Blob
			b[0] = byte(i)
			b[1] = byte(i >> 8)
			files[fmt.Sprintf("pkg/sub%03d/file%05d.go", i%100, i)] = b
		}
		s := *baseSnap
		s.Files = files
		return &s
	}

	var f *folder
	withLock(&fr.mu, func() { f = fr.folders[root] })

	measure := func(snap *workspace.Snapshot) (perHover time.Duration, allocBytesPerHover uint64) {
		cur := make(map[string]workspace.Blob, len(snap.Files))
		for p, b := range snap.Files {
			if goRelevant(p) {
				cur[p] = b
			}
		}
		withLock(&f.mu, func() {
			f.sent = cur
		})
		if got, err := h.Hover(context.Background(), atCall(root), snap); err != nil || got == "" {
			t.Fatalf("warm hover: %q, %v", got, err)
		}
		const runs = 10
		var m0, m1 runtime.MemStats
		runtime.ReadMemStats(&m0)
		t0 := time.Now()
		for range runs {
			if got, err := h.Hover(context.Background(), atCall(root), snap); err != nil || got == "" {
				t.Fatalf("hover: %q, %v", got, err)
			}
		}
		dur := time.Since(t0)
		runtime.ReadMemStats(&m1)
		return dur / runs, (m1.TotalAlloc - m0.TotalAlloc) / runs
	}

	smallDur, smallAlloc := measure(makeSnap(0))
	medDur, medAlloc := measure(makeSnap(20_000))
	largeDur, largeAlloc := measure(makeSnap(50_000))

	if largeAlloc > smallAlloc*4 && largeAlloc-smallAlloc > 8<<20 {
		t.Fatalf("BIG (P3): hover cost grows linearly with tree size: 2 files = %v (%d KB/hover), 20k files = %v (%d KB/hover), 50k files = %v (%d KB/hover)",
			smallDur, smallAlloc>>10, medDur, medAlloc>>10, largeDur, largeAlloc>>10)
	}
}
