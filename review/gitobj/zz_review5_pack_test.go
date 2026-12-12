package gitobj

// Review 5. Promise strained: "a lying index or pack can only make a read
// fail" (gitobj.go) and R16 "all work is bounded". Two 100-byte packs that
// each hold the base commit's id as a reference delta onto itself, added
// next to an intact, packed repository, make the read of that commit cost
// 2^4096 steps: every level of the delta chain asks the store for the base,
// the store tries both packs again, and a delta that fails to apply is not
// cached. No object of the base is damaged or removed (its own pack is
// intact and is the third one asked), yet every dtreview command stalls for
// IOTimeout (20 s) and exits 2, and the abandoned goroutine works on until
// the 10 minute budget ends. (git 2.54 itself spins forever on the same two
// packs, so no git oracle is run here.)
// Repro: git gc; drop pack-!a.{idx,pack} and pack-!b.{idx,pack} (below)
// into .git/objects/pack; dtreview status -base <full id of HEAD>.
// Severity: hang / visible denial of service, not a false green.

import (
	"bytes"
	"compress/zlib"
	"context"
	"encoding/binary"
	"encoding/hex"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/internal/loadbudget"
	"github.com/somefunprojects/kaagaz/internal/testgit"
)

func zz5git(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := testgit.Command(dir, args...)
	cmd.Env = testgit.Env("GIT_AUTHOR_NAME=a", "GIT_AUTHOR_EMAIL=a@b", "GIT_COMMITTER_NAME=a", "GIT_COMMITTER_EMAIL=a@b",
		"GIT_CONFIG_GLOBAL="+os.DevNull, "GIT_CONFIG_NOSYSTEM=1")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

// zz5selfDeltaPack writes a pack and a version 2 index holding one object:
// id, stored as a reference delta whose base is id, with a delta that does
// not apply.
func zz5selfDeltaPack(t *testing.T, packDir, name, id string) {
	t.Helper()
	bin, _ := hex.DecodeString(id)
	var z bytes.Buffer
	zw := zlib.NewWriter(&z)
	zw.Write([]byte{0, 0}) // "base of 0 bytes, result of 0 bytes"
	zw.Close()
	var p bytes.Buffer
	p.WriteString("PACK")
	binary.Write(&p, binary.BigEndian, uint32(2))
	binary.Write(&p, binary.BigEndian, uint32(1))
	p.WriteByte(objRefDelta<<4 | 2)
	p.Write(bin)
	p.Write(z.Bytes())
	p.Write(make([]byte, 20))

	var x bytes.Buffer
	x.WriteString("\xfftOc")
	binary.Write(&x, binary.BigEndian, uint32(2))
	for i := 0; i < 256; i++ {
		n := uint32(0)
		if i >= int(bin[0]) {
			n = 1
		}
		binary.Write(&x, binary.BigEndian, n)
	}
	x.Write(bin)
	binary.Write(&x, binary.BigEndian, uint32(0))  // crc
	binary.Write(&x, binary.BigEndian, uint32(12)) // offset
	x.Write(make([]byte, 40))
	for ext, data := range map[string][]byte{".pack": p.Bytes(), ".idx": x.Bytes()} {
		if err := os.WriteFile(filepath.Join(packDir, name+ext), data, 0o444); err != nil {
			t.Fatal(err)
		}
	}
}

func TestZZReview5_TwoSelfDeltaPacksStallAnIntactRepository(t *testing.T) {
	loadbudget.Watch(t)
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not found")
	}
	dir := t.TempDir()
	zz5git(t, dir, "init", "-q", "-b", "main", ".")
	os.WriteFile(filepath.Join(dir, "f.txt"), []byte("f\n"), 0o644)
	zz5git(t, dir, "add", "-A")
	zz5git(t, dir, "commit", "-q", "-m", "c")
	zz5git(t, dir, "gc", "-q")
	id := zz5git(t, dir, "rev-parse", "HEAD")
	packDir := filepath.Join(dir, ".git", "objects", "pack")
	if _, err := os.Stat(filepath.Join(dir, ".git", "objects", id[:2], id[2:])); err == nil {
		t.Fatal("fixture: the commit is still loose")
	}

	read := func() (string, error, time.Duration) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		// A short budget only so that this test ends; dtreview's is 10 minutes.
		b := NewBudget(ctx, 4*time.Second, 0)
		s := OpenRepo(b, filepath.Join(dir, ".git")).Store(SHA1, Limits{})
		defer s.Close()
		start := time.Now()
		typ, _, err := s.Read(id)
		return typ, err, time.Since(start)
	}
	if typ, err, _ := read(); err != nil || typ != "commit" {
		t.Fatalf("fixture: %v %v", typ, err)
	}

	// The agent adds two small packs. Nothing else changes.
	zz5selfDeltaPack(t, packDir, "pack-!a", id)
	zz5selfDeltaPack(t, packDir, "pack-!b", id)

	typ, err, took := read()
	if err != nil || typ != "commit" || took > loadbudget.Budget(2*time.Second) {
		t.Errorf("the commit is intact in its own pack (it was read from there a moment ago), and Store.Read gives (%q, %v) after %v: "+
			"the read only ends when the budget does", typ, err, took.Round(time.Millisecond))
	}
}
