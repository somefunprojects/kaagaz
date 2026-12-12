package changeset

import (
	"bytes"
	"compress/zlib"
	"context"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/internal/testgit"
	"github.com/somefunprojects/kaagaz/review/gitobj"
)

func zzSLSame(t *testing.T, r *repoT, base string, memo *gitobj.Memo, what string) {
	t.Helper()
	ctx := context.Background()
	warm, err := Load(ctx, r.dir, base, "", Options{Git: testGit, Memo: memo})
	if err != nil {
		t.Fatalf("%s: warm Load: %v", what, err)
	}
	cold, err := Load(ctx, r.dir, base, "", Options{Git: testGit})
	if err != nil {
		t.Fatalf("%s: cold Load: %v", what, err)
	}
	warm.IgnoredAsOf, cold.IgnoredAsOf = time.Time{}, time.Time{}
	if !reflect.DeepEqual(warm, cold) {
		t.Fatalf("%s: warm Load differs from cold Load\nwarm: %s\ncold: %s", what, csSummary(warm), csSummary(cold))
	}
}

// TestZZSLChangesetReloadAttack compares warm Load (with Memo) vs cold Load
// byte-for-byte across ref moves, retargeted annotated tags, loose->packed,
// gc/repack, shallow clones, worktree switches, two workspaces, and pruning.
func TestZZSLChangesetReloadAttack(t *testing.T) {
	r := newRepoT(t)
	r.write("a.txt", "alpha\n")
	r.write("b.txt", "beta\n")
	c1 := r.commit()

	memo1 := gitobj.NewMemo()
	memo2 := gitobj.NewMemo()
	zzSLSame(t, r, "HEAD", memo1, "initial")

	// Ref moved between loads
	r.write("a.txt", "alpha-2\n")
	c2 := r.commit()
	zzSLSame(t, r, "HEAD", memo1, "HEAD moved to c2")
	zzSLSame(t, r, "main", memo1, "branch main")

	// Annotated tag created and retargeted
	r.git("tag", "-a", "-m", "t1", "tg", c1)
	zzSLSame(t, r, "tg", memo1, "annotated tag c1")
	r.git("tag", "-f", "-a", "-m", "t2", "tg", c2)
	zzSLSame(t, r, "tg", memo1, "annotated tag retargeted to c2")

	// Loose -> packed
	r.git("repack", "-q", "-a", "-d")
	r.git("prune-packed")
	zzSLSame(t, r, c1, memo1, "loose packed")

	// Worktree switch
	wt := filepath.Join(t.TempDir(), "wt")
	r.git("worktree", "add", "-q", "-b", "wtb", wt, c1)
	rWT := &repoT{t: t, dir: wt}
	rWT.write("b.txt", "wt-edit\n")
	zzSLSame(t, rWT, c1, memo2, "second workspace on worktree")
	rWT.git("switch", "-q", "-c", "wtb2", c2)
	zzSLSame(t, rWT, c1, memo2, "worktree switched branch")
	zzSLSame(t, r, c1, memo1, "main workspace after worktree switch")

	// git gc
	r.git("gc", "-q")
	zzSLSame(t, r, c1, memo1, "after gc")

	// Shallow clone missing older commits/blobs
	shallowDir := filepath.Join(t.TempDir(), "shallow")
	r.git("clone", "-q", "--depth=1", "file://"+r.dir, shallowDir)
	rSh := &repoT{t: t, dir: shallowDir}
	rSh.write("a.txt", "shallow-edit\n")
	shMemo := gitobj.NewMemo()
	zzSLSame(t, rSh, "HEAD", shMemo, "shallow initial")
	zzSLSame(t, rSh, "HEAD", shMemo, "shallow reload")
}

func writeCSRefDeltaPack(t *testing.T, packDir, name, objID, baseID string, baseLen int, extra []byte) {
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
	delta.WriteByte(0x80 | 0x10 | 0x20)
	delta.WriteByte(byte(baseLen))
	delta.WriteByte(byte(baseLen >> 8))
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
	dlen := delta.Len()
	first := byte(7<<4 | (dlen & 0x0f))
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

// TestZZSLChangesetPackTruncatedAndRefDeltaPruned tests truncated packs
// (past the 12-byte header) and ref-deltas with pruned loose bases.
func TestZZSLChangesetPackTruncatedAndRefDeltaPruned(t *testing.T) {
	t.Run("truncated_pack_past_header", func(t *testing.T) {
		r := newRepoT(t)
		r.write("a.txt", "one\n")
		base := r.commit()
		b1 := strings.TrimSpace(r.git("rev-parse", "HEAD:a.txt"))
		// Pack only blob b1 while commit & tree stay loose.
		packPrefix := filepath.Join(r.dir, ".git", "objects", "pack", "pack-blob")
		cmd := testgit.Command(r.dir, "pack-objects", "--stdout")
		cmd.Stdin = strings.NewReader(b1 + "\n")
		packData, err := cmd.Output()
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(packPrefix+".pack", packData, 0o644); err != nil {
			t.Fatal(err)
		}
		r.git("index-pack", packPrefix+".pack")
		if err := os.Remove(filepath.Join(r.dir, ".git", "objects", b1[:2], b1[2:])); err != nil {
			t.Fatal(err)
		}

		memo := gitobj.NewMemo()
		zzSLSame(t, r, base, memo, "warm from pack")

		os.Chmod(packPrefix+".pack", 0o644)
		if err := os.Truncate(packPrefix+".pack", 20); err != nil {
			t.Fatal(err)
		}
		zzSLSame(t, r, base, memo, "pack truncated past 12-byte header")
	})

	t.Run("ref_delta_base_pruned", func(t *testing.T) {
		r := newRepoT(t)
		baseBytes := "base content\n"
		tail := []byte("added\n")
		r.write("f.txt", baseBytes)
		r.commit()
		b1 := strings.TrimSpace(r.git("rev-parse", "HEAD:f.txt"))

		r.write("f.txt", baseBytes+string(tail))
		c2 := r.commit()
		b2 := strings.TrimSpace(r.git("rev-parse", "HEAD:f.txt"))

		writeCSRefDeltaPack(t, filepath.Join(r.dir, ".git", "objects", "pack"), "pack-refd", b2, b1, len(baseBytes), tail)
		if err := os.Remove(filepath.Join(r.dir, ".git", "objects", b2[:2], b2[2:])); err != nil {
			t.Fatal(err)
		}

		memo := gitobj.NewMemo()
		zzSLSame(t, r, c2, memo, "warm from ref-delta pack")

		if err := os.Remove(filepath.Join(r.dir, ".git", "objects", b1[:2], b1[2:])); err != nil {
			t.Fatal(err)
		}
		zzSLSame(t, r, c2, memo, "ref-delta loose base pruned")
	})
}

// TestZZSLChangesetConcurrentAtMemoBound triggers the Memo.blobs data race
// inside Load's own parallel blob loop when Memo hits MemoMax.
func TestZZSLChangesetConcurrentAtMemoBound(t *testing.T) {
	r := newRepoT(t)
	for i := range 40 {
		r.write(fmt.Sprintf("f%02d.txt", i), fmt.Sprintf("body %d\n", i))
	}
	base := r.commit()
	memo := gitobj.NewMemo()
	for i := range gitobj.MemoMax - 5 {
		memo.PutBlob(fmt.Sprintf("%040x", i+1), gitobj.BlobFact{Size: int64(i)})
	}
	var wg sync.WaitGroup
	for range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := Load(context.Background(), r.dir, base, "", Options{Git: testGit, Memo: memo})
			if err != nil {
				t.Errorf("Load: %v", err)
			}
		}()
	}
	wg.Wait()
}
