package workspace

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/somefunprojects/kaagaz/review/gitobj"
)

// The parallel walk's promise: the serial walk's result, byte for byte,
// every run, whatever the scheduling; its first give-up in walk order wins.

// withWalk sets the walk's workers and open-directory bound for one test.
func withWalk(t *testing.T, workers, open int) {
	t.Helper()
	ow, oo := walkWorkers, walkOpenDirs
	walkWorkers, walkOpenDirs = workers, open
	t.Cleanup(func() { walkWorkers, walkOpenDirs = ow, oo })
}

// walkView is everything a walk leaves: the snapshot's files, Skipped (its
// slices' order too), ignored paths, directory records, the manifest and
// the stats counts.
type walkView struct {
	Files   map[string]Blob
	Skipped Skipped
	Ignored map[string]bool
	Dirs    map[string]string
	Entries map[string]string
	Stats   Stats
	Err     string
}

func viewOf(w *Workspace, s *Snapshot, err error) walkView {
	v := walkView{Stats: w.Stats(), Entries: map[string]string{}}
	if err != nil {
		v.Err = err.Error()
		return v
	}
	v.Files, v.Skipped, v.Ignored = s.Files, s.Skipped, s.ignored
	v.Dirs = map[string]string{}
	for d, r := range s.dirs {
		v.Dirs[d] = fmt.Sprintf("%v %v", r.key, r.nested)
	}
	for p, e := range w.entries {
		v.Entries[p] = fmt.Sprintf("%v %x", e.key, e.blob)
	}
	return v
}

// pwalkTree is a worktree with what the walk treats specially: ignore
// files at several levels (a child's negating its parent's), ignored files
// and directories, symlinks to files and directories, a nested root, a
// FIFO, files over MaxFile in two directories, an unreadable directory, a
// deep chain and a wide spread.
func pwalkTree(t *testing.T) string {
	t.Helper()
	dir := gitRepo(t)
	files := map[string]string{
		".gitignore":              "*.log\nbuild/\n!keep.log\nnode_modules/\n",
		"keep.log":                "k\n",
		"x.log":                   "x\n",
		"build/out.o":             "o\n",
		"a/.gitignore":            "secret*\n!secret-ok\n",
		"a/secret1":               "s\n",
		"a/secret-ok":             "ok\n",
		"a/b/secret2":             "s\n",
		"a/b/c.go":                "package c\n",
		"a-b/x.go":                "package x\n", // sorts before a/ byte-wise, after it by component
		"n/.git/HEAD":             "ref: refs/heads/main\n",
		"n/inner.go":              "package n\n",
		"node_modules/m/index.js": "m\n",
		"u/hidden.go":             "package u\n",
		"z/.gitignore":            "!*.log\n",
		"z/z.log":                 "z\n",
	}
	for p, data := range files {
		put(t, filepath.Join(dir, filepath.FromSlash(p)), data)
	}
	for i := 0; i < 12; i++ {
		for j := 0; j < 6; j++ {
			for k := 0; k < 5; k++ {
				put(t, filepath.Join(dir, fmt.Sprintf("w%02d", i), fmt.Sprintf("s%d", j), fmt.Sprintf("f%d.go", k)), fmt.Sprintf("package f%d%d%d\n", i, j, k))
			}
		}
	}
	deep := dir
	for i := 0; i < 40; i++ {
		deep = filepath.Join(deep, fmt.Sprintf("l%d", i))
		put(t, filepath.Join(deep, "f.txt"), fmt.Sprintf("%d\n", i))
	}
	for _, p := range []string{"z/big", "b/big"} {
		put(t, filepath.Join(dir, filepath.FromSlash(p)), "")
		if err := os.Truncate(filepath.Join(dir, filepath.FromSlash(p)), MaxFile+1); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink("a", filepath.Join(dir, "link")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("../x.log", filepath.Join(dir, "a", "flink")); err != nil {
		t.Fatal(err)
	}
	if err := unix.Mkfifo(filepath.Join(dir, "w03", "fifo"), 0o644); err != nil {
		t.Fatal(err)
	}
	backdate(t, dir)
	if os.Geteuid() != 0 {
		if err := os.Chmod(filepath.Join(dir, "u"), 0); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { os.Chmod(filepath.Join(dir, "u"), 0o755) })
	}
	return dir
}

// backdate moves every mtime under root an hour back, out of the racy
// window: a file written just before a walk is re-read by a walk starting
// within 2 s of it and not by one starting later, so the serial and parallel
// walks, which start at different moments, would disagree on re-reading it.
func backdate(t *testing.T, root string) {
	t.Helper()
	tv := unix.NsecToTimeval(time.Now().Add(-time.Hour).UnixNano())
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() && d.Name() == ".git" {
			return filepath.SkipDir
		}
		return unix.Lutimes(p, []unix.Timeval{tv, tv})
	})
	if err != nil {
		t.Fatal(err)
	}
}

// walkBoth refreshes a serial and a parallel workspace on dir and returns
// their views.
func walkBoth(t *testing.T, ser, par *Workspace) (walkView, walkView) {
	t.Helper()
	walkWorkers = 1
	s1, err1 := ser.Refresh(context.Background())
	a := viewOf(ser, s1, err1)
	walkWorkers = 8
	s2, err2 := par.Refresh(context.Background())
	b := viewOf(par, s2, err2)
	return a, b
}

func sameView(t *testing.T, round int, a, b walkView) {
	t.Helper()
	if !reflect.DeepEqual(a, b) {
		t.Fatalf("round %d: the parallel walk differs from the serial one:\nserial   %+v\nparallel %+v", round, a.Skipped, b.Skipped)
	}
}

// The same result as the serial walk, every run, under every bound on open
// directories (1 forces a listing past the bound at each step).
func TestPwalkSameAsSerial(t *testing.T) {
	dir := pwalkTree(t)
	for _, open := range []int{1, 2, 64} {
		t.Run(fmt.Sprint(open), func(t *testing.T) {
			withWalk(t, 8, open)
			ser, par := openWS(t, dir), openWS(t, dir)
			var first walkView
			for round := 0; round < 8; round++ {
				if round == 3 { // a change between walks: re-read on both
					f := filepath.Join(dir, "w05", "s2", "f1.go")
					put(t, f, fmt.Sprintf("package changed%d\n", open))
					backdate(t, f)
				}
				a, b := walkBoth(t, ser, par)
				sameView(t, round, a, b)
				if a.Err != "" {
					t.Fatal(a.Err)
				}
				if round == 0 {
					first = b
					if len(b.Skipped.TooLarge) != 2 || b.Skipped.TooLarge[0] != "b/big" || len(b.Skipped.NestedRoots) != 1 || b.Skipped.Special != 1 {
						t.Fatalf("fixture not walked as meant: %+v", b.Skipped)
					}
					if os.Geteuid() != 0 && b.Skipped.Unreadable != 1 {
						t.Fatalf("unreadable %d, want 1 (u/)", b.Skipped.Unreadable)
					}
				}
			}
			if _, ok := first.Files["a/secret-ok"]; !ok || first.Files["a/secret1"] != (Blob{}) {
				t.Fatalf("ignore rules: secret-ok %v, secret1 listed %v", ok, first.Files["a/secret1"] != (Blob{}))
			}
		})
	}
}

// A worktree with a folder over CollapseOver: the second refresh knows the
// tracked files and leaves untracked ones for the second pass.
func TestPwalkSameAsSerialCollapsed(t *testing.T) {
	dir := gitRepo(t)
	put(t, filepath.Join(dir, "a.go"), "package a\n")
	many(t, filepath.Join(dir, "trk"), 600)
	git(t, dir, "add", ".")
	git(t, dir, "commit", "-q", "-m", "x")
	oldIndex(t, dir)
	many(t, filepath.Join(dir, "gen"), 2100)
	many(t, filepath.Join(dir, "trk", "new"), 30)
	backdate(t, dir)
	ser, par := openWS(t, dir), openWS(t, dir)
	withWalk(t, 8, 64)
	for round := 0; round < 4; round++ {
		a, b := walkBoth(t, ser, par)
		sameView(t, round, a, b)
		if round > 0 && len(b.Skipped.Collapsed) != 1 {
			t.Fatalf("round %d: collapsed %v", round, b.Skipped.Collapsed)
		}
	}
}

// Two give-ups at once: stats hung in a directory early in walk order and
// in one late in it. The early one wins, every run, and the counts are the
// serial walk's for the same holds.
func TestPwalkFirstGiveUpInWalkOrder(t *testing.T) {
	dir := pwalkTree(t)
	old := gitobj.IOTimeout
	gitobj.IOTimeout = 60 * time.Millisecond
	t.Cleanup(func() { gitobj.IOTimeout = old })
	views := map[int]walkView{}
	for _, workers := range []int{1, 8, 8, 8} {
		w := openWS(t, dir)
		withWalk(t, workers, 64)
		release := make(chan struct{})
		hooks(t, func(op, rel string) {
			switch {
			case op == "stat" && rel == "w10/s3/f2.go":
				<-release
			case op == "stat" && rel == "a/b/c.go":
				<-release
			}
		}, nil)
		s, err := w.Refresh(context.Background())
		close(release)
		hooks(t, nil, nil)
		v := viewOf(w, s, err)
		if v.Err != gitobj.ErrTimeout.Error() {
			t.Fatalf("workers %d: %v, want ErrTimeout", workers, err)
		}
		if p, ok := views[1]; ok && !reflect.DeepEqual(p.Stats, v.Stats) {
			t.Fatalf("workers %d: stats %+v, serial %+v", workers, v.Stats, p.Stats)
		}
		views[workers] = v
	}
}

// A hang in one worker: the walk ends with ErrTimeout about the time limit
// after it began, the other workers stop at the first give-up, and no job
// is run after Refresh returns.
func TestPwalkHangStopsTheRest(t *testing.T) {
	dir := pwalkTree(t)
	withWalk(t, 8, 64)
	w := openWS(t, dir)
	refreshed(t, w)
	old := gitobj.IOTimeout
	gitobj.IOTimeout = 80 * time.Millisecond
	t.Cleanup(func() { gitobj.IOTimeout = old })
	release := make(chan struct{})
	defer close(release)
	var returned atomic.Bool
	var after atomic.Int32
	hooks(t, func(op, rel string) {
		if op == "readdir" && rel == "a" {
			<-release
		}
	}, func(op, rel string) {
		if returned.Load() {
			after.Add(1)
		}
	})
	start := time.Now()
	_, err := w.Refresh(context.Background())
	took := time.Since(start)
	returned.Store(true)
	if err != gitobj.ErrTimeout {
		t.Fatalf("Refresh: %v, want ErrTimeout", err)
	}
	if took > 2*time.Second {
		t.Fatalf("took %v", took)
	}
	time.Sleep(50 * time.Millisecond)
	if n := after.Load(); n != 0 {
		t.Fatalf("%d walk calls after Refresh returned", n)
	}
}

// A context cancelled while several workers are mid-call ends the walk
// with its error at once, and every directory the walk opened is closed.
func TestPwalkCancelManyMidCall(t *testing.T) {
	dir := pwalkTree(t)
	withWalk(t, 8, 64)
	w := openWS(t, dir)
	refreshed(t, w)
	base := openFDs(t)
	ctx, cancel := context.WithCancel(context.Background())
	release := make(chan struct{})
	var held atomic.Int32
	hooks(t, func(op, rel string) {
		if op == "stat" && strings.HasPrefix(rel, "w") && strings.HasSuffix(rel, "f0.go") {
			if held.Add(1) == 4 {
				cancel()
			}
			<-release
		}
	}, nil)
	start := time.Now()
	_, err := w.Refresh(ctx)
	if err != context.Canceled {
		t.Fatalf("Refresh: %v, want context.Canceled", err)
	}
	if took := time.Since(start); took > 2*time.Second {
		t.Fatalf("took %v", took)
	}
	close(release)
	hooks(t, nil, nil)
	deadline := time.Now().Add(2 * time.Second)
	for openFDs(t) > base && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if n := openFDs(t); n > base {
		t.Fatalf("%d descriptors open after the walk, %d before", n, base)
	}
	if s := refreshed(t, w); len(s.Files) == 0 {
		t.Fatal("no files after the cancelled walk")
	}
}

// A deadline passing while several workers are mid-call ends the walk
// with the deadline's error at once.
func TestPwalkDeadlineManyMidCall(t *testing.T) {
	dir := pwalkTree(t)
	withWalk(t, 8, 64)
	w := openWS(t, dir)
	refreshed(t, w)
	release := make(chan struct{})
	defer close(release)
	hooks(t, func(op, rel string) {
		if op == "stat" && strings.HasPrefix(rel, "w") && strings.HasSuffix(rel, "f0.go") {
			<-release
		}
	}, nil)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	start := time.Now()
	_, err := w.Refresh(ctx)
	if err != context.DeadlineExceeded {
		t.Fatalf("Refresh: %v, want context.DeadlineExceeded", err)
	}
	if took := time.Since(start); took > 2*time.Second {
		t.Fatalf("took %v", took)
	}
}

// A panic in the walk's own code (here a hook outside the guarded calls,
// on a worker) is re-raised on Refresh's goroutine, as the serial walk's
// would be: the walk neither hangs nor kills the process, and the next
// walk is whole.
func TestPwalkPanicOutsideGuard(t *testing.T) {
	dir := pwalkTree(t)
	withWalk(t, 8, 4)
	w := openWS(t, dir)
	base := openFDs(t)
	hooks(t, nil, func(op, rel string) {
		if op == "open" && rel == "w05/s2" {
			panic("a walk bug")
		}
	})
	got := func() (r any) {
		defer func() { r = recover() }()
		w.Refresh(context.Background())
		return nil
	}()
	if got == nil {
		t.Fatal("no panic from Refresh")
	}
	hooks(t, nil, nil)
	// The jobs the panic abandoned close what they opened as they end,
	// which may be after Refresh returns; none is hung here.
	for deadline := time.Now().Add(time.Second); ; time.Sleep(2 * time.Millisecond) {
		n := openFDs(t)
		if n <= base {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("%d descriptors open a second after the walk, %d before", n, base)
		}
	}
	ser := openWS(t, dir)
	a, b := walkBoth(t, ser, w)
	a.Stats, b.Stats = Stats{}, Stats{}
	sameView(t, 0, a, b)
}

// openFDs is the number of this process's open descriptors below 4096.
func openFDs(*testing.T) int {
	n := 0
	for fd := 0; fd < 4096; fd++ {
		if _, err := unix.FcntlInt(uintptr(fd), unix.F_GETFD, 0); err == nil {
			n++
		}
	}
	return n
}

// The walk holds at most walkOpenDirs directories plus one chain open, on a
// tree wide and deep at once.
func TestPwalkOpenDirsBounded(t *testing.T) {
	dir := gitRepo(t)
	for i := 0; i < 30; i++ {
		p := filepath.Join(dir, fmt.Sprintf("t%02d", i))
		for j := 0; j < 12; j++ {
			p = filepath.Join(p, fmt.Sprintf("d%d", j))
			put(t, filepath.Join(p, "f.txt"), "x\n")
			put(t, filepath.Join(p, "side", "g.txt"), "y\n")
		}
	}
	const bound = 4
	withWalk(t, 8, bound)
	w := openWS(t, dir)
	base := openFDs(t)
	var mu sync.Mutex
	most := 0
	hooks(t, func(op, rel string) {
		if op != "stat" {
			return
		}
		n := openFDs(t) - base
		mu.Lock()
		most = max(most, n)
		mu.Unlock()
	}, nil)
	refreshed(t, w)
	// bound + a chain of 25 (t/d0..d11/side) + each worker's read and
	// listing descriptors + the hook's own.
	if limit := bound + 26 + 3*8 + 1; most > limit {
		t.Fatalf("%d descriptors open at once, want at most %d", most, limit)
	}
	t.Logf("at most %d descriptors open beyond the base", most)
}

// A directory removed while the walk runs: no crash, no error, nothing
// below it listed that is gone, and the next walk agrees with the serial
// one.
func TestPwalkDirectoryRemovedMidWalk(t *testing.T) {
	dir := pwalkTree(t)
	withWalk(t, 8, 64)
	w := openWS(t, dir)
	var once sync.Once
	hooks(t, nil, func(op, rel string) {
		if op == "stat" && strings.HasPrefix(rel, "w01/") {
			once.Do(func() { os.RemoveAll(filepath.Join(dir, "w07")) })
		}
	})
	if _, err := w.Refresh(context.Background()); err != nil {
		t.Fatal(err)
	}
	hooks(t, nil, nil)
	ser := openWS(t, dir)
	a, b := walkBoth(t, ser, w)
	a.Stats, b.Stats = Stats{}, Stats{}
	sameView(t, 0, a, b)
	for p := range b.Files {
		if strings.HasPrefix(p, "w07/") {
			t.Fatalf("%s listed after its directory was removed", p)
		}
	}
}

// KGZ_PWALK_TREE (a scratch worktree, e.g. a kubernetes clone): the
// parallel walk equals the serial one there, cold and warm, and the times.
func TestPwalkTree(t *testing.T) {
	root := os.Getenv("KGZ_PWALK_TREE")
	if root == "" {
		t.Skip("KGZ_PWALK_TREE not set")
	}
	ser, err := Open(context.Background(), root)
	if err != nil {
		t.Fatal(err)
	}
	par, _ := Open(context.Background(), root)
	var ts, tp []time.Duration
	for round := 0; round < 6; round++ {
		walkWorkers = 1
		t0 := time.Now()
		s1, err1 := ser.Refresh(context.Background())
		ts = append(ts, time.Since(t0))
		walkWorkers = 8
		t0 = time.Now()
		s2, err2 := par.Refresh(context.Background())
		tp = append(tp, time.Since(t0))
		a, b := viewOf(ser, s1, err1), viewOf(par, s2, err2)
		sameView(t, round, a, b)
	}
	walkWorkers = 8
	t.Logf("serial %v\nparallel %v (first: cold in this process)", ts, tp)
	sort.Slice(tp[1:], func(i, j int) bool { return tp[1+i] < tp[1+j] })
}

// KGZ_PWALK_TREE with KGZ_PWALK_TIME=w1,w2,...: for each worker count, a
// fresh workspace's first refresh and the median of ten warm ones.
func TestPwalkTreeTimes(t *testing.T) {
	root, spec := os.Getenv("KGZ_PWALK_TREE"), os.Getenv("KGZ_PWALK_TIME")
	if root == "" || spec == "" {
		t.Skip("KGZ_PWALK_TREE or KGZ_PWALK_TIME not set")
	}
	defer func(n int) { walkWorkers = n }(walkWorkers)
	for _, f := range strings.Split(spec, ",") {
		var n int
		fmt.Sscan(f, &n)
		walkWorkers = n
		w, err := Open(context.Background(), root)
		if err != nil {
			t.Fatal(err)
		}
		t0 := time.Now()
		if _, err := w.Refresh(context.Background()); err != nil {
			t.Fatal(err)
		}
		first := time.Since(t0)
		var warm []time.Duration
		for i := 0; i < 10; i++ {
			t0 = time.Now()
			if _, err := w.Refresh(context.Background()); err != nil {
				t.Fatal(err)
			}
			warm = append(warm, time.Since(t0))
		}
		sort.Slice(warm, func(i, j int) bool { return warm[i] < warm[j] })
		t.Logf("workers %2d: first %4d ms, warm median %3d ms (min %3d, max %3d)", n, first.Milliseconds(), warm[5].Milliseconds(), warm[0].Milliseconds(), warm[9].Milliseconds())
	}
}

// starvation is a tree and hooks on which pick() (a listing before a stat
// job, not in walk order) makes a walk on a mount whose stats never answer
// wait out many time limits, not one (Known bug [rare], the two
// TestZZPwalk3* shapes): hold(op, rel) is the walk's testHold.
type starvation struct {
	name string
	tree func(t *testing.T) string
	hold func(release <-chan struct{}) func(op, rel string)
}

var starvations = []starvation{
	{"listings behind later hung stats", func(t *testing.T) string {
		dir := gitRepo(t)
		put(t, filepath.Join(dir, ".git", "info", "exclude"), "*.ign\n")
		cur := dir
		for level := 0; level < 36; level++ {
			for j := 0; j < 40; j++ {
				put(t, filepath.Join(cur, fmt.Sprintf("z%02d", j), "f.txt"), "z\n")
			}
			cur = filepath.Join(cur, "a")
			for k := 0; k < 20; k++ {
				put(t, filepath.Join(cur, fmt.Sprintf("pad%02d.ign", k)), "")
			}
		}
		put(t, filepath.Join(cur, "leaf.txt"), "leaf\n")
		return dir
	}, func(release <-chan struct{}) func(op, rel string) {
		return func(op, rel string) {
			if op == "stat" {
				<-release
			}
		}
	}},
	{"stats behind later listings", func(t *testing.T) string {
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
		return dir
	}, func(release <-chan struct{}) func(op, rel string) {
		return func(op, rel string) {
			if op == "stat" {
				<-release
				return
			}
			if op == "readdir" && strings.HasPrefix(rel, "b") {
				time.Sleep(25 * time.Millisecond) // a slow mount's listing, under the limit
			}
		}
	}},
}

// THE GATE for a walk on a dead mount (the default 8 workers and 64 open
// directories): uncancelled, it gives up after one limit as the serial walk
// does, not after the later hung calls (walk-pick: jobs in walk order); and
// while it waits out that limit, a newer click (its context cancelled) and
// a Close (the window's context cancelled, reaching the walk and a caller
// waiting for the lock in RefreshAfter) end it at once; the lock is free
// after.
func TestPwalkGateCancelDuringStarvation(t *testing.T) {
	for _, sv := range starvations {
		t.Run(sv.name, func(t *testing.T) {
			dir := sv.tree(t)
			withWalk(t, 8, 64)
			w := openWS(t, dir)
			refreshed(t, w)
			old := gitobj.IOTimeout
			gitobj.IOTimeout = 300 * time.Millisecond
			t.Cleanup(func() { gitobj.IOTimeout = old })
			release := make(chan struct{})
			var once sync.Once
			t.Cleanup(func() { once.Do(func() { close(release) }) })
			hooks(t, sv.hold(release), nil)

			// Uncancelled, the walk gives up after one limit, as the serial
			// walk does (before walk-pick: 3 to 20 limits).
			start := time.Now()
			if _, err := w.Refresh(context.Background()); !errors.Is(err, gitobj.ErrTimeout) {
				t.Fatalf("uncancelled: %v, want ErrTimeout", err)
			}
			starved := time.Since(start)
			if starved < gitobj.IOTimeout || starved > 3*gitobj.IOTimeout/2 {
				t.Fatalf("the uncancelled walk took %v, want about one limit (%v)", starved, gitobj.IOTimeout)
			}
			t.Logf("uncancelled: %v (limit %v)", starved, gitobj.IOTimeout)
			// A pause between walks. The calls it abandoned stay blocked in
			// the hold until release (the test's cleanup), not until after it.
			time.Sleep(gitobj.IOTimeout)

			const bound = 40 * time.Millisecond // well under the rest of the limit
			for _, tc := range []struct {
				name string
				run  func(ctx context.Context) error
			}{
				{"newer click", func(ctx context.Context) error { _, err := w.Refresh(ctx); return err }},
				{"close", func(ctx context.Context) error {
					// One walk holds the lock, a second caller waits for it:
					// Close cancels both.
					walked := make(chan error, 1)
					go func() { _, err := w.Refresh(ctx); walked <- err }()
					time.Sleep(5 * time.Millisecond)
					_, err := w.RefreshAfter(ctx, time.Now())
					if werr := <-walked; !errors.Is(werr, context.Canceled) {
						return werr
					}
					return err
				}},
			} {
				t.Run(tc.name, func(t *testing.T) {
					// The cancel comes a fifth of the way into the hung call's
					// limit.
					ctx, cancel := context.WithCancel(context.Background())
					defer cancel()
					var cancelledAt atomic.Int64
					go func() {
						time.Sleep(gitobj.IOTimeout / 5)
						cancelledAt.Store(time.Now().UnixNano())
						cancel()
					}()
					err := tc.run(ctx)
					at := cancelledAt.Load()
					if at == 0 {
						t.Fatalf("ended before the cancel: %v", err)
					}
					after := time.Since(time.Unix(0, at))
					if !errors.Is(err, context.Canceled) {
						t.Fatalf("%v, want context.Canceled", err)
					}
					if after > bound {
						t.Fatalf("returned %v after the cancel, want within %v (uncancelled: %v)", after, bound, starved)
					}
					t.Logf("returned %v after the cancel", after)
					if !w.mu.TryLock() {
						t.Fatal("the workspace lock is still held after the cancelled walk returned")
					}
					w.mu.Unlock()
				})
			}
		})
	}
}

// Reads hang while stats and listings answer (online-only cloud files
// while offline): on a chain 24 deep with a changed z.txt at each level,
// which in walk order comes after the level's a/, the serial walk goes
// down the chain and gives up at the deepest read, after one limit. The
// parallel walk must too, not hold its workers in later reads while
// earlier listings wait (a stat job's reads were ranked by its directory).
func TestPwalkHungReadsDoNotStarveEarlierListings(t *testing.T) {
	dir := gitRepo(t)
	const depth = 24
	cur := dir
	var zs []string
	for level := 0; level < depth; level++ {
		zs = append(zs, filepath.Join(cur, "z.txt"))
		put(t, zs[level], "z\n")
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
		for _, z := range zs { // changed since the last walk: each is read
			put(t, z, fmt.Sprintf("z %d %d\n", round, n))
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
	if took[8] > 2*limit {
		t.Fatalf("hung reads on a chain %d deep: serial %v, parallel %v (limit %v)", depth, took[1], took[8], limit)
	}
}
