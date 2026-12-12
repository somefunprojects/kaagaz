package ui

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"runtime/pprof"
	"sort"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/agentport/fake"
	"github.com/somefunprojects/kaagaz/backend/textsurface"
	"github.com/somefunprojects/kaagaz/comments"
	"github.com/somefunprojects/kaagaz/internal/testgit"
	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/view/filestore"
)

func buildRealisticTree1200(t *testing.T) (root string, paths []string, sizeStats string) {
	t.Helper()
	raw := t.TempDir()
	root, err := filepath.EvalSymlinks(raw)
	if err != nil {
		root = raw
	}
	if out, err := testgit.Command("", "init", "-q", root).CombinedOutput(); err != nil {
		t.Fatalf("git init: %v: %s", err, out)
	}
	const (
		nDirs     = 40
		nPerDir   = 30
		nModified = 1
	)
	targetSizes := []int{6144, 2048, 4096, 8192, 16384}
	sizes := make([]int, 0, nDirs*nPerDir)
	paths = make([]string, 0, nDirs*nPerDir)
	var totalBytes int64

	for d := 0; d < nDirs; d++ {
		pkg := fmt.Sprintf("pkg%02d", d)
		dir := filepath.Join(root, pkg)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		for f := 0; f < nPerDir; f++ {
			idx := d*nPerDir + f
			rel := fmt.Sprintf("%s/file_%04d.go", pkg, idx)
			tgt := targetSizes[idx%len(targetSizes)]
			var b strings.Builder
			fmt.Fprintf(&b, "package %s\n\nfunc F%04d(x int) int {\n", pkg, idx)
			line := 0
			for b.Len() < tgt-32 {
				fmt.Fprintf(&b, "\tv%d := x + %d // realistic source line padding\n", line, line)
				line++
			}
			b.WriteString("\treturn x\n}\n")
			content := []byte(b.String())
			if err := os.WriteFile(filepath.Join(root, rel), content, 0o644); err != nil {
				t.Fatal(err)
			}
			paths = append(paths, rel)
			sizes = append(sizes, len(content))
			totalBytes += int64(len(content))
		}
	}
	git := func(args ...string) {
		cmd := testgit.Command(root, append([]string{"-c", "user.name=bench", "-c", "user.email=bench@example.invalid"}, args...)...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
	}
	git("add", ".")
	git("commit", "-q", "-m", "initial 1200-file tree")

	// Modify 1 file so Base: "HEAD" has an active review on the 1200-file tree
	// without wsBuffers opening extra background tabs beyond docCount.
	for i := 0; i < nModified; i++ {
		rel := paths[i*13%len(paths)]
		p := filepath.Join(root, rel)
		orig, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		updated := append(orig, []byte(fmt.Sprintf("// modified for review %d\n", i))...)
		if err := os.WriteFile(p, updated, 0o644); err != nil {
			t.Fatal(err)
		}
	}

	sorted := append([]int(nil), sizes...)
	sort.Ints(sorted)
	stats := fmt.Sprintf("files=%d total=%.2fMB min=%dB p50=%dB mean=%dB max=%dB",
		len(sizes), float64(totalBytes)/(1024*1024),
		sorted[0], sorted[len(sorted)/2], int(totalBytes)/len(sizes), sorted[len(sorted)-1])
	return root, paths, stats
}

func rusageCPUSec(r syscall.Rusage) float64 {
	return float64(r.Utime.Sec) + float64(r.Utime.Usec)/1e6 +
		float64(r.Stime.Sec) + float64(r.Stime.Usec)/1e6
}

func settleTextSurface(t *testing.T, sf *textsurface.Surface, w *Workspace) {
	t.Helper()
	deadline := time.Now().Add(30 * time.Second)
	for i := 0; ; i++ {
		sf.Frame(time.Now())
		w.mu.Lock()
		looking := w.rv.looking
		w.mu.Unlock()
		if !w.Busy() && !looking && !sf.Dirty() && i > 2 {
			sf.Frame(time.Now())
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("workspace did not settle: busy=%v looking=%v dirty=%v msg=%q", w.Busy(), looking, sf.Dirty(), w.Message())
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func measureIdleCase(t *testing.T, root string, paths []string, docCount int, poll time.Duration, idleDur time.Duration, pprofTag string) {
	t.Helper()
	book, err := comments.OpenBook(&comments.MemJournal{}, comments.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer book.Close()
	marks := reviewdoc.NewMemStore()

	var store filestore.Store
	if poll > 0 {
		store = filestore.Local{Poll: poll}
	}

	w, err := New(Config{
		Root:       root,
		Base:       "HEAD",
		Font:       testFont(),
		Book:       book,
		Marks:      marks,
		Port:       fake.New(),
		Store:      store,
		MadeOnHost: true,
	}, paths[0])
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()

	sf := textsurface.New(w, textsurface.Options{Cols: 160, Rows: 39})
	settleTextSurface(t, sf, w)

	const batch = 25
	for i := 1; i < docCount; i++ {
		if err := w.Open(sf, paths[i], nil); err != nil {
			t.Fatalf("open %s: %v", paths[i], err)
		}
		if i%batch == 0 || i == docCount-1 {
			settleTextSurface(t, sf, w)
		}
	}
	if got := len(w.tabs); got != docCount {
		t.Fatalf("open tabs = %d, want %d", got, docCount)
	}
	if items := len(w.ReviewItems()); items == 0 {
		t.Fatalf("expected active review items on 1200-file tree, got 0")
	}

	// Let initial focus/settle finish cleanly before measuring.
	settleTextSurface(t, sf, w)
	runtime.GC()

	pprofDir := os.Getenv("KAAGAZ_IDLE_PPROF_DIR")
	var cpuFile *os.File
	if pprofDir != "" && pprofTag != "" {
		if err := os.MkdirAll(pprofDir, 0o755); err != nil {
			t.Fatal(err)
		}
		bf, err := os.Create(filepath.Join(pprofDir, pprofTag+"_alloc_before.pb.gz"))
		if err != nil {
			t.Fatal(err)
		}
		if err := pprof.Lookup("allocs").WriteTo(bf, 0); err != nil {
			t.Fatal(err)
		}
		bf.Close()
		cpuFile, err = os.Create(filepath.Join(pprofDir, pprofTag+"_cpu.pb.gz"))
		if err != nil {
			t.Fatal(err)
		}
		if err := pprof.StartCPUProfile(cpuFile); err != nil {
			t.Fatal(err)
		}
	}

	var m0, m1 runtime.MemStats
	var ru0, ru1 syscall.Rusage
	runtime.ReadMemStats(&m0)
	if err := syscall.Getrusage(syscall.RUSAGE_SELF, &ru0); err != nil {
		t.Fatal(err)
	}
	t0 := time.Now()
	end := t0.Add(idleDur)
	frames := 0
	for {
		now := time.Now()
		if !now.Before(end) {
			break
		}
		wake := sf.WakeAt()
		if sf.Dirty() || (!wake.IsZero() && !now.Before(wake)) {
			sf.Frame(now)
			frames++
		}
		time.Sleep(10 * time.Millisecond)
	}
	elapsed := time.Since(t0).Seconds()
	if err := syscall.Getrusage(syscall.RUSAGE_SELF, &ru1); err != nil {
		t.Fatal(err)
	}
	runtime.ReadMemStats(&m1)

	if cpuFile != nil {
		pprof.StopCPUProfile()
		cpuFile.Close()
		af, err := os.Create(filepath.Join(pprofDir, pprofTag+"_alloc_after.pb.gz"))
		if err != nil {
			t.Fatal(err)
		}
		if err := pprof.Lookup("allocs").WriteTo(af, 0); err != nil {
			t.Fatal(err)
		}
		af.Close()
	}

	allocBytes := float64(m1.TotalAlloc - m0.TotalAlloc)
	allocObjs := float64(m1.Mallocs - m0.Mallocs)
	cpuMs := (rusageCPUSec(ru1) - rusageCPUSec(ru0)) * 1000.0
	t.Logf("docs=%d poll=%v elapsed=%.2fs frames=%d bytes/s=%.0f allocs/s=%.0f cpu_ms/s=%.2f numGC=%d heapMB=%.2f",
		docCount, poll, elapsed, frames,
		allocBytes/elapsed, allocObjs/elapsed, cpuMs/elapsed,
		m1.NumGC-m0.NumGC, float64(m1.HeapAlloc)/(1024*1024))
	if poll == idleBarPoll {
		// one line for scripts/review-speed, which runs the 65-doc case
		fmt.Printf("IDLECOST {\"docs\":%d,\"cpu_ms_s\":%.2f,\"mb_s\":%.3f}\n", docCount, cpuMs/elapsed, allocBytes/elapsed/1e6)
		if b, ok := idleBar[docCount]; ok {
			if mbs := allocBytes / elapsed / 1e6; mbs > b.mbPerSec {
				t.Errorf("idle with %d docs allocates %.2f MB/s, over the bar %.2f", docCount, mbs, b.mbPerSec)
			}
			if cms := cpuMs / elapsed; cms > b.cpuMsPerSec {
				t.Errorf("idle with %d docs uses %.1f ms CPU/s, over the bar %.1f", docCount, cms, b.cpuMsPerSec)
			}
		}
	}
}

// idleBar is the idle cost bar for the watch poll (the front, 2026-12-04):
// the measured numbers after the stat fast path with one goroutine per
// watch (65 docs 0.42 MB/s and 22.9 ms CPU/s; 500 docs 0.84 MB/s and 85
// ms CPU/s, of which about 11 ms is frames and gitlist), with about half
// again as headroom for a loaded machine. Before: 4.6 MB/s and 82 ms; 34
// MB/s and 564 ms.
const idleBarPoll = 300 * time.Millisecond

var idleBar = map[int]struct{ mbPerSec, cpuMsPerSec float64 }{
	65:  {0.65, 35},
	500: {1.3, 130},
}

func TestIdleAllocMeasure(t *testing.T) {
	if testing.Short() {
		t.Skip("idle allocation measurement; runs via scripts/bprobe")
	}
	root, paths, stats := buildRealisticTree1200(t)
	t.Logf("tree: %s", stats)

	const idleDur = 10 * time.Second
	for _, docs := range []int{1, 65, 500} {
		docs := docs
		t.Run(fmt.Sprintf("docs_%d", docs), func(t *testing.T) {
			measureIdleCase(t, root, paths, docs, 300*time.Millisecond, idleDur, fmt.Sprintf("docs_%d", docs))
		})
	}
	for _, docs := range []int{1, 65, 500} {
		docs := docs
		t.Run(fmt.Sprintf("nopoll_docs_%d", docs), func(t *testing.T) {
			measureIdleCase(t, root, paths, docs, 24*time.Hour, idleDur, fmt.Sprintf("nopoll_docs_%d", docs))
		})
	}
	t.Run("lookAtTree_1200", func(t *testing.T) {
		book, err := comments.OpenBook(&comments.MemJournal{}, comments.Options{})
		if err != nil {
			t.Fatal(err)
		}
		defer book.Close()
		w, err := New(Config{
			Root:       root,
			Base:       "HEAD",
			Font:       testFont(),
			Book:       book,
			Marks:      reviewdoc.NewMemStore(),
			Port:       fake.New(),
			Store:      filestore.Local{Poll: 24 * time.Hour},
			MadeOnHost: true,
		}, paths[0])
		if err != nil {
			t.Fatal(err)
		}
		defer w.Close()
		sf := textsurface.New(w, textsurface.Options{Cols: 160, Rows: 39})
		settleTextSurface(t, sf, w)
		cs := w.rv.load.ChangeSet
		if cs == nil {
			t.Fatal("missing ChangeSet")
		}
		runtime.GC()
		const n = 20
		var m0, m1 runtime.MemStats
		var ru0, ru1 syscall.Rusage
		runtime.ReadMemStats(&m0)
		_ = syscall.Getrusage(syscall.RUSAGE_SELF, &ru0)
		t0 := time.Now()
		for i := 0; i < n; i++ {
			moved, err := cs.Moved(context.Background())
			if err != nil || moved != "" {
				t.Fatalf("Moved: %q, %v", moved, err)
			}
		}
		elapsed := time.Since(t0).Seconds()
		_ = syscall.Getrusage(syscall.RUSAGE_SELF, &ru1)
		runtime.ReadMemStats(&m1)
		cpuMs := (rusageCPUSec(ru1) - rusageCPUSec(ru0)) * 1000.0
		t.Logf("lookAtTree/ChangeSet.Moved: calls=%d wall=%.3fs bytes/call=%.0f allocs/call=%.0f cpu_ms/call=%.2f",
			n, elapsed,
			float64(m1.TotalAlloc-m0.TotalAlloc)/n,
			float64(m1.Mallocs-m0.Mallocs)/n,
			cpuMs/n)
	})
}
