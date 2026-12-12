package changeset_test

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/review/changeset"
	"github.com/somefunprojects/kaagaz/review/gitguard"
	"github.com/somefunprojects/kaagaz/review/gitsource"
)

// R117 B 3c gaps, Confine: the walk's promise of ignoresrc_test.go
// (TestIgnoreConfine, TestIgnoreConfineRulesOnlyAbove) through the
// production path. remote/server/review.go loads its root this way:
// changeset.Load(ctx, root, base, "", Options{Confine: true, BaseBlobs:
// gitguard.Blobs, Git: gitsource.Git}). The old tests' repository has no
// commit; these split that from Confine.

// loadSub loads the subfolder sub of f as remote does (f.opts.Confine).
func (f *walkFix) loadSub(sub string) *changeset.ChangeSet {
	f.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	o := f.opts
	o.BaseBlobs, o.Git = gitguard.Blobs, gitsource.Git
	cs, err := changeset.Load(ctx, f.abs(sub), "HEAD", "", o)
	if err != nil {
		f.t.Fatalf("load %s: %v", sub, err)
	}
	return cs
}

func gap3cIgnoredPaths(cs *changeset.ChangeSet) []string {
	var out []string
	for _, ip := range cs.Ignored {
		out = append(out, ip.Path)
	}
	return out
}

// gap3cWant fails unless cs lists exactly rows, names exactly ignored, and
// warns of nothing.
func gap3cWant(t *testing.T, what string, cs *changeset.ChangeSet, rowsWant, ignoredWant []string) {
	t.Helper()
	got, ign := rows(cs), gap3cIgnoredPaths(cs)
	g, w := slices.Sorted(slices.Values(got)), slices.Sorted(slices.Values(rowsWant))
	if !slices.Equal(g, w) {
		t.Errorf("%s: rows %q, want %q", what, got, rowsWant)
	}
	if !slices.Equal(slices.Sorted(slices.Values(ign)), slices.Sorted(slices.Values(ignoredWant))) {
		t.Errorf("%s: ignored %q, want %q", what, ign, ignoredWant)
	}
	if len(cs.Warnings) > 0 {
		t.Errorf("%s: warnings %q, want none", what, cs.Warnings)
	}
}

// TestZZR117b3cGapConfineTrackedFolder: a repository with a commit,
// confined to a folder that holds a tracked file: the new file is added,
// the ignored one named, files outside the folder not listed. (Control:
// Confine itself works.)
func TestZZR117b3cGapConfineTrackedFolder(t *testing.T) {
	f := newWalkFix(t)
	f.write(".gitignore", "*.o\n")
	f.write("sub/kept.c", "k\n")
	f.commit()
	f.write("sub/y.c", "y\n")
	f.write("sub/x.o", "x\n")
	f.write("top.c", "t\n")
	f.opts.Confine = true
	gap3cWant(t, "confined to sub", f.loadSub("sub"), []string{"added y.c"}, []string{"x.o"})
}

// TestZZR117b3cGapConfineNewFolder: a repository with a commit, confined
// to a folder git does not track at all (a new project folder): its files
// are added rows, as the walk showed them, and its ignored file named.
func TestZZR117b3cGapConfineNewFolder(t *testing.T) {
	f := newWalkFix(t)
	f.write(".gitignore", "*.o\n")
	f.write("a.c", "a\n")
	f.commit()
	f.write("newdir/n.c", "n\n")
	f.write("newdir/deep/m.c", "m\n")
	f.write("newdir/x.o", "x\n")
	f.opts.Confine = true
	gap3cWant(t, "confined to newdir", f.loadSub("newdir"), []string{"added n.c", "added deep/m.c"}, []string{"x.o"})
}

// TestZZR117b3cGapConfineNoCommit: a repository with no commit, confined
// to a subfolder: every file in it is added (the base is the empty tree).
func TestZZR117b3cGapConfineNoCommit(t *testing.T) {
	f := newWalkFix(t)
	f.write(".gitignore", "*.o\n")
	f.write("sub/kept.c", "k\n")
	f.write("sub/y.c", "y\n")
	f.write("sub/x.o", "x\n")
	f.write("top.c", "t\n")
	f.opts.Confine = true
	gap3cWant(t, "no commit, confined to sub", f.loadSub("sub"), []string{"added kept.c", "added y.c"}, []string{"x.o"})
}

// TestZZR117b3cGapConfineNoCommitWhole: a repository with no commit, not
// confined: every file is added. (Control: no commit alone works.)
func TestZZR117b3cGapConfineNoCommitWhole(t *testing.T) {
	f := newWalkFix(t)
	f.write(".gitignore", "*.o\n")
	f.write("sub/kept.c", "k\n")
	f.write("sub/y.c", "y\n")
	f.write("sub/x.o", "x\n")
	f.write("top.c", "t\n")
	gap3cWant(t, "no commit, whole tree", f.loadSub("."),
		[]string{"added .gitignore", "added sub/kept.c", "added sub/y.c", "added top.c"}, []string{"sub/x.o"})
	f.opts.Confine = true // Confine on the top itself
	gap3cWant(t, "no commit, confined to the top", f.loadSub("."),
		[]string{"added .gitignore", "added sub/kept.c", "added sub/y.c", "added top.c"}, []string{"sub/x.o"})
}

// TestZZR117b3cGapConfineInsideIgnored: confined to a folder inside a
// folder info/exclude ignores (out/ ignores out/in): what it holds is
// ignored, as the walk named it, and no warning says git failed.
func TestZZR117b3cGapConfineInsideIgnored(t *testing.T) {
	f := newWalkFix(t)
	f.write("a.c", "a\n")
	f.commit()
	f.write(".git/info/exclude", "out/\n")
	f.write("out/in/z", "")
	f.opts.Confine = true
	cs := f.loadSub("out/in")
	gap3cWant(t, "confined to out/in", cs, nil, []string{"z"})
	for _, w := range cs.Warnings {
		if strings.Contains(w, "git failed") {
			t.Logf("git's own error is behind it: ls-files --ignored --directory -- out/in/ dies with \"directory entry not superset of prefix\"")
		}
	}
}

// TestZZR117b3cGapConfineIgnoredFolder: confined to a folder a rule
// ignores itself (/a/b/c/ in the top .gitignore): what it holds is
// ignored (the walk named d/).
func TestZZR117b3cGapConfineIgnoredFolder(t *testing.T) {
	f := newWalkFix(t)
	f.write(".gitignore", "/a/b/c/\n")
	f.write("a/b/t.c", "t\n")
	f.commit()
	f.write("a/b/c/d/e", "")
	f.opts.Confine = true
	gap3cWant(t, "confined to a/b/c", f.loadSub("a/b/c"), nil, []string{"d/"})
}

// TestZZR117b3cGapConfineRulesOnlyAbove: only a .gitignore above the
// confined folder holds a rule; it applies inside. In a repository with a
// commit and a tracked file in the folder (the case of the old test
// without its no-commit repository).
func TestZZR117b3cGapConfineRulesOnlyAbove(t *testing.T) {
	f := newWalkFix(t)
	f.write("a/.gitignore", "*.o\n")
	f.write("a/b/t.c", "t\n")
	f.commit()
	f.write("a/b/x.o", "")
	f.write("a/b/y.c", "")
	f.opts.Confine = true
	gap3cWant(t, "confined to a/b", f.loadSub("a/b"), []string{"added y.c"}, []string{"x.o"})
}
