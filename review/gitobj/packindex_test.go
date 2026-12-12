package gitobj

import (
	"bytes"
	"encoding/hex"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// The pack index held in memory answers every lookup as reading the index
// file does (version 2 and version 1, SHA-1 and SHA-256), and Has agrees
// with Read.
func TestPackIndexInMemoryMatchesTheFile(t *testing.T) {
	for _, format := range []string{"sha1", "sha256"} {
		t.Run(format, func(t *testing.T) {
			a := SHA1
			if format == "sha256" {
				a = SHA256
			}
			dir := fixture(t, format)
			git(t, dir, nil, "repack", "-q", "-a", "-d")
			git(t, dir, nil, "prune-packed")
			gitDirs := []string{filepath.Join(dir, ".git")}
			packs, _ := filepath.Glob(filepath.Join(dir, ".git/objects/pack/*.pack"))
			if a == SHA1 && len(packs) == 1 {
				v1 := filepath.Join(t.TempDir(), "v1.git")
				git(t, dir, nil, "init", "-q", "--bare", v1)
				data, _ := os.ReadFile(packs[0])
				git(t, v1, data, "index-pack", "--index-version=1", "--stdin")
				gitDirs = append(gitDirs, v1)
			}
			ids := strings.Fields(string(git(t, dir, nil, "cat-file", "--batch-all-objects", "--batch-check=%(objectname)")))
			for _, gd := range gitDirs {
				mem := OpenRepo(nil, gd).Store(a, Limits{})
				file := OpenRepo(nil, gd).Store(a, Limits{})
				for _, st := range file.sups { // the index file, read per probe
					st.once.Do(func() { st.packs = openPacks(st.sup, a) })
					for _, p := range st.packs {
						if p.table == nil {
							t.Fatalf("%s: the index was not held in memory", gd)
						}
						p.table = nil
					}
				}
				for _, id := range ids {
					t1, d1, e1 := mem.Read(id)
					t2, d2, e2 := file.Read(id)
					if e1 != nil || e2 != nil || t1 != t2 || !bytes.Equal(d1, d2) {
						t.Fatalf("%s %s: in memory %s %v, from the file %s %v", gd, id, t1, e1, t2, e2)
					}
					if !mem.Has(id) || !file.Has(id) {
						t.Fatalf("%s: Has(%s) false for an object Read reads", gd, id)
					}
				}
				absent := strings.Repeat("0", len(ids[0]))
				if mem.Has(absent) || file.Has(absent) || mem.Has(ids[0][:len(ids[0])-2]) {
					t.Fatalf("%s: Has true for an id the store does not hold", gd)
				}
				mem.Close()
				file.Close()
			}
		})
	}
}

// Packs are looked in first, then the loose object: a damaged packed copy
// still gives way to a good loose one, as before the order changed.
func TestDamagedPackedCopyFallsBackToLoose(t *testing.T) {
	dir := fixture(t, "sha1")
	blob := strings.TrimSpace(string(git(t, dir, nil, "rev-parse", "HEAD:big.txt")))
	want := git(t, dir, nil, "cat-file", "blob", blob)
	git(t, dir, nil, "repack", "-q", "-a", "-d", "--depth=0")
	git(t, dir, nil, "prune-packed")
	packs, _ := filepath.Glob(filepath.Join(dir, ".git/objects/pack/*.pack"))
	if len(packs) != 1 {
		t.Fatalf("fixture: %d packs", len(packs))
	}
	s := OpenRepo(nil, filepath.Join(dir, ".git")).Store(SHA1, Limits{})
	bin, _ := hex.DecodeString(blob)
	var off int64
	for _, st := range s.sups {
		st.once.Do(func() { st.packs = openPacks(st.sup, SHA1) })
		for _, p := range st.packs {
			if o, ok, err := p.find(bin); err == nil && ok {
				off = o
			}
		}
	}
	s.Close()
	if off == 0 {
		t.Fatal("fixture: the blob is not packed")
	}
	data, _ := os.ReadFile(packs[0])
	data[off+8] ^= 0x55 // inside the blob's compressed bytes
	os.Chmod(packs[0], 0o644)
	os.WriteFile(packs[0], data, 0o644)
	s = OpenRepo(nil, filepath.Join(dir, ".git")).Store(SHA1, Limits{})
	if _, _, err := s.Read(blob); err == nil {
		t.Fatal("fixture: the damaged packed copy still reads")
	}
	s.Close()
	writeLoose(t, dir, blob, append([]byte("blob "+strconv.Itoa(len(want))+"\x00"), want...))
	s = OpenRepo(nil, filepath.Join(dir, ".git")).Store(SHA1, Limits{})
	defer s.Close()
	typ, got, err := s.Read(blob)
	if err != nil || typ != "blob" || !bytes.Equal(got, want) {
		t.Fatalf("a good loose copy beside a damaged packed one: %s %v", typ, err)
	}
}

// The memo is bounded: a map that fills is emptied, and a nil memo
// remembers nothing.
func TestMemoBounds(t *testing.T) {
	var none *Memo
	none.PutBlob("a", BlobFact{Size: 1})
	if _, ok := none.Blob("a"); ok {
		t.Fatal("a nil memo remembered")
	}
	m := NewMemo()
	for i := range MemoMax + 1 {
		m.PutBlob(strconv.Itoa(i), BlobFact{Size: int64(i)})
	}
	if len(m.blobs) > MemoMax {
		t.Fatalf("%d blobs held, bound %d", len(m.blobs), MemoMax)
	}
	big := make([]TreeEntry, MemoTreeEntries/2+1)
	m.PutTree("t1", big)
	m.PutTree("t2", big)
	if m.treeN > MemoTreeEntries {
		t.Fatalf("%d tree entries held, bound %d", m.treeN, MemoTreeEntries)
	}
	c := &Commit{Tree: "t", Parents: []string{"p"}, Time: 1, Message: []byte("long message")}
	m.PutCommit("c", c)
	if got, _ := m.Commit("c"); got.Message != nil || got.Tree != "t" {
		t.Fatalf("commit kept as %+v", got)
	}
}
