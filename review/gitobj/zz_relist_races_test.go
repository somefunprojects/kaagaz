package gitobj

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
)

type gatedSupplier struct {
	Supplier
	mu     sync.Mutex
	onOpen func(name string)
	onList func(dir string)
	lists  atomic.Int32
}

func (g *gatedSupplier) Open(name string) (File, error) {
	g.mu.Lock()
	fn := g.onOpen
	g.mu.Unlock()
	if fn != nil {
		fn(name)
	}
	return g.Supplier.Open(name)
}

func (g *gatedSupplier) List(dir string) ([]string, error) {
	if dir == "pack" {
		g.lists.Add(1)
	}
	names, err := g.Supplier.List(dir)
	g.mu.Lock()
	fn := g.onList
	g.mu.Unlock()
	if fn != nil {
		fn(dir)
	}
	return names, err
}

// TestZZRelistStaleSwapSkipsRelistOnMiss verifies that when a reader R1 caches
// the initial pack list, a concurrent reader R2 swaps st.packs to an
// intermediate pack set, and a second repack moves an existing loose object
// into a newer pack before R1 checks loose, R1 still re-lists pack/ and finds
// the object instead of trusting R2's stale swap and reporting it missing.
func TestZZRelistStaleSwapSkipsRelistOnMiss(t *testing.T) {
	needGit(t)
	for _, useHas := range []bool{false, true} {
		name := "Read"
		if useHas {
			name = "Has"
		}
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			git(t, dir, nil, "init", "-q", "-b", "main")
			git(t, dir, nil, "config", "maintenance.auto", "false")
			git(t, dir, nil, "config", "gc.auto", "0")
			os.WriteFile(filepath.Join(dir, "f1.txt"), []byte("one\n"), 0o644)
			git(t, dir, nil, "add", "-A")
			git(t, dir, nil, "commit", "-q", "-m", "c1")
			git(t, dir, nil, "repack", "-q", "-a", "-d")
			git(t, dir, nil, "prune-packed")
			b1 := strings.TrimSpace(string(git(t, dir, nil, "rev-parse", "HEAD:f1.txt")))

			// Create pack2 via git maintenance (so pack1 stays) holding b2,
			// then prune loose b2.
			os.WriteFile(filepath.Join(dir, "f2.txt"), []byte("two\n"), 0o644)
			git(t, dir, nil, "add", "-A")
			git(t, dir, nil, "commit", "-q", "-m", "c2")
			b2 := strings.TrimSpace(string(git(t, dir, nil, "rev-parse", "HEAD:f2.txt")))

			sup := &gatedSupplier{
				Supplier: DirSupplier{Dir: filepath.Join(dir, ".git", "objects")},
			}
			s := NewStore(SHA1, Limits{}, nil, sup)
			defer s.Close()

			// Warm initial pack list [pack1].
			if _, _, err := s.Read(b1); err != nil {
				t.Fatalf("warm read b1: %v", err)
			}

			// Now pack b2 into an additional pack (loose-*.pack) and prune loose b2.
			git(t, dir, nil, "maintenance", "run", "--task=loose-objects")
			git(t, dir, nil, "prune-packed")
			if _, err := os.Stat(filepath.Join(dir, ".git", "objects", b2[:2], b2[2:])); err == nil {
				t.Fatal("fixture: b2 still loose after maintenance+prune-packed")
			}

			// Add f3.txt (b3) as a loose object: b3 exists in the repo now and
			// will continue to exist through the whole read.
			os.WriteFile(filepath.Join(dir, "f3.txt"), []byte("three\n"), 0o644)
			git(t, dir, nil, "add", "-A")
			git(t, dir, nil, "commit", "-q", "-m", "c3")
			b3 := strings.TrimSpace(string(git(t, dir, nil, "rev-parse", "HEAD:f3.txt")))
			want3 := git(t, dir, nil, "cat-file", "blob", b3)
			b3Loose := b3[:2] + "/" + b3[2:]

			r1BeforeLoose := make(chan struct{})
			r1Release := make(chan struct{})
			var pausedOnce sync.Once
			sup.mu.Lock()
			sup.onOpen = func(n string) {
				if n == b3Loose {
					pausedOnce.Do(func() {
						close(r1BeforeLoose)
						<-r1Release
					})
				}
			}
			sup.mu.Unlock()

			type res struct {
				has bool
				typ string
				got []byte
				err error
			}
			r1Done := make(chan res, 1)
			go func() {
				if useHas {
					r1Done <- res{has: s.Has(b3)}
					return
				}
				typ, got, err := s.Read(b3)
				r1Done <- res{typ: typ, got: got, err: err}
			}()
			<-r1BeforeLoose

			// While R1 is between its initial pack scan (seen=[pack1]) and
			// checking loose b3:
			// 1. R2 reads b2, triggering relistPacks -> swaps st.packs to
			//    [pack1, loose-b2] (which does NOT contain b3).
			listsBeforeR2 := sup.lists.Load()
			if typ, _, err := s.Read(b2); err != nil || typ != "blob" {
				close(r1Release)
				t.Fatalf("R2 Read(b2): %q %v", typ, err)
			}
			if sup.lists.Load() != listsBeforeR2+1 {
				close(r1Release)
				t.Fatalf("fixture: expected R2 to relist pack/, lists went %d -> %d", listsBeforeR2, sup.lists.Load())
			}
			// 2. Repack everything (including loose b3) into pack3 and prune loose.
			git(t, dir, nil, "repack", "-q", "-a", "-d")
			git(t, dir, nil, "prune-packed")
			if _, err := os.Stat(filepath.Join(dir, ".git", "objects", b3Loose)); err == nil {
				close(r1Release)
				t.Fatal("fixture: b3 still loose after repack")
			}

			// Let R1 proceed: loose b3 is gone, and st.packs != seen[0], so
			// relistPacks must still verify pack/ is current rather than
			// returning R2's stale [pack1, loose-b2] without listing.
			close(r1Release)
			got := <-r1Done
			if useHas {
				if !got.has {
					t.Fatalf("Store.Has(%s) = false for live object moved from loose to pack mid-Has", b3)
				}
			} else if got.err != nil || got.typ != "blob" || !bytes.Equal(got.got, want3) {
				t.Fatalf("Store.Read(%s) = (%q, %d bytes, %v), want blob %d bytes", b3, got.typ, len(got.got), got.err, len(want3))
			}
		})
	}
}

// TestZZRelistRepackDuringRelistDropsDisappearingPack verifies that if a
// second repack deletes pack2 and replaces it with pack3 while relistPacks is
// opening pack2's files (either before .idx opens or between .idx and .pack),
// a live object present throughout the call is still found rather than reported
// missing or corrupt.
func TestZZRelistRepackDuringRelistDropsDisappearingPack(t *testing.T) {
	needGit(t)
	for _, stage := range []string{"before_idx_open", "between_idx_and_pack"} {
		for _, useHas := range []bool{false, true} {
			mode := "Read"
			if useHas {
				mode = "Has"
			}
			t.Run(stage+"/"+mode, func(t *testing.T) {
				dir := t.TempDir()
				git(t, dir, nil, "init", "-q", "-b", "main")
				os.WriteFile(filepath.Join(dir, "f1.txt"), []byte("one\n"), 0o644)
				git(t, dir, nil, "add", "-A")
				git(t, dir, nil, "commit", "-q", "-m", "c1")
				git(t, dir, nil, "repack", "-q", "-a", "-d")
				git(t, dir, nil, "prune-packed")
				b1 := strings.TrimSpace(string(git(t, dir, nil, "rev-parse", "HEAD:f1.txt")))

				sup := &gatedSupplier{
					Supplier: DirSupplier{Dir: filepath.Join(dir, ".git", "objects")},
				}
				s := NewStore(SHA1, Limits{}, nil, sup)
				defer s.Close()
				if _, _, err := s.Read(b1); err != nil {
					t.Fatalf("warm read b1: %v", err)
				}

				// First repack puts b2 into pack2 and removes loose b2.
				os.WriteFile(filepath.Join(dir, "f2.txt"), []byte("two\n"), 0o644)
				git(t, dir, nil, "add", "-A")
				git(t, dir, nil, "commit", "-q", "-m", "c2")
				b2 := strings.TrimSpace(string(git(t, dir, nil, "rev-parse", "HEAD:f2.txt")))
				want2 := git(t, dir, nil, "cat-file", "blob", b2)
				git(t, dir, nil, "repack", "-q", "-a", "-d")
				git(t, dir, nil, "prune-packed")

				p2IdxList, _ := filepath.Glob(filepath.Join(dir, ".git/objects/pack/*.idx"))
				if len(p2IdxList) != 1 {
					t.Fatalf("fixture: expected 1 pack idx, got %d", len(p2IdxList))
				}
				p2Base := strings.TrimSuffix(filepath.Base(p2IdxList[0]), ".idx")

				// Trigger a second repack (creating pack3 containing b1, b2, b3
				// and deleting pack2) at the exact moment relistPacks tries to
				// open pack2.
				var once sync.Once
				var seq atomic.Int32
				repackToPack3 := func() {
					once.Do(func() {
						n := seq.Add(1)
						os.WriteFile(filepath.Join(dir, fmt.Sprintf("f3_%d.txt", n)), []byte("three\n"), 0o644)
						git(t, dir, nil, "add", "-A")
						git(t, dir, nil, "commit", "-q", "-m", "c3")
						git(t, dir, nil, "repack", "-q", "-a", "-d")
						git(t, dir, nil, "prune-packed")
					})
				}
				sup.mu.Lock()
				sup.onOpen = func(n string) {
					switch stage {
					case "before_idx_open":
						if n == "pack/"+p2Base+".idx" {
							repackToPack3()
						}
					case "between_idx_and_pack":
						if n == "pack/"+p2Base+".pack" {
							repackToPack3()
						}
					}
				}
				sup.mu.Unlock()

				if useHas {
					if !s.Has(b2) {
						t.Fatalf("Store.Has(%s) = false when pack2 was replaced by pack3 mid-relist", b2)
					}
				} else {
					typ, got, err := s.Read(b2)
					if err != nil || typ != "blob" || !bytes.Equal(got, want2) {
						t.Fatalf("Store.Read(%s) = (%q, %d bytes, %v), want blob %d bytes", b2, typ, len(got), err, len(want2))
					}
				}
			})
		}
	}
}
