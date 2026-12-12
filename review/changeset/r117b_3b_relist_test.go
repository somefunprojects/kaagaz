package changeset_test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/review/changeset"
	"github.com/somefunprojects/kaagaz/review/gitguard"
	"github.com/somefunprojects/kaagaz/review/gitsource"
)

// R117 B 3b, manager's stream check: a file written after git's list
// began is listed and read again after a pause, within MaxScans, as the
// walk walked again. A one-off write settles (the load is not torn); a
// file written at every list stays "changed during scan" and the passes
// stop at the bound.

// writingGit is git's list with an agent writing f.txt right after each
// list, while writes lasts.
type writingGit struct {
	changeset.GitList
	path   string
	writes int
	lists  int
}

func (g *writingGit) List(ctx context.Context, dir, base string, ignored bool) (*changeset.WorkList, error) {
	wl, err := g.GitList.List(ctx, dir, base, ignored)
	g.lists++
	if g.lists <= g.writes {
		if werr := os.WriteFile(g.path, []byte(fmt.Sprintf("agent write %d\n", g.lists)), 0o644); werr != nil {
			return nil, werr
		}
	}
	return wl, err
}

func relistLoad(t *testing.T, f *walkFix, g *writingGit) *changeset.ChangeSet {
	t.Helper()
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

func relistFix(t *testing.T) *walkFix {
	f := newWalkFix(t)
	f.write("f.txt", "f\n")
	f.write("g.txt", "g\n")
	f.commit()
	f.write("f.txt", "edited\n")
	f.write("g.txt", "edited\n")
	return f
}

func TestR117b3bWriteAfterListOnceSettles(t *testing.T) {
	f := relistFix(t)
	g := &writingGit{GitList: gitsource.Git, path: f.abs("f.txt"), writes: 1}
	f.opts.MaxScans = 3
	cs := relistLoad(t, f, g)
	if cs.Torn {
		t.Fatalf("one write after git's list tore the load: %q %q", rows(cs), cs.Warnings)
	}
	if g.lists != 2 {
		t.Errorf("git listed %d times, want 2 (the list and one re-list)", g.lists)
	}
	wantRows(t, cs, "modified f.txt", "modified g.txt")
}

func TestR117b3bWriteAfterEveryListStaysTorn(t *testing.T) {
	f := relistFix(t)
	g := &writingGit{GitList: gitsource.Git, path: f.abs("f.txt"), writes: 100}
	f.opts.MaxScans = 3
	cs := relistLoad(t, f, g)
	wantTorn(t, cs, "f.txt")
	if g.lists != 3 {
		t.Errorf("git listed %d times, want 3 (MaxScans)", g.lists)
	}
	if fc := fileAt(cs, "g.txt"); fc == nil || fc.Status != changeset.Modified {
		t.Errorf("the file nobody wrote is not shown: %q", rows(cs))
	}
}

// hookGit is git's list with after run once, right after the first list.
type hookGit struct {
	changeset.GitList
	after func()
	done  bool
}

func (g *hookGit) List(ctx context.Context, dir, base string, ignored bool) (*changeset.WorkList, error) {
	wl, err := g.GitList.List(ctx, dir, base, ignored)
	if !g.done && g.after != nil {
		g.done = true
		g.after()
	}
	return wl, err
}

// R115 on git's list: git named the blob of a staged file (WorkID); an
// agent puts the base's bytes back right after the list and sets the
// mtime back, so no stat says it was written. The bytes read are not the
// blob git listed: the file is changed during scan, though its bytes are
// the base's (not kept) and its mtime is before the list.
func TestR117b3bBytesNotGitsBlobMtimeKeptIsTorn(t *testing.T) {
	f := newWalkFix(t)
	f.write("f.txt", "f\n")
	f.write("g.txt", "g\n")
	f.commit()
	f.write("f.txt", "edited, staged\n")
	f.git("add", "f.txt")
	f.write("g.txt", "edited\n")
	fi, err := os.Stat(f.abs("f.txt"))
	if err != nil {
		t.Fatal(err)
	}
	old := fi.ModTime().Add(-time.Hour)
	if err := os.Chtimes(f.abs("f.txt"), old, old); err != nil {
		t.Fatal(err)
	}
	f.git("add", "f.txt") // the index's stat is the file's again: git names its blob
	g := &hookGit{GitList: gitsource.Git, after: func() {
		if err := os.WriteFile(f.abs("f.txt"), []byte("f\n"), 0o644); err != nil {
			t.Error(err)
		}
		if err := os.Chtimes(f.abs("f.txt"), old, old); err != nil {
			t.Error(err)
		}
	}}
	f.opts.MaxScans = 3
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	o := f.opts
	o.BaseBlobs, o.Git = gitguard.Blobs, g
	cs, err := changeset.Load(ctx, f.dir, "HEAD", "", o)
	if err != nil {
		t.Fatal(err)
	}
	wantTorn(t, cs, "f.txt")
}

// unconfirmedGit is git's list with one could-not-open warning the disk
// did not confirm.
type unconfirmedGit struct{ changeset.GitList }

func (g unconfirmedGit) List(ctx context.Context, dir, base string, ignored bool) (*changeset.WorkList, error) {
	wl, err := g.GitList.List(ctx, dir, base, ignored)
	if wl != nil {
		wl.Unconfirmed = append(wl.Unconfirmed, "gone/: unreadable folder (unconfirmed)")
	}
	return wl, err
}

// R117 B 3b r4, fail closed: a warning the disk does not confirm is no
// row, but the load says it, and Verify and Apply refuse
// (ErrUnverifiable), as for an unreadable row.
func TestR117b3bUnconfirmedWarningFailsClosed(t *testing.T) {
	f := relistFix(t)
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	o := f.opts
	o.BaseBlobs, o.Git = gitguard.Blobs, unconfirmedGit{gitsource.Git}
	cs, err := changeset.Load(ctx, f.dir, "HEAD", "", o)
	if err != nil {
		t.Fatal(err)
	}
	if fc := fileAt(cs, changeset.UnconfirmedPath); fc == nil || fc.Status != changeset.Unreadable {
		t.Fatalf("no unreadable change at %q: %q", changeset.UnconfirmedPath, rows(cs))
	}
	if err := cs.Verify(); !errors.Is(err, changeset.ErrUnverifiable) {
		t.Errorf("Verify = %v, want ErrUnverifiable", err)
	}
	if _, err := changeset.Apply(map[string]changeset.Entry{}, cs.Changes()); !errors.Is(err, changeset.ErrUnverifiable) {
		t.Errorf("Apply = %v, want ErrUnverifiable", err)
	}
	if w := strings.Join(cs.Warnings, "\n"); !strings.Contains(w, "gone/: unreadable folder (unconfirmed)") {
		t.Errorf("warnings %q do not name the unconfirmed folder", w)
	}
	if fc := fileAt(cs, "f.txt"); fc == nil || fc.Status != changeset.Modified {
		t.Errorf("the listed rows are not shown: %q", rows(cs))
	}
}
