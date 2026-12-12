package changeset_test

import (
	"context"
	"runtime"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/review/changeset"
	"github.com/somefunprojects/kaagaz/review/gitguard"
	"github.com/somefunprojects/kaagaz/review/gitsource"
)

func rev3RestatLoad(t *testing.T, f *walkFix, g *listHookGit, maxScans int) *changeset.ChangeSet {
	t.Helper()
	g.GitList = gitsource.Git
	f.opts.MaxScans = maxScans
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	o := f.opts
	o.BaseBlobs, o.Git = gitguard.Blobs, g
	cs, err := changeset.Load(ctx, f.dir, "HEAD", "", o)
	if err != nil {
		t.Fatal(err)
	}
	return cs
}

// SMALL (added by round 3, ba5f91533, fromgit.go:547,554): a file deleted
// before its first read (w.gone, so w.first[p] is unset) and recreated before
// listed2 settled cleanly in 2 lists on e97136890. Round 3 compares the newly
// read (dev, ino) against zero was[p] without checking was[p].present, keeping
// p late past MaxScans=2 and tearing the load (or costing an extra pass 3).
func TestZZRev3RestatOpenQGoneRecreatedMaxScans2(t *testing.T) {
	f := newWalkFix(t)
	f.write("a.txt", "base\n")
	f.write("b.txt", "base\n")
	f.commit()
	f.write("a.txt", "0\n")
	f.write("b.txt", "0\n")
	time.Sleep(20 * time.Millisecond)

	defer runtime.GOMAXPROCS(runtime.GOMAXPROCS(1))
	bFull := f.abs("b.txt")
	bAfter := false
	*changeset.R117bAfterOpen = func(full string) {
		if full == bFull && !bAfter {
			bAfter = true
			f.write("b.txt", "1\n")
		}
	}
	bOpens, recreated := 0, false
	*changeset.R117bBeforeOpen = func(full string) {
		if full == bFull {
			bOpens++
			if bOpens == 2 && !recreated {
				recreated = true
				f.write("a.txt", "1\n")
			}
		}
	}
	t.Cleanup(func() {
		*changeset.R117bAfterOpen = nil
		*changeset.R117bBeforeOpen = nil
	})

	g := &listHookGit{
		after: func(n int) {
			if n == 1 {
				f.remove("a.txt")
			}
		},
	}
	cs := rev3RestatLoad(t, f, g, 2)
	if !bAfter || !recreated || g.lists != 2 {
		t.Fatalf("premise: bAfter=%v recreated=%v lists=%d", bAfter, recreated, g.lists)
	}
	if cs.Torn {
		t.Fatalf("file deleted before read 1 and settled recreated before listed2 tore at MaxScans=2 (lists=%d): %q", g.lists, rows(cs))
	}
	if got := shown(cs, "a.txt"); got != "1\n" {
		t.Errorf("a.txt=%q, want 1\\n", got)
	}
}
