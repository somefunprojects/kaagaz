package changeset_test

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/internal/testgit"
	"github.com/somefunprojects/kaagaz/review/changeset"
	"github.com/somefunprojects/kaagaz/review/gitguard"
	"github.com/somefunprojects/kaagaz/review/gitsource"
)

// R117 B piece 3a: the tree walk's visible behaviour, pinned before git's
// list replaces it (rulings in notes/RULINGS.md R117; the table is the
// review manager's of 2026-12-06). Every r117b_walk_*_test.go builds its
// fixture with walkFix and reads it through walkFix.load, the one seam:
// piece 3b points load at the new source and every test then compares the
// same fixture old and new. A test of a ruled change calls namedChange
// first and is skipped by name (r117bChanges in zz_skips_test.go) until 3b
// turns it on.

// walkFix is a scratch repository for one test.
type walkFix struct {
	t   *testing.T
	dir string
	// opts are the load's options beyond the review's own (BaseBlobs).
	opts changeset.Options
}

func newWalkFix(t *testing.T) *walkFix {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not found")
	}
	f := &walkFix{t: t, dir: t.TempDir()}
	if real, err := filepath.EvalSymlinks(f.dir); err == nil {
		f.dir = real
	}
	f.git("init", "-q", "-b", "main", ".")
	f.git("config", "user.name", "t")
	f.git("config", "user.email", "t@example.com")
	f.git("config", "commit.gpgSign", "false")
	f.git("config", "core.autocrlf", "false")
	return f
}

func (f *walkFix) abs(p string) string { return filepath.Join(f.dir, filepath.FromSlash(p)) }

func (f *walkFix) git(args ...string) string {
	f.t.Helper()
	cmd := testgit.Command(f.dir, args...)
	cmd.Env = append(cleanEnv(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t")
	out, err := cmd.CombinedOutput()
	if err != nil {
		f.t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return string(out)
}

func (f *walkFix) write(p, data string) { f.t.Helper(); f.writeMode(p, data, 0o644) }

func (f *walkFix) writeMode(p, data string, mode os.FileMode) {
	f.t.Helper()
	full := f.abs(p)
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		f.t.Fatal(err)
	}
	if err := os.WriteFile(full, []byte(data), mode); err != nil {
		f.t.Fatal(err)
	}
	if err := os.Chmod(full, mode); err != nil {
		f.t.Fatal(err)
	}
}

func (f *walkFix) remove(p string) {
	f.t.Helper()
	if err := os.RemoveAll(f.abs(p)); err != nil {
		f.t.Fatal(err)
	}
}

func (f *walkFix) move(from, to string) {
	f.t.Helper()
	if err := os.MkdirAll(filepath.Dir(f.abs(to)), 0o755); err != nil {
		f.t.Fatal(err)
	}
	if err := os.Rename(f.abs(from), f.abs(to)); err != nil {
		f.t.Fatal(err)
	}
}

func (f *walkFix) commit() string {
	f.t.Helper()
	f.git("add", "-A")
	f.git("commit", "-q", "--allow-empty", "-m", "c")
	return strings.TrimSpace(f.git("rev-parse", "HEAD"))
}

// load is the one seam (see the top of this file): the review's load of
// the working tree against HEAD, with the options the review passes; since
// piece 3b, from git's list (Options.Git).
func (f *walkFix) load() *changeset.ChangeSet {
	f.t.Helper()
	cs, err := f.loadErr()
	if err != nil {
		f.t.Fatal(err)
	}
	return cs
}

func (f *walkFix) loadErr() (*changeset.ChangeSet, error) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	o := f.opts
	o.BaseBlobs, o.Git = gitguard.Blobs, gitsource.Git
	return changeset.Load(ctx, f.dir, "HEAD", "", o)
}

// row is how one listed file reads in the review, reduced to what the
// table's rows decide: status, paths and similarity.
func row(fc *changeset.FileChange) string {
	switch fc.Status {
	case changeset.Renamed, changeset.Copied:
		return fmt.Sprintf("%v %s -> %s %d%%", fc.Status, fc.OldPath, fc.NewPath, fc.Similarity)
	}
	return fmt.Sprintf("%v %s", fc.Status, fc.Path())
}

// rows lists every file of cs as row says it, in the change set's order.
func rows(cs *changeset.ChangeSet) []string {
	var out []string
	for _, fc := range cs.Files {
		out = append(out, row(fc))
	}
	return out
}

// fileAt is the listed file whose path (either side) is p, or nil.
func fileAt(cs *changeset.ChangeSet, p string) *changeset.FileChange {
	for _, fc := range cs.Files {
		if fc.NewPath == p || fc.OldPath == p {
			return fc
		}
	}
	return nil
}

// details joins the details of every change of fc.
func details(fc *changeset.FileChange) string {
	var d []string
	for _, c := range fc.Changes {
		if c.Detail != "" {
			d = append(d, c.Detail)
		}
	}
	return strings.Join(d, "; ")
}

// wantRows fails unless cs lists exactly want, in any order.
func wantRows(t *testing.T, cs *changeset.ChangeSet, want ...string) {
	t.Helper()
	got := rows(cs)
	g, w := slices.Clone(got), slices.Clone(want)
	slices.Sort(g)
	slices.Sort(w)
	if !slices.Equal(g, w) {
		t.Fatalf("rows:\n  %s\nwant:\n  %s", strings.Join(got, "\n  "), strings.Join(want, "\n  "))
	}
}

// namedChange skips the calling test while its name is in r117bChanges: a
// change the front ruled, asserted as it will be after piece 3b.
// R117B_RUN_CHANGES=1 runs them all (to see which fail today, or 3b's
// progress).
func namedChange(t *testing.T) {
	t.Helper()
	if why, ok := r117bChanges[t.Name()]; ok && os.Getenv("R117B_RUN_CHANGES") != "1" {
		t.Skip(why)
	}
}

// moved is the seam for "changed since loaded" (R61): the first path not
// as cs was loaded, "" when none is seen.
func (f *walkFix) moved(cs *changeset.ChangeSet) string {
	f.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	p, err := cs.Moved(ctx)
	if err != nil {
		f.t.Fatal(err)
	}
	return p
}

// saveRows is the seam for the save fast path: the rows after saving
// paths, from the last load cs (today Refresh; a full load when it
// refuses, as the review does).
func (f *walkFix) saveRows(cs *changeset.ChangeSet, paths []string) *changeset.ChangeSet {
	f.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	c, err := cs.Refresh(ctx, paths, nil, nil)
	if err != nil {
		f.t.Logf("refresh refused (%v): full load", err)
		return f.load()
	}
	return c
}
