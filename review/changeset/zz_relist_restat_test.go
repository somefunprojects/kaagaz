package changeset_test

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/review/changeset"
	"github.com/somefunprojects/kaagaz/review/gitguard"
	"github.com/somefunprojects/kaagaz/review/gitsource"
)

// listHookGit runs before(n) right before git's nth list and after(n)
// right after it.
type listHookGit struct {
	changeset.GitList
	before, after func(n int)
	lists         int
}

func (g *listHookGit) List(ctx context.Context, dir, base string, ignored bool) (*changeset.WorkList, error) {
	g.lists++
	if g.before != nil {
		g.before(g.lists)
	}
	wl, err := g.GitList.List(ctx, dir, base, ignored)
	if g.after != nil {
		g.after(g.lists)
	}
	return wl, err
}

// restatFix: a.txt and z.txt modified, written well before the load.
func restatFix(t *testing.T) *walkFix {
	f := newWalkFix(t)
	f.write("a.txt", "base\n")
	f.write("z.txt", "base\n")
	f.commit()
	f.write("a.txt", "0\n")
	f.write("z.txt", "0\n")
	time.Sleep(20 * time.Millisecond)
	return f
}

func restatLoad(t *testing.T, f *walkFix, g *listHookGit) *changeset.ChangeSet {
	t.Helper()
	g.GitList = gitsource.Git
	f.opts.MaxScans = 3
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

func shown(cs *changeset.ChangeSet, p string) string {
	if fc := fileAt(cs, p); fc != nil {
		return string(fc.New.Data)
	}
	return ""
}

// A file read before the re-list and changed after its read, in ways a
// stat may hide, is read again or tears: a clean load never shows its
// old bytes beside z.txt's later ones.
func TestRelistRestatChangedAfterRead(t *testing.T) {
	cases := []struct {
		name   string
		before func(f *walkFix) // right before the re-list
		after  func(f *walkFix) // right after the re-list
		want   string           // a.txt in a clean load
	}{
		{name: "written once", want: "1\n",
			before: func(f *walkFix) { f.write("a.txt", "1\n") }},
		{name: "written twice", want: "2\n",
			before: func(f *walkFix) { f.write("a.txt", "1\n") },
			after:  func(f *walkFix) { f.write("a.txt", "2\n") }},
		{name: "touched, bytes kept", want: "0\n",
			before: func(f *walkFix) {
				now := time.Now()
				if err := os.Chtimes(f.abs("a.txt"), now, now); err != nil {
					f.t.Fatal(err)
				}
			}},
		{name: "replaced by rename, same size and mtime", want: "X\n",
			before: func(f *walkFix) {
				fi, err := os.Lstat(f.abs("a.txt"))
				if err != nil {
					f.t.Fatal(err)
				}
				f.write("a.tmp", "X\n")
				if err := os.Chtimes(f.abs("a.tmp"), fi.ModTime(), fi.ModTime()); err != nil {
					f.t.Fatal(err)
				}
				f.move("a.tmp", "a.txt")
			}},
		{name: "written in place, same size, mtime put back", want: "X\n",
			before: func(f *walkFix) {
				fi, err := os.Lstat(f.abs("a.txt"))
				if err != nil {
					f.t.Fatal(err)
				}
				f.write("a.txt", "X\n")
				if err := os.Chtimes(f.abs("a.txt"), fi.ModTime(), fi.ModTime()); err != nil {
					f.t.Fatal(err)
				}
			}},
		{name: "deleted and made again", want: "Y\n",
			before: func(f *walkFix) { f.remove("a.txt"); f.write("a.txt", "Y\n") }},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := restatFix(t)
			g := &listHookGit{
				after: func(n int) {
					if n == 1 {
						f.write("z.txt", "1\n") // late: the load lists again
					} else if n == 2 && c.after != nil {
						c.after(f)
					}
				},
				before: func(n int) {
					if n == 2 {
						c.before(f)
					}
				}}
			cs := restatLoad(t, f, g)
			if g.lists < 2 {
				t.Fatalf("git listed %d times: no re-list", g.lists)
			}
			if cs.Torn {
				if c.name == "touched, bytes kept" {
					t.Errorf("a touch tore the load: %q", rows(cs))
				}
				return
			}
			if a, z := shown(cs, "a.txt"), shown(cs, "z.txt"); a != c.want || z != "1\n" {
				t.Errorf("clean load shows a.txt %q, z.txt %q; want %q, %q", a, z, c.want, "1\n")
			}
		})
	}
}

// A writer that writes a.txt before and after every list never lets the
// load settle: it ends torn, at its bound of lists.
func TestRelistRestatSteadyWriterEndsTornAtTheBound(t *testing.T) {
	f := restatFix(t)
	v := 0
	write := func(n int) {
		v++
		f.write("a.txt", string(rune('a'+v%26))+"\n")
	}
	g := &listHookGit{before: func(n int) {
		if n > 1 {
			write(n)
		}
	}, after: func(n int) {
		if n == 1 {
			f.write("z.txt", "1\n")
		} else {
			write(n)
		}
	}}
	cs := restatLoad(t, f, g)
	if !cs.Torn {
		t.Fatalf("not torn: %q", rows(cs))
	}
	if g.lists != 3 {
		t.Errorf("git listed %d times, want 3 (MaxScans)", g.lists)
	}
	wantTorn(t, cs, "a.txt")
}
