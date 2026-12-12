package changeset_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/review/changeset"
	"github.com/somefunprojects/kaagaz/review/gitguard"
	"github.com/somefunprojects/kaagaz/review/gitsource"
)

// cutGit is git's list cut at its row cap (gitlist's MaxRows, 200,000 in
// the review), with more paths not listed.
type cutGit struct{ changeset.GitList }

func (g cutGit) List(ctx context.Context, dir, base string, ignored bool) (*changeset.WorkList, error) {
	wl, err := g.GitList.List(ctx, dir, base, ignored)
	if wl != nil {
		wl.More = 5
	}
	return wl, err
}

// R117 B hiding #4, git's own row cap: the paths past it are one row at
// CutPath that cannot be reviewed, so the review is never done; Verify and
// Apply refuse, as for any change set that is not all of the change.
func TestR117bHidingGitRowCapIsACutRow(t *testing.T) {
	f := newWalkFix(t)
	f.write("a.txt", "a\n")
	f.commit()
	f.write("a.txt", "a, edited\n")
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	o := f.opts
	o.BaseBlobs, o.Git = gitguard.Blobs, cutGit{gitsource.Git}
	cs, err := changeset.Load(ctx, f.dir, "HEAD", "", o)
	if err != nil {
		t.Fatal(err)
	}
	cut := fileAt(cs, changeset.CutPath)
	if cut == nil || cut.Status != changeset.Unreadable || !strings.Contains(details(cut), "5 more paths not shown") {
		t.Fatalf("no cut row for git's row cap: %q", rows(cs))
	}
	if err := cs.Verify(); !errors.Is(err, changeset.ErrUnverifiable) {
		t.Errorf("Verify = %v, want ErrUnverifiable", err)
	}
	if fc := fileAt(cs, "a.txt"); fc == nil || fc.Status != changeset.Modified {
		t.Errorf("the listed rows are not shown: %q", rows(cs))
	}
}
