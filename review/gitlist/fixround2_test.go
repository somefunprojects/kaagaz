package gitlist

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
)

// gitNames is every name under .git (sorted), to see what a call wrote.
func gitNames(t *testing.T, dir string) []string {
	t.Helper()
	var out []string
	filepath.WalkDir(filepath.Join(dir, ".git"), func(p string, d os.DirEntry, err error) error {
		if err == nil {
			rel, _ := filepath.Rel(dir, p)
			out = append(out, rel)
		}
		return nil
	})
	slices.Sort(out)
	return out
}

// 1: whatever index features the repository turns on, counting files no
// longer tracked writes nothing inside .git and leaves no temp folder.
func TestTempIndexWritesNothingInGit(t *testing.T) {
	for _, cfg := range [][]string{
		{"core.splitIndex", "true"}, {"feature.manyFiles", "true"}, {"index.skipHash", "true"},
		{"core.untrackedCache", "true"}, {"index.version", "4"}, {"index.sparse", "true"},
	} {
		t.Run(cfg[0], func(t *testing.T) {
			dir := newRepo(t)
			tmp := t.TempDir()
			t.Setenv("TMPDIR", tmp)
			git(t, dir, "config", cfg[0], cfg[1])
			write(t, dir, "ü/a.go", "package a\n")
			write(t, dir, "b.go", "package b\n")
			commitAll(t, dir)
			git(t, dir, "rm", "-q", "--cached", "ü/a.go")
			write(t, dir, "ü/a.go", "package a\n\nfunc A() {}\n")
			write(t, dir, "ü/keep.go", "package a\n")
			git(t, dir, "add", "ü/keep.go")
			before := gitNames(t, dir)
			_, res := list(t, dir, Options{})
			if r := rowOf(res, "ü/a.go"); r == nil || !r.NoLongerTracked() || !r.Counted || r.Added != 2 {
				t.Errorf("ü/a.go: %+v", r)
			}
			var added []string
			for _, p := range gitNames(t, dir) {
				if !slices.Contains(before, p) {
					added = append(added, p)
				}
			}
			if len(added) > 0 {
				t.Errorf("wrote inside .git: %q", added)
			}
			if ents, _ := os.ReadDir(tmp); len(ents) > 0 {
				t.Errorf("left in TMPDIR: %v", ents)
			}
		})
	}
}

// 2: a rename's source back on disk, by every route: plain (reviewer),
// ignored, the only file of a folder now untracked, below a root with
// non-ASCII names.
func TestRenameSourceRoutes(t *testing.T) {
	body := "package a\n\nfunc A() { /* long enough to be a rename */ }\n"
	t.Run("ignored", func(t *testing.T) {
		dir := newRepo(t)
		write(t, dir, "a.go", body)
		commitAll(t, dir)
		git(t, dir, "mv", "a.go", "b.go")
		write(t, dir, "a.go", body+"// again\n")
		write(t, dir, ".gitignore", "a.go\n")
		_, res := list(t, dir, Options{})
		r := rowOf(res, "a.go")
		if r == nil || !r.NoLongerTracked() || !r.Ignored || !r.Counted || r.Added != 1 {
			t.Fatalf("a.go: %+v rows %q", r, paths(res))
		}
	})
	t.Run("only file of a folder", func(t *testing.T) {
		dir := newRepo(t)
		write(t, dir, "d/a.go", body)
		commitAll(t, dir)
		git(t, dir, "mv", "d/a.go", "b.go")
		write(t, dir, "d/a.go", body)
		_, res := list(t, dir, Options{})
		r := rowOf(res, "d/")
		if r == nil || r.Files != 1 || r.BaseFiles != 1 || !r.NoLongerTracked() || rowOf(res, "d/a.go") != nil {
			t.Fatalf("d/: %+v rows %q", r, paths(res))
		}
	})
	t.Run("root below top, non-ASCII", func(t *testing.T) {
		dir := newRepo(t)
		write(t, dir, "ü/日本.go", body)
		write(t, dir, "ü/stay.go", "package s\n")
		commitAll(t, dir)
		git(t, dir, "mv", "ü/日本.go", "out.go")
		write(t, dir, "ü/日本.go", body)
		_, res := list(t, filepath.Join(dir, "ü"), Options{})
		r := rowOf(res, "ü/日本.go")
		if r == nil || r.Rel != "日本.go" || !r.NoLongerTracked() || !r.Counted || r.Added != 0 || r.Deleted != 0 {
			t.Fatalf("ü/日本.go: %+v", r)
		}
		if o := rowOf(res, "out.go"); o == nil || o.OldRel != "日本.go" || o.Rel != "" {
			t.Fatalf("out.go: %+v", o)
		}
	})
}

// 3: the cut oracle below a root with non-ASCII names: rows a prefix of
// the full list, More exact, folder counts unchanged by the cut.
func TestCutOracleBelowRoot(t *testing.T) {
	dir := newRepo(t)
	for i := range 3 {
		write(t, dir, fmt.Sprintf("r/é/x%d.go", i), "x\n")
	}
	write(t, dir, "r/m.go", "m\n")
	write(t, dir, "r/n.go", "n\n")
	write(t, dir, "outside.go", "o\n")
	commitAll(t, dir)
	git(t, dir, "rm", "-q", "-r", "--cached", "r/é")
	git(t, dir, "rm", "-q", "--cached", "r/n.go")
	write(t, dir, "r/m.go", "m2\n")
	write(t, dir, "outside.go", "o2\n")
	write(t, dir, "r/日/new.go", "e\n")
	write(t, dir, "r/a.go", "a\n")
	root := filepath.Join(dir, "r")
	_, full := list(t, root, Options{})
	fp := paths(full)
	for max := 1; max <= len(fp)+1; max++ {
		_, res := list(t, root, Options{MaxRows: max})
		if got := paths(res); !slices.Equal(got, fp[:min(max, len(fp))]) || res.More != len(fp)-min(max, len(fp)) {
			t.Errorf("max %d: rows %q more %d; full %q", max, got, res.More, fp)
		}
		for i := range res.Rows {
			if f := rowOf(full, res.Rows[i].Path); f.Files != res.Rows[i].Files || f.BaseFiles != res.Rows[i].BaseFiles {
				t.Errorf("max %d: %q counts changed by the cut", max, f.Path)
			}
		}
	}
}

// 4: Converts against git itself, both ways: for each attribute and
// autocrlf setting, Converts is set exactly when `git hash-object
// --path` (git's conversion) differs from `--no-filters`, for a file
// whose bytes every conversion changes (CRLF, $Id$, a letter the filter
// changes, a Latin-1 byte).
func TestConvertsOracle(t *testing.T) {
	body := "a\r\n/* $Id: 0123456789abcdef0123456789abcdef01234567 $ */\r\nb\xe9\r\n"
	for _, c := range []struct{ name, attrs, autocrlf string }{
		{"nothing", "", ""}, {"text", "*.f text\n", ""}, {"-text", "*.f -text\n", ""},
		{"text=auto", "*.f text=auto\n", ""}, {"eol=lf", "*.f eol=lf\n", ""}, {"eol=crlf", "*.f eol=crlf\n", ""},
		{"-text eol=crlf", "*.f -text eol=crlf\n", ""}, {"crlf", "*.f crlf\n", ""}, {"-crlf", "*.f -crlf\n", ""},
		{"text -crlf", "*.f text -crlf\n", ""}, {"ident", "*.f ident\n", ""}, {"filter", "*.f filter=tr\n", ""},
		{"wte", "*.f working-tree-encoding=ISO-8859-1\n", ""},
		{"autocrlf=true", "", "true"}, {"autocrlf=input", "", "input"}, {"autocrlf=false", "", "false"},
		{"autocrlf=0", "", "0"}, {"autocrlf=2", "", "2"}, {"autocrlf=yes", "", "yes"},
		{"-text under autocrlf", "*.f -text\n", "true"}, {"-crlf under autocrlf", "*.f -crlf\n", "true"},
	} {
		t.Run(c.name, func(t *testing.T) {
			dir := newRepo(t)
			git(t, dir, "config", "filter.tr.clean", "tr a z")
			if c.attrs != "" {
				write(t, dir, ".gitattributes", c.attrs)
			}
			write(t, dir, "x.f", "base\n")
			commitAll(t, dir)
			if c.autocrlf != "" {
				git(t, dir, "config", "core.autocrlf", c.autocrlf)
			}
			write(t, dir, "x.f", body)
			conv := strings.TrimSpace(git(t, dir, "hash-object", "--path=x.f", "x.f")) !=
				strings.TrimSpace(git(t, dir, "hash-object", "--no-filters", "x.f"))
			_, res := list(t, dir, Options{})
			if r := rowOf(res, "x.f"); r == nil || r.Converts != conv {
				t.Errorf("git converts: %v; row %+v", conv, r)
			}
		})
	}
	t.Run("symlink and submodule never", func(t *testing.T) {
		dir := newRepo(t)
		git(t, dir, "config", "core.autocrlf", "true")
		write(t, dir, ".gitattributes", "* text eol=crlf ident\n")
		os.Symlink("a", filepath.Join(dir, "ln"))
		commitAll(t, dir)
		os.Remove(filepath.Join(dir, "ln"))
		os.Symlink("b", filepath.Join(dir, "ln"))
		_, res := list(t, dir, Options{})
		if r := rowOf(res, "ln"); r == nil || r.Converts {
			t.Fatalf("ln: %+v", r)
		}
	})
}

// 6: many files no longer tracked: the list comes without their counts
// (CountsPending), and CountPending gives them; a Close while it
// counts stops it, says Closed and leaves no temp folder.
func TestCountsPendingAndSecondCall(t *testing.T) {
	dir := newRepo(t)
	n := maxCountedInList + 20
	var names []string
	for i := range n {
		p := fmt.Sprintf("f%02d/x%04d.go", i%20, i)
		write(t, dir, p, "a\nb\n")
		names = append(names, p)
	}
	for i := range 20 { // each folder keeps a tracked file, so git lists the others one by one
		write(t, dir, fmt.Sprintf("f%02d/keep.go", i), "k\n")
	}
	commitAll(t, dir)
	pl := filepath.Join(t.TempDir(), "pl")
	os.WriteFile(pl, []byte(strings.Join(names, "\x00")), 0o644)
	git(t, dir, "rm", "-q", "--cached", "--pathspec-from-file="+pl, "--pathspec-file-nul")
	for i := 0; i < n; i += 50 {
		write(t, dir, names[i], "a\nb\nc\n")
	}
	tmp := t.TempDir()
	t.Setenv("TMPDIR", tmp)
	l, res := list(t, dir, Options{})
	if res.CountsPending != n || res.Uncounted < n {
		t.Fatalf("pending %d uncounted %d, want %d", res.CountsPending, res.Uncounted, n)
	}
	counts, err := l.CountPending(context.Background(), res)
	if err != nil || len(counts) != n {
		t.Fatalf("counts %d %v", len(counts), err)
	}
	for i, p := range names {
		want := 0
		if i%50 == 0 {
			want = 1
		}
		if c := counts[p]; c.Added != want || c.Deleted != 0 {
			t.Fatalf("%s: %+v want +%d", p, c, want)
		}
	}
	// Close during the second call.
	real, _ := exec.LookPath("git")
	slow := fakeGit(t, `for a in "$@"; do [ "$a" = update-index ] && { sleep 30; exit 1; }; done; exec "`+real+`" "$@"`)
	l2, err := New(context.Background(), dir, Options{Git: slow})
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { _, err := l2.CountPending(context.Background(), res); done <- err }()
	time.Sleep(300 * time.Millisecond)
	l2.Close()
	select {
	case err := <-done:
		if KindOf(err) != Closed {
			t.Fatalf("after Close: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("CountPending did not stop after Close")
	}
	if ents, _ := os.ReadDir(tmp); len(ents) > 0 {
		t.Fatalf("left in TMPDIR: %v", ents)
	}
}

// NIT: a blob missing from a partial clone never reaches the network:
// the promisor remote's upload-pack (a script that leaves a mark) is
// never run by List, though plain git runs it for the same diff.
func TestPartialCloneNeverFetches(t *testing.T) {
	src := newRepo(t)
	write(t, src, "f.txt", "one\n")
	commitAll(t, src)
	git(t, src, "config", "uploadpack.allowFilter", "true")
	real, err := exec.LookPath("git-upload-pack")
	if err != nil {
		out, _ := testgit.Command("", "--exec-path").Output()
		real = filepath.Join(strings.TrimSpace(string(out)), "git-upload-pack")
	}
	mark := filepath.Join(t.TempDir(), "fetched")
	up := filepath.Join(t.TempDir(), "upload-pack")
	os.WriteFile(up, []byte("#!/bin/sh\necho x >> "+mark+"\nexec \""+real+"\" \"$@\"\n"), 0o755)
	clone := func() string {
		d := filepath.Join(t.TempDir(), "c")
		git(t, src, "clone", "-q", "--filter=blob:none", "file://"+src, d)
		git(t, d, "config", "remote.origin.uploadpack", up)
		return d
	}
	a, b := clone(), clone()
	write(t, src, "f.txt", "two\n")
	commitAll(t, src)
	for _, d := range []string{a, b} {
		git(t, d, "fetch", "-q", "--filter=blob:none", "origin")
	}
	os.Remove(mark)
	// Control: plain git fetches the missing blob for this diff.
	testgit.Command(b, "diff", "--numstat", "origin/main").Run()
	if _, err := os.Stat(mark); err != nil {
		t.Fatalf("control: plain git did not fetch, so this proves nothing")
	}
	os.Remove(mark)
	l, err := New(context.Background(), a, Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	_, err = l.List(context.Background(), "origin/main")
	if _, serr := os.Stat(mark); serr == nil {
		t.Fatal("List fetched from the promisor remote")
	}
	t.Logf("List against a base whose blob is missing: %v", err)
}

// 6, deletions: many files gone from disk: rows first, uncounted, and
// CountPending gives each its base's line count; a few are counted in
// List itself.
func TestDeletedCountsPending(t *testing.T) {
	dir := newRepo(t)
	n := maxCountedInList + 5
	for i := range n {
		write(t, dir, fmt.Sprintf("é/%02d/x%04d.go", i%10, i), strings.Repeat("l\n", 1+i%3))
	}
	write(t, dir, "few/a.go", "a\nb\n")
	write(t, dir, "few/b.go", "b\n")
	write(t, dir, "keep.go", "k\n")
	commitAll(t, dir)
	os.RemoveAll(filepath.Join(dir, "é"))
	l, res := list(t, dir, Options{})
	if res.CountsPending != n+0 || len(res.Rows) != n {
		t.Fatalf("pending %d rows %d, want %d", res.CountsPending, len(res.Rows), n)
	}
	counts, err := l.CountPending(context.Background(), res)
	if err != nil || len(counts) != n {
		t.Fatalf("counts %d %v", len(counts), err)
	}
	for i := range n {
		if c := counts[fmt.Sprintf("é/%02d/x%04d.go", i%10, i)]; c.Deleted != 1+i%3 || c.Added != 0 {
			t.Fatalf("x%04d: %+v", i, c)
		}
	}
	os.Remove(filepath.Join(dir, "few", "a.go"))
	_, res = list(t, filepath.Join(dir, "few"), Options{})
	if r := rowOf(res, "few/a.go"); r == nil || r.Status != Deleted || !r.Counted || r.Deleted != 2 || res.CountsPending != 0 {
		t.Fatalf("few/a.go below a root: %+v pending %d", r, res.CountsPending)
	}
}
