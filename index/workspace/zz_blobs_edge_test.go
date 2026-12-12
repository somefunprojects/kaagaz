package workspace

import (
	"bytes"
	"context"
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"unsafe"

	"github.com/somefunprojects/kaagaz/index/internal/fixture"
	"github.com/somefunprojects/kaagaz/internal/diskguard"
)

// TestBlobsEmptyHugeManyTiny covers boundary file sizes and counts:
// empty files, MaxFile / MaxFile+1 files, and hundreds of tiny identical files.
func TestBlobsEmptyHugeManyTiny(t *testing.T) {
	tmp := t.TempDir()
	tinyBody := "tiny\n"
	hugeBody := string(bytes.Repeat([]byte("H"), MaxFile))
	overBody := string(bytes.Repeat([]byte("O"), MaxFile+1))

	files := map[string]string{
		"empty.txt": "",
		"huge.bin":  hugeBody,
		"over.bin":  overBody,
	}
	const tinyCount = 300
	for i := range tinyCount {
		files[fmt.Sprintf("tiny/f%03d.txt", i)] = tinyBody
	}

	w1 := blobRepo(t, filepath.Join(tmp, "w1"), files)
	w2 := blobRepo(t, filepath.Join(tmp, "w2"), files)
	s1 := mustRefresh(t, w1)
	s2 := mustRefresh(t, w2)

	// over.bin must be skipped as TooLarge and never stored.
	if len(s1.Skipped.TooLarge) != 1 || s1.Skipped.TooLarge[0] != "over.bin" {
		t.Fatalf("TooLarge = %v, want [over.bin]", s1.Skipped.TooLarge)
	}
	if _, ok := s1.Content("over.bin"); ok {
		t.Fatal("over.bin had content despite exceeding MaxFile")
	}
	overSum := Blob(sha256.Sum256([]byte(overBody)))
	if storeHas(overSum) {
		t.Fatal("MaxFile+1 blob entered store")
	}

	// huge.bin (MaxFile) must be shared across w1 and w2.
	h1, ok1 := s1.Content("huge.bin")
	h2, ok2 := s2.Content("huge.bin")
	if !ok1 || !ok2 || len(h1) != MaxFile || len(h2) != MaxFile {
		t.Fatalf("huge.bin ok=(%v,%v) len=(%d,%d)", ok1, ok2, len(h1), len(h2))
	}
	if unsafe.SliceData(h1) != unsafe.SliceData(h2) {
		t.Fatal("huge.bin not shared between workspaces")
	}

	// Empty file must be present with valid hash and zero length.
	e1, ok := s1.Content("empty.txt")
	if !ok || len(e1) != 0 {
		t.Fatalf("empty.txt ok=%v len=%d", ok, len(e1))
	}
	emptySum := Blob(sha256.Sum256(nil))
	if s1.Files["empty.txt"] != emptySum || s2.Files["empty.txt"] != emptySum {
		t.Fatalf("empty.txt hash mismatch: %x vs %x", s1.Files["empty.txt"], s2.Files["empty.txt"])
	}

	// All 300 tiny identical files across both workspaces must share one backing slice.
	t0, ok := s1.Content("tiny/f000.txt")
	if !ok || string(t0) != tinyBody {
		t.Fatalf("tiny/f000.txt ok=%v got=%q", ok, t0)
	}
	tinyPtr := unsafe.SliceData(t0)
	for i := range tinyCount {
		p := fmt.Sprintf("tiny/f%03d.txt", i)
		for idx, s := range []*Snapshot{s1, s2} {
			got, ok := s.Content(p)
			if !ok || string(got) != tinyBody {
				t.Fatalf("s%d %s: ok=%v got=%q", idx+1, p, ok, got)
			}
			if unsafe.SliceData(got) != tinyPtr {
				t.Fatalf("s%d %s did not share tiny blob backing slice", idx+1, p)
			}
		}
	}

	hugeSum := Blob(sha256.Sum256([]byte(hugeBody)))
	tinySum := Blob(sha256.Sum256([]byte(tinyBody)))
	runtime.KeepAlive(w1)
	runtime.KeepAlive(w2)
	runtime.KeepAlive(s1)
	runtime.KeepAlive(s2)
	w1, w2, s1, s2 = nil, nil, nil, nil
	waitGone(t, hugeSum, tinySum, emptySum)
}

// TestBlobsEditBackToIdentical edits a file in one worktree to a new value and
// then back to the original content, checking re-interning and cleanup.
func TestBlobsEditBackToIdentical(t *testing.T) {
	tmp := t.TempDir()
	v1 := fmt.Sprintf("package p // v1 %d\n", time.Now().UnixNano())
	v2 := fmt.Sprintf("package p // v2 %d\n", time.Now().UnixNano())
	sum1 := Blob(sha256.Sum256([]byte(v1)))
	sum2 := Blob(sha256.Sum256([]byte(v2)))

	dirA := filepath.Join(tmp, "a")
	dirB := filepath.Join(tmp, "b")
	a := blobRepo(t, dirA, map[string]string{"a.go": v1})
	b := blobRepo(t, dirB, map[string]string{"a.go": v1})
	sa1 := mustRefresh(t, a)
	sb := mustRefresh(t, b)

	cA1 := content(t, sa1, "a.go")
	cB := content(t, sb, "a.go")
	if unsafe.SliceData(cA1) != unsafe.SliceData(cB) {
		t.Fatal("initial identical files not shared")
	}

	// Edit A -> v2.
	fixture.Write(t, dirA, map[string]string{"a.go": v2})
	fixture.Age(t, dirA)
	sa2 := mustRefresh(t, a)
	if got := string(content(t, sa2, "a.go")); got != v2 {
		t.Fatalf("sa2 = %q, want v2", got)
	}
	if got := string(content(t, sb, "a.go")); got != v1 {
		t.Fatalf("sb mutated to %q", got)
	}
	if !storeHas(sum1) || !storeHas(sum2) {
		t.Fatalf("expected both sum1(%v) and sum2(%v) in store", storeHas(sum1), storeHas(sum2))
	}

	// Edit A back to v1; drop sa1 and sa2 so only a's new snapshot + b hold v1.
	fixture.Write(t, dirA, map[string]string{"a.go": v1})
	fixture.Age(t, dirA)
	sa3 := mustRefresh(t, a)
	cA3 := content(t, sa3, "a.go")
	if unsafe.SliceData(cA3) != unsafe.SliceData(cB) {
		t.Fatal("file edited back to identical content was not re-interned to shared blob")
	}

	sa1, sa2 = nil, nil
	waitGone(t, sum2)
	if !storeHas(sum1) {
		t.Fatal("v1 was dropped even though a and b still hold it")
	}

	runtime.KeepAlive(a)
	runtime.KeepAlive(b)
	runtime.KeepAlive(sa3)
	runtime.KeepAlive(sb)
	a, b, sa3, sb = nil, nil, nil, nil
	waitGone(t, sum1)
}

// TestBlobsChangingOnDiskDuringRead mutates a file concurrently while Refresh
// reads and hashes it, asserting that every snapshot's stored Blob hash matches
// the SHA-256 of its stored bytes.
func TestBlobsChangingOnDiskDuringRead(t *testing.T) {
	tmp := t.TempDir()
	dir := filepath.Join(tmp, "w")
	w := blobRepo(t, dir, map[string]string{"race.txt": "init\n"})
	target := filepath.Join(dir, "race.txt")

	var stop atomic.Bool
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for i := 0; !stop.Load(); i++ {
			payload := fmt.Sprintf("version-%d-%s\n", i, bytes.Repeat([]byte{'A' + byte(i%26)}, 1024*(1+i%4)))
			_ = os.WriteFile(target, []byte(payload), 0o644)
		}
	}()

	for range 25 {
		s, err := w.Refresh(context.Background())
		if err != nil {
			stop.Store(true)
			wg.Wait()
			t.Fatalf("Refresh: %v", err)
		}
		got, ok := s.Content("race.txt")
		if !ok {
			stop.Store(true)
			wg.Wait()
			t.Fatal("race.txt missing from snapshot")
		}
		wantHash := Blob(sha256.Sum256(got))
		if s.Files["race.txt"] != wantHash {
			stop.Store(true)
			wg.Wait()
			t.Fatalf("stored hash %x != sha256(stored bytes) %x", s.Files["race.txt"], wantHash)
		}
	}
	stop.Store(true)
	wg.Wait()
}

// TestBlobsSnapshotKeepsEntryAfterWorkspaceRefreshAndFolderSharing verifies
// that an old snapshot retains its blob across workspace deletion/refresh until
// the snapshot itself is dropped, and OpenFolder shares blobs with Open.
func TestBlobsSnapshotKeepsEntryAfterWorkspaceRefreshAndFolderSharing(t *testing.T) {
	tmp := t.TempDir()
	text := fmt.Sprintf("package life // %d\n", time.Now().UnixNano())
	sum := Blob(sha256.Sum256([]byte(text)))

	dirGit := filepath.Join(tmp, "gitwt")
	wGit := blobRepo(t, dirGit, map[string]string{"x.go": text})
	sGit := mustRefresh(t, wGit)

	dirPlain := filepath.Join(tmp, "plain")
	fixture.Write(t, dirPlain, map[string]string{"x.go": text})
	fixture.Age(t, dirPlain)
	wPlain, err := OpenFolder(dirPlain, Limits{})
	if err != nil {
		t.Fatal(err)
	}
	sPlain := mustRefresh(t, wPlain)

	if unsafe.SliceData(content(t, sGit, "x.go")) != unsafe.SliceData(content(t, sPlain, "x.go")) {
		t.Fatal("OpenFolder and Open did not share identical blob")
	}

	// Delete x.go from gitwt and refresh: wGit.content drops it, wPlain dropped,
	// but sGit still refers to it so the store must keep it.
	if err := os.Remove(filepath.Join(dirGit, "x.go")); err != nil {
		t.Fatal(err)
	}
	sGit2 := mustRefresh(t, wGit)
	if _, ok := sGit2.Content("x.go"); ok {
		t.Fatal("deleted file still in sGit2")
	}
	wPlain, sPlain = nil, nil
	runtime.GC()
	time.Sleep(30 * time.Millisecond)
	if !storeHas(sum) {
		t.Fatal("blob freed while old snapshot sGit still holds it")
	}
	if got := string(content(t, sGit, "x.go")); got != text {
		t.Fatalf("sGit content changed to %q", got)
	}

	runtime.KeepAlive(wGit)
	runtime.KeepAlive(sGit)
	runtime.KeepAlive(sGit2)
	wGit, sGit, sGit2 = nil, nil, nil
	waitGone(t, sum)
}

// TestBlobsFastPathRefreshKeepsStoreShared verifies that a workspace taking
// the stat fast path on a second Refresh keeps its blob shared with a newly
// opened second workspace.
func TestBlobsFastPathRefreshKeepsStoreShared(t *testing.T) {
	tmp := t.TempDir()
	text := fmt.Sprintf("package fast // %d\n", time.Now().UnixNano())
	w1 := blobRepo(t, filepath.Join(tmp, "w1"), map[string]string{"a.go": text})
	_ = mustRefresh(t, w1)
	before := w1.Stats().Hashed
	s1 := mustRefresh(t, w1)
	if w1.Stats().Hashed != before {
		t.Fatalf("second refresh hashed %d files, want 0 new hashes", w1.Stats().Hashed-before)
	}
	w2 := blobRepo(t, filepath.Join(tmp, "w2"), map[string]string{"a.go": text})
	s2 := mustRefresh(t, w2)
	if unsafe.SliceData(content(t, s1, "a.go")) != unsafe.SliceData(content(t, s2, "a.go")) {
		t.Fatal("fast-path refresh did not remain shared with second workspace")
	}
}

// TestBlobsCollapsedFolderDropsStoreEntry verifies that blobs read during an
// early collapse pass and dropped by wk.drop are not retained by Workspace or store.
func TestBlobsCollapsedFolderDropsStoreEntry(t *testing.T) {
	dir := gitRepo(t)
	kept := fmt.Sprintf("package kept // %d\n", time.Now().UnixNano())
	dropped := fmt.Sprintf("dropped untracked // %d\n", time.Now().UnixNano())
	put(t, filepath.Join(dir, "kept.go"), kept)
	git(t, dir, "add", "kept.go")
	git(t, dir, "commit", "-q", "-m", "init")
	oldIndex(t, dir)

	for i := range CollapseOver + 5 {
		put(t, filepath.Join(dir, "gen", fmt.Sprintf("u%04d.txt", i)), dropped)
	}
	w := openWS(t, dir)
	s := refreshed(t, w)
	if len(s.Skipped.Collapsed) != 1 || s.Skipped.Collapsed[0].Dir != "gen" {
		t.Fatalf("Collapsed = %+v, want [gen]", s.Skipped.Collapsed)
	}
	droppedSum := Blob(sha256.Sum256([]byte(dropped)))
	keptSum := Blob(sha256.Sum256([]byte(kept)))
	waitGone(t, droppedSum)
	if !storeHas(keptSum) {
		t.Fatal("keptSum was dropped while workspace still holds it")
	}
	runtime.KeepAlive(w)
	runtime.KeepAlive(s)
}

// TestBlobsReadMethodsDoNotTouchDisk checks R102: reading snapshot contents,
// paths, and Workspace.Last does zero disk I/O (safe if called on host thread).
func TestBlobsReadMethodsDoNotTouchDisk(t *testing.T) {
	tmp := t.TempDir()
	w := blobRepo(t, filepath.Join(tmp, "r"), map[string]string{"a.go": "package a\n"})
	s := mustRefresh(t, w)

	var hits []string
	var mu sync.Mutex
	unsub := diskguard.Observe(func(op, path string) {
		mu.Lock()
		hits = append(hits, op+":"+path)
		mu.Unlock()
	})
	defer unsub()

	func() {
		defer diskguard.UI("TestBlobsReadMethodsDoNotTouchDisk")()
		if got := w.Last(); got != s {
			t.Fatalf("Last() = %v, want %v", got, s)
		}
		_ = s.Paths()
		_, _ = s.Content("a.go")
	}()

	mu.Lock()
	defer mu.Unlock()
	if len(hits) != 0 {
		t.Fatalf("disk calls during UI-marked read methods: %+v", hits)
	}
}

func waitGone(t *testing.T, sums ...Blob) {
	t.Helper()
	for end := time.Now().Add(4 * time.Second); time.Now().Before(end); {
		runtime.GC()
		anyLeft := false
		for _, s := range sums {
			if storeHas(s) {
				anyLeft = true
				break
			}
		}
		if !anyLeft {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	for _, s := range sums {
		if storeHas(s) {
			t.Fatalf("blob %x still in store after all references were dropped", s[:6])
		}
	}
}
