package changeset_test

import (
	"runtime"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/review/changeset"
)

// BIG (pre-existing in readListed fromgit.go:785-787): when a.txt is read as
// "0\n", then a writer updates a.txt to "1\n" and deletes z.txt before z.txt
// is read, readListed treats z.txt as a settled delete on pass 2 and drops it
// from w.m.Entries without populating w.first["z.txt"]. writtenSince sees only
// old stats, no re-list or re-stat runs, and Load returns clean showing
// a.txt="0\n" with z.txt deleted — a state that never existed.
func TestZZRev1RestatDeletedFileCrossFileSkew(t *testing.T) {
	f := newWalkFix(t)
	f.write("a.txt", "base\n")
	f.write("m.txt", "base\n")
	f.write("z.txt", "base\n")
	f.commit()
	f.write("a.txt", "0\n")
	f.write("m.txt", "0\n")
	f.write("z.txt", "0\n")
	time.Sleep(20 * time.Millisecond)

	defer runtime.GOMAXPROCS(runtime.GOMAXPROCS(1))
	mFull := f.abs("m.txt")
	swapped := false
	*changeset.R117bBeforeOpen = func(full string) {
		if full == mFull && !swapped {
			swapped = true
			f.write("a.txt", "1\n")
			f.remove("z.txt")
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
	z := fileAt(cs, "z.txt")
	if a := shown(cs, "a.txt"); a == "0\n" && z != nil && z.Status == changeset.Deleted {
		t.Fatalf("clean load (lists=%d) shows a.txt=%q with z.txt deleted, a state that never existed: %q", g.lists, a, rows(cs))
	}
}
