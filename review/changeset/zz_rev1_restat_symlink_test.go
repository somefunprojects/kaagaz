package changeset_test

import (
	"fmt"
	"os"
	"runtime"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/review/changeset"
)

func replaceSymlink(t *testing.T, path, target string) {
	t.Helper()
	_ = os.Remove(path)
	if err := os.Symlink(target, path); err != nil {
		t.Fatal(err)
	}
}

// BIG: writtenSince (fromgit.go:674) and the post-loop tear (fromgit.go:542)
// only check TypeFile, omitting TypeSymlink. When a.txt is read, then a.txt is
// updated and symlink zlink's target is changed before zlink is read,
// writtenSince ignores zlink, no re-list runs, and Load returns clean showing
// old a.txt beside new zlink — a state that never existed.
func TestZZRev1RestatSymlinkCrossFileSkew(t *testing.T) {
	f := newWalkFix(t)
	f.write("a.txt", "base\n")
	f.write("m.txt", "base\n")
	replaceSymlink(t, f.abs("zlink"), "base")
	f.commit()
	f.write("a.txt", "0\n")
	f.write("m.txt", "0\n")
	replaceSymlink(t, f.abs("zlink"), "0")
	time.Sleep(20 * time.Millisecond)

	defer runtime.GOMAXPROCS(runtime.GOMAXPROCS(1))
	mFull := f.abs("m.txt")
	swapped := false
	*changeset.R117bBeforeOpen = func(full string) {
		if full == mFull && !swapped {
			swapped = true
			f.write("a.txt", "1\n")
			replaceSymlink(t, f.abs("zlink"), "1")
		}
	}
	t.Cleanup(func() { *changeset.R117bBeforeOpen = nil })

	g := &listHookGit{}
	cs := restatLoad(t, f, g)
	if !swapped {
		t.Fatal("premise: hook did not run")
	}
	if cs.Torn {
		return
	}
	if a, l := shown(cs, "a.txt"), shown(cs, "zlink"); a == "0\n" && l == "1" {
		t.Fatalf("clean load (lists=%d) shows a.txt=%q beside zlink=%q, a state that never existed", g.lists, a, l)
	}
}

// BIG: a steady writer replacing a symlink's target before and after every
// re-list never triggers another pass or tears at the bound because
// writtenSince (fromgit.go:674) skips TypeSymlink.
func TestZZRev1RestatSymlinkSteadyWriterEndsTorn(t *testing.T) {
	f := newWalkFix(t)
	f.write("a.txt", "base\n")
	f.write("z.txt", "base\n")
	replaceSymlink(t, f.abs("link"), "base")
	f.commit()
	f.write("a.txt", "0\n")
	f.write("z.txt", "0\n")
	replaceSymlink(t, f.abs("link"), "0")
	time.Sleep(20 * time.Millisecond)

	g := &listHookGit{
		before: func(n int) {
			if n > 1 {
				replaceSymlink(t, f.abs("link"), fmt.Sprintf("b%d", n))
			}
		},
		after: func(n int) {
			if n == 1 {
				f.write("z.txt", "1\n") // triggers re-list
			} else {
				replaceSymlink(t, f.abs("link"), fmt.Sprintf("a%d", n))
			}
		},
	}
	cs := restatLoad(t, f, g)
	if g.lists < 2 {
		t.Fatalf("premise: git listed %d times, want >= 2", g.lists)
	}
	if !cs.Torn {
		t.Fatalf("steady symlink writer ended clean after %d lists with link=%q: %q", g.lists, shown(cs, "link"), rows(cs))
	}
	if g.lists != 3 {
		t.Errorf("git listed %d times, want 3 (MaxScans)", g.lists)
	}
	wantTorn(t, cs, "link")
}

// BIG: a regular file replaced by a symlink right after list 2 is caught by
// the re-stat loop (fromgit.go:519), re-read as TypeSymlink, and then skipped
// by writtenSince (fromgit.go:674). Load returns clean showing the post-list-2
// symlink while both git lists saw a regular file.
func TestZZRev1RestatFileReplacedBySymlinkAfterRelist(t *testing.T) {
	f := restatFix(t)
	g := &listHookGit{
		after: func(n int) {
			if n == 1 {
				f.write("z.txt", "1\n")
			} else if n == 2 {
				replaceSymlink(t, f.abs("a.txt"), "after-list2")
			}
		},
	}
	cs := restatLoad(t, f, g)
	if !cs.Torn {
		t.Fatalf("file replaced by symlink after list 2 ended clean (lists=%d) with a.txt=%q mode=%v: %q",
			g.lists, shown(cs, "a.txt"), fileAt(cs, "a.txt").New.Mode, rows(cs))
	}
}
