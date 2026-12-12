package ui

// Fresh review of R103 Stage 0 part 3 (7d29c99e), promise 1: one file's
// change shows in the next frame with UI-thread work proportional to that
// file. The builder's test counts internal/work, which counts what the
// code chooses to count; this counts what the UI thread allocates (every
// copy, map and slice made; see revMeasure), at 1x, 2x, 4x and 8x files,
// for a mark (press and the frame after it) and for an agent's edit of one
// file (the frame that takes the reload in).

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"runtime/pprof"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/ui/reviewcomp"
	"github.com/somefunprojects/kaagaz/view"
)

type revAlloc struct{ mallocs, bytes uint64 }

// revMarked runs f with this function on the stack: that is how a memory
// profile sample is known to come from the measured call.
//
//go:noinline
func revMarked(f func()) { f() }

// revMeasure is what the calling goroutine allocates inside f, and no other
// goroutine: a watcher look, a tree look or the collector running at the
// same moment is not counted (runtime.MemStats counted them all, and failed
// this test on a loaded machine). It samples every allocation while f runs
// and sums the profile's samples whose stack goes through revMarked. Not
// counted: a goroutine f starts, and a tiny pointer-free object that fits
// in a 16-byte block already made (the block's bytes are counted once).
func revMeasure(t *testing.T, f func()) revAlloc {
	t.Helper()
	a := revSampled(t)
	rate := runtime.MemProfileRate
	defer func() { runtime.MemProfileRate = rate }() // if f ends the test
	runtime.MemProfileRate = 1
	revMarked(f)
	runtime.MemProfileRate = rate // not the reader's own allocations
	b := revSampled(t)
	d := revAlloc{b.mallocs - a.mallocs, b.bytes - a.bytes}
	if d.mallocs == 0 {
		t.Fatal("premise: the memory profile holds no sample of the measured call")
	}
	return d
}

// revSampled totals the profile's samples under revMarked. It reads the
// profile's text form because that keeps deep stacks: up to 128 frames
// (the frame's are under 40), where runtime.MemProfile cuts at 32.
func revSampled(t *testing.T) revAlloc {
	t.Helper()
	runtime.GC() // publishes the samples made before it
	var buf bytes.Buffer
	if err := pprof.Lookup("allocs").WriteTo(&buf, 1); err != nil {
		t.Fatal(err)
	}
	var sum, rec revAlloc
	counted := true // no record yet
	for _, line := range strings.Split(buf.String(), "\n") {
		switch {
		case line != "" && line[0] >= '0' && line[0] <= '9': // "inuse: bytes [allocs: bytes] @ pcs"
			var n, size uint64
			if _, err := fmt.Sscanf(line, "%d: %d [%d: %d]", &n, &size, &rec.mallocs, &rec.bytes); err != nil {
				t.Fatalf("memory profile line %q: %v", line, err)
			}
			counted = false
		case !counted && strings.Contains(line, "/ui.revMarked+"):
			sum.mallocs += rec.mallocs
			sum.bytes += rec.bytes
			counted = true
		}
	}
	return sum
}

func TestZZRevInplaceWorkAllocsFlat(t *testing.T) {
	if os.Getenv("REV_PROF") != "" {
		runtime.MemProfileRate = 1
	}
	sizes := []int{150, 300, 600, 1200}
	mark := make([]revAlloc, len(sizes))
	edit := make([]revAlloc, len(sizes))
	for si, n := range sizes {
		g, sc := inplaceRig(t, n)
		k := n / 2
		if err := g.w.CodeReveal(k); err != nil {
			t.Fatal(err)
		}
		g.rest()
		l := g.w.ReviewList()
		// a mark: the press, and the frame after it shows the ✓
		mark[si] = revMeasure(t, func() {
			g.pressMark(k)
			g.frame()
		})
		if g.w.codeBuilding() {
			t.Fatalf("%d files: the mark began a build", n)
		}
		p, _ := l.Painted().(*reviewcomp.Snapshot)
		if m := markOf(t, g.w, p, k); m == view.MarkOpen {
			t.Fatalf("%d files: the frame after the mark painted it unmarked", n)
		}
		g.rest()
		// an agent's edit of one file below the screen: the frame that
		// takes the reload in
		it := g.w.ReviewComposite().ItemOf(g.w.codeHeads()[k+5])
		rel := it.NewPath
		text := gfile(filepath.Dir(rel), rel, 2, 8, 0) + gfunc("F00002", 8, 2, rel) // as many lines: no file moves (zz_rev_inplace_cap_test.go)
		if err := os.WriteFile(filepath.Join(sc.root, rel), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
		g.w.reviewDirty.Store(true)
		g.frame()
		g.awaitLoad()
		if d := os.Getenv("REV_PROF"); d != "" && n == sizes[len(sizes)-1] {
			runtime.GC()
			f0, _ := os.Create(d + ".base")
			pprof.Lookup("allocs").WriteTo(f0, 0)
			f0.Close()
			g.frame()
			runtime.GC()
			f1, _ := os.Create(d)
			pprof.Lookup("allocs").WriteTo(f1, 0)
			f1.Close()
			continue
		}
		edit[si] = revMeasure(t, g.frame)
		if g.w.codeBuilding() {
			t.Fatalf("%d files: the agent's edit began a build (%q)", n, g.w.rv.code.src.Refusal())
		}
	}
	for si, n := range sizes {
		t.Logf("%5d files: mark %6d allocs %8d B; agent edit %6d allocs %8d B", n, mark[si].mallocs, mark[si].bytes, edit[si].mallocs, edit[si].bytes)
	}
	last := len(sizes) - 1
	check := func(what string, a []revAlloc) {
		if lo, hi := a[0].mallocs, a[last].mallocs; hi > 2*lo+500 {
			t.Errorf("%s: the UI thread's allocations grow with the files: %d at %d files, %d at %d (8x)", what, lo, sizes[0], hi, sizes[last])
		}
		if lo, hi := a[0].bytes, a[last].bytes; hi > 2*lo+64<<10 {
			t.Errorf("%s: the UI thread's bytes allocated grow with the files: %d at %d files, %d at %d (8x)", what, lo, sizes[0], hi, sizes[last])
		}
	}
	check("a mark", mark)
	check("an agent's edit of one file", edit)
	_ = fmt.Sprint
}
