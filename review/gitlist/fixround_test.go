package gitlist

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/internal/loadbudget"
)

// A: files the base has, on disk, out of the index: untracked, never
// deleted, with line counts against the base; plain, ignored, under a
// folder taken out whole, non-ASCII, and below a root.
func TestNoLongerTracked(t *testing.T) {
	dir := newRepo(t)
	write(t, dir, "same.go", "package a\n")
	write(t, dir, "edited.go", "package a\n\nfunc A() {}\n")
	write(t, dir, "secret.env", "K=1\n")
	write(t, dir, "d/x.go", "package d\n")
	write(t, dir, "d/y.go", "package d\n")
	write(t, dir, "ü/日本.go", "package u\n")
	write(t, dir, "sub/in.go", "package s\n")
	write(t, dir, "gone.go", "package g\n")
	commitAll(t, dir)
	git(t, dir, "rm", "-q", "--cached", "same.go", "edited.go", "secret.env", "ü/日本.go", "sub/in.go")
	git(t, dir, "rm", "-q", "-r", "--cached", "d")
	git(t, dir, "rm", "-q", "gone.go")
	write(t, dir, "edited.go", "package a\n\nfunc A() { _ = 1 }\nfunc B() {}\n")
	write(t, dir, ".gitignore", "*.env\n")
	_, res := list(t, dir, Options{})
	if len(res.Notes) != 0 {
		t.Errorf("notes %q", res.Notes)
	}
	for _, c := range []struct {
		path           string
		ignored        bool
		added, deleted int
	}{{"same.go", false, 0, 0}, {"edited.go", false, 2, 1}, {"secret.env", true, 0, 0}} {
		r := rowOf(res, c.path)
		if r == nil || !r.NoLongerTracked() || r.Ignored != c.ignored || !r.Counted || r.Added != c.added || r.Deleted != c.deleted {
			t.Errorf("%q: %+v", c.path, r)
		}
	}
	if r := rowOf(res, "gone.go"); r == nil || r.Status != Deleted {
		t.Errorf("gone.go (not on disk): %+v", r)
	}
	// Folders that are now wholly untracked: one row each, saying how many
	// of their files the base has.
	for _, c := range []struct {
		path         string
		files, based int
	}{{"d/", 2, 2}, {"ü/", 1, 1}, {"sub/", 1, 1}} {
		r := rowOf(res, c.path)
		if r == nil || r.Files != c.files || r.BaseFiles != c.based || !r.NoLongerTracked() {
			t.Errorf("folder %q: %+v / %q", c.path, r, paths(res))
		}
	}
	if rowOf(res, "d/x.go") != nil || rowOf(res, "ü/日本.go") != nil {
		t.Errorf("a file under a folder row listed too: %q", paths(res))
	}
	if res.Uncounted != 0 {
		t.Errorf("uncounted %d", res.Uncounted)
	}
	// Below a root.
	_, res = list(t, filepath.Join(dir, "sub"), Options{})
	if len(res.Rows) != 1 || res.Rows[0].Rel != "./" || res.Rows[0].BaseFiles != 1 || !res.Rows[0].NoLongerTracked() {
		t.Errorf("root sub: %+v", res.Rows)
	}
}

// B: a file that became a folder is one row, by any route: plain, the
// file renamed without git rm, an older base, a non-ASCII name, a root
// inside the hidden folder.
func TestHiddenFolderRoutes(t *testing.T) {
	dir := newRepo(t)
	write(t, dir, "ü/keep", "k\n")
	commitAll(t, dir)
	os.Remove(filepath.Join(dir, "ü", "keep"))
	for i := range 4 {
		write(t, dir, fmt.Sprintf("ü/keep/deep/f%d.txt", i), "u\n")
	}
	_, res := list(t, dir, Options{})
	if r := rowOf(res, "ü/keep/"); r == nil || r.Files != 4 || len(res.Rows) != 2 {
		t.Fatalf("non-ASCII: %q", paths(res))
	}
	_, res = list(t, filepath.Join(dir, "ü", "keep", "deep"), Options{})
	if len(res.Rows) != 1 || res.Rows[0].Path != "ü/keep/deep/" || res.Rows[0].Rel != "./" || res.Rows[0].Files != 4 {
		t.Fatalf("root inside the hidden folder: %+v", res.Rows)
	}
}

// C, ruling (2): the converts bit, from attributes and core.autocrlf.
func TestConvertsBit(t *testing.T) {
	dir := newRepo(t)
	write(t, dir, ".gitattributes", "*.txt text\n*.crlf eol=crlf\n*.bin -text\n*.enc working-tree-encoding=ISO-8859-1\n")
	for _, n := range []string{"a.txt", "b.crlf", "c.bin", "d.go", "e.enc"} {
		write(t, dir, n, "x\n")
	}
	commitAll(t, dir)
	for _, n := range []string{"a.txt", "b.crlf", "c.bin", "d.go", "e.enc"} {
		write(t, dir, n, "y\n")
	}
	_, res := list(t, dir, Options{})
	want := map[string]bool{"a.txt": true, "b.crlf": true, "c.bin": false, "d.go": false, "e.enc": true}
	for p, w := range want {
		if r := rowOf(res, p); r == nil || r.Converts != w {
			t.Errorf("%q: converts %v, want %v", p, r != nil && r.Converts, w)
		}
	}
	git(t, dir, "config", "core.autocrlf", "input")
	_, res = list(t, dir, Options{})
	if r := rowOf(res, "d.go"); !r.Converts {
		t.Error("autocrlf=input: d.go not marked")
	}
	if r := rowOf(res, "c.bin"); r.Converts {
		t.Error("-text with autocrlf: marked")
	}
}

// E: with MaxRows, the rows kept are the smallest paths of all sources
// together (a prefix of the full sorted list), and the rest counted.
func TestCapKeepsSortedPrefix(t *testing.T) {
	dir := newRepo(t)
	for i := range 6 {
		write(t, dir, fmt.Sprintf("z%d.go", i), "a\n")
	}
	commitAll(t, dir)
	for i := range 6 {
		write(t, dir, fmt.Sprintf("z%d.go", i), "b\n")
		write(t, dir, fmt.Sprintf("a%d.go", i), "new\n")
		write(t, dir, fmt.Sprintf("m%d/x", i), "new\n")
	}
	_, full := list(t, dir, Options{})
	for _, max := range []int{1, 3, 7, 12} {
		_, res := list(t, dir, Options{MaxRows: max})
		if len(res.Rows) != max || res.More != len(full.Rows)-max {
			t.Fatalf("max %d: rows %d more %d (full %d)", max, len(res.Rows), res.More, len(full.Rows))
		}
		for i := range res.Rows {
			if res.Rows[i].Path != full.Rows[i].Path {
				t.Fatalf("max %d: row %d is %q, sorted list has %q", max, i, res.Rows[i].Path, full.Rows[i].Path)
			}
		}
	}
}

// Close while List runs: the calls stop, List says Closed at once, and
// every git diff it started is gone. List runs two git diffs at once
// (diffBoth): each appends its own pid line, so neither can truncate the
// other's (a shared ">" once left the file empty: "diff's git 0").
func TestCloseMidList(t *testing.T) {
	loadbudget.Watch(t)
	isolate(t)
	top := t.TempDir()
	pidf := filepath.Join(top, "pid")
	g := fakeGit(t, answers(top, "2.50.0")+`
case "$*" in
*"rev-parse --verify"*) echo 0123456789012345678901234567890123456789; exit 0;;
*" diff "*) echo $$ >> "`+pidf+`"; exec /bin/sleep 30;;
esac
exit 0`)
	l, err := New(context.Background(), top, Options{Git: g})
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	done := make(chan error, 1)
	go func() { _, err := l.List(context.Background(), ""); done <- err }()
	// Wait for a git diff to have started (a whole pid line), not a fixed
	// time; a List that returns first fails here with its own error.
	deadline := time.Now().Add(60 * time.Second)
	for {
		if b, _ := os.ReadFile(pidf); strings.Contains(string(b), "\n") {
			break
		}
		select {
		case err := <-done:
			t.Fatalf("List returned before any git diff started: %v", err)
		default:
		}
		if time.Now().After(deadline) {
			t.Fatal("no git diff started in 60 s")
		}
		time.Sleep(10 * time.Millisecond)
	}
	t0 := time.Now()
	l.Close()
	select {
	case err := <-done:
		if KindOf(err) != Closed || time.Since(t0) > loadbudget.Budget(3*time.Second) {
			t.Fatalf("List after Close: %v (%v)", err, time.Since(t0))
		}
	case <-time.After(loadbudget.Budget(3*time.Second) + 2*time.Second):
		t.Fatal("List did not return after Close")
	}
	b, _ := os.ReadFile(pidf)
	for _, line := range strings.Split(strings.TrimSpace(string(b)), "\n") {
		if pid, _ := strconv.Atoi(line); pid == 0 || !gone(t, pid, 3*time.Second) {
			t.Fatalf("diff's git %q still there (pid lines %q)", line, b)
		}
	}
}

// A check-attr that fails: the list still comes back, and the claim says
// the attributes are not all known (no "no listed file uses one").
func TestAttrFailureSaysUnknown(t *testing.T) {
	isolate(t)
	top := t.TempDir()
	z := strings.Repeat("1", 40)
	g := fakeGit(t, answers(top, "2.50.0")+`
case "$*" in
*"rev-parse --verify"*) echo `+z+`; exit 0;;
*" config "*) printf 'filter.lfs.clean\ngit-lfs clean\0'; exit 0;;
*" check-attr "*) cat >/dev/null; echo "fatal: attributes broke" >&2; exit 128;;
*" diff "*) printf ':100644 100644 `+z+` `+z+` M\000a.go\000'"1\t1\ta.go"'\0'; exit 0;;
*) exit 0;;
esac`)
	l, err := New(context.Background(), top, Options{Git: g})
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	res, err := l.List(context.Background(), "")
	if err != nil {
		t.Fatal(err)
	}
	if !res.AttrsCut || res.Filters.Used != -1 || res.Filters.CheckErr == nil {
		t.Fatalf("%+v", res)
	}
	for _, s := range res.Claim() {
		if strings.Contains(s, "no listed file uses one") {
			t.Fatalf("claim %q", res.Claim())
		}
	}
	t.Log(res.Claim())
}
