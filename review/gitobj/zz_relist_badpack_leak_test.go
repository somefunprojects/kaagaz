package gitobj

import (
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

type trackedFile struct {
	File
	openHandles *atomic.Int32
	closed      atomic.Bool
}

func (f *trackedFile) Close() error {
	if f.closed.CompareAndSwap(false, true) {
		f.openHandles.Add(-1)
	}
	return f.File.Close()
}

type trackingSupplier struct {
	Supplier
	packOpens   atomic.Int32
	openHandles atomic.Int32
}

func (s *trackingSupplier) Open(name string) (File, error) {
	f, err := s.Supplier.Open(name)
	if err != nil {
		return nil, err
	}
	if strings.HasPrefix(name, "pack/") {
		s.packOpens.Add(1)
		s.openHandles.Add(1)
		return &trackedFile{File: f, openHandles: &s.openHandles}, nil
	}
	return f, nil
}

// TestZZRelistBadPackUnchangedDirReopensAndLeaksFDs verifies that when pack/
// contains a corrupt/bad pack (e.g. a truncated .pack or orphan .idx) and
// pack/ does not change across misses, relistPacks returns at once without
// re-opening all packs and accumulating unclosed handles in supState.old.
func TestZZRelistBadPackUnchangedDirReopensAndLeaksFDs(t *testing.T) {
	needGit(t)
	for _, kind := range []string{"truncated_pack_header", "orphan_idx"} {
		t.Run(kind, func(t *testing.T) {
			dir := t.TempDir()
			git(t, dir, nil, "init", "-q", "-b", "main")
			os.WriteFile(filepath.Join(dir, "a.txt"), []byte("alpha\n"), 0o644)
			git(t, dir, nil, "add", "-A")
			git(t, dir, nil, "commit", "-q", "-m", "c1")
			git(t, dir, nil, "repack", "-q", "-a", "-d")
			git(t, dir, nil, "prune-packed")
			aID := strings.TrimSpace(string(git(t, dir, nil, "rev-parse", "HEAD:a.txt")))

			packDir := filepath.Join(dir, ".git", "objects", "pack")
			// Add a corrupt/incomplete second pack in pack/.
			os.WriteFile(filepath.Join(packDir, "pack-zzbad.idx"), []byte("bad"), 0o644)
			if kind == "truncated_pack_header" {
				os.WriteFile(filepath.Join(packDir, "pack-zzbad.pack"), []byte("PA"), 0o644)
			}

			sup := &trackingSupplier{Supplier: DirSupplier{Dir: filepath.Join(dir, ".git", "objects")}}
			s := NewStore(SHA1, Limits{}, nil, sup)

			// Warm on the healthy pack.
			if typ, _, err := s.Read(aID); err != nil || typ != "blob" {
				s.Close()
				t.Fatalf("warm read: %q %v", typ, err)
			}
			initialOpens := sup.packOpens.Load()
			initialLive := sup.openHandles.Load()

			// Repeated misses while pack/ is completely unchanged must not
			// re-open packs or accumulate unclosed file handles in st.old.
			gone := strings.Repeat("e", 40)
			for i := range 20 {
				if s.Has(gone) {
					s.Close()
					t.Fatalf("iter %d: Has(gone) = true", i)
				}
			}
			gotOpens := sup.packOpens.Load()
			gotLive := sup.openHandles.Load()
			s.Close()

			if gotOpens != initialOpens {
				t.Errorf("packOpens grew from %d to %d across 20 Has(missing) calls with unchanged pack/", initialOpens, gotOpens)
			}
			if gotLive > initialLive {
				t.Errorf("open pack handles grew from %d to %d before Store.Close() with unchanged pack/", initialLive, gotLive)
			}
			if afterClose := sup.openHandles.Load(); afterClose != 0 {
				t.Errorf("open pack handles after Close() = %d, want 0", afterClose)
			}
		})
	}
}
