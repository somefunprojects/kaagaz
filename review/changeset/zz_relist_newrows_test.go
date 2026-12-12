package changeset_test

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/review/changeset"
	"github.com/somefunprojects/kaagaz/review/gitguard"
	"github.com/somefunprojects/kaagaz/review/gitsource"
)

// countGit is git's list that runs after once, right after the first
// list, and counts the lists.
type countGit struct {
	changeset.GitList
	after func()
	lists int
}

func (g *countGit) List(ctx context.Context, dir, base string, ignored bool) (*changeset.WorkList, error) {
	wl, err := g.GitList.List(ctx, dir, base, ignored)
	if g.lists++; g.lists == 1 && g.after != nil {
		g.after()
	}
	return wl, err
}

// A load whose own later list differs from its first in a path's
// presence or kind is torn, with that path changed during scan; a path
// neither list names, or one listed the same, does not tear it.
func TestRelistPathSetDiffersIsTorn(t *testing.T) {
	type agent func(f *walkFix)
	cases := []struct {
		name  string
		setup agent // before the load, after the commit
		after agent // right after git's first list (f.txt is written too)
		torn  []string
	}{
		{name: "new file in an untracked folder",
			setup: func(f *walkFix) { f.write("u/a.txt", "a\n") },
			after: func(f *walkFix) { f.write("u/b.txt", "b\n") }, torn: []string{"u/b.txt"}},
		{name: "new untracked folder",
			after: func(f *walkFix) { f.write("n/x.txt", "x\n") }, torn: []string{"n/x.txt"}},
		{name: "new symlink",
			after: func(f *walkFix) {
				if err := os.Symlink("f.txt", f.abs("l")); err != nil {
					f.t.Fatal(err)
				}
			}, torn: []string{"l"}},
		{name: "created then deleted",
			after: func(f *walkFix) { f.write("tmp.txt", "t\n"); f.remove("tmp.txt") }},
		{name: "ignored file",
			setup: func(f *walkFix) {
				f.write(".gitignore", "*.log\n")
				f.commit()
				f.write("f.txt", "f2\n")
				f.write("g.txt", "g2\n")
			},
			after: func(f *walkFix) { f.write("x.log", "x\n") }},
		{name: "rename",
			after: func(f *walkFix) { f.move("g.txt", "h.txt") }, torn: []string{"g.txt", "h.txt"}},
		{name: "file to directory",
			after: func(f *walkFix) { f.remove("g.txt"); f.write("g.txt/x", "x\n") }, torn: []string{"g.txt/x"}},
		{name: "untracked file gone",
			setup: func(f *walkFix) { f.write("u.txt", "u\n") },
			after: func(f *walkFix) { f.remove("u.txt") }, torn: []string{"u.txt"}},
		{name: "file to symlink",
			after: func(f *walkFix) {
				f.remove("g.txt")
				if err := os.Symlink("f.txt", f.abs("g.txt")); err != nil {
					f.t.Fatal(err)
				}
			}, torn: []string{"g.txt"}},
		{name: "ignored file in a new folder",
			setup: func(f *walkFix) {
				f.write(".gitignore", "*.log\n")
				f.commit()
				f.write("f.txt", "f2\n")
				f.write("g.txt", "g2\n")
			},
			after: func(f *walkFix) { f.write("logs/x.log", "x\n") }},
		{name: "empty new folder",
			after: func(f *walkFix) {
				if err := os.Mkdir(f.abs("e"), 0o755); err != nil {
					f.t.Fatal(err)
				}
			}},
		{name: "stray .git below a new folder",
			after: func(f *walkFix) { f.write("s/sub/.git/HEAD", "ref: refs/heads/x\n") }, torn: []string{"s/"}},
		{name: "chmod +x",
			after: func(f *walkFix) {
				if err := os.Chmod(f.abs("g.txt"), 0o755); err != nil {
					f.t.Fatal(err)
				}
			}, torn: []string{"g.txt"}},
	}
	for _, cache := range []bool{false, true} {
		for _, c := range cases {
			name := c.name
			if cache {
				name += " untrackedCache"
			}
			t.Run(name, func(t *testing.T) {
				f := relistFix(t)
				if cache {
					f.git("config", "core.untrackedCache", "true")
				}
				if c.setup != nil {
					c.setup(f)
				}
				if cache {
					f.git("status", "--porcelain") // fill the cache
				}
				cs, g := relistNewLoad(t, f, func() {
					f.write("f.txt", "agent\n") // late: the load lists again
					c.after(f)
				})
				if g.lists < 2 {
					t.Fatalf("git listed %d times: the load did not list again", g.lists)
				}
				if len(c.torn) == 0 {
					if cs.Torn {
						t.Fatalf("torn: %q %q", rows(cs), cs.Warnings)
					}
					return
				}
				if !cs.Torn {
					t.Fatalf("not torn: %q", rows(cs))
				}
				for _, p := range c.torn {
					if fc := fileAt(cs, p); fc == nil || !strings.HasPrefix(details(fc), "changed during scan") {
						t.Errorf("%s: %+v, want changed during scan (rows %q)", p, fc, rows(cs))
					}
				}
			})
		}
	}
}

// The clean load lists once and is not torn.
func TestRelistCleanLoadListsOnce(t *testing.T) {
	for _, cache := range []bool{false, true} {
		f := relistFix(t)
		f.write("u/a.txt", "a\n")
		if cache {
			f.git("config", "core.untrackedCache", "true")
			f.git("status", "--porcelain")
		}
		cs, g := relistNewLoad(t, f, nil)
		if cs.Torn || g.lists != 1 {
			t.Errorf("cache %v: torn %v, %d lists, want clean and 1: %q", cache, cs.Torn, g.lists, rows(cs))
		}
		wantRows(t, cs, "modified f.txt", "modified g.txt", "added u/a.txt")
	}
}

func relistNewLoad(t *testing.T, f *walkFix, after func()) (*changeset.ChangeSet, *countGit) {
	t.Helper()
	g := &countGit{GitList: gitsource.Git, after: after}
	f.opts.MaxScans = 3
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	o := f.opts
	o.BaseBlobs, o.Git = gitguard.Blobs, g
	cs, err := changeset.Load(ctx, f.dir, "HEAD", "", o)
	if err != nil {
		t.Fatal(err)
	}
	return cs, g
}
