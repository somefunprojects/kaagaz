package changeset_test

import (
	"testing"
	"time"
)

// SMALL (added by restat, fromgit.go:552): late = append(..., stale...) retains
// stale entries even when they went to moved (not reread, so w.first[p] is
// never updated). When u/a.txt in an untracked WorkFolder is edited alongside a
// new sibling u/b.txt before list 2, relisted only tears u/b.txt, sameRow
// rejects u/a.txt because Files grew, and stale spins all MaxScans passes
// (up to 6.35 s) instead of stopping after pass 2.
func TestZZRev3RestatWorkFolderStaleSiblingSpinsToBound(t *testing.T) {
	f := newWalkFix(t)
	f.write("z.txt", "base\n")
	f.commit()
	f.write("z.txt", "0\n")
	f.write("u/a.txt", "0\n")
	time.Sleep(20 * time.Millisecond)

	g := &listHookGit{
		after: func(n int) {
			if n == 1 {
				f.write("z.txt", "1\n")
			}
		},
		before: func(n int) {
			if n == 2 {
				f.write("u/a.txt", "1\n")
				f.write("u/b.txt", "new\n")
			}
		},
	}
	cs := rev3RestatLoad(t, f, g, 5)
	if !cs.Torn {
		t.Fatalf("premise: expected torn")
	}
	if g.lists != 2 {
		t.Fatalf("stale file already in moved spun %d lists (bound 5) instead of stopping after pass 2", g.lists)
	}
}
