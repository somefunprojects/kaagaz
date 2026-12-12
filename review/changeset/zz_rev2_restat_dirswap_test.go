package changeset_test

import (
	"runtime"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/review/changeset"
)

// BIG: a folder swapped between git's first list and the reads, with
// nothing late by its times, starts no re-list at all (fromgit.go:492:
// late comes from writtenSince(listed0) and w.gone only), so no re-stat
// runs: a staged folder's files keep their old mtime and ctime across a
// rename. The load ends clean showing staging's d/x.txt and hiding its
// sibling d/y.txt, a state that never existed.
func TestZZRev2RestatDirSwapBeforeFirstRead(t *testing.T) {
	f := newWalkFix(t)
	f.write(".gitignore", "staging/\nold_d/\n")
	f.write("d/x.txt", "base\n")
	f.commit()
	f.write("d/x.txt", "0\n")
	f.write("staging/x.txt", "1\n")
	f.write("staging/y.txt", "SECRET\n")
	time.Sleep(20 * time.Millisecond)

	g := &listHookGit{after: func(n int) {
		if n == 1 {
			f.move("d", "old_d")
			f.move("staging", "d")
		}
	}}
	cs := restatLoad(t, f, g)
	if cs.Torn {
		return
	}
	if x, y := shown(cs, "d/x.txt"), fileAt(cs, "d/y.txt"); x == "1\n" && y == nil {
		t.Fatalf("clean load (lists=%d) shows d/x.txt=%q and hides sibling d/y.txt: %q", g.lists, x, rows(cs))
	}
}

// BIG: the same swap in the middle of the first reads mixes two folders'
// bytes: d/w.txt read from the old d, d/x.txt from the new one. Both keep
// old times, nothing is late, no re-list runs, and the load ends clean
// with a pair that never stood together on disk.
func TestZZRev2RestatDirSwapMidFirstReads(t *testing.T) {
	f := newWalkFix(t)
	f.write(".gitignore", "staging/\nold_d/\n")
	f.write("d/w.txt", "base\n")
	f.write("d/x.txt", "base\n")
	f.commit()
	f.write("d/w.txt", "0\n")
	f.write("d/x.txt", "0\n")
	f.write("staging/w.txt", "1\n")
	f.write("staging/x.txt", "1\n")
	time.Sleep(20 * time.Millisecond)

	defer runtime.GOMAXPROCS(runtime.GOMAXPROCS(1))
	xFull := f.abs("d/x.txt")
	swapped := false
	*changeset.R117bBeforeOpen = func(full string) {
		if full == xFull && !swapped {
			swapped = true
			f.move("d", "old_d")
			f.move("staging", "d")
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
	if w, x := shown(cs, "d/w.txt"), shown(cs, "d/x.txt"); w != x {
		t.Fatalf("clean load (lists=%d) shows d/w.txt=%q beside d/x.txt=%q, never on disk together: %q", g.lists, w, x, rows(cs))
	}
}

// BIG: the round-1 fix keeps a re-stat change late a pass more, but a
// swap between pass 2's re-stat and its reread is seen by no re-stat. c.txt
// and d/z.txt are late; while c.txt is read again, d is swapped for a
// staged folder whose files keep old times, so d/z.txt is read again from
// it, writtenSince(listedN) settles it, and no pass follows. The load ends
// clean with d/w.txt from the old folder beside d/z.txt from the new one,
// and the new folder's d/y.txt hidden.
func TestZZRev2RestatDirSwapDuringReread(t *testing.T) {
	f := newWalkFix(t)
	f.write(".gitignore", "staging/\nold_d/\n")
	f.write("c.txt", "base\n")
	f.write("d/w.txt", "base\n")
	f.write("d/z.txt", "base\n")
	f.commit()
	f.write("c.txt", "0\n")
	f.write("d/w.txt", "0\n")
	f.write("d/z.txt", "0\n")
	f.write("staging/w.txt", "S\n")
	f.write("staging/z.txt", "S\n")
	f.write("staging/y.txt", "SECRET\n")
	time.Sleep(20 * time.Millisecond)

	defer runtime.GOMAXPROCS(runtime.GOMAXPROCS(1))
	cFull := f.abs("c.txt")
	opens, swapped := 0, false
	*changeset.R117bBeforeOpen = func(full string) {
		if full != cFull {
			return
		}
		if opens++; opens == 2 && !swapped { // c.txt's reread in pass 2, before d/z.txt's
			swapped = true
			f.move("d", "old_d")
			f.move("staging", "d")
		}
	}
	t.Cleanup(func() { *changeset.R117bBeforeOpen = nil })

	g := &listHookGit{after: func(n int) {
		if n == 1 { // late: pass 2 lists again and reads both again
			f.write("c.txt", "1\n")
			f.write("d/z.txt", "1\n")
		}
	}}
	cs := restatLoad(t, f, g)
	if !swapped {
		t.Fatalf("premise: no reread of c.txt (opens=%d, lists=%d)", opens, g.lists)
	}
	if cs.Torn {
		return
	}
	if w, z := shown(cs, "d/w.txt"), shown(cs, "d/z.txt"); w != z || fileAt(cs, "d/y.txt") == nil {
		t.Fatalf("clean load (lists=%d) shows d/w.txt=%q beside d/z.txt=%q, d/y.txt shown: %v: %q", g.lists, w, z, fileAt(cs, "d/y.txt") != nil, rows(cs))
	}
}
