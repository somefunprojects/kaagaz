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

type rev3FailList2Git struct {
	changeset.GitList
	lists int
}

func (g *rev3FailList2Git) List(ctx context.Context, dir, base string, ignored bool) (*changeset.WorkList, error) {
	g.lists++
	if g.lists == 2 {
		return nil, changeset.ErrTreeChanged
	}
	return g.GitList.List(ctx, dir, base, ignored)
}

// BIG (pre-existing on 23e4482f7; left open by e97136890's w.gone fix at
// fromgit.go:501-502,559-564,809-810): when z.txt is deleted before its first
// read, readListed deletes w.m.Entries["z.txt"] and appends it to w.gone. If
// pass 2's GitList.List returns an error (e.g. ErrTreeChanged), the loop breaks
// and the post-loop tear only marks TypeFile/TypeSymlink entries, skipping the
// deleted w.gone entry. Load ends CLEAN showing stale a.txt="0\n" beside
// deleted z.txt — a state that never existed.
func TestZZRev3RestatGoneList2ErrorEndsCleanSkew(t *testing.T) {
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

	g := &rev3FailList2Git{GitList: gitsource.Git}
	f.opts.MaxScans = 3
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	o := f.opts
	o.BaseBlobs, o.Git = gitguard.Blobs, g
	cs, err := changeset.Load(ctx, f.dir, "HEAD", "", o)
	if err != nil {
		t.Fatal(err)
	}
	if !swapped || g.lists != 2 {
		t.Fatalf("premise: swapped=%v lists=%d", swapped, g.lists)
	}
	if !cs.Torn {
		t.Fatalf("re-list failed on w.gone entry yet Load ended CLEAN (lists=%d) showing a.txt=%q and z.txt=%v: %q",
			g.lists, shown(cs, "a.txt"), fileAt(cs, "z.txt").Status, rows(cs))
	}
}
