package changeset

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// Reviewer (Fable), 2026-12-12, on the load's re-list (gitTree: late,
// writtenSince).
//
// A listed file is "late" when its mtime or ctime is at or after the moment
// git's list began, and stays late while that holds at each re-list. A file
// whose mtime is ahead of the clock (written while the clock ran ahead and
// was then set right, unpacked from an archive, copied with its times from
// another machine, a build tool's stamp) is at or after every list the load
// will ever make: it is read again at every pass and the load ends "changed
// during scan: written after git listed the tree" at its bound, though
// nothing wrote the tree. Every load of that tree does, until the clock
// passes the stamp: the review of a tree at rest can never be finished.
//
// A stamp ahead of the clock says nothing about when the file was written;
// the load has other evidence that it holds still (the same stat and the
// same row at two lists).
func TestZZFableFutureMtimeTearsEveryLoad(t *testing.T) {
	r := newRepoT(t)
	r.write("f.txt", "0\n")
	r.write("keep.txt", "k\n")
	base := r.commit()
	r.write("f.txt", "changed\n")
	ahead := time.Now().Add(time.Hour)
	if err := os.Chtimes(filepath.Join(r.dir, "f.txt"), ahead, ahead); err != nil {
		t.Fatal(err)
	}
	time.Sleep(20 * time.Millisecond) // its ctime (now) is before the list begins

	var pauses []time.Duration
	old := scanWait
	scanWait = func(_ context.Context, d time.Duration) { pauses = append(pauses, d) }
	defer func() { scanWait = old }()

	for n := 1; n <= 2; n++ {
		pauses = nil
		cs, err := Load(context.Background(), r.dir, base, "", Options{Git: testGit})
		if err != nil {
			t.Fatal(err)
		}
		var total time.Duration
		for _, d := range pauses {
			total += d
		}
		if cs.Torn {
			why := ""
			for _, f := range cs.Files {
				for _, c := range f.Changes {
					if c.Path == "f.txt" {
						why = c.Detail
					}
				}
			}
			t.Errorf("load %d of a tree at rest is torn after %d pauses (%v): f.txt, whose mtime is an hour ahead of the clock, is %q", n, len(pauses), total, why)
		}
	}
}
