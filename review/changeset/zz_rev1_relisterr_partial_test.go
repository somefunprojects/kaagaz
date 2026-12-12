package changeset_test

import (
	"context"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/review/changeset"
	"github.com/somefunprojects/kaagaz/review/gitguard"
	"github.com/somefunprojects/kaagaz/review/gitsource"
)

type rev1RelistPartialGit struct {
	changeset.GitList
	f     *walkFix
	lists int
}

func (g *rev1RelistPartialGit) List(ctx context.Context, dir, base string, ignored bool) (*changeset.WorkList, error) {
	g.lists++
	wl, err := g.GitList.List(ctx, dir, base, ignored)
	if err != nil {
		return nil, err
	}
	switch g.lists {
	case 1:
		g.f.write("a.txt", "0\n")
	case 2:
		wl.More = 5 // re-list was cut past the kept rows
	}
	return wl, nil
}

// SMALL (fromgit.go:507-521,725; pre-existing on editor): when the first list
// is uncut (wl.More == 0) and a re-list is partial/cut (again.More > 0) with
// the same kept rows, neither warnedAgain nor relisted checks again.More, so
// Load ends clean (Torn=false, no CutPath, Verify() == nil) as if nothing
// changed.
func TestZZRev1RelistErrPartialRelistEndsClean(t *testing.T) {
	f := newWalkFix(t)
	f.write("a.txt", "base\n")
	f.write("b.txt", "base\n")
	f.commit()
	f.write("a.txt", "0\n")
	time.Sleep(20 * time.Millisecond)

	g := &rev1RelistPartialGit{GitList: gitsource.Git, f: f}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	o := f.opts
	o.MaxScans = 3
	o.BaseBlobs, o.Git = gitguard.Blobs, g
	cs, err := changeset.Load(ctx, f.dir, "HEAD", "", o)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if g.lists != 2 {
		t.Fatalf("premise: lists=%d, want 2", g.lists)
	}
	if !cs.Torn && fileAt(cs, changeset.CutPath) == nil {
		t.Fatalf("partial re-list (again.More=5 on uncut first list) ended clean: torn=%v verify=%v rows=%q", cs.Torn, cs.Verify(), rows(cs))
	}
}
