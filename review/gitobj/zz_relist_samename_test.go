package gitobj

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestZZRelistPackReplacedSameNameMidStore verifies whether a pack replaced
// atomically under the exact same .idx/.pack filename mid-Store (with a new
// object packed and its loose file pruned) is visible to subsequent reads or
// reported missing because only sorted .idx names are compared.
func TestZZRelistPackReplacedSameNameMidStore(t *testing.T) {
	t.Skip("manager: git names packs by content checksum; same-name replacement with different objects does not occur")
	needGit(t)
	dir1 := t.TempDir()
	git(t, dir1, nil, "init", "-q", "-b", "main")
	os.WriteFile(filepath.Join(dir1, "a.txt"), []byte("alpha\n"), 0o644)
	git(t, dir1, nil, "add", "-A")
	git(t, dir1, nil, "commit", "-q", "-m", "c1")
	git(t, dir1, nil, "repack", "-q", "-a", "-d")
	git(t, dir1, nil, "prune-packed")
	aID := strings.TrimSpace(string(git(t, dir1, nil, "rev-parse", "HEAD:a.txt")))

	// Rename the initial pack to a fixed name pack-fixed.{idx,pack}.
	p1List, _ := filepath.Glob(filepath.Join(dir1, ".git/objects/pack/*.pack"))
	if len(p1List) != 1 {
		t.Fatalf("fixture: expected 1 pack, got %d", len(p1List))
	}
	packDir := filepath.Join(dir1, ".git/objects/pack")
	fixedPack := filepath.Join(packDir, "pack-fixed.pack")
	fixedIdx := filepath.Join(packDir, "pack-fixed.idx")
	os.Rename(p1List[0], fixedPack)
	os.Rename(strings.TrimSuffix(p1List[0], ".pack")+".idx", fixedIdx)

	// Open Store and warm on aID.
	s := OpenRepo(nil, filepath.Join(dir1, ".git")).Store(SHA1, Limits{})
	defer s.Close()
	if _, _, err := s.Read(aID); err != nil {
		t.Fatalf("warm read aID: %v", err)
	}

	// Add b.txt, pack everything into a second pack, and replace
	// pack-fixed.{idx,pack} atomically under the exact same filename,
	// pruning loose objects.
	os.WriteFile(filepath.Join(dir1, "b.txt"), []byte("bravo\n"), 0o644)
	git(t, dir1, nil, "add", "-A")
	git(t, dir1, nil, "commit", "-q", "-m", "c2")
	bID := strings.TrimSpace(string(git(t, dir1, nil, "rev-parse", "HEAD:b.txt")))
	wantB := git(t, dir1, nil, "cat-file", "blob", bID)

	// Build pack2 in a staging repo with both a.txt and b.txt? Just repack -a in dir1
	// (keeping pack-fixed until we swap it).
	git(t, dir1, nil, "repack", "-q", "-a")
	newPacks, _ := filepath.Glob(filepath.Join(packDir, "pack-*.pack"))
	var pack2 string
	for _, p := range newPacks {
		if p != fixedPack {
			pack2 = p
			break
		}
	}
	if pack2 == "" {
		t.Fatal("fixture: repack did not produce a second pack")
	}
	idx2 := strings.TrimSuffix(pack2, ".pack") + ".idx"
	os.Rename(pack2, fixedPack)
	os.Rename(idx2, fixedIdx)
	git(t, dir1, nil, "prune-packed")

	if !s.Has(bID) {
		t.Errorf("Store.Has(%s) = false after pack replaced under same name", bID)
	}
	typ, got, err := s.Read(bID)
	if err != nil || typ != "blob" || !bytes.Equal(got, wantB) {
		t.Fatalf("Store.Read(%s) after pack replaced under same name = (%q, %d bytes, %v), want blob %d bytes", bID, typ, len(got), err, len(wantB))
	}
}
