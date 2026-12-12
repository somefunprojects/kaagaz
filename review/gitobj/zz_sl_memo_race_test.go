package gitobj

import (
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
)

// TestZZSLMemoBoundRace attacks Memo.Blob/Commit/Peel/Tree racing with
// Put* at MemoMax / MemoTreeEntries: memoGet reads the map field before
// acquiring m.mu while memoPut/PutTree reassigns it under m.mu.
func TestZZSLMemoBoundRace(t *testing.T) {
	t.Run("blobs", func(t *testing.T) {
		m := NewMemo()
		for i := range MemoMax - 2 {
			m.PutBlob(strconv.Itoa(i), BlobFact{Size: int64(i)})
		}
		var wg sync.WaitGroup
		for g := range 4 {
			wg.Add(1)
			go func(g int) {
				defer wg.Done()
				for i := range 200 {
					k := fmt.Sprintf("b%d-%d", g, i)
					m.PutBlob(k, BlobFact{Size: int64(i)})
					m.Blob(k)
				}
			}(g)
		}
		wg.Wait()
	})

	t.Run("commits", func(t *testing.T) {
		m := NewMemo()
		for i := range MemoMax - 2 {
			m.PutCommit(strconv.Itoa(i), &Commit{Tree: "t"})
		}
		var wg sync.WaitGroup
		for g := range 4 {
			wg.Add(1)
			go func(g int) {
				defer wg.Done()
				for i := range 200 {
					k := fmt.Sprintf("c%d-%d", g, i)
					m.PutCommit(k, &Commit{Tree: "t"})
					m.Commit(k)
				}
			}(g)
		}
		wg.Wait()
	})

	t.Run("peeled", func(t *testing.T) {
		m := NewMemo()
		for i := range MemoMax - 2 {
			k := strconv.Itoa(i)
			m.PutPeel(k, Peeled{ID: k, Type: "commit", Commit: &Commit{Tree: "t"}})
		}
		var wg sync.WaitGroup
		for g := range 4 {
			wg.Add(1)
			go func(g int) {
				defer wg.Done()
				for i := range 200 {
					k := fmt.Sprintf("p%d-%d", g, i)
					m.PutPeel(k, Peeled{ID: k, Type: "commit", Commit: &Commit{Tree: "t"}})
					m.Peel(k)
				}
			}(g)
		}
		wg.Wait()
	})

	t.Run("trees", func(t *testing.T) {
		m := NewMemo()
		big := make([]TreeEntry, MemoTreeEntries/2)
		m.PutTree("t0", big)
		var wg sync.WaitGroup
		for g := range 4 {
			wg.Add(1)
			go func(g int) {
				defer wg.Done()
				for i := range 200 {
					k := fmt.Sprintf("t%d-%d", g, i)
					m.PutTree(k, big)
					m.Tree(k)
				}
			}(g)
		}
		wg.Wait()
	})
}

// TestZZSLPackTruncatedPastHeader checks whether Store.Has agrees with
// Store.Read when a pack is truncated past its 12-byte header.
func TestZZSLPackTruncatedPastHeader(t *testing.T) {
	dir := fixture(t, "sha1")
	blob := strings.TrimSpace(string(git(t, dir, nil, "rev-parse", "HEAD:big.txt")))
	git(t, dir, nil, "repack", "-q", "-a", "-d")
	git(t, dir, nil, "prune-packed")
	packs, _ := filepath.Glob(filepath.Join(dir, ".git/objects/pack/*.pack"))
	if len(packs) != 1 {
		t.Fatalf("fixture: %d packs", len(packs))
	}

	if err := os.Chmod(packs[0], 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Truncate(packs[0], 20); err != nil {
		t.Fatal(err)
	}

	s := OpenRepo(nil, filepath.Join(dir, ".git")).Store(SHA1, Limits{})
	defer s.Close()
	_, _, readErr := s.Read(blob)
	has := s.Has(blob)
	if readErr != nil && has {
		t.Fatalf("Store.Has(%s) = true while Store.Read failed on truncated pack: %v", blob, readErr)
	}
}

// TestZZSLPackReplacedSameName verifies that replacing a pack and index
// under the same filename between Stores is seen by the next Store.
func TestZZSLPackReplacedSameName(t *testing.T) {
	dir1 := fixture(t, "sha1")
	git(t, dir1, nil, "repack", "-q", "-a", "-d")
	git(t, dir1, nil, "prune-packed")
	blob1 := strings.TrimSpace(string(git(t, dir1, nil, "rev-parse", "HEAD:big.txt")))

	dir2 := newGitRepo(t)
	os.WriteFile(filepath.Join(dir2, "other.txt"), []byte("other\n"), 0o644)
	git(t, dir2, nil, "add", "-A")
	git(t, dir2, nil, "commit", "-q", "-m", "other")
	git(t, dir2, nil, "repack", "-q", "-a", "-d")
	git(t, dir2, nil, "prune-packed")
	blob2 := strings.TrimSpace(string(git(t, dir2, nil, "rev-parse", "HEAD:other.txt")))

	p1, _ := filepath.Glob(filepath.Join(dir1, ".git/objects/pack/*.pack"))
	p2, _ := filepath.Glob(filepath.Join(dir2, ".git/objects/pack/*.pack"))
	i1 := strings.TrimSuffix(p1[0], ".pack") + ".idx"
	i2 := strings.TrimSuffix(p2[0], ".pack") + ".idx"

	pb, _ := os.ReadFile(p2[0])
	ib, _ := os.ReadFile(i2)
	os.Chmod(p1[0], 0o644)
	os.Chmod(i1, 0o644)
	if err := os.WriteFile(p1[0], pb, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(i1, ib, 0o644); err != nil {
		t.Fatal(err)
	}

	s := OpenRepo(nil, filepath.Join(dir1, ".git")).Store(SHA1, Limits{})
	defer s.Close()
	if s.Has(blob1) {
		t.Fatalf("replaced pack still reports old blob1 %s", blob1)
	}
	if !s.Has(blob2) {
		t.Fatalf("replaced pack missing new blob2 %s", blob2)
	}
	if typ, data, err := s.Read(blob2); err != nil || typ != "blob" || string(data) != "other\n" {
		t.Fatalf("replaced pack Read(blob2) = %q, %q, %v", typ, data, err)
	}
}

// writeRefDeltaPack writes a valid 1-object pack and v2 index storing objID
// as an objRefDelta against baseID.
func writeRefDeltaPack(t *testing.T, packDir, name, objID, baseID string, baseLen int, extra []byte) {
	t.Helper()
	objBin, _ := hex.DecodeString(objID)
	baseBin, _ := hex.DecodeString(baseID)
	dstLen := baseLen + len(extra)
	var delta bytes.Buffer
	writeVarint := func(v int) {
		for {
			b := byte(v & 0x7f)
			v >>= 7
			if v != 0 {
				b |= 0x80
			}
			delta.WriteByte(b)
			if v == 0 {
				break
			}
		}
	}
	writeVarint(baseLen)
	writeVarint(dstLen)
	// Copy all of base (assume baseLen < 65536).
	delta.WriteByte(0x80 | 0x10 | 0x20)
	delta.WriteByte(byte(baseLen))
	delta.WriteByte(byte(baseLen >> 8))
	// Insert extra.
	delta.WriteByte(byte(len(extra)))
	delta.Write(extra)

	var z bytes.Buffer
	zw := zlib.NewWriter(&z)
	zw.Write(delta.Bytes())
	zw.Close()

	var p bytes.Buffer
	p.WriteString("PACK")
	binary.Write(&p, binary.BigEndian, uint32(2))
	binary.Write(&p, binary.BigEndian, uint32(1))
	// Pack object header: type=objRefDelta (7), uncompressed delta len
	dlen := delta.Len()
	first := byte(objRefDelta<<4 | (dlen & 0x0f))
	dlen >>= 4
	if dlen > 0 {
		first |= 0x80
	}
	p.WriteByte(first)
	for dlen > 0 {
		b := byte(dlen & 0x7f)
		dlen >>= 7
		if dlen > 0 {
			b |= 0x80
		}
		p.WriteByte(b)
	}
	p.Write(baseBin)
	p.Write(z.Bytes())
	p.Write(make([]byte, 20))

	var x bytes.Buffer
	x.WriteString("\xfftOc")
	binary.Write(&x, binary.BigEndian, uint32(2))
	for i := range 256 {
		n := uint32(0)
		if i >= int(objBin[0]) {
			n = 1
		}
		binary.Write(&x, binary.BigEndian, n)
	}
	x.Write(objBin)
	binary.Write(&x, binary.BigEndian, uint32(0))
	binary.Write(&x, binary.BigEndian, uint32(12))
	x.Write(make([]byte, 40))

	for ext, data := range map[string][]byte{".pack": p.Bytes(), ".idx": x.Bytes()} {
		if err := os.WriteFile(filepath.Join(packDir, name+ext), data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// TestZZSLRefDeltaMissingBase verifies Store.Has vs Store.Read when a pack
// stores an object as a ref-delta onto a loose base object that was pruned.
func TestZZSLRefDeltaMissingBase(t *testing.T) {
	dir := newGitRepo(t)
	baseBytes := []byte("base content\n")
	tail := []byte("added\n")
	os.WriteFile(filepath.Join(dir, "f.txt"), baseBytes, 0o644)
	git(t, dir, nil, "add", "-A")
	git(t, dir, nil, "commit", "-q", "-m", "c1")
	b1 := strings.TrimSpace(string(git(t, dir, nil, "rev-parse", "HEAD:f.txt")))

	os.WriteFile(filepath.Join(dir, "f.txt"), append(bytes.Clone(baseBytes), tail...), 0o644)
	git(t, dir, nil, "add", "-A")
	git(t, dir, nil, "commit", "-q", "-m", "c2")
	b2 := strings.TrimSpace(string(git(t, dir, nil, "rev-parse", "HEAD:f.txt")))

	writeRefDeltaPack(t, filepath.Join(dir, ".git", "objects", "pack"), "pack-refd", b2, b1, len(baseBytes), tail)
	os.Remove(filepath.Join(dir, ".git", "objects", b2[:2], b2[2:]))

	// Verify the ref-delta pack reads b2 cleanly while loose b1 exists.
	s := OpenRepo(nil, filepath.Join(dir, ".git")).Store(SHA1, Limits{})
	if typ, got, err := s.Read(b2); err != nil || typ != "blob" || string(got) != string(baseBytes)+string(tail) {
		s.Close()
		t.Fatalf("fixture: Read(b2) = %q, %q, %v", typ, got, err)
	}
	s.Close()

	// Now prune loose b1!
	if err := os.Remove(filepath.Join(dir, ".git", "objects", b1[:2], b1[2:])); err != nil {
		t.Fatal(err)
	}
	s2 := OpenRepo(nil, filepath.Join(dir, ".git")).Store(SHA1, Limits{})
	defer s2.Close()
	_, _, err := s2.Read(b2)
	if !errors.Is(err, ErrMissing) {
		t.Fatalf("fixture: expected ErrMissing, got %v", err)
	}
	if s2.Has(b2) {
		t.Fatalf("Store.Has(%s) = true while Store.Read failed with missing ref-delta base: %v", b2, err)
	}
}

func newGitRepo(t *testing.T) string {
	t.Helper()
	needGit(t)
	dir := t.TempDir()
	git(t, dir, nil, "init", "-q", "-b", "main")
	return dir
}
