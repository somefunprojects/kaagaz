package changeset_test

import (
	"context"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/review/changeset"
	"github.com/somefunprojects/kaagaz/review/gitguard"
	"github.com/somefunprojects/kaagaz/review/gitsource"
)

type rev1RelistFailGit struct {
	changeset.GitList
	f     *walkFix
	err   error
	lists int
}

func (g *rev1RelistFailGit) List(ctx context.Context, dir, base string, ignored bool) (*changeset.WorkList, error) {
	g.lists++
	if g.lists == 2 {
		return nil, g.err
	}
	wl, err := g.GitList.List(ctx, dir, base, ignored)
	if g.lists == 1 && err == nil {
		g.f.write("a.txt", "0\n")
	}
	return wl, err
}

// BIG (regression of c1133c099, fromgit.go:503,1283): when the session's first
// load gets a real first list (with its Settings and HooksPath) and then its
// re-list fails, setting w.m.Entries[TopPath] = scanChanged causes loadFromGit
// at fromgit.go:1283 to skip settingsChanged. A setting changed before the next
// load (e.g. core.hooksPath) is then recorded as the session's baseline by the
// next load, permanently missing the change (LocalRulesChanged == false).
func TestZZRev1RelistErrFirstLoadSkipsSettingsBaseline(t *testing.T) {
	f := newWalkFix(t)
	f.write("a.txt", "base\n")
	f.write("b.txt", "base\n")
	f.commit()
	f.write("a.txt", "0\n")
	time.Sleep(20 * time.Millisecond)

	g := &rev1RelistFailGit{GitList: gitsource.Git, f: f, err: changeset.ErrTreeChanged}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	o := f.opts
	o.MaxScans = 3
	o.BaseBlobs, o.Git = gitguard.Blobs, g
	cs1, err := changeset.Load(ctx, f.dir, "HEAD", "", o)
	if err != nil {
		t.Fatalf("first Load: %v", err)
	}
	if g.lists != 2 || !cs1.Torn || fileAt(cs1, changeset.TopPath) == nil {
		t.Fatalf("premise: lists=%d torn=%v rows=%q", g.lists, cs1.Torn, rows(cs1))
	}

	// An agent changes core.hooksPath before the next load settles.
	f.git("config", "core.hooksPath", "agent-hooks")

	cs2 := f.load()
	if !cs2.LocalRulesChanged {
		t.Fatalf("second Load has LocalRulesChanged=false after core.hooksPath changed between torn first load and second load (first load skipped recording its listed settings)")
	}
}
