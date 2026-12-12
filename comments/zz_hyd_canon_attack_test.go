package comments

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/internal/diskguard"
)

func TestZZHydCanonCaseRenameFileInsideOneSecond(t *testing.T) {
	tmp := canonTemp(t)
	if !foldsCase(t, tmp) {
		t.Skip("volume is case-sensitive")
	}
	names := []string{"a.go", "A.go", "a.Go", "A.GO"}
	p0 := filepath.Join(tmp, names[0])
	ok(t, os.WriteFile(p0, []byte("package p\n"), 0o600))

	start := time.Now()
	cur := names[0]
	for i := 0; i < 60; i++ {
		checkCanon(t, fmt.Sprintf("iter %d before (%s)", i, cur), filepath.Join(tmp, "a.go"), filepath.Join(tmp, cur))
		checkCanon(t, fmt.Sprintf("iter %d exact (%s)", i, cur), filepath.Join(tmp, cur), filepath.Join(tmp, cur))
		next := names[(i+1)%len(names)]
		ok(t, os.Rename(filepath.Join(tmp, cur), filepath.Join(tmp, next)))
		cur = next
		checkCanon(t, fmt.Sprintf("iter %d after (%s)", i, cur), filepath.Join(tmp, "a.go"), filepath.Join(tmp, cur))
	}
	if d := time.Since(start); d > time.Second {
		t.Logf("note: 60 file renames + checks took %v (> 1s)", d)
	}

	// Resetting mtime back via Chtimes must not fool the stamp check because ctime moves.
	infoBefore, err := os.Lstat(tmp)
	ok(t, err)
	checkCanon(t, "warm before chtimes", filepath.Join(tmp, "a.go"), filepath.Join(tmp, cur))
	next := names[0]
	if cur == next {
		next = names[1]
	}
	ok(t, os.Rename(filepath.Join(tmp, cur), filepath.Join(tmp, next)))
	_ = os.Chtimes(tmp, infoBefore.ModTime(), infoBefore.ModTime())
	checkCanon(t, "after rename + chtimes back", filepath.Join(tmp, "a.go"), filepath.Join(tmp, next))
}

func TestZZHydCanonParentInodeReuseAndDeleteRecreate(t *testing.T) {
	tmp := canonTemp(t)
	fold := foldsCase(t, tmp)
	for i := 0; i < 30; i++ {
		dirName := "Parent"
		fileName := "Child.go"
		if i%2 == 1 {
			dirName = "parent"
			fileName = "child.go"
		}
		dirPath := filepath.Join(tmp, dirName)
		ok(t, os.Mkdir(dirPath, 0o700))
		ok(t, os.WriteFile(filepath.Join(dirPath, fileName), nil, 0o600))

		if fold {
			checkCanon(t, fmt.Sprintf("iter %d folded", i), filepath.Join(tmp, "PARENT", "CHILD.GO"), filepath.Join(tmp, dirName, fileName))
		}
		checkCanon(t, fmt.Sprintf("iter %d exact", i), filepath.Join(tmp, dirName, fileName), filepath.Join(tmp, dirName, fileName))
		ok(t, os.RemoveAll(dirPath))
	}
}

func TestZZHydCanonUnicodeNormalFormsMixedAndCase(t *testing.T) {
	tmp := canonTemp(t)
	ok(t, os.MkdirAll(filepath.Join(tmp, nfc), 0o700))
	if _, err := os.Stat(filepath.Join(tmp, nfd)); err != nil {
		t.Skip("volume does not fold normal forms")
	}
	ok(t, os.RemoveAll(filepath.Join(tmp, nfc)))

	// Mixed NFC ancestor + NFD leaf, queried in opposite forms and cases.
	nfcUpper := "CAFÉ"
	nfdUpper := "CAFE\u0301"
	ok(t, os.MkdirAll(filepath.Join(tmp, nfc, nfd), 0o700))
	ok(t, os.WriteFile(filepath.Join(tmp, nfc, nfd, "File.go"), nil, 0o600))

	readName := func(dir, a, b string) string {
		es, err := os.ReadDir(dir)
		ok(t, err)
		for _, e := range es {
			if e.Name() == a || e.Name() == b {
				return e.Name()
			}
		}
		t.Fatalf("neither %q nor %q in %s", a, b, dir)
		return ""
	}
	storedTop := readName(tmp, nfc, nfd)
	storedSub := readName(filepath.Join(tmp, storedTop), nfc, nfd)
	want := filepath.Join(tmp, storedTop, storedSub, "File.go")

	for _, q := range []string{
		filepath.Join(tmp, nfc, nfc, "file.go"),
		filepath.Join(tmp, nfd, nfd, "FILE.GO"),
		filepath.Join(tmp, nfd, nfc, "File.go"),
		filepath.Join(tmp, nfcUpper, nfdUpper, "file.go"),
	} {
		checkCanon(t, "query "+q, q, want)
	}

	// Rename top to uppercase NFC/NFD, check cache invalidation.
	ok(t, os.Rename(filepath.Join(tmp, storedTop), filepath.Join(tmp, nfcUpper)))
	storedTop2 := readName(tmp, nfcUpper, nfdUpper)
	want2 := filepath.Join(tmp, storedTop2, storedSub, "File.go")
	checkCanon(t, "after upper rename", filepath.Join(tmp, nfd, nfc, "file.go"), want2)
}

func TestZZHydCanonSymlinkChainAndLeafRetargeted(t *testing.T) {
	tmp := canonTemp(t)
	fold := foldsCase(t, tmp)
	ok(t, os.MkdirAll(filepath.Join(tmp, "One", "Sub"), 0o700))
	ok(t, os.MkdirAll(filepath.Join(tmp, "Two", "SUB"), 0o700))
	ok(t, os.WriteFile(filepath.Join(tmp, "One", "Sub", "a.go"), nil, 0o600))
	ok(t, os.WriteFile(filepath.Join(tmp, "Two", "SUB", "A.GO"), nil, 0o600))

	link2 := filepath.Join(tmp, "link2")
	link1 := filepath.Join(tmp, "link1")
	ok(t, os.Symlink(filepath.Join(tmp, "One"), link2))
	ok(t, os.Symlink(link2, link1))

	q1 := filepath.Join(link1, "Sub", "a.go")
	if fold {
		q1 = filepath.Join(link1, "sub", "A.go")
	}
	checkCanon(t, "chain -> One", q1, filepath.Join(tmp, "One", "Sub", "a.go"))

	// Retarget inner link2 -> Two while link1 is untouched.
	ok(t, os.Remove(link2))
	ok(t, os.Symlink(filepath.Join(tmp, "Two"), link2))
	q2 := filepath.Join(link1, "SUB", "A.GO")
	if fold {
		q2 = q1
	}
	checkCanon(t, "chain -> Two", q2, filepath.Join(tmp, "Two", "SUB", "A.GO"))

	// Leaf symlink retargeted.
	leaf := filepath.Join(tmp, "leaf")
	ok(t, os.Symlink(filepath.Join(tmp, "One", "Sub", "a.go"), leaf))
	checkCanon(t, "leaf -> One", leaf, filepath.Join(tmp, "One", "Sub", "a.go"))
	ok(t, os.Remove(leaf))
	ok(t, os.Symlink(filepath.Join(tmp, "Two", "SUB", "A.GO"), leaf))
	checkCanon(t, "leaf -> Two", leaf, filepath.Join(tmp, "Two", "SUB", "A.GO"))
}

func TestZZHydCanonCacheCapEviction(t *testing.T) {
	tmp := canonTemp(t)
	fold := foldsCase(t, tmp)

	// Populate > spellingsMax (4096) entries across 140 directories x 30 files = 4200 entries.
	const nDirs = 140
	const nFiles = 30
	for d := 0; d < nDirs; d++ {
		dir := filepath.Join(tmp, fmt.Sprintf("Dir-%03d", d))
		ok(t, os.Mkdir(dir, 0o700))
		for f := 0; f < nFiles; f++ {
			ok(t, os.WriteFile(filepath.Join(dir, fmt.Sprintf("File-%02d.go", f)), nil, 0o600))
		}
	}
	forgetSpellings()
	for d := 0; d < nDirs; d++ {
		for f := 0; f < nFiles; f++ {
			want := filepath.Join(tmp, fmt.Sprintf("Dir-%03d", d), fmt.Sprintf("File-%02d.go", f))
			q := want
			if fold && (d+f)%2 == 0 {
				q = filepath.Join(tmp, fmt.Sprintf("dir-%03d", d), fmt.Sprintf("file-%02d.go", f))
			}
			got, err := Canonical(q)
			ok(t, err)
			if got != want {
				t.Fatalf("populate (%d,%d): got %q, want %q", d, f, got, want)
			}
		}
	}

	// Rename an early entry and verify both evicted and surviving entries stay accurate.
	d0 := filepath.Join(tmp, "Dir-000")
	ok(t, os.Rename(filepath.Join(d0, "File-00.go"), filepath.Join(d0, "file-00.go")))
	checkCanon(t, "evicted renamed", filepath.Join(tmp, "Dir-000", "File-00.go"), filepath.Join(d0, "file-00.go"))
	if fold {
		checkCanon(t, "evicted renamed folded", filepath.Join(tmp, "dir-000", "FILE-00.GO"), filepath.Join(d0, "file-00.go"))
	}
	last := filepath.Join(tmp, fmt.Sprintf("Dir-%03d", nDirs-1), fmt.Sprintf("File-%02d.go", nFiles-1))
	checkCanon(t, "surviving entry", last, last)
}

func TestZZHydCanonConcurrentRenameRace(t *testing.T) {
	tmp := canonTemp(t)
	fold := foldsCase(t, tmp)
	if !fold {
		t.Skip("volume is case-sensitive")
	}

	curDir := "Proj"
	curSub := "Sub"
	curFile := "File.go"
	ok(t, os.MkdirAll(filepath.Join(tmp, curDir, curSub), 0o700))
	ok(t, os.WriteFile(filepath.Join(tmp, curDir, curSub, curFile), nil, 0o600))

	var stop atomic.Bool
	var wg sync.WaitGroup
	errs := make(chan string, 32)
	report := func(msg string) {
		select {
		case errs <- msg:
		default:
		}
	}

	for g := 0; g < 6; g++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			q := filepath.Join(tmp, "proj", "sub", "file.go")
			if id%2 == 1 {
				q = filepath.Join(tmp, "PROJ", "SUB", "FILE.GO")
			}
			for !stop.Load() {
				got, err := Canonical(q)
				if err != nil {
					if !os.IsNotExist(err) {
						report(fmt.Sprintf("reader %d error: %v", id, err))
					}
					continue
				}
				if !strings.EqualFold(got, q) {
					report(fmt.Sprintf("reader %d unexpected path: %q", id, got))
				}
			}
		}(g)
	}

	dirNames := []string{"Proj", "proj", "PROJ"}
	subNames := []string{"Sub", "sub", "SUB"}
	fileNames := []string{"File.go", "file.go", "FILE.GO"}
	for i := 0; i < 150; i++ {
		nextFile := fileNames[(i+1)%len(fileNames)]
		ok(t, os.Rename(filepath.Join(tmp, curDir, curSub, curFile), filepath.Join(tmp, curDir, curSub, nextFile)))
		curFile = nextFile

		if i%3 == 0 {
			nextSub := subNames[(i/3+1)%len(subNames)]
			ok(t, os.Rename(filepath.Join(tmp, curDir, curSub), filepath.Join(tmp, curDir, nextSub)))
			curSub = nextSub
		}
		if i%5 == 0 {
			nextDir := dirNames[(i/5+1)%len(dirNames)]
			ok(t, os.Rename(filepath.Join(tmp, curDir), filepath.Join(tmp, nextDir)))
			curDir = nextDir
		}
	}
	stop.Store(true)
	wg.Wait()
	close(errs)
	for msg := range errs {
		t.Error(msg)
	}

	// After the writer stops, no racing reader may have poisoned the cache with a stale spelling.
	want := filepath.Join(tmp, curDir, curSub, curFile)
	for _, q := range []string{
		filepath.Join(tmp, "proj", "sub", "file.go"),
		filepath.Join(tmp, "PROJ", "SUB", "FILE.GO"),
		want,
	} {
		checkCanon(t, "post-race "+q, q, want)
	}
}

func TestZZHydCanonCtimeMoveWithUnchangedListingAndCacheHitObservation(t *testing.T) {
	tmp := canonTemp(t)
	ok(t, os.MkdirAll(filepath.Join(tmp, "Keep", "Inner"), 0o700))
	target := filepath.Join(tmp, "Keep", "Inner")
	if foldsCase(t, tmp) {
		target = filepath.Join(tmp, "keep", "inner")
	}
	want := filepath.Join(tmp, "Keep", "Inner")

	var readdirs atomic.Int32
	stop := diskguard.Observe(func(op, path string) {
		if op == "readdir" && strings.HasPrefix(path, tmp) {
			readdirs.Add(1)
		}
	})
	defer stop()

	// Cold call: lists tmp and Keep.
	forgetSpellings()
	readdirs.Store(0)
	checkCanon(t, "cold", target, want)
	if readdirs.Load() == 0 {
		t.Errorf("cold call did 0 readdirs")
	}

	// Warm call: zero readdirs under tmp.
	readdirs.Store(0)
	checkCanon(t, "warm", target, want)
	if n := readdirs.Load(); n != 0 {
		t.Errorf("warm call did %d readdirs, want 0", n)
	}

	// Move tmp's ctime without changing its listing (chmod same mode).
	ok(t, os.Chmod(tmp, 0o700))
	readdirs.Store(0)
	checkCanon(t, "after chmod", target, want)
	if readdirs.Load() == 0 {
		t.Errorf("call after ctime change did 0 readdirs")
	}

	// Warm again: zero readdirs.
	readdirs.Store(0)
	checkCanon(t, "warm after chmod", target, want)
	if n := readdirs.Load(); n != 0 {
		t.Errorf("warm call after chmod did %d readdirs, want 0", n)
	}
}

func TestZZHydCanonHardLinks(t *testing.T) {
	tmp := canonTemp(t)
	fold := foldsCase(t, tmp)
	ok(t, os.MkdirAll(filepath.Join(tmp, "D1"), 0o700))
	ok(t, os.MkdirAll(filepath.Join(tmp, "D2"), 0o700))

	a := filepath.Join(tmp, "D1", "Alpha.go")
	b := filepath.Join(tmp, "D1", "Beta.go")
	c := filepath.Join(tmp, "D2", "Gamma.go")
	ok(t, os.WriteFile(a, []byte("x"), 0o600))
	ok(t, os.Link(a, b))
	ok(t, os.Link(a, c))

	for i := 0; i < 3; i++ {
		if fold {
			// Note: listed checks EqualFold before SameFile, so folded query for Beta.go
			// returns Beta.go (unlike pre-change Canonical which returned Alpha.go).
			for _, tc := range []struct{ spell, want string }{
				{filepath.Join(tmp, "d1", "alpha.go"), a},
				{filepath.Join(tmp, "d1", "beta.go"), b},
				{filepath.Join(tmp, "d2", "gamma.go"), c},
			} {
				got, err := Canonical(tc.spell)
				ok(t, err)
				if got != tc.want {
					t.Errorf("Canonical(%q) = %q, want %q", tc.spell, got, tc.want)
				}
			}
		}
		checkCanon(t, "alpha exact", a, a)
		checkCanon(t, "beta exact", b, b)
		checkCanon(t, "gamma exact", c, c)
	}

	// Unlink Alpha.go and rename Beta.go -> beta.go.
	ok(t, os.Remove(a))
	b2 := filepath.Join(tmp, "D1", "beta.go")
	ok(t, os.Rename(b, b2))
	checkCanon(t, "alpha gone", a, a)
	if fold {
		checkCanon(t, "beta renamed", filepath.Join(tmp, "d1", "BETA.GO"), b2)
	}
	checkCanon(t, "gamma intact", c, c)
}

func TestZZHydCanonDarwinPrivateVar(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("macOS only")
	}
	checkCanon(t, "/var", "/var", "/private/var")
	checkCanon(t, "/private/var", "/private/var", "/private/var")
	checkCanon(t, "/VAR", "/VAR", "/private/var")
	checkCanon(t, "/Private/Var", "/Private/Var", "/private/var")
	checkCanon(t, "/var/tmp", "/var/tmp", "/private/var/tmp")
	checkCanon(t, "/tmp", "/tmp", "/private/tmp")
}

func TestZZHydCanonDiskguardObservesCalls(t *testing.T) {
	tmp := canonTemp(t)
	ok(t, os.MkdirAll(filepath.Join(tmp, "Sub"), 0o700))
	target := filepath.Join(tmp, "Sub")

	var evals, lstats atomic.Int32
	stop := diskguard.Observe(func(op, _ string) {
		switch op {
		case "evalsymlinks":
			evals.Add(1)
		case "lstat":
			lstats.Add(1)
		}
	})
	defer stop()

	_, err := Canonical(target)
	ok(t, err)
	if evals.Load() == 0 || lstats.Load() == 0 {
		t.Errorf("Canonical bypassed diskguard: evalsymlinks=%d lstat=%d", evals.Load(), lstats.Load())
	}
}
