package fileid

import (
	"fmt"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
)

// counted counts the file system calls fileid makes until the returned
// function puts the real ones back.
func counted(t *testing.T) (calls *atomic.Int64, lists *atomic.Int64) {
	t.Helper()
	calls, lists = new(atomic.Int64), new(atomic.Int64)
	l0, s0, r0, e0 := lstat, stat, readDir, evalSymlinks
	lstat = func(p string) (os.FileInfo, error) { calls.Add(1); return l0(p) }
	stat = func(p string) (os.FileInfo, error) { calls.Add(1); return s0(p) }
	readDir = func(p string) ([]os.DirEntry, error) { calls.Add(1); lists.Add(1); return r0(p) }
	evalSymlinks = func(p string) (string, error) { calls.Add(1); return e0(p) }
	t.Cleanup(func() { lstat, stat, readDir, evalSymlinks = l0, s0, r0, e0 })
	return calls, lists
}

// TestBatchNamesAsNameDoes: a batch's answer is Name's for every kind of
// spelling (exact, case-folded, NFD, a symlink in and out of the root, a
// symlinked directory, a file not there yet, a directory not there yet).
func TestBatchNamesAsNameDoes(t *testing.T) {
	root := t.TempDir()
	out := t.TempDir()
	write(t, filepath.Join(root, "Dir", "c.go"), "x")
	write(t, filepath.Join(root, "Dir", "sub", "d.go"), "x")
	write(t, filepath.Join(root, "é.go"), "y")
	write(t, filepath.Join(out, "o.go"), "o")
	links := os.Symlink("Dir/c.go", filepath.Join(root, "l.go")) == nil &&
		os.Symlink("Dir", filepath.Join(root, "ld")) == nil &&
		os.Symlink(filepath.Join(out, "o.go"), filepath.Join(root, "out.go")) == nil
	paths := []string{"Dir/c.go", "dir/C.go", "DIR/SUB/d.go", "Dir/sub/D.GO", "é.go", "é.go", "Dir/new.go", "New/x.go", "dir/new/x.go",
		filepath.Join(root, "dir", "c.go")}
	if links {
		paths = append(paths, "l.go", "ld/c.go", "LD/sub/d.go", "out.go", "ld/new.go")
	}
	b := New(root).Batch()
	for _, p := range paths {
		want, werr := New(root).Name(p)
		got, gerr := b.Name(p)
		if got != want || (werr == nil) != (gerr == nil) {
			t.Errorf("%s: batch %q, %v; Name %q, %v", p, got, gerr, want, werr)
		}
	}
}

// TestBatchListsEachDirectoryOnce: 200 files in 20 directories list 21
// directories plus the ancestors of the root, once each.
func TestBatchListsEachDirectoryOnce(t *testing.T) {
	root := t.TempDir()
	var paths []string
	for i := 0; i < 200; i++ {
		p := fmt.Sprintf("d%02d/f%03d.go", i%20, i)
		write(t, filepath.Join(root, filepath.FromSlash(p)), "x")
		paths = append(paths, p)
	}
	n := New(root)
	real, err := filepath.EvalSymlinks(root) // ancestors as listed: /var is /private/var on macOS
	if err != nil {
		t.Fatal(err)
	}
	_, lists := counted(t)
	b := n.Batch()
	for _, p := range paths {
		if got, err := b.Name(p); err != nil || got != p {
			t.Fatalf("%s: %q, %v", p, got, err)
		}
	}
	depth := 0
	for d := real; filepath.Dir(d) != d; d = filepath.Dir(d) {
		depth++
	}
	if got, max := lists.Load(), int64(depth+20+1); got > max {
		t.Errorf("listed %d directories for 200 files in 20 (at most %d)", got, max)
	}
}

// TestLookupNeverAsksTheDisk: Lookup answers from what Name decided, with
// no file system call, and only for a spelling that is itself a name (any
// other is an answer about the past: R102 round 2); Known answers those
// too, for questions about what is open, and by another case on a volume
// that folds case. A path never named is not known.
func TestLookupNeverAsksTheDisk(t *testing.T) {
	root := t.TempDir()
	write(t, filepath.Join(root, "Dir", "c.go"), "x")
	n := New(root)
	if _, err := n.Name("dir/C.go"); err != nil {
		t.Fatal(err)
	}
	insensitive := caseInsensitiveNow(root)
	calls, _ := counted(t)
	for _, p := range []string{"Dir/c.go", filepath.Join(root, "Dir", "c.go")} {
		if got, ok := n.Lookup(p); !ok || got != "Dir/c.go" {
			t.Errorf("Lookup(%s) = %q, %v", p, got, ok)
		}
	}
	if got, ok := n.Lookup("dir/C.go"); insensitive && ok {
		t.Errorf("Lookup of another spelling answered %q: only Name may", got)
	}
	if insensitive {
		for _, p := range []string{"dir/C.go", "DIR/C.GO"} {
			if got, ok := n.Known(p); !ok || got != "Dir/c.go" {
				t.Errorf("Known(%s) = %q, %v", p, got, ok)
			}
		}
	}
	if _, ok := n.Lookup("Dir/other.go"); ok {
		t.Error("a path never named is known")
	}
	if _, ok := n.Known("../x.go"); ok {
		t.Error("a path outside is known")
	}
	if c := calls.Load(); c != 0 {
		t.Errorf("Lookup and Known made %d file system calls", c)
	}
	n.Forget("dir/C.go")
	if _, ok := n.Known("dir/C.go"); ok {
		t.Error("forgotten, still known")
	}
	if _, ok := n.Lookup("Dir/c.go"); ok {
		t.Error("the name of a forgotten spelling still known")
	}
}

// TestARetargetedLinkIsNamedAgain: a name remembered for a link is checked
// at the next Name (as SameFile did): retargeted, it is the new target.
func TestARetargetedLinkIsNamedAgain(t *testing.T) {
	root := t.TempDir()
	write(t, filepath.Join(root, "a.go"), "a")
	write(t, filepath.Join(root, "b.go"), "b")
	link := filepath.Join(root, "l.go")
	if err := os.Symlink("a.go", link); err != nil {
		t.Skip(err)
	}
	n := New(root)
	if got := name(t, n, "l.go"); got != "a.go" {
		t.Fatalf("%q", got)
	}
	os.Remove(link)
	if err := os.Symlink("b.go", link); err != nil {
		t.Fatal(err)
	}
	if got := name(t, n, "l.go"); got != "b.go" {
		t.Fatalf("retargeted: %q, want b.go", got)
	}
	// a file replaced by a link to another is that other one now
	os.Remove(filepath.Join(root, "a.go"))
	if err := os.Symlink("b.go", filepath.Join(root, "a.go")); err != nil {
		t.Fatal(err)
	}
	if got := name(t, n, "a.go"); got != "b.go" {
		t.Fatalf("a.go replaced by a link to b.go: %q", got)
	}
	n.LearnLinks(root)
	if got, ok := n.Known("l.go"); !ok || got != "b.go" {
		t.Errorf("Known(l.go) after LearnLinks = %q, %v", got, ok)
	}
}

func caseInsensitiveNow(dir string) bool {
	_, err := os.Stat(filepath.Join(dir, "DIR"))
	return err == nil
}
