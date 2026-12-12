package gitlist

import (
	"context"
	"fmt"
	"github.com/somefunprojects/kaagaz/internal/loadbudget"
	"github.com/somefunprojects/kaagaz/internal/testgit"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// A file that became a folder: git's folder listing (and git status
// without -uall) hides the new folder because the index still holds the
// file; it is one row "keep/" all the same, with its file count.
func TestFileBecameFolderIsOneRow(t *testing.T) {
	dir := newRepo(t)
	write(t, dir, "keep", "k\n")
	commitAll(t, dir)
	os.Remove(filepath.Join(dir, "keep"))
	write(t, dir, "keep/a", "1\n")
	write(t, dir, "keep/b/c", "2\n")
	_, res := list(t, dir, Options{})
	if r := rowOf(res, "keep"); r == nil || r.Status != Deleted {
		t.Fatalf("keep: %+v", r)
	}
	r := rowOf(res, "keep/")
	if r == nil || r.Status != Untracked || r.Files != 2 {
		t.Fatalf("keep/: %+v; rows %+v", r, res.Rows)
	}
	if len(res.Rows) != 2 {
		t.Fatalf("rows %d, want 2: %+v", len(res.Rows), res.Rows)
	}
}

// An untracked folder of 10k files is one row with its count, and the
// package reads no file of it (TestNoFilesystemReads: it reads none at all).
func TestUntrackedFolderOneRow(t *testing.T) {
	dir := newRepo(t)
	write(t, dir, "tracked.txt", "t\n")
	commitAll(t, dir)
	n := 10_000
	if testing.Short() {
		n = 3_000
	}
	for i := range n {
		write(t, dir, fmt.Sprintf("big/%d/%d.txt", i%50, i), "x")
	}
	write(t, dir, "big/.gitignore", "")
	write(t, dir, "ignored/x.log", "x")
	write(t, dir, ".gitignore", "ignored/\n")
	_, res := list(t, dir, Options{})
	big := rowOf(res, "big/")
	if big == nil || big.Files != n+1 || big.FilesAtLeast {
		t.Fatalf("big/: %+v", big)
	}
	if rowOf(res, "ignored/") != nil {
		t.Fatal("ignored folder listed")
	}
	if len(res.Rows) != 2 { // big/ and .gitignore
		t.Fatalf("rows: %+v", res.Rows)
	}
}

// The package's own code touches no file: every byte comes from git. A
// scan of its non-test source for filesystem calls finds none (os.Pipe and
// the like are pipes to git, not files of the tree).
func TestNoFilesystemReads(t *testing.T) {
	// os.MkdirTemp and os.RemoveAll: the temporary index for counting
	// files no longer tracked lives in a folder of our own (countAgainstBase);
	// git writes and reads it, never a file of the tree.
	allowed := map[string]bool{"os.Pipe": true, "os.Environ": true, "os.File": true, "os.Process": true,
		"os.ErrProcessDone": true, "os.ErrNotExist": true, "os.MkdirTemp": true, "os.RemoveAll": true,
		"os.ModeSymlink": true, "os.ModeDir": true, "os.FileMode": true} // type bits read from diskguard's answers, not calls
	forbiddenPkgs := map[string]bool{"os": true, "filepath": true, "fs": true, "ioutil": true}
	files, _ := filepath.Glob("*.go")
	fset := token.NewFileSet()
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		file, err := parser.ParseFile(fset, f, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, imp := range file.Imports {
			if p := strings.Trim(imp.Path.Value, `"`); p == "path/filepath" || p == "io/fs" || p == "io/ioutil" {
				t.Errorf("%s imports %s", f, p)
			}
		}
		ast.Inspect(file, func(n ast.Node) bool {
			sel, ok := n.(*ast.SelectorExpr)
			if !ok {
				return true
			}
			x, ok := sel.X.(*ast.Ident)
			if !ok || !forbiddenPkgs[x.Name] {
				return true
			}
			if name := x.Name + "." + sel.Sel.Name; !allowed[name] {
				t.Errorf("%s: %s uses %s", f, fset.Position(sel.Pos()), name)
			}
			return true
		})
	}
}

// Names with spaces, newlines, quotes, tabs, backslashes, a leading
// dash, non-ASCII and (in the index only: the Mac's file system refuses
// them on disk) non-UTF-8 bytes come back as their bytes.
func TestOddNames(t *testing.T) {
	dir := newRepo(t)
	odd := []string{"with space.txt", "new\nline.txt", `quo"te'.txt`, "tab\there.txt", `back\slash.txt`,
		"-rf", "--output=x", "ünïcödé/日本.txt", "*", ":(glob)x", "sp ace dir/x"}
	for _, n := range odd {
		write(t, dir, n, "base "+n+"\n")
	}
	commitAll(t, dir)
	// A non-UTF-8 name, committed through the index alone.
	blob := strings.TrimSpace(git(t, dir, "hash-object", "-w", "--stdin"))
	bad := "bad\xff\xfe.txt"
	git(t, dir, "update-index", "--add", "--cacheinfo", "100644,"+blob+","+bad)
	git(t, dir, "commit", "-q", "-m", "bad name")
	for _, n := range odd {
		write(t, dir, n, "changed "+n+"\n")
	}
	write(t, dir, "untracked\nnew.txt", "u")
	write(t, dir, "-untracked dir/a", "u")
	_, res := list(t, dir, Options{})
	for _, n := range odd {
		if r := rowOf(res, n); r == nil || r.Status != Modified || !r.Counted || r.Added != 1 {
			t.Errorf("%q: %+v", n, r)
		}
	}
	if r := rowOf(res, bad); r == nil || r.Status != Deleted {
		t.Errorf("%q: %+v", bad, r)
	}
	if r := rowOf(res, "untracked\nnew.txt"); r == nil || r.Status != Untracked {
		t.Errorf("untracked newline: %+v", r)
	}
	if r := rowOf(res, "-untracked dir/"); r == nil || r.Files != 1 {
		t.Errorf("untracked dash folder: %+v", r)
	}
	if len(res.Rows) != len(odd)+3 {
		t.Errorf("%d rows: %q", len(res.Rows), paths(res))
	}
	if _, err := os.Stat(filepath.Join(dir, "x")); err == nil {
		t.Error(`a name like "--output=x" was read as an option`)
	}
}

func paths(res *Result) []string {
	var out []string
	for _, r := range res.Rows {
		out = append(out, r.Path)
	}
	return out
}

// A root below the top: rows are those with a path inside it, Rel is
// below the root, and a rename from outside keeps its old path with
// OldRel "". An untracked folder that holds the root is the root's row.
func TestRootBelowTop(t *testing.T) {
	dir := newRepo(t)
	write(t, dir, "out.txt", "o\n")
	write(t, dir, "a/b/in.txt", "i\n")
	write(t, dir, "a/b/c/deep.go", "package c\n")
	write(t, dir, "a/sibling.txt", "s\n")
	write(t, dir, "moved/far.txt", strings.Repeat("far line\n", 20))
	commitAll(t, dir)
	write(t, dir, "out.txt", "o2\n")
	write(t, dir, "a/sibling.txt", "s2\n")
	write(t, dir, "a/b/in.txt", "i2\n")
	write(t, dir, "a/b/c/deep.go", "package c // x\n")
	git(t, dir, "mv", "moved/far.txt", "a/b/far.txt")
	write(t, dir, "a/b/new/u.txt", "u")
	write(t, dir, "elsewhere/u.txt", "u")
	l, res := list(t, filepath.Join(dir, "a", "b"), Options{})
	if l.Prefix() != "a/b/" {
		t.Fatalf("prefix %q", l.Prefix())
	}
	got := map[string]string{}
	for _, r := range res.Rows {
		got[r.Path] = r.Rel + "|" + r.OldRel + "|" + r.Status.String()
	}
	want := map[string]string{
		"a/b/in.txt":    "in.txt||modified",
		"a/b/c/deep.go": "c/deep.go||modified",
		"a/b/far.txt":   "far.txt||renamed",
		"a/b/new/":      "new/||untracked",
	}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("rows\n got %v\nwant %v", got, want)
	}
	if r := rowOf(res, "a/b/far.txt"); r.OldPath != "moved/far.txt" {
		t.Fatalf("old path %q", r.OldPath)
	}

	// A root inside a wholly untracked folder.
	write(t, dir, "fresh/inner/x.txt", "x")
	write(t, dir, "fresh/inner/y.txt", "y")
	write(t, dir, "fresh/other.txt", "o")
	_, res = list(t, filepath.Join(dir, "fresh", "inner"), Options{})
	if len(res.Rows) != 1 || res.Rows[0].Path != "fresh/inner/" || res.Rows[0].Rel != "./" || res.Rows[0].Files != 2 {
		t.Fatalf("untracked root: %+v", res.Rows)
	}
}

// Unmerged entries during a merge conflict: one row each, unmerged, with
// the stages the index holds.
func TestUnmerged(t *testing.T) {
	dir := newRepo(t)
	write(t, dir, "f", "base\n")
	write(t, dir, "g", "g\n")
	commitAll(t, dir)
	git(t, dir, "checkout", "-q", "-b", "other")
	write(t, dir, "f", "theirs\n")
	git(t, dir, "rm", "-q", "g")
	commitAll(t, dir)
	git(t, dir, "checkout", "-q", "main")
	write(t, dir, "f", "ours\n")
	write(t, dir, "g", "ours g\n")
	commitAll(t, dir)
	_ = runIgnore(dir, "merge", "other") // fails with conflicts, on purpose
	_, res := list(t, dir, Options{})
	f, g := rowOf(res, "f"), rowOf(res, "g")
	if f == nil || f.Status != Unmerged || f.Stages != 1<<1|1<<2|1<<3 {
		t.Fatalf("f: %+v", f)
	}
	if g == nil || g.Status != Unmerged || g.Stages != 1<<1|1<<2 {
		t.Fatalf("g (deleted by them): %+v", g)
	}
	if len(res.Rows) != 2 {
		t.Fatalf("rows: %+v", res.Rows)
	}
}

func runIgnore(dir string, args ...string) error {
	cmd := testgit.Command(dir, args...)
	return cmd.Run()
}

// A submodule is one row with its commit ids; its insides are not listed.
func TestSubmodule(t *testing.T) {
	dir := newRepo(t)
	sub := filepath.Join(dir, "sub")
	os.MkdirAll(sub, 0o755)
	git(t, sub, "init", "-q", "-b", "main", ".")
	write(t, sub, "s.txt", "1\n")
	commitAll(t, sub)
	c1 := strings.TrimSpace(git(t, sub, "rev-parse", "HEAD"))
	write(t, dir, "top.txt", "t\n")
	git(t, dir, "add", "top.txt")
	git(t, dir, "update-index", "--add", "--cacheinfo", "160000,"+c1+",sub")
	git(t, dir, "commit", "-q", "-m", "with sub")
	write(t, sub, "s.txt", "2\n")
	commitAll(t, sub)
	c2 := strings.TrimSpace(git(t, sub, "rev-parse", "HEAD"))
	write(t, sub, "dirty.txt", "inside, uncommitted")
	_, res := list(t, dir, Options{})
	r := rowOf(res, "sub")
	if r == nil || !r.Submodule() || r.Status != Modified || r.BaseID != c1 {
		t.Fatalf("sub: %+v (c1 %s c2 %s)", r, c1, c2)
	}
	if len(res.Rows) != 1 {
		t.Fatalf("rows: %+v", res.Rows)
	}
}

// No commit yet: base HEAD is the empty tree; staged files are added,
// others untracked; the claim says so.
func TestEmptyRepo(t *testing.T) {
	dir := newRepo(t)
	write(t, dir, "staged.txt", "s\n")
	git(t, dir, "add", "staged.txt")
	write(t, dir, "loose.txt", "l\n")
	_, res := list(t, dir, Options{})
	if !res.Unborn || res.BaseID != "4b825dc642cb6eb9a060e54bf8d69288fbee4904" {
		t.Fatalf("unborn %v base %q", res.Unborn, res.BaseID)
	}
	if r := rowOf(res, "staged.txt"); r == nil || r.Status != Added || r.Added != 1 {
		t.Fatalf("staged: %+v", r)
	}
	if r := rowOf(res, "loose.txt"); r == nil || r.Status != Untracked {
		t.Fatalf("loose: %+v", r)
	}
	if !slices.Contains(res.Claim(), "this repository has no commit yet: every file is listed as added or untracked") {
		t.Fatalf("claim %q", res.Claim())
	}
	// An explicit base that is not a commit is refused, not taken as empty.
	l, _ := New(context.Background(), dir, Options{})
	defer l.Close()
	if _, err := l.List(context.Background(), "main"); KindOf(err) != BadBase {
		t.Fatalf("base main in an empty repo: %v", err)
	}
}

// Detached HEAD, and bases named by branches with odd characters; a base
// that looks like an option is a name that matches nothing.
func TestBases(t *testing.T) {
	dir := newRepo(t)
	write(t, dir, "f.txt", "1\n")
	commitAll(t, dir)
	odd := "feat/ünï-cøde_1.2+x#y"
	git(t, dir, "branch", odd)
	write(t, dir, "f.txt", "2\n")
	commitAll(t, dir)
	git(t, dir, "checkout", "-q", "--detach")
	write(t, dir, "f.txt", "3\n")
	l, res := list(t, dir, Options{})
	if r := rowOf(res, "f.txt"); r == nil || r.Added != 1 || r.Deleted != 1 {
		t.Fatalf("detached: %+v", res.Rows)
	}
	res, err := l.List(context.Background(), odd)
	if err != nil {
		t.Fatal(err)
	}
	base := strings.TrimSpace(git(t, dir, "rev-parse", odd))
	if res.BaseID != base || rowOf(res, "f.txt").BaseID != strings.TrimSpace(git(t, dir, "rev-parse", odd+":f.txt")) {
		t.Fatalf("odd base: %+v", res)
	}
	for _, b := range []string{"--output=" + filepath.Join(dir, "PWNED"), "-p", "nope", "HEAD~5"} {
		_, err := l.List(context.Background(), b)
		if KindOf(err) != BadBase || !strings.Contains(err.(*Error).Sentence(), "is not a commit") {
			t.Errorf("base %q: %v", b, err)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, "PWNED")); err == nil {
		t.Fatal("a base was read as an option")
	}
}

// The caps: rows past MaxRows are counted, and output past MaxOutput
// stops the reading with "at least".
func TestCaps(t *testing.T) {
	dir := newRepo(t)
	for i := range 12 {
		write(t, dir, fmt.Sprintf("f%02d.txt", i), "a\n")
	}
	commitAll(t, dir)
	for i := range 12 {
		write(t, dir, fmt.Sprintf("f%02d.txt", i), "b\n")
	}
	_, res := list(t, dir, Options{MaxRows: 5})
	if len(res.Rows) != 5 || res.More != 7 || res.MoreAtLeast {
		t.Fatalf("rows %d more %d atLeast %v", len(res.Rows), res.More, res.MoreAtLeast)
	}
	if !slices.Contains(res.Claim(), "and 7 more") {
		t.Fatalf("claim %q", res.Claim())
	}
	_, res = list(t, dir, Options{MaxOutput: 400})
	if !res.MoreAtLeast || len(res.Rows) == 0 || len(res.Rows) >= 12 {
		t.Fatalf("byte cap: rows %d more %d atLeast %v", len(res.Rows), res.More, res.MoreAtLeast)
	}
	if !slices.ContainsFunc(res.Claim(), func(s string) bool { return strings.HasPrefix(s, "and at least ") }) {
		t.Fatalf("claim %q", res.Claim())
	}
}

// A review never takes index.lock or writes the index: with stale stats
// (same bytes, new mtime: git diff would refresh them), List leaves
// .git/index as it was (same file, size, mtime and bytes) and makes no
// lock. With index.lock held by someone else, List neither fails nor
// waits, and leaves their lock alone.
func TestNoIndexLock(t *testing.T) {
	dir := newRepo(t)
	write(t, dir, "a.txt", "a\n")
	write(t, dir, "b.txt", "b\n")
	commitAll(t, dir)
	future := time.Now().Add(time.Hour)
	os.Chtimes(filepath.Join(dir, "a.txt"), future, future)
	write(t, dir, "b.txt", "b2\n")
	index := filepath.Join(dir, ".git", "index")
	lock := index + ".lock"
	before := readIndexState(t, index)

	_, res := list(t, dir, Options{})
	if len(res.Rows) != 1 || res.Rows[0].Path != "b.txt" {
		t.Fatalf("rows: %+v", res.Rows)
	}
	if d := before.diff(readIndexState(t, index)); d != "" {
		t.Fatalf("the index changed: %s", d)
	}
	if _, err := os.Lstat(lock); err == nil {
		t.Fatal("index.lock left behind")
	}

	if err := os.WriteFile(lock, []byte("someone else's"), 0o644); err != nil {
		t.Fatal(err)
	}
	t0 := time.Now()
	_, res = list(t, dir, Options{})
	if len(res.Rows) != 1 || res.Rows[0].Path != "b.txt" {
		t.Fatalf("rows with the lock held: %+v", res.Rows)
	}
	if took := time.Since(t0); took > loadbudget.Budget(10*time.Second) {
		t.Errorf("the list took %v with the lock held", took)
	}
	if b, err := os.ReadFile(lock); err != nil || string(b) != "someone else's" {
		t.Errorf("their lock: %q, %v", b, err)
	}
	if d := before.diff(readIndexState(t, index)); d != "" {
		t.Fatalf("the index changed with the lock held: %s", d)
	}
	os.Remove(lock)
}
