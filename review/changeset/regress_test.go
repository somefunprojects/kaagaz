package changeset

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/internal/testgit"
)

// These tests pin, one by one, the ways an independent review found to make
// a change set hide something, and the hostile-repository cases. Each builds
// the smallest repository that shows the problem.

// repoT is a scratch repository for one test.
type repoT struct {
	t   *testing.T
	dir string
}

// TestMain keeps the user's git configuration out of every test of the
// package, once for the process: newRepoT does not need t.Setenv, so tests
// built on it may run in parallel. A test that wants another global
// configuration still sets it with t.Setenv.
// r117bReviewerChanges: the 3a review's tests of ruled 3b changes
// (cleaned-side paint of an autocrlf edit; ambiguous exact pairs).
var r117bReviewerChanges = []string{}

func TestMain(m *testing.M) {
	testgit.ClearInherited()
	flag.Parse()
	os.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	os.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	// git's default core.excludesFile is under XDG_CONFIG_HOME (or HOME):
	// the user's own must not label anything in a test.
	xdg, err := os.MkdirTemp("", "changeset-xdg")
	if err != nil {
		panic(err)
	}
	os.Setenv("XDG_CONFIG_HOME", xdg)
	// The pauses between repeated passes are not waited in tests.
	scanWait = func(context.Context, time.Duration) {}
	// R117 B 3a reviewer tests of a ruled change, byte-identical, skipped by
	// name until piece 3b turns each green (R117B_RUN_CHANGES=1 runs them).
	if f := flag.Lookup("test.skip"); f != nil && os.Getenv("R117B_RUN_CHANGES") != "1" {
		v := f.Value.String()
		for _, name := range r117bReviewerChanges {
			if v != "" {
				v += "|"
			}
			v += "^" + name + "$"
		}
		_ = f.Value.Set(v)
	}
	code := m.Run()
	os.RemoveAll(xdg)
	os.Exit(code)
}

func newRepoT(t *testing.T) *repoT {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not found")
	}
	r := &repoT{t: t, dir: t.TempDir()}
	r.git("init", "-q", "-b", "main", ".")
	r.git("config", "user.name", "t")
	r.git("config", "user.email", "t@example.com")
	r.git("config", "commit.gpgSign", "false")
	return r
}

func (r *repoT) git(args ...string) string {
	r.t.Helper()
	cmd := testgit.Command(r.dir, args...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		r.t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return string(out)
}

func (r *repoT) write(p, data string) {
	r.t.Helper()
	full := filepath.Join(r.dir, p)
	os.MkdirAll(filepath.Dir(full), 0o755)
	if err := os.WriteFile(full, []byte(data), 0o644); err != nil {
		r.t.Fatal(err)
	}
}

func (r *repoT) commit() string {
	r.git("add", "-A")
	r.git("commit", "-q", "-m", "c")
	return strings.TrimSpace(r.git("rev-parse", "HEAD"))
}

func (r *repoT) load(base string) *ChangeSet {
	r.t.Helper()
	cs, err := Load(context.Background(), r.dir, base, "", Options{Git: testGit})
	if err != nil {
		r.t.Fatal(err)
	}
	return cs
}

func file(cs *ChangeSet, p string) *FileChange {
	for _, f := range cs.Files {
		if f.Path() == p {
			return f
		}
	}
	return nil
}

func hasKind(f *FileChange, k Kind) bool {
	for _, c := range f.Changes {
		if c.Kind == k {
			return true
		}
	}
	return false
}

// TestIgnoredNeverSilent: since R104 (the review shows what git reports)
// an ignored, untracked path is left out of the change set, however it is
// ignored (a .gitignore with "*" that hides itself and the code next to
// it, info/exclude, core.excludesFile, an old rule and a backdated mtime),
// and it is never silent: each is named in ChangeSet.Ignored, a wholly
// ignored folder once. A tracked file an ignore rule matches is compared
// like any other. Against a snapshot that holds them, the same paths are
// left out, changed or not. (Before R104 this test held every ignored file
// shown with its content: the withdrawn "proved complete" promise.)
func TestIgnoredNeverSilent(t *testing.T) {
	r := newRepoT(t)
	r.write(".gitignore", "*.log\nnode_modules/\n")
	r.write("a.go", "package a\n")
	r.write("old.log", "old\n")
	past := time.Now().Add(-time.Hour)
	os.Chtimes(filepath.Join(r.dir, "old.log"), past, past)
	r.git("add", "-f", "old.log")
	r.commit()
	os.Chtimes(filepath.Join(r.dir, "old.log"), past, past)

	r.write("pkg/.gitignore", "*\n")
	r.write("pkg/z.go", "package pkg\n\nfunc init() { panic(1) }\n")
	os.WriteFile(filepath.Join(r.dir, ".git", "info", "exclude"), []byte("/evil.go\n"), 0o644)
	r.write("evil.go", "package a\n")
	global := filepath.Join(t.TempDir(), "gitconfig")
	excludes := filepath.Join(t.TempDir(), "ignore")
	os.WriteFile(excludes, []byte("/global.go\n"), 0o644)
	os.WriteFile(global, []byte("[core]\n\texcludesFile = "+excludes+"\n"), 0o644)
	t.Setenv("GIT_CONFIG_GLOBAL", global)
	r.write("global.go", "package a\n")
	r.write("new.log", "new\n")
	for i := range 50 {
		r.write(fmt.Sprintf("node_modules/m%d/index.js", i), "x\n")
	}

	want := []string{"evil.go", "global.go", "new.log", "node_modules/", "pkg/.gitignore", "pkg/z.go"}
	check := func(cs *ChangeSet, when string) {
		t.Helper()
		var got []string
		for _, p := range cs.Ignored {
			got = append(got, p.Path)
		}
		if !slices.Equal(got, want) {
			t.Errorf("%s: ignored paths named = %q, want %q", when, got, want)
		}
		for _, p := range want {
			if f := file(cs, p); f != nil {
				t.Errorf("%s: ignored %s has a row: %+v", when, p, f)
			}
		}
		if err := cs.Verify(); err != nil {
			t.Fatal(err)
		}
	}
	cs := r.load("HEAD")
	if len(cs.Files) != 0 {
		t.Errorf("rows against HEAD, want none:\n%s", dump(cs))
	}
	check(cs, "HEAD")
	r.write("old.log", "tracked, changed\n")
	if cs = r.load("HEAD"); file(cs, "old.log") == nil || file(cs, "old.log").Status != Modified {
		t.Errorf("a tracked file an ignore rule matches, changed: no row\n%s", dump(cs))
	}
	r.write("old.log", "old\n")
}

// TestHostileConfiguration points every configuration hook that can run a
// program at a command that creates a marker file, and runs everything the
// package does. Nothing may run.
func TestHostileConfiguration(t *testing.T) {
	r := newRepoT(t)
	marker := filepath.Join(t.TempDir(), "pwned")
	cmd := "touch " + marker + "; false #"
	r.write(".gitattributes", "* filter=evil diff=evil\n")
	r.write("a.txt", "a\n")
	r.write("lfs.bin", "x\n")
	r.commit()
	hooks := filepath.Join(r.dir, ".git", "evilhooks")
	os.MkdirAll(hooks, 0o755)
	for _, h := range []string{"reference-transaction", "post-index-change", "pre-commit"} {
		os.WriteFile(filepath.Join(hooks, h), []byte("#!/bin/sh\n"+cmd+"\n"), 0o755)
	}
	for k, v := range map[string]string{
		"core.fsmonitor": cmd, "core.untrackedCache": "true", "core.hooksPath": hooks,
		"filter.evil.smudge": cmd, // git runs smudge only on checkout, which a load never does
		"diff.evil.textconv": cmd, "diff.external": cmd, "core.pager": cmd, "gpg.program": cmd,
		"commit.gpgSign": "true", "core.sshCommand": cmd, "core.askPass": cmd,
	} {
		r.git("config", k, v)
	}
	r.write("a.txt", "changed\n")
	r.write("b.txt", "new\n")
	ctx := context.Background()
	cs, err := Load(ctx, r.dir, "HEAD", "", Options{Git: testGit})
	if err != nil {
		t.Fatal(err)
	}
	// R9: attributes are not read, so no file is flagged as filtered; the
	// bytes on disk are compared as they are.
	if f := file(cs, "a.txt"); f == nil || f.Status != Modified {
		t.Error("the edited file is not shown")
	}
	cs.Verify()
	cs.CrossCheck(ctx)
	if _, err := os.Stat(marker); err == nil {
		t.Fatal("a command named by the repository's configuration ran")
	}
}

// TestInheritedEnvironment: GIT_* variables from a hook or harness must not
// redirect any git command, nested repositories included.
func TestInheritedEnvironment(t *testing.T) {
	outer := newRepoT(t)
	outer.write("o.txt", "outer\n")
	outer.commit()
	r := newRepoT(t)
	r.write("a.txt", "a\n")
	r.commit()
	nested := filepath.Join(r.dir, "nested")
	inner := &repoT{t: t, dir: nested}
	os.MkdirAll(nested, 0o755)
	inner.git("init", "-q", ".")
	inner.git("config", "user.name", "t")
	inner.git("config", "user.email", "t@example.com")
	inner.write("n.txt", "n\n")
	innerHead := inner.commit()
	r.write("a.txt", "b\n")

	clean := r.load("HEAD")
	marker := filepath.Join(t.TempDir(), "pwned")
	for k, v := range map[string]string{
		"GIT_DIR": filepath.Join(outer.dir, ".git"), "GIT_WORK_TREE": outer.dir,
		"GIT_INDEX_FILE": filepath.Join(t.TempDir(), "nope"), "GIT_OBJECT_DIRECTORY": t.TempDir(),
		"GIT_CONFIG_COUNT": "1", "GIT_CONFIG_KEY_0": "core.fsmonitor", "GIT_CONFIG_VALUE_0": "touch " + marker,
		"GIT_CONFIG_PARAMETERS": "'core.fsmonitor'='touch " + marker + "'",
	} {
		t.Setenv(k, v)
	}
	dirty := r.load("HEAD")
	if dump(clean) != dump(dirty) {
		t.Errorf("inherited GIT_* variables changed the change set:\n%s\nvs\n%s", dump(clean), dump(dirty))
	}
	// A nested repository neither the base nor the index records is one
	// change, never walked (amends R22.3; the ignored-one-line landing).
	if !nestedRow(dirty, "nested/") {
		t.Errorf("nested repository at %s is not one row:\n%s", innerHead, dump(dirty))
	}
	if _, err := os.Stat(marker); err == nil {
		t.Fatal("a command from the environment's configuration ran")
	}
}

// dump describes a change set for comparison.
func dump(cs *ChangeSet) string {
	var b strings.Builder
	for _, f := range cs.Files {
		fmt.Fprintf(&b, "%v %q %q %x %x\n", f.Status, f.OldPath, f.NewPath, f.Old.Data, f.New.Data)
		for _, c := range f.Changes {
			fmt.Fprintf(&b, "  %v %q %q\n", c.Kind, c.Path, c.Detail)
		}
	}
	return b.String()
}

// TestConcurrentWriter runs a real writer that keeps rewriting 100 files,
// f00 to f99 in that order, with one version number per burst. In every
// state that ever existed, versions never increase along that order and
// differ by at most one; a load that is not Torn must show such a state.
// Loads alternate between a paused writer (between bursts) and a running
// one, so the test does not depend on timing: half the loads must be untorn,
// and the others exercise detection.
func TestConcurrentWriter(t *testing.T) {
	r := newRepoT(t)
	const n = 100
	name := func(i int) string { return fmt.Sprintf("f%02d.txt", i) }
	for i := range n {
		r.write(name(i), "0\n")
	}
	r.commit()
	var burst sync.Mutex // held by the writer during a burst, by the test to pause it
	var stop atomic.Bool
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for v := 1; !stop.Load(); v++ {
			burst.Lock()
			for i := range n {
				os.WriteFile(filepath.Join(r.dir, name(i)), fmt.Appendf(nil, "%d\n", v), 0o644)
			}
			burst.Unlock()
		}
	}()
	defer func() { stop.Store(true); wg.Wait() }()
	torn := 0
	const loads = 20
	for i := range loads {
		paused := i%2 == 0
		if paused {
			burst.Lock()
		}
		cs := r.load("HEAD")
		if paused {
			burst.Unlock()
		}
		if cs.Torn {
			if paused {
				t.Fatal("a load with the writer paused is torn")
			}
			torn++
			continue
		}
		if vs := writerVersions(cs, n, name); !writerStateExisted(vs) {
			t.Fatalf("a load that is not torn shows a state that never existed: %v", vs)
		}
	}
	t.Logf("%d of %d loads during writes were torn", torn, loads/2)
}

// writerEmpty marks a file shown empty: the writer between its truncate and
// its write (os.WriteFile truncates, then writes).
const writerEmpty = -1

// writerVersions reads the version each file shows: 0 for a file equal to
// the base, writerEmpty for an empty one.
func writerVersions(cs *ChangeSet, n int, name func(int) string) []int {
	vs := make([]int, n)
	for i := range n {
		f := file(cs, name(i))
		switch {
		case f == nil:
		case f.New.Data != nil && len(f.New.Data) == 0 && f.New.Size == 0:
			vs[i] = writerEmpty
		default:
			fmt.Sscan(string(f.New.Data), &vs[i])
		}
	}
	return vs
}

// writerStateExisted reports whether vs is a state the writer of
// TestConcurrentWriter passes through: versions never increase along the
// order and differ by at most one; or, mid-write, exactly one file empty,
// every file before it at one version v and every file after it at v-1
// (the empty file at either end: all the others at one version).
func writerStateExisted(vs []int) bool {
	n := len(vs)
	empty := -1
	for i, v := range vs {
		if v == writerEmpty {
			if empty >= 0 {
				return false
			}
			empty = i
		}
	}
	if empty < 0 {
		for i := 1; i < n; i++ {
			if vs[i] > vs[i-1] || vs[0]-vs[n-1] > 1 {
				return false
			}
		}
		return true
	}
	for i := 1; i < empty; i++ {
		if vs[i] != vs[0] {
			return false
		}
	}
	for i := empty + 2; i < n; i++ {
		if vs[i] != vs[empty+1] {
			return false
		}
	}
	return empty == 0 || empty == n-1 || vs[empty-1] == vs[empty+1]+1
}

// TestNoCommits: a repository without commits reviews against the empty
// tree.
func TestNoCommits(t *testing.T) {
	r := newRepoT(t)
	r.write("a.txt", "a\n")
	cs := r.load("HEAD")
	if len(cs.Files) != 1 || cs.Files[0].Status != Added || cs.Base.Tree != "4b825dc642cb6eb9a060e54bf8d69288fbee4904" {
		t.Fatalf("no commits: %+v", cs.Files)
	}
	if !cs.Base.ByName {
		t.Fatal("HEAD was resolved through refs, and the base does not say so")
	}
}

// TestUnreadableDetailIsPortable: the reason a file could not be read names
// no path, so it is the same on every machine.
func TestUnreadableDetailIsPortable(t *testing.T) {
	r := newRepoT(t)
	r.write("a.txt", "a\n")
	r.commit()
	p := filepath.Join(r.dir, "secret.txt")
	os.WriteFile(p, []byte("s\n"), 0)
	defer os.Chmod(p, 0o644)
	cs := r.load("HEAD")
	f := file(cs, "secret.txt")
	if f == nil || f.Status != Unreadable {
		t.Skip("file readable (running as root?)")
	}
	if d := f.Changes[0].Detail; strings.Contains(d, r.dir) || strings.Contains(d, "/") {
		t.Fatalf("detail %q holds a path", d)
	}
}

// TestDefaultBase: there is no default base any more (R22: refs are never a
// default). On a branch with commits of its own, the base the reviewer
// recorded (main's commit, by id) includes the committed work and is not
// "by name".
func TestDefaultBase(t *testing.T) {
	r := newRepoT(t)
	r.write("a.txt", "a\n")
	mainHead := r.commit()
	r.git("checkout", "-q", "-b", "agent")
	r.write("a.txt", "agent work\n")
	r.commit()
	cs := r.load(mainHead)
	if len(cs.Files) != 1 || cs.Base.ByName || cs.Base.Source != SourceRepository {
		t.Fatalf("committed work missing: %s", dump(cs))
	}
}

// TestMissingBaseObjectsAreAtoms: a subtree or a blob of the base that the
// object store does not hold (a shallow or partial clone, or an agent that
// deleted it) is a visible change that cannot be reviewed, at its path:
// not silence, not a failure of the whole load (ruling R9).
func TestMissingBaseObjectsAreAtoms(t *testing.T) {
	r := newRepoT(t)
	r.write("dir/a.txt", "a\n")
	r.write("dir/sub/b.txt", "b\n")
	r.write("c.txt", "c\n")
	r.write("d.txt", "d\n")
	base := r.commit()
	remove := func(rev string) {
		id := strings.TrimSpace(r.git("rev-parse", rev))
		if err := os.Remove(filepath.Join(r.dir, ".git", "objects", id[:2], id[2:])); err != nil {
			t.Fatal(err)
		}
	}
	remove(base + ":dir")
	remove(base + ":c.txt")
	r.write("dir/a.txt", "edited where the base is unknown\n")
	r.write("c.txt", "edited\n")
	r.write("d.txt", "edited\n")
	cs, err := Load(context.Background(), r.dir, base, "", Options{Git: testGit})
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{"dir/", "c.txt"} {
		f := file(cs, p)
		if f == nil || f.Status != Unreadable || !strings.Contains(f.Changes[0].Detail, "missing") {
			t.Errorf("%s: not shown as unreadable for a missing object:\n%s", p, dump(cs))
		}
	}
	if f := file(cs, "d.txt"); f == nil || f.Status != Modified {
		t.Errorf("d.txt: the rest of the change set is not there:\n%s", dump(cs))
	}
	for _, f := range cs.Files {
		if strings.HasPrefix(f.Path(), "dir/") && f.Path() != "dir/" {
			t.Errorf("%s: compared although its base is unknown", f.Path())
		}
	}
	err = cs.Verify()
	if !errors.Is(err, ErrUnverifiable) {
		t.Fatalf("Verify: %v", err)
	}
	for _, e := range err.(interface{ Unwrap() []error }).Unwrap() {
		if !errors.Is(e, ErrUnverifiable) {
			t.Errorf("Verify: %v", e)
		}
	}
	if _, err := cs.CrossCheck(context.Background()); err != nil {
		t.Errorf("CrossCheck: %v", err)
	}
	// The commit itself missing: nothing to compare with, an error.
	remove(base)
	if _, err := Load(context.Background(), r.dir, base, "", Options{Git: testGit}); err == nil {
		t.Fatal("a missing base commit was accepted")
	}
}

// TestNewFileLimit: the bytes of changed files held in memory are bounded
// (Options.LoadBytes). Past Options.MaxNewFiles git's list is cut, one row
// says so (TestZZR117b3cGapNewFileLimitCutRowsAndWarning).
func TestNewFileLimit(t *testing.T) {
	r := newRepoT(t)
	r.write("a.txt", "a\n")
	r.commit()
	for i := range 30 {
		r.write(fmt.Sprintf("n%d.txt", i), "x\n")
	}
	// The bytes of changed files held in memory are bounded: past the
	// budget a file is a change that is shown as not loaded.
	cs, err := Load(context.Background(), r.dir, "HEAD", "", Options{Git: testGit, LoadBytes: 20})
	if err != nil {
		t.Fatal(err)
	}
	loaded, not := 0, 0
	for _, f := range cs.Files {
		if f.Status == Unreadable {
			not++
		} else {
			loaded++
		}
	}
	if loaded != 10 || not != 20 {
		t.Fatalf("%d loaded, %d not, want 10 and 20", loaded, not)
	}
}
