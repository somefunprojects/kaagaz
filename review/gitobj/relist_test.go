package gitobj

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
)

type countingSupplier struct {
	Supplier
	lists     atomic.Int32
	packOpens atomic.Int32
}

func (c *countingSupplier) List(dir string) ([]string, error) {
	if dir == "pack" {
		c.lists.Add(1)
	}
	return c.Supplier.List(dir)
}

func (c *countingSupplier) Open(name string) (File, error) {
	if strings.HasPrefix(name, "pack/") {
		c.packOpens.Add(1)
	}
	return c.Supplier.Open(name)
}

// TestRelistTrulyMissingCostsOneRelist verifies that a truly absent object
// remains ErrMissing / Has=false, triggers one pack re-list, and reopens zero
// packs when pack/ is unchanged.
func TestRelistTrulyMissingCostsOneRelist(t *testing.T) {
	needGit(t)
	dir := t.TempDir()
	git(t, dir, nil, "init", "-q", "-b", "main")
	os.WriteFile(filepath.Join(dir, "a.txt"), []byte("alpha\n"), 0o644)
	git(t, dir, nil, "add", "-A")
	git(t, dir, nil, "commit", "-q", "-m", "c1")
	git(t, dir, nil, "repack", "-q", "-a", "-d")
	git(t, dir, nil, "prune-packed")
	aID := strings.TrimSpace(string(git(t, dir, nil, "rev-parse", "HEAD:a.txt")))

	sup := &countingSupplier{Supplier: DirSupplier{Dir: filepath.Join(dir, ".git", "objects")}}
	s := NewStore(SHA1, Limits{}, nil, sup)
	defer s.Close()

	if typ, _, err := s.Read(aID); err != nil || typ != "blob" {
		t.Fatalf("initial read: %q %v", typ, err)
	}
	if got := sup.lists.Load(); got != 1 {
		t.Fatalf("initial List(pack) count = %d, want 1", got)
	}
	initialOpens := sup.packOpens.Load()

	gone := strings.Repeat("f", 40)
	if _, _, err := s.Read(gone); !errors.Is(err, ErrMissing) {
		t.Fatalf("Read(gone) = %v, want ErrMissing", err)
	}
	if got := sup.lists.Load(); got != 2 {
		t.Fatalf("List(pack) count after one miss = %d, want 2 (1 initial + 1 re-list)", got)
	}
	if got := sup.packOpens.Load(); got != initialOpens {
		t.Fatalf("pack opens after unchanged re-list = %d, want %d (no reopen)", got, initialOpens)
	}
	if s.Has(gone) {
		t.Fatal("Has(gone) = true, want false")
	}
	if got := sup.lists.Load(); got != 3 {
		t.Fatalf("List(pack) count after Has(gone) = %d, want 3", got)
	}
	if got := sup.packOpens.Load(); got != initialOpens {
		t.Fatalf("pack opens after Has(gone) unchanged re-list = %d, want %d (no reopen)", got, initialOpens)
	}
}

// TestRelistConcurrentReadersDuringRepack exercises concurrent Read and Has
// goroutines across two back-to-back real git repacks on a single Store.
func TestRelistConcurrentReadersDuringRepack(t *testing.T) {
	needGit(t)
	dir := t.TempDir()
	git(t, dir, nil, "init", "-q", "-b", "main")

	type blob struct {
		id   string
		want []byte
	}
	var batch1 []blob
	for i := range 8 {
		body := []byte(fmt.Sprintf("batch1 file %d content\n", i))
		os.WriteFile(filepath.Join(dir, fmt.Sprintf("a%d.txt", i)), body, 0o644)
	}
	git(t, dir, nil, "add", "-A")
	git(t, dir, nil, "commit", "-q", "-m", "c1")
	for i := range 8 {
		id := strings.TrimSpace(string(git(t, dir, nil, "rev-parse", fmt.Sprintf("HEAD:a%d.txt", i))))
		batch1 = append(batch1, blob{id: id, want: git(t, dir, nil, "cat-file", "blob", id)})
	}

	s := OpenRepo(nil, filepath.Join(dir, ".git")).Store(SHA1, Limits{})
	defer s.Close()
	if _, _, err := s.Read(batch1[0].id); err != nil {
		t.Fatalf("warm read: %v", err)
	}

	var stop atomic.Bool
	var wg sync.WaitGroup
	for g := range 12 {
		wg.Add(1)
		go func(g int) {
			defer wg.Done()
			for !stop.Load() {
				b := batch1[g%len(batch1)]
				if !s.Has(b.id) {
					t.Errorf("Has(%s) = false during repack", b.id)
					return
				}
				typ, got, err := s.Read(b.id)
				if err != nil || typ != "blob" || !bytes.Equal(got, b.want) {
					t.Errorf("Read(%s) = (%q, %d bytes, %v), want blob %d bytes", b.id, typ, len(got), err, len(b.want))
					return
				}
			}
		}(g)
	}

	// First real repack while readers are active.
	git(t, dir, nil, "repack", "-q", "-a", "-d")
	git(t, dir, nil, "prune-packed")

	// Add a second batch of loose commits and immediately repack again
	// (tests back-to-back repacks without waiting for any cooldown).
	var batch2 []blob
	for i := range 4 {
		body := []byte(fmt.Sprintf("batch2 file %d content\n", i))
		os.WriteFile(filepath.Join(dir, fmt.Sprintf("b%d.txt", i)), body, 0o644)
	}
	git(t, dir, nil, "add", "-A")
	git(t, dir, nil, "commit", "-q", "-m", "c2")
	for i := range 4 {
		id := strings.TrimSpace(string(git(t, dir, nil, "rev-parse", fmt.Sprintf("HEAD:b%d.txt", i))))
		batch2 = append(batch2, blob{id: id, want: git(t, dir, nil, "cat-file", "blob", id)})
	}
	git(t, dir, nil, "repack", "-q", "-a", "-d")
	git(t, dir, nil, "prune-packed")

	for _, b := range batch2 {
		if !s.Has(b.id) {
			t.Errorf("Has(%s) = false after second repack", b.id)
		}
		typ, got, err := s.Read(b.id)
		if err != nil || typ != "blob" || !bytes.Equal(got, b.want) {
			t.Errorf("Read(%s) after second repack = (%q, %d bytes, %v)", b.id, typ, len(got), err)
		}
	}

	stop.Store(true)
	wg.Wait()
}

type hookedFile struct {
	File
	onRead  func(off int64)
	onClose func()
}

func (f *hookedFile) ReadAt(p []byte, off int64) (int, error) {
	if f.onRead != nil {
		f.onRead(off)
	}
	return f.File.ReadAt(p, off)
}

func (f *hookedFile) Close() error {
	err := f.File.Close()
	if f.onClose != nil {
		f.onClose()
	}
	return err
}

type hookSupplier struct {
	Supplier
	mu       sync.Mutex
	wrapOpen func(name string, f File) File
}

func (h *hookSupplier) Open(name string) (File, error) {
	f, err := h.Supplier.Open(name)
	if err != nil {
		return nil, err
	}
	h.mu.Lock()
	fn := h.wrapOpen
	h.mu.Unlock()
	if fn != nil {
		return fn(name, f), nil
	}
	return f, nil
}

// TestRelistPackDeletedMidReadClosesSafely verifies that when a repack deletes
// an old pack and another reader triggers a re-list while a first reader is
// mid-ReadAt on the old pack, the old handle stays open until the in-flight
// reader finishes, succeeds on the unlinked handle, and closes immediately once
// the reader releases it.
func TestRelistPackDeletedMidReadClosesSafely(t *testing.T) {
	needGit(t)
	dir := t.TempDir()
	git(t, dir, nil, "init", "-q", "-b", "main")
	os.WriteFile(filepath.Join(dir, "f0.txt"), []byte("zero\n"), 0o644)
	os.WriteFile(filepath.Join(dir, "f1.txt"), []byte("one-mid-read-payload\n"), 0o644)
	git(t, dir, nil, "add", "-A")
	git(t, dir, nil, "commit", "-q", "-m", "c1")
	git(t, dir, nil, "repack", "-q", "-a", "-d")
	git(t, dir, nil, "prune-packed")

	b0 := strings.TrimSpace(string(git(t, dir, nil, "rev-parse", "HEAD:f0.txt")))
	b1 := strings.TrimSpace(string(git(t, dir, nil, "rev-parse", "HEAD:f1.txt")))
	want1 := git(t, dir, nil, "cat-file", "blob", b1)

	inRead := make(chan struct{})
	releaseRead := make(chan struct{})
	var pauseArmed atomic.Bool
	var pauseOnce sync.Once
	var oldPackClosed atomic.Int32
	var oldIdxClosed atomic.Int32

	hs := &hookSupplier{
		Supplier: DirSupplier{Dir: filepath.Join(dir, ".git", "objects")},
	}
	var firstPackName string
	hs.wrapOpen = func(name string, f File) File {
		if strings.HasPrefix(name, "pack/") && strings.HasSuffix(name, ".pack") && firstPackName == "" {
			firstPackName = name
			return &hookedFile{
				File: f,
				onRead: func(off int64) {
					if off >= 12 && pauseArmed.Load() {
						pauseOnce.Do(func() {
							close(inRead)
							<-releaseRead
						})
					}
				},
				onClose: func() { oldPackClosed.Add(1) },
			}
		}
		if strings.HasPrefix(name, "pack/") && strings.HasSuffix(name, ".idx") && firstPackName == "" {
			return &hookedFile{
				File:    f,
				onClose: func() { oldIdxClosed.Add(1) },
			}
		}
		return f
	}

	s := NewStore(SHA1, Limits{}, nil, hs)
	defer s.Close()

	// Warm initial pack (pack1).
	if _, _, err := s.Read(b0); err != nil {
		t.Fatalf("warm read b0: %v", err)
	}
	hs.mu.Lock()
	hs.wrapOpen = nil
	hs.mu.Unlock()
	if firstPackName == "" {
		t.Fatal("fixture: expected pack1 to be opened")
	}

	// Arm pause and start reader R1 reading b1 from pack1.
	pauseArmed.Store(true)
	type readRes struct {
		typ  string
		data []byte
		err  error
	}
	r1Done := make(chan readRes, 1)
	go func() {
		typ, data, err := s.Read(b1)
		r1Done <- readRes{typ, data, err}
	}()
	<-inRead

	// While R1 is paused inside pack1.data.ReadAt, commit f2 and repack -ad,
	// deleting pack1 from disk and writing pack2.
	os.WriteFile(filepath.Join(dir, "f2.txt"), []byte("two-in-new-pack\n"), 0o644)
	git(t, dir, nil, "add", "-A")
	git(t, dir, nil, "commit", "-q", "-m", "c2")
	b2 := strings.TrimSpace(string(git(t, dir, nil, "rev-parse", "HEAD:f2.txt")))
	want2 := git(t, dir, nil, "cat-file", "blob", b2)
	git(t, dir, nil, "repack", "-q", "-a", "-d")
	git(t, dir, nil, "prune-packed")

	if _, err := os.Stat(filepath.Join(dir, ".git", "objects", firstPackName)); err == nil {
		t.Fatal("fixture: old pack was not deleted by repack")
	}

	// Reader R2 misses on b2, triggers a re-list, and installs pack2 while R1
	// is still mid-read on pack1.
	if typ, got, err := s.Read(b2); err != nil || typ != "blob" || !bytes.Equal(got, want2) {
		close(releaseRead)
		t.Fatalf("R2 Read(b2) = (%q, %d bytes, %v), want blob %d bytes", typ, len(got), err, len(want2))
	}

	// pack1 handles MUST NOT be closed while R1 is still reading from pack1.
	if oldPackClosed.Load() != 0 || oldIdxClosed.Load() != 0 {
		close(releaseRead)
		t.Fatalf("replaced pack closed while reader mid-use (pack=%d idx=%d)", oldPackClosed.Load(), oldIdxClosed.Load())
	}

	// Let R1 finish; it must succeed on its open unlinked handle, and
	// Store.Close must close the replaced pack handles.
	close(releaseRead)
	r1 := <-r1Done
	if r1.err != nil || r1.typ != "blob" || !bytes.Equal(r1.data, want1) {
		t.Fatalf("R1 Read(b1) = (%q, %d bytes, %v), want blob %d bytes", r1.typ, len(r1.data), r1.err, len(want1))
	}
	s.Close()
	if oldPackClosed.Load() != 1 || oldIdxClosed.Load() != 1 {
		t.Fatalf("replaced pack not closed on Store.Close (pack=%d idx=%d)", oldPackClosed.Load(), oldIdxClosed.Load())
	}
}

// TestRelistMultiPackIndex verifies that mid-load repacks writing and expiring
// a multi-pack-index (plus git maintenance loose-objects) are handled cleanly.
func TestRelistMultiPackIndex(t *testing.T) {
	needGit(t)
	dir := t.TempDir()
	git(t, dir, nil, "init", "-q", "-b", "main")
	os.WriteFile(filepath.Join(dir, "a.txt"), []byte("alpha\n"), 0o644)
	os.WriteFile(filepath.Join(dir, "b.txt"), []byte("bravo\n"), 0o644)
	git(t, dir, nil, "add", "-A")
	git(t, dir, nil, "commit", "-q", "-m", "c1")
	aID := strings.TrimSpace(string(git(t, dir, nil, "rev-parse", "HEAD:a.txt")))
	bID := strings.TrimSpace(string(git(t, dir, nil, "rev-parse", "HEAD:b.txt")))
	wantB := git(t, dir, nil, "cat-file", "blob", bID)

	s := OpenRepo(nil, filepath.Join(dir, ".git")).Store(SHA1, Limits{})
	defer s.Close()
	if _, _, err := s.Read(aID); err != nil {
		t.Fatalf("warm read: %v", err)
	}

	// Repack with multi-pack-index.
	git(t, dir, nil, "repack", "-q", "-a", "-d", "--write-midx")
	git(t, dir, nil, "prune-packed")
	if _, err := os.Stat(filepath.Join(dir, ".git", "objects", "pack", "multi-pack-index")); err != nil {
		t.Fatalf("fixture: multi-pack-index not written: %v", err)
	}
	if !s.Has(bID) {
		t.Fatalf("Has(%s) = false after repack --write-midx", bID)
	}
	if typ, got, err := s.Read(bID); err != nil || typ != "blob" || !bytes.Equal(got, wantB) {
		t.Fatalf("Read(%s) after repack --write-midx = (%q, %v)", bID, typ, err)
	}

	// Second commit packed via git maintenance loose-objects, then midx repack+expire.
	os.WriteFile(filepath.Join(dir, "c.txt"), []byte("charlie\n"), 0o644)
	git(t, dir, nil, "add", "-A")
	git(t, dir, nil, "commit", "-q", "-m", "c2")
	cID := strings.TrimSpace(string(git(t, dir, nil, "rev-parse", "HEAD:c.txt")))
	wantC := git(t, dir, nil, "cat-file", "blob", cID)

	git(t, dir, nil, "maintenance", "run", "--task=loose-objects")
	if !s.Has(cID) {
		t.Fatalf("Has(%s) = false after git maintenance loose-objects", cID)
	}
	if typ, got, err := s.Read(cID); err != nil || typ != "blob" || !bytes.Equal(got, wantC) {
		t.Fatalf("Read(%s) after git maintenance loose-objects = (%q, %v)", cID, typ, err)
	}

	git(t, dir, nil, "multi-pack-index", "write")
	git(t, dir, nil, "multi-pack-index", "repack", "--batch-size=0")
	git(t, dir, nil, "multi-pack-index", "expire")

	for _, tc := range []struct {
		id   string
		want []byte
	}{{bID, wantB}, {cID, wantC}} {
		if !s.Has(tc.id) {
			t.Fatalf("Has(%s) = false after midx repack+expire", tc.id)
		}
		if typ, got, err := s.Read(tc.id); err != nil || typ != "blob" || !bytes.Equal(got, tc.want) {
			t.Fatalf("Read(%s) after midx repack+expire = (%q, %v)", tc.id, typ, err)
		}
	}
}
