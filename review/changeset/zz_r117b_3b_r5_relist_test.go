package changeset_test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/review/changeset"
	"github.com/somefunprojects/kaagaz/review/gitguard"
	"github.com/somefunprojects/kaagaz/review/gitsource"
)

// R117 B 3b r5, R1 (fail closed) on a re-list: git's could-not-open
// warning that the disk does not confirm, said first on a list after the
// load's first one. lateWarnGit is git's list; from list number from on it
// carries one unconfirmed warning, and while lists <= writes an agent
// writes f.txt after the list (so the load lists again to settle it).
type lateWarnGit struct {
	changeset.GitList
	path         string
	from, writes int
	lists        int
}

func (g *lateWarnGit) List(ctx context.Context, dir, base string, ignored bool) (*changeset.WorkList, error) {
	wl, err := g.GitList.List(ctx, dir, base, ignored)
	g.lists++
	if wl != nil && g.lists >= g.from {
		wl.Unconfirmed = append(wl.Unconfirmed, "gone/: unreadable folder (unconfirmed)")
	}
	if g.lists <= g.writes {
		if werr := os.WriteFile(g.path, []byte(fmt.Sprintf("agent write %d\n", g.lists)), 0o644); werr != nil {
			return nil, werr
		}
	}
	return wl, err
}

func lateWarnLoad(t *testing.T, g *lateWarnGit) (*changeset.ChangeSet, *walkFix) {
	t.Helper()
	f := relistFix(t)
	g.GitList, g.path = gitsource.Git, f.abs("f.txt")
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	o := f.opts
	o.BaseBlobs, o.Git = gitguard.Blobs, g
	cs, err := changeset.Load(ctx, f.dir, "HEAD", "", o)
	if err != nil {
		t.Fatal(err)
	}
	return cs, f
}

// The settle pass lists again (fromgit.go: again := o.Git.List) and reads
// only its rows: a warning on that list is dropped, and the load, whose
// re-read bytes are as of that list, refuses nothing.
func TestZZR117b3bR5SettleListWarningFailsClosed(t *testing.T) {
	g := &lateWarnGit{from: 2, writes: 1}
	cs, _ := lateWarnLoad(t, g)
	if g.lists < 2 {
		t.Fatalf("the load listed %d times: no settle pass to test", g.lists)
	}
	if err := cs.Verify(); !errors.Is(err, changeset.ErrUnverifiable) {
		t.Errorf("git could not open a folder on the load's settle list, yet Verify = %v (want ErrUnverifiable); rows %q",
			err, rows(cs))
	}
}

// Moved's re-list (listed.relist) compares rows only: a warning git says
// after the load is no move, so the change set reads as still as loaded.
func TestZZR117b3bR5MovedListWarningIsAMove(t *testing.T) {
	g := &lateWarnGit{from: 2}
	cs, _ := lateWarnLoad(t, g)
	if fileAt(cs, changeset.UnconfirmedPath) != nil {
		t.Fatalf("the load's own list carried the warning: %q", rows(cs))
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	moved, err := cs.Moved(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if moved == "" {
		t.Errorf("git now cannot open a folder (list %d), yet Moved = %q: the change set reads as still as loaded", g.lists, moved)
	}
}
