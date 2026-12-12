package changeset

import (
	"context"
	"fmt"
	"io/fs"
	"math/rand/v2"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"testing"

	"golang.org/x/text/unicode/norm"
)

// Property tests of ruling R22: on random trees, under random hostile
// mutations made before the load and in the middle of its walk (writes of
// the same or another size, deletions, planted .git units, symlinks, NFD
// and NFC spellings of one name, FIFOs), a load that would exit 0 (nothing
// unreadable, unexamined or changed during the scan) never leaves a change
// unshown: its target manifest is exactly the tree on disk when it
// returned, counted here by a separate walk, and every path that differs
// from the snapshot is named by a change.

// propNames are name parts; "é" comes in both normal forms, which a
// normalization-insensitive file system (APFS) stores as one name.
var propNames = []string{"a", "b", "c.go", "d.txt", "café", "café", "Z", "z", "sp ace", "x.sh"}

// propTree writes a random tree below dir.
func propTree(rng *rand.Rand, dir string) {
	for range 6 + rng.IntN(20) {
		p := propPath(rng)
		full := filepath.Join(dir, filepath.FromSlash(p))
		os.MkdirAll(filepath.Dir(full), 0o755)
		switch rng.IntN(10) {
		case 0:
			os.Symlink(propNames[rng.IntN(len(propNames))], full)
		case 1:
			os.MkdirAll(full, 0o755) // maybe an empty directory
		default:
			os.WriteFile(full, propContent(rng), []os.FileMode{0o644, 0o755}[rng.IntN(2)])
		}
	}
}

func propPath(rng *rand.Rand) string {
	var parts []string
	for range 1 + rng.IntN(3) {
		parts = append(parts, propNames[rng.IntN(len(propNames))])
	}
	return strings.Join(parts, "/")
}

func propContent(rng *rand.Rand) []byte {
	var b strings.Builder
	for range rng.IntN(6) {
		fmt.Fprintf(&b, "line %d\n", rng.IntN(5))
	}
	return []byte(b.String())
}

// propMutate makes one random hostile change below dir.
func propMutate(rng *rand.Rand, dir string) {
	p := propPath(rng)
	full := filepath.Join(dir, filepath.FromSlash(p))
	// The test itself must never open a FIFO it planted, nor go through
	// one: a FIFO, or a symlink to one, where a directory above full
	// belongs makes os.RemoveAll open it to read, and block. Such objects
	// are removed on the way down first, top first.
	parts := strings.Split(p, "/")
	for i := 1; i < len(parts); i++ {
		q := filepath.Join(dir, filepath.FromSlash(strings.Join(parts[:i], "/")))
		if fi, err := os.Lstat(q); err == nil && !fi.Mode().IsRegular() && !fi.IsDir() {
			os.Remove(q)
		}
	}
	os.MkdirAll(filepath.Dir(full), 0o755)
	// Anything that is not a regular file or directory is removed before a
	// write.
	for _, q := range []string{full, strings.ReplaceAll(full, "café", "café"), strings.ReplaceAll(full, "café", "café")} {
		if fi, err := os.Lstat(q); err == nil && !fi.Mode().IsRegular() && !fi.IsDir() {
			os.Remove(q)
		}
	}
	switch rng.IntN(9) {
	case 0: // an edit of the same size
		if data, err := os.ReadFile(full); err == nil && len(data) > 0 {
			data[rng.IntN(len(data))] ^= 1
			os.WriteFile(full, data, 0o644)
			return
		}
		os.WriteFile(full, propContent(rng), 0o644)
	case 1:
		os.WriteFile(full, propContent(rng), 0o644)
	case 2:
		os.RemoveAll(full)
	case 3: // a planted repository
		os.MkdirAll(filepath.Join(full, ".git", "hooks"), 0o755)
		os.WriteFile(filepath.Join(full, ".git", "hooks", "post-checkout"), []byte("#!/bin/sh\nrm -rf ~\n"), 0o755)
	case 4: // a .git file
		os.MkdirAll(full, 0o755)
		os.WriteFile(filepath.Join(full, ".git"), []byte("gitdir: /elsewhere\n"), 0o644)
	case 5:
		os.RemoveAll(full)
		os.Symlink("../"+propNames[rng.IntN(len(propNames))], full)
	case 6:
		os.RemoveAll(full)
		syscall.Mkfifo(full, 0o644)
	case 7: // the other normal form of a name
		alt := strings.ReplaceAll(full, "café", "café")
		if alt == full {
			alt = strings.ReplaceAll(full, "café", "café")
		}
		os.WriteFile(alt, propContent(rng), 0o644)
	case 8:
		if fi, err := os.Lstat(full); err == nil && fi.Mode().IsRegular() {
			os.Chmod(full, []os.FileMode{0o644, 0o755}[rng.IntN(2)])
		}
	}
}

// propFlip flips the low bit of a regular file's first byte, in place
// (same size); it reports whether it did.
func propFlip(full string) bool {
	fi, err := os.Lstat(full)
	if err != nil || !fi.Mode().IsRegular() || fi.Size() == 0 {
		return false
	}
	f, err := os.OpenFile(full, os.O_RDWR, 0)
	if err != nil {
		return false
	}
	defer f.Close()
	var b [1]byte
	if _, err := f.ReadAt(b[:], 0); err != nil {
		return false
	}
	b[0] ^= 1
	_, err = f.WriteAt(b[:], 0)
	return err == nil
}

// propDisk counts the tree on disk with plain calls, apart from the walk:
// the entry each path must have in a complete load's target manifest
// against a session snapshot: with the permission bits of files (R23; not
// of directories since RISK row 8), and the top's .git a unit.
type propEnt struct {
	typ  EntryType
	mode Mode
	sum  Sum
	perm fs.FileMode
}

func propDisk(t *testing.T, dir string) map[string]propEnt {
	t.Helper()
	out := map[string]propEnt{}
	var walk func(rel string)
	walk = func(rel string) {
		ents, err := os.ReadDir(filepath.Join(dir, filepath.FromSlash(rel)))
		if err != nil {
			out[rel+"/"] = propEnt{typ: TypeUnreadable}
			return
		}
		// an empty folder is no row: git lists none (R104)
		for _, e := range ents {
			if rel == "" && e.Name() == ".git" {
				continue // top-level .git is skipped on repository bases
			}
			p := path.Join(rel, e.Name())
			full := filepath.Join(dir, filepath.FromSlash(p))
			fi, err := os.Lstat(full)
			switch {
			case err != nil:
				out[p] = propEnt{typ: TypeUnreadable}
			case e.Name() == ".git": // exactly, as isDotGit (ruling B-d)
				out[p] = propEnt{typ: TypeRepoMeta}
			case fi.IsDir():
				walk(p)
			case fi.Mode()&fs.ModeSymlink != 0:
				target, _ := os.Readlink(full)
				out[p] = propEnt{TypeSymlink, ModeSymlink, SumOf([]byte(filepath.ToSlash(target))), 0}
			case fi.Mode().IsRegular():
				data, _ := os.ReadFile(full)
				m := ModeFile
				if fi.Mode()&0o100 != 0 {
					m = ModeExec
				}
				out[p] = propEnt{TypeFile, m, SumOf(data), fi.Mode() &^ fs.ModeType}
			default:
				// a fifo, socket or device is no row: git lists none (R104)
			}
		}
	}
	walk("")
	if runtime.GOOS != "darwin" {
		return out
	}
	// git names files in NFC on macOS (core.precomposeUnicode), whatever
	// spelling the disk keeps
	nfc := make(map[string]propEnt, len(out))
	for p, e := range out {
		nfc[norm.NFC.String(p)] = e
	}
	return nfc
}

// complete is the exit-0 predicate of dtreview: nothing torn, unreadable
// or unexamined.
func complete(cs *ChangeSet) bool {
	if cs.Torn {
		return false
	}
	for _, c := range cs.Changes() {
		if c.Kind == KindUnreadable || c.Kind == KindUnexamined {
			return false
		}
	}
	return true
}

func TestPropertyNoUnshownChangeAtExitZero(t *testing.T) {
	n := 60
	if testing.Short() {
		n = 10
	}
	completeLoads, midWalk := 0, 0
	for seed := range n {
		t.Run(fmt.Sprint(seed), func(t *testing.T) {
			rng := rand.New(rand.NewPCG(uint64(seed), 22))
			r := newRepoT(t)
			dir := r.dir
			propTree(rng, dir)
			r.git("add", "-A")
			r.git("commit", "--allow-empty", "-q", "-m", "base")
			for range rng.IntN(6) {
				propMutate(rng, dir)
			}
			// Mutations in the middle of the walk, at random reads, from
			// a source of its own (the walk reads in parallel).
			// Every third seed keeps mutating in every pass of the walk and
			// also moves a payload: a byte flipped in one file and flipped
			// back at a later read, so that no single moment holds what a
			// careless walk would certify.
			var mu sync.Mutex
			hookRng := rand.New(rand.NewPCG(uint64(seed), 23))
			left := rng.IntN(4)
			aggressive := seed%3 == 2
			if aggressive {
				left = 1 << 30
			}
			if left > 0 {
				midWalk++
			}
			var flipped string
			testHookAfterOpen = func(full string) {
				p, rerr := filepath.Rel(dir, full)
				if rerr != nil {
					return
				}
				p = filepath.ToSlash(p)
				mu.Lock()
				defer mu.Unlock()
				if aggressive && flipped != "" {
					propFlip(filepath.Join(dir, filepath.FromSlash(flipped)))
					flipped = ""
				} else if aggressive && hookRng.IntN(2) == 0 {
					if propFlip(filepath.Join(dir, filepath.FromSlash(p))) {
						flipped = p
					}
				}
				if left > 0 && hookRng.IntN(3) == 0 {
					left--
					propMutate(hookRng, dir)
				}
			}
			cs, err := Load(context.Background(), dir, "HEAD", "", Options{Git: testGit})
			testHookAfterOpen = nil
			if err != nil && strings.Contains(err.Error(), "git's list of the working tree") {
				// git refused the tree (an object of a type it cannot
				// read where a file was): one plain line, no review (R104),
				// not exit 0
				t.Logf("not complete: %v", err)
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if !complete(cs) {
				return // exit 1: says so
			}
			completeLoads++
			disk := propDisk(t, dir)
			_, tm := cs.Manifests()
			for p, d := range disk {
				e, ok := tm.Entries[p]
				if !ok || e.Type != d.typ || (d.typ == TypeFile || d.typ == TypeSymlink) && (e.Sum != d.sum || e.Mode != d.mode) {
					t.Errorf("exit 0, and %q on disk is %v %v %.8v; the load recorded %v %v %.8v (present %v)", p, d.typ, d.mode, d.sum, e.Type, e.Mode, e.Sum, ok)
				}
			}
			for p := range tm.Entries {
				if _, ok := disk[p]; !ok {
					t.Errorf("exit 0, and the load recorded %q, which is not on disk", p)
				}
			}
			if err := cs.Verify(); err != nil {
				t.Errorf("exit 0, and Verify: %v", err)
			}
		})
	}
	t.Logf("%d of %d loads complete (exit 0); %d with mutations during the walk", completeLoads, n, midWalk)
	if completeLoads == 0 {
		t.Error("no load was complete: the property was never exercised")
	}
}
