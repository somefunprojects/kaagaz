package changeset_test

import (
	"os"
	"testing"
	"time"
)

// BIG: swapping a parent directory after list 2 with an older staged directory
// (mv d old_d && mv staging d) changes d/x.txt's inode without updating
// d/x.txt's mtime or ctime. The re-stat loop (fromgit.go:519) sees the inode
// change and re-reads d/x.txt ("1\n"), then writtenSince (fromgit.go:539) sees
// old mtime/ctime < listedN and ends clean — showing d/x.txt="1\n" while
// hiding d/y.txt="SECRET\n" that always existed alongside it.
func TestZZRev1RestatDirSwapAfterRelistHidesSibling(t *testing.T) {
	f := newWalkFix(t)
	f.write(".gitignore", "staging/\nold_d/\n")
	f.write("z.txt", "base\n")
	f.write("d/x.txt", "base\n")
	f.commit()
	f.write("z.txt", "0\n")
	f.write("d/x.txt", "0\n")
	f.write("staging/x.txt", "1\n")
	f.write("staging/y.txt", "SECRET\n")
	time.Sleep(20 * time.Millisecond)

	g := &listHookGit{
		after: func(n int) {
			if n == 1 {
				f.write("z.txt", "1\n")
			} else if n == 2 {
				f.move("d", "old_d")
				f.move("staging", "d")
			}
		},
	}
	cs := restatLoad(t, f, g)
	if cs.Torn {
		return
	}
	if x, y := shown(cs, "d/x.txt"), fileAt(cs, "d/y.txt"); x == "1\n" && y == nil {
		t.Fatalf("clean load (lists=%d) shows d/x.txt=%q while hiding sibling d/y.txt: %q", g.lists, x, rows(cs))
	}
}

// BIG: replacing directory d with a symlink d -> staging after list 2 (where
// staging/x.txt has old mtime/ctime) causes re-stat (fromgit.go:519) to follow
// the symlink, re-read d/x.txt="1\n", and return clean showing d/x.txt as a
// regular file with no symlink row for d and sibling d/y.txt hidden.
func TestZZRev1RestatDirToSymlinkAfterRelist(t *testing.T) {
	f := newWalkFix(t)
	f.write(".gitignore", "staging/\nold_d/\n")
	f.write("z.txt", "base\n")
	f.write("d/x.txt", "base\n")
	f.commit()
	f.write("z.txt", "0\n")
	f.write("d/x.txt", "0\n")
	f.write("staging/x.txt", "1\n")
	f.write("staging/y.txt", "SECRET\n")
	time.Sleep(20 * time.Millisecond)

	g := &listHookGit{
		after: func(n int) {
			if n == 1 {
				f.write("z.txt", "1\n")
			} else if n == 2 {
				f.move("d", "old_d")
				if err := os.Symlink("staging", f.abs("d")); err != nil {
					t.Error(err)
				}
			}
		},
	}
	cs := restatLoad(t, f, g)
	if cs.Torn {
		return
	}
	if x, d := shown(cs, "d/x.txt"), fileAt(cs, "d"); x == "1\n" && d == nil {
		t.Fatalf("clean load (lists=%d) shows d/x.txt=%q through symlink d with no row for d: %q", g.lists, x, rows(cs))
	}
}
