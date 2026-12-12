package gitobj

import (
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/internal/testgit"
)

// git is the oracle and the fixture builder here, never the code under test.
func git(t *testing.T, dir string, stdin []byte, args ...string) []byte {
	t.Helper()
	cmd := testgit.Command(dir, args...)
	cmd.Env = testgit.Env("GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL="+os.DevNull,
		"GIT_AUTHOR_NAME=a", "GIT_AUTHOR_EMAIL=a@b", "GIT_COMMITTER_NAME=a", "GIT_COMMITTER_EMAIL=a@b")
	if stdin != nil {
		cmd.Stdin = bytes.NewReader(stdin)
	}
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("git %v: %v", args, err)
	}
	return out
}

func needGit(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
}

// fixture builds a repository with history, so that packing makes deltas.
func fixture(t *testing.T, format string) string {
	needGit(t)
	dir := t.TempDir()
	git(t, dir, nil, "init", "-q", "--object-format="+format)
	var body bytes.Buffer
	for i := range 30 {
		fmt.Fprintf(&body, "line %d of the file, with some text to make deltas worth it\n", i)
		os.WriteFile(filepath.Join(dir, "big.txt"), bytes.Repeat(body.Bytes(), 20), 0o644)
		os.MkdirAll(filepath.Join(dir, "d", "e"), 0o755)
		os.WriteFile(filepath.Join(dir, "d", "e", fmt.Sprintf("f%d.txt", i%7)), body.Bytes(), 0o644)
		git(t, dir, nil, "add", "-A")
		git(t, dir, nil, "commit", "-q", "-m", fmt.Sprintf("c%d", i))
	}
	git(t, dir, nil, "tag", "-a", "-m", "tag", "v1")
	return dir
}

// checkAll reads every object git lists through the store and compares.
func checkAll(t *testing.T, dir string, a Algo) int {
	t.Helper()
	s := OpenRepo(nil, filepath.Join(dir, ".git")).Store(a, Limits{})
	defer s.Close()
	n := 0
	for _, line := range strings.Split(strings.TrimSpace(string(git(t, dir, nil, "cat-file", "--batch-all-objects", "--batch-check"))), "\n") {
		f := strings.Fields(line)
		typ, data, err := s.Read(f[0])
		if err != nil {
			t.Fatalf("%s: %v", f[0], err)
		}
		want := git(t, dir, nil, "cat-file", f[1], f[0])
		if typ != f[1] || !bytes.Equal(data, want) {
			t.Fatalf("%s: got %s %d bytes, git has %s %d bytes", f[0], typ, len(data), f[1], len(want))
		}
		n++
	}
	return n
}

func TestReadMatchesGit(t *testing.T) {
	if testing.Short() {
		t.Skip("slow randomized/differential test; runs in scripts/check full")
	}
	for _, format := range []string{"sha1", "sha256"} {
		t.Run(format, func(t *testing.T) {
			a := SHA1
			if format == "sha256" {
				a = SHA256
			}
			dir := fixture(t, format)
			n := checkAll(t, dir, a) // loose
			git(t, dir, nil, "repack", "-q", "-a", "-d", "--depth=50", "--window=50")
			git(t, dir, nil, "prune-packed")
			if m := checkAll(t, dir, a); m != n || n < 100 {
				t.Fatalf("%d objects packed, %d loose", m, n)
			}
			// Deltas must have been exercised.
			if out := git(t, dir, nil, "count-objects", "-v"); !strings.Contains(string(out), "count: 0") {
				t.Fatalf("objects still loose: %s", out)
			}
			// Ref deltas and an index of version 1.
			packs, _ := filepath.Glob(filepath.Join(dir, ".git/objects/pack/*.pack"))
			if a == SHA1 && len(packs) == 1 {
				other := filepath.Join(t.TempDir(), "o.git")
				git(t, dir, nil, "init", "-q", "--bare", other)
				data, _ := os.ReadFile(packs[0])
				git(t, other, data, "index-pack", "--index-version=1", "--stdin")
				checkAllBare(t, dir, other, a)
			}
			// A linked worktree and an alternate.
			wt := filepath.Join(t.TempDir(), "wt")
			git(t, dir, nil, "worktree", "add", "-q", "--detach", wt)
			gd, ok := GitDirAt(nil, wt)
			if !ok {
				t.Fatal("no git directory for the linked worktree")
			}
			r := OpenRepo(nil, gd)
			head, _, err := r.Ref("HEAD")
			if want := strings.TrimSpace(string(git(t, dir, nil, "rev-parse", "HEAD"))); err != nil || head != want {
				t.Fatalf("HEAD of the worktree: %q %v, want %s", head, err, want)
			}
			s := r.Store(a, Limits{})
			if _, typ, c, err := s.Peel(head); err != nil || typ != "commit" || c.Tree == "" {
				t.Fatalf("peel: %v", err)
			}
			s.Close()
			git(t, dir, nil, "pack-refs", "--all")
			tag, _, err := OpenRepo(nil, filepath.Join(dir, ".git")).Ref("refs/tags/v1")
			if want := strings.TrimSpace(string(git(t, dir, nil, "rev-parse", "refs/tags/v1"))); err != nil || tag != want {
				t.Fatalf("packed ref: %q %v", tag, err)
			}
			clone := filepath.Join(t.TempDir(), "clone")
			git(t, dir, nil, "clone", "-q", "--shared", dir, clone)
			checkAll(t, clone, a)
		})
	}
}

func checkAllBare(t *testing.T, src, bare string, a Algo) {
	t.Helper()
	s := OpenRepo(nil, bare).Store(a, Limits{})
	defer s.Close()
	for _, line := range strings.Split(strings.TrimSpace(string(git(t, src, nil, "cat-file", "--batch-all-objects", "--batch-check"))), "\n") {
		f := strings.Fields(line)
		if typ, _, err := s.Read(f[0]); err != nil || typ != f[1] {
			t.Fatalf("index v1: %s: %s %v", f[0], typ, err)
		}
	}
}

// The id format is the caller's: a store of the other format never returns
// an object, whatever the repository says about itself.
func TestFormatIsTheCallers(t *testing.T) {
	dir := fixture(t, "sha256")
	head := strings.TrimSpace(string(git(t, dir, nil, "rev-parse", "HEAD")))
	s := OpenRepo(nil, filepath.Join(dir, ".git")).Store(SHA1, Limits{})
	defer s.Close()
	if _, _, err := s.Read(head); err == nil {
		t.Fatal("a SHA-1 store read a SHA-256 id")
	}
	if _, _, err := s.Read(head[:40]); !errors.Is(err, ErrMissing) && !errors.Is(err, ErrCorrupt) {
		t.Fatalf("truncated id: %v", err)
	}
}

func writeLoose(t *testing.T, dir, id string, raw []byte) {
	t.Helper()
	var b bytes.Buffer
	z := zlib.NewWriter(&b)
	z.Write(raw)
	z.Close()
	p := filepath.Join(dir, ".git", "objects", id[:2], id[2:])
	os.MkdirAll(filepath.Dir(p), 0o755)
	os.Remove(p)
	if err := os.WriteFile(p, b.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestDamageIsAnError(t *testing.T) {
	dir := fixture(t, "sha1")
	blob := strings.TrimSpace(string(git(t, dir, nil, "rev-parse", "HEAD:big.txt")))
	open := func(lim Limits) *Store { return OpenRepo(nil, filepath.Join(dir, ".git")).Store(SHA1, lim) }

	// Other content under the id.
	writeLoose(t, dir, blob, []byte("blob 5\x00wrong"))
	if _, _, err := open(Limits{}).Read(blob); !errors.Is(err, ErrCorrupt) {
		t.Fatalf("wrong content: %v", err)
	}
	// A header that lies about the size (a bomb): bounded by the limit.
	writeLoose(t, dir, blob, append([]byte("blob 4000000000\x00"), make([]byte, 1<<20)...))
	if _, _, err := open(Limits{}).Read(blob); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("bomb: %v", err)
	}
	writeLoose(t, dir, blob, append([]byte("blob 100\x00"), make([]byte, 1<<20)...))
	if _, _, err := open(Limits{}).Read(blob); !errors.Is(err, ErrCorrupt) {
		t.Fatalf("size mismatch: %v", err)
	}
	// A FIFO where the object should be: refused by its type, at once. A
	// blocking open would end only when the I/O guard gives up, with
	// ErrTimeout instead of ErrNotRegular, so the error tells which
	// happened without timing it. Read reports both as ErrCorrupt with the
	// cause as text, so the cause is matched by its text.
	p := filepath.Join(dir, ".git", "objects", blob[:2], blob[2:])
	os.Remove(p)
	if err := syscall.Mkfifo(p, 0o644); err == nil {
		_, _, err := open(Limits{}).Read(blob)
		if !errors.Is(err, ErrCorrupt) || !strings.Contains(err.Error(), ErrNotRegular.Error()) || strings.Contains(err.Error(), ErrTimeout.Error()) {
			t.Fatalf("FIFO object: %v, want it refused as not a regular file", err)
		}
	}
	os.Remove(p)
	if _, _, err := open(Limits{}).Read(blob); !errors.Is(err, ErrMissing) {
		t.Fatalf("missing: %v", err)
	}

	// Packed: flip bytes all over the pack; every read is right or an error.
	git(t, dir, nil, "hash-object", "-w", "big.txt")
	git(t, dir, nil, "repack", "-q", "-a", "-d")
	git(t, dir, nil, "prune-packed")
	packs, _ := filepath.Glob(filepath.Join(dir, ".git/objects/pack/*.pack"))
	orig, _ := os.ReadFile(packs[0])
	ids := strings.Fields(string(git(t, dir, nil, "rev-list", "--objects", "--all", "--no-object-names")))
	want := map[string][]byte{}
	for _, id := range ids[:40] {
		want[id] = git(t, dir, nil, "cat-file", "-p", id)
	}
	os.Chmod(packs[0], 0o644)
	bad := 0
	for i := 12; i < len(orig); i += len(orig)/97 + 1 {
		mut := bytes.Clone(orig)
		mut[i] ^= 0x41
		os.WriteFile(packs[0], mut, 0o644)
		s := open(Limits{MaxChain: 100})
		for id := range want {
			typ, data, err := s.Read(id)
			if err != nil {
				bad++
				continue
			}
			if got, _ := HashObject(SHA1, typ, data); got != id {
				t.Fatalf("a damaged pack returned bytes that do not hash to %s", id)
			}
		}
		s.Close()
	}
	if bad == 0 {
		t.Fatal("no damage was noticed")
	}
	// A delta chain longer than the limit.
	os.WriteFile(packs[0], orig, 0o644)
	s := open(Limits{MaxChain: 1})
	over := 0
	for _, id := range ids {
		if _, _, err := s.Read(id); errors.Is(err, ErrTooLarge) {
			over++
		} else if err != nil {
			t.Fatal(err)
		}
	}
	if over == 0 {
		t.Fatal("no chain exceeded the limit of 1")
	}
}

func TestApplyDeltaBounds(t *testing.T) {
	base := []byte("0123456789")
	for _, d := range [][]byte{
		{10, 5},                            // nothing produced
		{10, 5, 0x91, 8, 5},                // copy past the end of the base
		{10, 2, 0x91, 0, 5},                // more than the declared size
		{10, 5, 0},                         // reserved
		{10, 5, 9, 'a'},                    // truncated insert
		{9, 5, 5, 'a', 'b', 'c', 'd', 'e'}, // wrong base size
		{10, 0xff, 0xff, 0xff, 0xff, 0x7f}, // absurd size
	} {
		if _, err := applyDelta(base, d, 1<<20); err == nil {
			t.Errorf("delta %v accepted", d)
		}
	}
	if out, err := applyDelta(base, []byte{10, 5, 0x91, 2, 3, 2, 'x', 'y'}, 1<<20); err != nil || string(out) != "234xy" {
		t.Errorf("valid delta: %q %v", out, err)
	}
}

func TestParseTreeStrict(t *testing.T) {
	id := bytes.Repeat([]byte{0xab}, 20)
	ent := func(mode, name string) []byte { return append([]byte(mode+" "+name+"\x00"), id...) }
	cat := func(parts ...[]byte) []byte { return bytes.Join(parts, nil) }
	ok := cat(ent("100644", "Case"), ent("100644", "a"), ent("100755", "a.b"), ent("40000", "b"), ent("120000", "b0"), ent("160000", "c"), ent("100644", "case"))
	got, err := ParseTree(SHA1, ok, false)
	if err != nil || len(got) != 7 || got[3].Mode != ModeTree || got[0].ID != hex.EncodeToString(id) {
		t.Fatalf("valid tree: %v %v", got, err)
	}
	for name, data := range map[string][]byte{
		"duplicate":            cat(ent("100644", "a"), ent("100644", "a")),
		"duplicate file, tree": cat(ent("100644", "a"), ent("100644", "a.b"), ent("40000", "a")),
		"unsorted":             cat(ent("100644", "b"), ent("100644", "a")),
		"tree order":           cat(ent("40000", "a"), ent("100644", "a.b")),
		"empty name":           ent("100644", ""),
		"dot":                  ent("40000", "."),
		"dotdot":               ent("40000", ".."),
		"slash":                ent("100644", "a/b"),
		"dotgit":               ent("40000", ".git"),
		"dotGIT":               ent("40000", ".GiT"),
		"mode":                 ent("100600", "a"),
		"mode letters":         ent("10x644", "a"),
		"no mode":              ent("", "a"),
		"truncated":            ent("100644", "a")[:10],
		"truncated id":         ent("100644", "a")[:20],
	} {
		if _, err := ParseTree(SHA1, data, false); !errors.Is(err, ErrCorrupt) {
			t.Errorf("%s: accepted (%v)", name, err)
		}
	}
	if _, err := ParseTree(SHA1, ent("40000", ".git"), true); err != nil {
		t.Errorf(".git with allowDotGit: %v", err)
	}
}

func TestSafeOpen(t *testing.T) {
	dir := t.TempDir()
	fifo := filepath.Join(dir, "fifo")
	if err := syscall.Mkfifo(fifo, 0o644); err != nil {
		t.Skip(err)
	}
	os.WriteFile(filepath.Join(dir, "file"), []byte("x"), 0o644)
	os.Symlink("file", filepath.Join(dir, "link"))
	os.Symlink("fifo", filepath.Join(dir, "linkfifo"))
	// Every refusal must come from the type check on a non-blocking open:
	// a blocking open would end only when the I/O guard gives up, with
	// ErrTimeout, so the error tells which happened without timing it.
	for _, c := range []struct {
		name   string
		follow bool
		ok     bool
	}{{"fifo", false, false}, {"fifo", true, false}, {"file", false, true}, {"link", false, false}, {"link", true, true}, {"linkfifo", true, false}, {"none", true, false}} {
		_, err := ReadRegular(nil, filepath.Join(dir, c.name), 10, c.follow)
		if (err == nil) != c.ok || errors.Is(err, ErrTimeout) {
			t.Errorf("%s follow=%v: %v", c.name, c.follow, err)
		}
		if !c.ok && c.name != "none" && !errors.Is(err, ErrNotRegular) {
			t.Errorf("%s follow=%v: %v, want it refused as not a regular file", c.name, c.follow, err)
		}
	}
	if _, err := ReadRegular(nil, filepath.Join(dir, "none"), 10, true); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("missing file: %v", err)
	}
	// GuardValue gives up on a call that never returns.
	old := IOTimeout
	IOTimeout = 50 * time.Millisecond
	defer func() { IOTimeout = old }()
	block := make(chan struct{})
	time.AfterFunc(3*time.Second, func() { close(block) })
	if _, err := GuardValue((*Budget)(nil), func() (struct{}, error) { <-block; return struct{}{}, nil }); !errors.Is(err, ErrTimeout) {
		t.Fatalf("guard: %v", err)
	}
	_ = binary.BigEndian
}
