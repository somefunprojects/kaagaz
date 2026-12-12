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

// failListGit is git whose list number failAt fails with err (after
// calling cancel, when set), and which rewrites a.txt with the same bytes
// after each of its first writes lists: late, though nothing changed.
type failListGit struct {
	changeset.GitList
	f              *walkFix
	failAt, writes int
	err            error
	cancel         context.CancelFunc
	lists          int
}

func (g *failListGit) List(ctx context.Context, dir, base string, ignored bool) (*changeset.WorkList, error) {
	g.lists++
	if g.lists == g.failAt {
		if g.cancel != nil {
			g.cancel()
			return nil, ctx.Err()
		}
		return nil, g.err
	}
	wl, err := g.GitList.List(ctx, dir, base, ignored)
	if g.lists <= g.writes {
		g.f.write("a.txt", "0\n")
	}
	return wl, err
}

// relistErrFix is a tree with a.txt changed from the base and b.txt not.
func relistErrFix(t *testing.T) *walkFix {
	f := newWalkFix(t)
	f.write("a.txt", "base\n")
	f.write("b.txt", "base\n")
	f.commit()
	f.write("a.txt", "0\n")
	time.Sleep(20 * time.Millisecond)
	return f
}

func loadWith(f *walkFix, ctx context.Context, g changeset.GitList, maxScans int) (*changeset.ChangeSet, error) {
	o := f.opts
	o.MaxScans = maxScans
	o.BaseBlobs, o.Git = gitguard.Blobs, g
	return changeset.Load(ctx, f.dir, "HEAD", "", o)
}

// A re-list that fails tears the load at the top ("changed during scan"):
// what changed since git's first list is not known, which is not
// "nothing changed", whether the error is ErrTreeChanged or another, on
// pass 2, on pass 3 or at the bound, and even when nothing did change.
func TestRelistErrorTears(t *testing.T) {
	boom := errors.New("git died")
	cases := []struct {
		name                     string
		maxScans, failAt, writes int
		err                      error
	}{
		{"pass 2, ErrTreeChanged", 3, 2, 1, changeset.ErrTreeChanged},
		{"pass 2, other error, no change", 3, 2, 1, boom},
		{"pass 3", 3, 3, 2, boom},
		{"at the bound", 2, 2, 1, changeset.ErrTreeChanged},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := relistErrFix(t)
			g := &failListGit{GitList: gitsource.Git, f: f, failAt: c.failAt, writes: c.writes, err: c.err}
			ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
			defer cancel()
			cs, err := loadWith(f, ctx, g, c.maxScans)
			if err != nil {
				t.Fatal(err)
			}
			if g.lists != c.failAt {
				t.Fatalf("premise: %d lists, want %d (the failing one last)", g.lists, c.failAt)
			}
			top := fileAt(cs, changeset.TopPath)
			if !cs.Torn || top == nil || !strings.Contains(details(top), "git's later list failed or was cut") {
				t.Fatalf("a failed re-list ended torn=%v, rows %q", cs.Torn, rows(cs))
			}
		})
	}
}

// A cancel during a re-list is not a failure: the load ends with the
// context's error, as a cancel anywhere else does, and no change set.
func TestRelistCancelEndsLoad(t *testing.T) {
	f := relistErrFix(t)
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	g := &failListGit{GitList: gitsource.Git, f: f, failAt: 2, writes: 1, cancel: cancel}
	cs, err := loadWith(f, ctx, g, 3)
	if g.lists != 2 {
		t.Fatalf("premise: %d lists, want 2", g.lists)
	}
	if !errors.Is(err, context.Canceled) || cs != nil {
		t.Fatalf("cancel mid re-list: err %v, change set %v", err, cs != nil)
	}
}

// A load with no file written after git's list lists once: no re-list
// runs, so none can fail, and it ends clean.
func TestRelistNoneOnCleanLoad(t *testing.T) {
	f := relistErrFix(t)
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	g := &failListGit{GitList: gitsource.Git, f: f, failAt: 2, err: errors.New("git died")}
	cs, err := loadWith(f, ctx, g, 3)
	if err != nil {
		t.Fatal(err)
	}
	if g.lists != 1 || cs.Torn {
		t.Fatalf("clean load: %d lists, torn=%v, rows %q", g.lists, cs.Torn, rows(cs))
	}
}

// cutBothGit is git whose every list was cut, and which rewrites a.txt after
// its first list (late).
type cutBothGit struct {
	changeset.GitList
	f     *walkFix
	lists int
}

func (g *cutBothGit) List(ctx context.Context, dir, base string, ignored bool) (*changeset.WorkList, error) {
	g.lists++
	wl, err := g.GitList.List(ctx, dir, base, ignored)
	if err != nil {
		return nil, err
	}
	if g.lists == 1 {
		g.f.write("a.txt", "0\n")
	}
	wl.More = 5
	return wl, nil
}

// A re-list cut where the first list was cut too compares the rows both
// kept: the load shows the cut (its row), not a tear at the top.
func TestRelistCutAfterCutFirstNoTopTear(t *testing.T) {
	f := relistErrFix(t)
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	g := &cutBothGit{GitList: gitsource.Git, f: f}
	cs, err := loadWith(f, ctx, g, 3)
	if err != nil {
		t.Fatal(err)
	}
	if g.lists != 2 || fileAt(cs, changeset.CutPath) == nil || fileAt(cs, changeset.TopPath) != nil {
		t.Fatalf("both lists cut: %d lists, rows %q", g.lists, rows(cs))
	}
}
