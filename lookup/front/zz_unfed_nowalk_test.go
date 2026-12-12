package front

import (
	"context"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/index/workspace"
	"github.com/somefunprojects/kaagaz/internal/diskguard"
	"github.com/somefunprojects/kaagaz/internal/testgit"
)

// distRepo is a repo whose gitignored dist/ holds n Go files in folders
// of 1000 (empty files: cheap), plus z.go, gitignored too.
func distRepo(t *testing.T, n int) string {
	root := newRepo(t)
	write(t, filepath.Join(root, ".gitignore"), "dist/\nz.go\n")
	write(t, filepath.Join(root, "z.go"), "package a\n")
	for i := 0; i < n; i++ {
		p := filepath.Join(root, "dist", fmt.Sprintf("d%d", i/1000), fmt.Sprintf("f%d.go", i))
		if i%1000 == 0 {
			if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
				t.Fatal(err)
			}
		}
		if err := os.WriteFile(p, nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

func distSnap(t *testing.T, root string) *workspace.Snapshot {
	ws, err := workspace.Open(context.Background(), root)
	if err != nil {
		t.Fatal(err)
	}
	s, err := ws.Refresh(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// Promise 1 for the gopls feed: unfed makes no file system call; a
// gitignored folder is neither walked nor counted (manager's ruling).
func TestZZUnfedNeverWalksIgnored(t *testing.T) {
	root := distRepo(t, 50)
	s := distSnap(t, root)
	diskguard.Arm(io.Discard)
	done := diskguard.UI("unfed")
	files, dirs := unfed(s)
	done()
	if hits := diskguard.Take(); len(hits) != 0 {
		t.Fatalf("unfed made %d file system calls, first %s %s", len(hits), hits[0].Op, hits[0].Path)
	}
	if files != 1 || dirs != 0 {
		t.Fatalf("unfed = %d files, %d folders; want z.go only", files, dirs)
	}
	fk := newFake(t)
	h := newHooked(t, fk.options())
	if ans := h.answer(t, atCall(root)); ans.Unfed != 1 || ans.UnfedDirs != 0 {
		t.Fatalf("answer Unfed %d, UnfedDirs %d", ans.Unfed, ans.UnfedDirs)
	}
}

// oldUnfed is the walk unfed did before (cce9ad45), for the timing only.
func oldUnfed(root string, snap *workspace.Snapshot) int {
	files, dirs := snap.IgnoredPaths()
	n := 0
	for _, p := range slices.Concat(files, snap.Skipped.TooLarge, snap.Skipped.Symlinks) {
		if goRelevant(p) && goVisible(p) {
			n++
		}
	}
	exists := func(dir, name string) bool { _, err := diskguard.Lstat(filepath.Join(dir, name)); return err == nil }
	for _, d := range dirs {
		if !goVisible(d) {
			continue
		}
		_ = diskguard.WalkDir(filepath.Join(root, filepath.FromSlash(d)), func(p string, e fs.DirEntry, err error) error {
			switch {
			case err != nil:
			case e.IsDir():
				if !goVisible(e.Name()) || exists(p, ".git") || exists(p, "go.mod") {
					return filepath.SkipDir
				}
			case goRelevant(e.Name()) && goVisible(e.Name()) && (e.Type().IsRegular() || e.Type()&fs.ModeSymlink != 0):
				n++
			}
			return nil
		})
	}
	return n
}

// Timing, 20k-file gitignored dist/: the old walk against unfed now, and
// a whole query (fake gopls). Not -short.
func TestZZUnfedTiming(t *testing.T) {
	if testing.Short() {
		t.Skip("timing")
	}
	root := distRepo(t, 20_000)
	s := distSnap(t, root)
	oldUnfed(root, s) // warm
	t0 := time.Now()
	const reps = 5
	for range reps {
		oldUnfed(root, s)
	}
	old := time.Since(t0) / reps
	t0 = time.Now()
	for range reps {
		unfed(s)
	}
	now := time.Since(t0) / reps
	fk := newFake(t)
	h := newHooked(t, fk.options())
	h.answer(t, atCall(root))
	t0 = time.Now()
	for range reps {
		h.answer(t, atCall(root))
	}
	q := time.Since(t0) / reps
	t.Logf("20k ignored Go files: old unfed walk %v, unfed now %v; one query now %v", old, now, q)
}

// A collapsed untracked folder (index/workspace) is counted as a folder
// gopls may load but is never fed; a gitignored one is not counted.
func TestZZUnfedCountsCollapsedFolders(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git")
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	root := realTemp(t)
	if out, err := testgit.Command("", "init", "-q", root).CombinedOutput(); err != nil {
		t.Fatalf("git init: %v %s", err, out)
	}
	write(t, filepath.Join(root, ".gitignore"), "dist/\n")
	write(t, filepath.Join(root, "dist", "x.go"), "package d\n")
	for i := 0; i < 2100; i++ {
		write(t, filepath.Join(root, "gen", fmt.Sprintf("d%d", i/500), fmt.Sprintf("f%d.go", i)), "package g\n")
	}
	s := distSnap(t, root)
	if len(s.Skipped.Collapsed) != 1 || s.Skipped.Collapsed[0].Dir != "gen" {
		t.Fatalf("Collapsed = %+v (%q)", s.Skipped.Collapsed, s.Skipped.Short())
	}
	if files, dirs := unfed(s); files != 0 || dirs != 1 {
		t.Fatalf("unfed = %d files, %d folders; want gen/ only", files, dirs)
	}
}
