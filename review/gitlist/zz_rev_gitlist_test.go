package gitlist

// Reviewer's attacks on review/gitlist (fresh review of 11757e4f). Tests
// only; no production code changed. Every repository is built under
// isolate (HOME, XDG_CONFIG_HOME, GIT_CONFIG_GLOBAL point at temp dirs).

import (
	"context"
	"fmt"
	"math/rand/v2"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/internal/loadbudget"
)

// ---------------------------------------------------------------- oracle

// oracleEntry is what git's own porcelain says of one path.
type oracleEntry struct {
	status byte   // A M D R C T U, or '?' for untracked
	old    string // rename source
}

// gitOracle: `git diff --name-status -z -M <base>` (working tree vs base,
// the package's own question) plus `git status --porcelain=v2 -z
// --untracked-files=all` for untracked and unmerged entries.
func gitOracle(t *testing.T, dir, base string) (diff map[string]oracleEntry, untracked []string, unmerged []string) {
	t.Helper()
	diff = map[string]oracleEntry{}
	out := git(t, dir, "-c", "core.quotepath=off", "diff", "--name-status", "-z", "-M", "--no-relative", base, "--")
	toks := strings.Split(out, "\x00")
	for i := 0; i+1 < len(toks); {
		st := toks[i]
		if st == "" {
			break
		}
		switch st[0] {
		case 'R', 'C':
			diff[toks[i+2]] = oracleEntry{status: st[0], old: toks[i+1]}
			i += 3
		default:
			diff[toks[i+1]] = oracleEntry{status: st[0]}
			i += 2
		}
	}
	st := git(t, dir, "-c", "core.quotepath=off", "status", "--porcelain=v2", "-z", "--untracked-files=all", "--no-renames")
	for _, tok := range strings.Split(st, "\x00") {
		switch {
		case strings.HasPrefix(tok, "? "):
			untracked = append(untracked, tok[2:])
		case strings.HasPrefix(tok, "u "):
			f := strings.SplitN(tok, " ", 11)
			unmerged = append(unmerged, f[10])
		}
	}
	return diff, untracked, unmerged
}

var statusLetter = map[Status]byte{Added: 'A', Modified: 'M', Deleted: 'D', Renamed: 'R', Copied: 'C',
	TypeChanged: 'T', Unmerged: 'U', Untracked: '?'}

// checkAgainstOracle: every path git names is listed exactly once with
// git's status; nothing else is listed.
func checkAgainstOracle(t *testing.T, dir, base string, res *Result) {
	t.Helper()
	diff, untracked, unmerged := gitOracle(t, dir, base)
	seen := map[string]int{}
	for _, r := range res.Rows {
		seen[r.Path]++
	}
	for p, n := range seen {
		if n != 1 {
			t.Errorf("path %q listed %d times", p, n)
		}
	}
	unm := map[string]bool{}
	for _, u := range unmerged {
		unm[u] = true
	}
	for p, e := range diff {
		r := rowOf(res, p)
		if r == nil {
			t.Errorf("git diff %s: %c %q, not listed", base, e.status, p)
			continue
		}
		want := e.status
		if unm[p] {
			want = 'U'
		}
		// Manager (2026-11-26, ruling on class A): a base file out of the index but on
		// disk is Untracked with NoLongerTracked, never git diff's D. Superseded case only.
		if want == 'D' && r.NoLongerTracked() {
			want = statusLetter[r.Status]
		}
		if statusLetter[r.Status] != want {
			t.Errorf("%q: listed %v, git diff says %c", p, r.Status, want)
		}
		if e.old != r.OldPath {
			t.Errorf("%q: old path %q, git says %q", p, r.OldPath, e.old)
		}
	}
	// Each untracked file git status names is a row of its own or under
	// an untracked folder row, and that row says Untracked.
	for _, u := range untracked {
		r := rowOf(res, u)
		if r == nil {
			for i := range res.Rows {
				if res.Rows[i].IsDir() && strings.HasPrefix(u, res.Rows[i].Path) {
					r = &res.Rows[i]
					break
				}
			}
		}
		if r == nil {
			t.Errorf("git status: ? %q, not listed", u)
			continue
		}
		if r.Status != Untracked {
			t.Errorf("git status: ? %q (the file is on disk, untracked); listed as %v", u, r.Status)
		}
	}
	for _, r := range res.Rows {
		if r.Status == Untracked {
			continue
		}
		if _, ok := diff[r.Path]; !ok && !unm[r.Path] {
			t.Errorf("listed %v %q; git diff %s names no such path", r.Status, r.Path, base)
		}
	}
}

// ------------------------------------------------- index-only deletions

// A file taken out of the index (git rm --cached) is still on disk. git
// status says both "D" (staged) and "?? f" (untracked); git diff <base>
// says "D". The working tree does not lack the file: listing it as
// Deleted alone says the review's base file is gone when it is on disk,
// and the edit made to it is in no row (the "?? f" is dropped as a
// duplicate in assemble).
func TestZZRevRemovedFromIndexStillOnDisk(t *testing.T) {
	t.Run("unchanged", func(t *testing.T) {
		dir := newRepo(t)
		write(t, dir, "keep.go", "package a\n")
		write(t, dir, "f.go", "package a\n")
		commitAll(t, dir)
		git(t, dir, "rm", "-q", "--cached", "f.go")
		_, res := list(t, dir, Options{})
		checkAgainstOracle(t, dir, "HEAD", res)
	})
	t.Run("edited", func(t *testing.T) {
		dir := newRepo(t)
		write(t, dir, "f.go", "package a\n")
		commitAll(t, dir)
		write(t, dir, "f.go", "package a\n\nfunc New() {}\n")
		git(t, dir, "rm", "-q", "--cached", "f.go")
		_, res := list(t, dir, Options{})
		r := rowOf(res, "f.go")
		if r == nil || r.Status == Deleted {
			t.Errorf("f.go (on disk, 3 lines, out of the index): row %+v; git status says ?? f.go", r)
		}
	})
	t.Run("base other than HEAD, file recreated", func(t *testing.T) {
		// main has f; the branch deletes it and commits; then f comes
		// back on disk, not added. Against base main, git diff says D f.
		dir := newRepo(t)
		write(t, dir, "f.go", "package a\n")
		write(t, dir, "g.go", "package a\n")
		commitAll(t, dir)
		git(t, dir, "checkout", "-q", "-b", "topic")
		git(t, dir, "rm", "-q", "f.go")
		git(t, dir, "commit", "-q", "-m", "rm")
		write(t, dir, "f.go", "package b\n")
		l, err := New(context.Background(), dir, Options{})
		if err != nil {
			t.Fatal(err)
		}
		defer l.Close()
		res, err := l.List(context.Background(), "main")
		if err != nil {
			t.Fatal(err)
		}
		checkAgainstOracle(t, dir, "main", res)
	})
}

// ---------------------------------------------------- random edit scripts

// Random scripts over every op the brief names, each done unstaged,
// staged, or staged then changed again; checked against git's porcelain.
// rm --cached is left out here (TestZZRevRemovedFromIndexStillOnDisk has
// it) so a failure here is a different bug.
func TestZZRevOracleScripts(t *testing.T) {
	seeds := 30
	if testing.Short() {
		seeds = 10
	}
	for seed := range seeds {
		t.Run(strconv.Itoa(seed), func(t *testing.T) { revScript(t, uint64(seed)) })
	}
}

func revScript(t *testing.T, seed uint64) {
	rnd := rand.New(rand.NewPCG(seed, 7))
	dir := newRepo(t)
	abs := func(n string) string { return filepath.Join(dir, filepath.FromSlash(n)) }
	body := func(tag string, n int) string {
		var b strings.Builder
		for i := range n {
			fmt.Fprintf(&b, "line %d %s\n", i, tag)
		}
		return b.String()
	}
	var names []string
	for i := range 30 {
		n := fmt.Sprintf("%s/f%d.txt", []string{"a", "b/c", "d"}[i%3], i)
		write(t, dir, n, body(n, 10+i))
		names = append(names, n)
	}
	write(t, dir, "bin.dat", "\x00\x01\x02"+strings.Repeat("z", 100))
	os.Symlink("a/f0.txt", abs("link"))
	commitAll(t, dir)
	rnd.Shuffle(len(names), func(i, j int) { names[i], names[j] = names[j], names[i] })
	next := 0
	take := func() string { next++; return names[next-1] }
	stage := func(paths ...string) { git(t, dir, append([]string{"add", "-A", "--"}, paths...)...) }
	for op := range 16 {
		n := take()
		how := rnd.IntN(3) // 0 unstaged, 1 staged, 2 staged then edited again
		switch rnd.IntN(10) {
		case 0, 1: // modify
			write(t, dir, n, body(n+"x", 12))
			if how > 0 {
				stage(n)
			}
			if how == 2 {
				write(t, dir, n, body(n+"y", 13))
			}
		case 2: // delete
			os.Remove(abs(n))
			if how > 0 {
				stage(n)
			}
		case 3: // rename (staged: git mv), maybe edit
			nn := fmt.Sprintf("r/m%d.txt", op)
			os.MkdirAll(filepath.Dir(abs(nn)), 0o755)
			git(t, dir, "mv", "--", n, nn)
			if how == 2 {
				f, _ := os.OpenFile(abs(nn), os.O_APPEND|os.O_WRONLY, 0)
				f.WriteString("edit\n")
				f.Close()
			}
		case 4: // mode
			os.Chmod(abs(n), 0o755)
			if how > 0 {
				stage(n)
			}
		case 5: // file -> symlink
			os.Remove(abs(n))
			os.Symlink("x", abs(n))
			if how > 0 {
				stage(n)
			}
		case 6: // file -> folder of files
			os.Remove(abs(n))
			write(t, dir, n+"/in.txt", "x\n")
			write(t, dir, n+"/in2.txt", "y\n")
			if how > 0 {
				stage(n)
			}
		case 7: // new file, maybe intent-to-add
			nn := fmt.Sprintf("new/n%d.txt", op)
			write(t, dir, nn, body(nn, 3))
			switch how {
			case 1:
				stage(nn)
			case 2:
				git(t, dir, "add", "-N", "--", nn)
			}
		case 8: // empty it
			write(t, dir, n, "")
			if how > 0 {
				stage(n)
			}
		case 9: // staged change, then working file put back as the base
			old, _ := os.ReadFile(abs(n))
			write(t, dir, n, "changed\n")
			stage(n)
			os.WriteFile(abs(n), old, 0o644)
		}
	}
	if rnd.IntN(2) == 0 {
		write(t, dir, "bin.dat", "\x00\x09"+strings.Repeat("q", 50))
	}
	_, res := list(t, dir, Options{})
	checkAgainstOracle(t, dir, "HEAD", res)
	// Line counts: every counted row matches git diff --numstat.
	ns := git(t, dir, "diff", "--numstat", "-z", "-M", "HEAD", "--")
	toks := strings.Split(ns, "\x00")
	for i := 0; i < len(toks); i++ {
		f := strings.SplitN(toks[i], "\t", 3)
		if len(f) != 3 {
			continue
		}
		p := f[2]
		if p == "" {
			p = toks[i+2]
			i += 2
		}
		r := rowOf(res, p)
		if r == nil {
			continue
		}
		if f[0] == "-" {
			if !r.Binary {
				t.Errorf("%q: git says binary, row %+v", p, *r)
			}
			continue
		}
		if a, d := strconv.Itoa(r.Added), strconv.Itoa(r.Deleted); !r.Counted || a != f[0] || d != f[1] {
			t.Errorf("%q: +%s -%s counted=%v, git numstat +%s -%s", p, a, d, r.Counted, f[0], f[1])
		}
	}
}

// assume-unchanged, skip-worktree and a sparse checkout hide changes
// from git; the list is as git reports it (claim.AsGitReports) and
// matches git's own porcelain.
func TestZZRevIndexFlags(t *testing.T) {
	dir := newRepo(t)
	for _, n := range []string{"au.txt", "sw.txt", "in/x.txt", "out/y.txt"} {
		write(t, dir, n, "a\n")
	}
	commitAll(t, dir)
	git(t, dir, "update-index", "--assume-unchanged", "au.txt")
	git(t, dir, "update-index", "--skip-worktree", "sw.txt")
	write(t, dir, "au.txt", "b\n")
	write(t, dir, "sw.txt", "b\n")
	git(t, dir, "sparse-checkout", "set", "--no-cone", "/in/", "/au.txt", "/sw.txt")
	write(t, dir, "in/x.txt", "c\n")
	_, res := list(t, dir, Options{})
	checkAgainstOracle(t, dir, "HEAD", res)
	if res.Claim()[0] != "the file list is as git reports it" {
		t.Errorf("claim %q", res.Claim())
	}
}

// ---------------------------------------------------------------- bases

func TestZZRevBases(t *testing.T) {
	dir := newRepo(t)
	write(t, dir, "a.go", "package a\n\nfunc A() {}\n")
	write(t, dir, "b.go", strings.Repeat("package b // long enough to be a rename\n", 8))
	commitAll(t, dir)
	git(t, dir, "tag", "-a", "-m", "v", "v1")
	git(t, dir, "branch", "old")
	os.MkdirAll(filepath.Join(dir, "moved"), 0o755)
	git(t, dir, "mv", "b.go", "moved/b.go")
	write(t, dir, "c.go", "package c\n")
	commitAll(t, dir)
	write(t, dir, "d.go", "package d\n")
	commitAll(t, dir)
	write(t, dir, "a.go", "package a\n\nfunc A() { _ = 1 }\n")
	l, err := New(context.Background(), dir, Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	for _, base := range []string{"HEAD", "old", "v1", "HEAD~2", "HEAD~1"} {
		res, err := l.List(context.Background(), base)
		if err != nil {
			t.Fatalf("%s: %v", base, err)
		}
		t.Run(base, func(t *testing.T) { checkAgainstOracle(t, dir, base, res) })
	}
	// Detached HEAD.
	git(t, dir, "checkout", "-q", "--detach", "HEAD~1")
	res, err := l.List(context.Background(), "")
	if err != nil {
		t.Fatal(err)
	}
	checkAgainstOracle(t, dir, "HEAD", res)
	// Orphan branch: HEAD unborn in a repository with commits; the index
	// still holds the files.
	git(t, dir, "checkout", "-q", "--orphan", "fresh")
	res, err = l.List(context.Background(), "")
	if err != nil {
		t.Fatal(err)
	}
	if !res.Unborn {
		t.Errorf("orphan: Unborn false")
	}
	for _, r := range res.Rows {
		if r.Status != Added && r.Status != Untracked {
			t.Errorf("orphan: %q %v", r.Path, r.Status)
		}
	}
	if rowOf(res, "c.go") == nil {
		t.Errorf("orphan: c.go (in the index) not listed as added")
	}
	// Base names that are not commits.
	for _, base := range []string{"v1^{tree}", "nope", "-h", "--output=" + filepath.Join(t.TempDir(), "x")} {
		if _, err := l.List(context.Background(), base); KindOf(err) != BadBase {
			t.Errorf("base %q: %v", base, err)
		}
	}
}

// ---------------------------------------------------------- root below top

func TestZZRevRootBelowTopBoundary(t *testing.T) {
	dir := newRepo(t)
	big := strings.Repeat("a line that makes renames certain\n", 10)
	write(t, dir, "in/stay.go", big+"stay\n")
	write(t, dir, "in/leaves.go", big+"leaves\n")
	write(t, dir, "out/comes.go", big+"comes\n")
	write(t, dir, "out/other.go", "package o\n")
	write(t, dir, "inside/x.go", "package x\n") // "in" is a prefix of "inside"
	commitAll(t, dir)
	git(t, dir, "mv", "in/leaves.go", "out/leaves.go")
	git(t, dir, "mv", "out/comes.go", "in/comes.go")
	write(t, dir, "in/stay.go", big+"stay2\n")
	write(t, dir, "out/other.go", "package o2\n")
	write(t, dir, "inside/x.go", "package x2\n")
	write(t, dir, "out/untracked.go", "u\n")
	write(t, dir, "in/new/u.go", "u\n")
	write(t, dir, "inside/u.go", "u\n")
	l, err := New(context.Background(), filepath.Join(dir, "in"), Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	res, err := l.List(context.Background(), "")
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, r := range res.Rows {
		got[r.Path] = fmt.Sprintf("%v rel=%q old=%q oldrel=%q", r.Status, r.Rel, r.OldPath, r.OldRel)
	}
	want := map[string]string{
		"in/stay.go":    `modified rel="stay.go" old="" oldrel=""`,
		"out/leaves.go": `renamed rel="" old="in/leaves.go" oldrel="leaves.go"`,
		"in/comes.go":   `renamed rel="comes.go" old="out/comes.go" oldrel=""`,
		"in/new/":       `untracked rel="new/" old="" oldrel=""`,
	}
	for p, w := range want {
		if got[p] != w {
			t.Errorf("%q: got %q, want %q", p, got[p], w)
		}
	}
	for p := range got {
		if _, ok := want[p]; !ok {
			t.Errorf("listed %q (outside the root): %s", p, got[p])
		}
	}
}

// ---------------------------------------------------------------- names

func TestZZRevNames(t *testing.T) {
	dir := newRepo(t)
	names := []string{"nl\nname.go", "tab\tname.go", `q"uote.go`, `back\slash.go`, "-dash.go", "-",
		"--output=x", ":(glob)*", "*", "sp ace.go", "é-nfc.go", "é-nfd.go", "Case.go"}
	for _, n := range names {
		write(t, dir, n, "a\n")
	}
	commitAll(t, dir)
	for _, n := range names {
		write(t, dir, n, "b\n")
	}
	write(t, dir, "new\nline.go", "u\n")
	write(t, dir, "-untracked", "u\n")
	_, res := list(t, dir, Options{})
	checkAgainstOracle(t, dir, "HEAD", res)
	// Case-only rename on a case-insensitive filesystem: as git reports.
	os.Rename(filepath.Join(dir, "Case.go"), filepath.Join(dir, "case.go"))
	_, res = list(t, dir, Options{})
	checkAgainstOracle(t, dir, "HEAD", res)
}

// ------------------------------------------------------------- filters

// A filter driver configured for every repository (lfs in ~/.gitconfig)
// with no attribute using it: the sentence must not say files use it.
func TestZZRevGlobalFilterUnused(t *testing.T) {
	dir := newRepo(t)
	gc := os.Getenv("GIT_CONFIG_GLOBAL")
	os.WriteFile(gc, []byte("[filter \"lfs\"]\n\tclean = git-lfs clean -- %f\n\tsmudge = git-lfs smudge -- %f\n\tprocess = git-lfs filter-process\n\trequired = true\n"), 0o644)
	write(t, dir, "a.go", "a\n")
	commitAll(t, dir)
	write(t, dir, "a.go", "b\n")
	write(t, dir, "u.bin", "u\n")
	_, res := list(t, dir, Options{})
	if res.Filters.Used != 0 {
		t.Fatalf("Used %d", res.Filters.Used)
	}
	s := res.Filters.Sentence()
	t.Log(s)
	if !strings.Contains(s, "no listed file uses one") {
		t.Errorf("sentence %q", s)
	}
}

// An untracked file whose attributes name a configured driver: git ran
// no filter on it (git diff does not read untracked files) and there is
// no base blob. The sentence counts it and says "git compared it through
// the filter, and its base blob holds the filtered form": false on both
// counts.
func TestZZRevFilterSentenceUntrackedFile(t *testing.T) {
	dir := newRepo(t)
	git(t, dir, "config", "filter.fake.clean", "cat")
	git(t, dir, "config", "filter.fake.smudge", "cat")
	write(t, dir, ".gitattributes", "*.bin filter=fake\n")
	write(t, dir, "a.go", "a\n")
	commitAll(t, dir)
	write(t, dir, "a.go", "b\n")
	write(t, dir, "new.bin", "fresh\n")
	_, res := list(t, dir, Options{})
	if r := rowOf(res, "new.bin"); r == nil || r.Status != Untracked {
		t.Fatalf("new.bin row %+v", r)
	}
	s := res.Filters.Sentence()
	if res.Filters.Used != 0 || strings.Contains(s, "compared it through the filter") {
		t.Errorf("only an untracked file has the attribute; Used %d, sentence %q", res.Filters.Used, s)
	}
}

// ------------------------------------------------------------- blobs

// A Blob call whose context is already done must not end the shared
// cat-file process another caller is using next. Blob's select between
// taking the turn and ctx.Done picks at random when both are ready; when
// it takes the turn, the AfterFunc fires at once and kills the process.
func TestZZRevCancelledBlobKeepsProcess(t *testing.T) {
	dir := newRepo(t)
	write(t, dir, "f", "x\n")
	commitAll(t, dir)
	ids := blobIDs(t, dir)
	ps := newPids()
	l, err := New(context.Background(), dir, Options{started: ps.hook()})
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	ps.all()
	if _, err := l.Blob(context.Background(), ids["f"], 10); err != nil {
		t.Fatal(err)
	}
	pid := ps.all()[0]
	done, cancel := context.WithCancel(context.Background())
	cancel()
	for range 40 {
		if _, err := l.Blob(done, ids["f"], 10); KindOf(err) != Timeout {
			t.Fatalf("cancelled Blob: %v", err)
		}
	}
	if err := syscall.Kill(pid, 0); err != nil || !l.blobs.running() {
		t.Errorf("cat-file %d ended by a call that was cancelled before it began (kill 0: %v); restarts: %v", pid, err, ps.all())
	}
}

// Many Listers at once, each listing and reading blobs, closed while
// still busy: every cat-file pid is gone afterwards, and nothing hangs.
func TestZZRevManyListersClose(t *testing.T) {
	dir := newRepo(t)
	for i := range 20 {
		write(t, dir, fmt.Sprintf("f%d", i), strings.Repeat("x", i*100)+"\n")
	}
	commitAll(t, dir)
	ids := blobIDs(t, dir)
	write(t, dir, "f3", "changed\n")
	ps := &pids{ch: make(chan int, 4096)}
	var wg sync.WaitGroup
	errs := make(chan error, 64)
	for i := range 12 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			l, err := New(context.Background(), dir, Options{started: ps.hook()})
			if err != nil {
				errs <- err
				return
			}
			var inner sync.WaitGroup
			for j := range 4 {
				inner.Add(1)
				go func() {
					defer inner.Done()
					for k := range 10 {
						_, err := l.Blob(context.Background(), ids[fmt.Sprintf("f%d", (j*10+k)%20)], 1<<20)
						if err != nil && KindOf(err) != Closed {
							errs <- err
						}
					}
				}()
			}
			inner.Add(1)
			go func() {
				defer inner.Done()
				if _, err := l.List(context.Background(), ""); err != nil && KindOf(err) != Closed {
					errs <- err
				}
			}()
			time.Sleep(time.Duration(i) * time.Millisecond)
			l.Close()
			inner.Wait()
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Errorf("%v", err)
	}
	for _, pid := range ps.all() {
		if !gone(t, pid, 5*time.Second) {
			t.Errorf("pid %d still there after Close", pid)
		}
	}
}

// ------------------------------------------------------- process hygiene

// revFake answers New's calls, then runs diffBody for `git diff` and
// answers every other List call with nothing.
func revFake(t *testing.T, top, diffBody string) string {
	return fakeGit(t, answers(top, "2.50.0")+`
case "$*" in
*"rev-parse --verify"*) echo 1111111111111111111111111111111111111111; exit 0;;
*" diff "*) `+diffBody+`;;
*) exit 0;;
esac`)
}

// git that ignores SIGTERM and SIGINT is still stopped at the limit, and so
// is a child it started (which inherits the ignored signals): only a kill
// of the whole group stops both. A kill of git alone, os/exec's WaitDelay
// kill included, leaves the child.
func TestZZRevGitIgnoresTerm(t *testing.T) {
	loadbudget.Watch(t)
	isolate(t)
	tmp := t.TempDir()
	pidf, childf := filepath.Join(tmp, "pid"), filepath.Join(tmp, "child")
	g := revFake(t, tmp, `trap '' TERM INT HUP; echo $$ >> "`+pidf+`"; /bin/sleep 1000 & echo $! >> "`+childf+`"; wait`)
	// New's own calls (git version, rev-parse) get the default limit: a 1 s
	// limit on them failed New under load, before the hanging diff ran.
	l, err := New(context.Background(), tmp, Options{Git: g})
	if err != nil {
		t.Fatal(err)
	}
	l.r.timeout = loadbudget.Budget(time.Second) // the limit under test: List's git diff
	t0 := time.Now()
	_, err = l.List(context.Background(), "")
	took := time.Since(t0)
	// List may run git diff more than once: every pid written is checked.
	for _, f := range []string{childf, pidf} {
		b, _ := os.ReadFile(f)
		pids := strings.Fields(string(b))
		if len(pids) == 0 {
			t.Fatalf("%s: no pid written (%v after %v)", filepath.Base(f), err, took)
		}
		for _, p := range pids {
			pid, _ := strconv.Atoi(p)
			if pid <= 0 || !gone(t, pid, 5*time.Second) {
				if pid > 0 {
					_ = syscall.Kill(pid, syscall.SIGKILL) // there a moment ago: ours
				}
				t.Errorf("%s %s still there after List (%v after %v)", filepath.Base(f), p, err, took)
			}
		}
	}
	if t.Failed() {
		t.FailNow()
	}
	if KindOf(err) != Timeout || took > loadbudget.Budget(5*time.Second) {
		t.Fatalf("%v after %v", err, took)
	}
}

// git that writes without end (1 GB and more) is cut at MaxOutput, and
// the program is gone.
func TestZZRevGitFloodsOutput(t *testing.T) {
	loadbudget.Watch(t)
	isolate(t)
	tmp := t.TempDir()
	pidf := filepath.Join(tmp, "pid")
	// An endless stream of valid-looking raw entries.
	g := revFake(t, tmp, `echo $$ > "`+pidf+`"; exec /usr/bin/perl -e '$| = 0; my $i = 0; while (1) { printf(":100644 100644 %040d %040d M\0f%09d\0", 1, 2, $i++) }'`)
	l, err := New(context.Background(), tmp, Options{Git: g, Timeout: 20 * time.Second, MaxOutput: 8 << 20, MaxRows: 1000})
	if err != nil {
		t.Fatal(err)
	}
	t0 := time.Now()
	res, err := l.List(context.Background(), "")
	took := time.Since(t0)
	if err != nil {
		t.Fatalf("%v after %v", err, took)
	}
	if len(res.Rows) != 1000 || !res.MoreAtLeast || res.More < 1000 || took > loadbudget.Budget(10*time.Second) {
		t.Errorf("rows %d more %d atLeast %v took %v", len(res.Rows), res.More, res.MoreAtLeast, took)
	}
	b, _ := os.ReadFile(pidf)
	pid, _ := strconv.Atoi(strings.TrimSpace(string(b)))
	if pid == 0 || !gone(t, pid, 3*time.Second) {
		t.Fatalf("pid %d still there", pid)
	}
}

// git that exits 0 part way through an entry: the list it gave is not
// all of git's answer, and must not be returned as if it were.
func TestZZRevGitEndsMidEntry(t *testing.T) {
	isolate(t)
	tmp := t.TempDir()
	z := strings.Repeat("1", 40)
	for name, body := range map[string]string{
		"in a path":       `printf ':100644 100644 ` + z + ` ` + z + ` M\0first\0:100644 100644 ` + z + ` ` + z + ` M\0seco'; exit 0`,
		"in a raw header": `printf ':100644 100644 ` + z + ` ` + z + ` M\0first\0:100644 1006'; exit 0`,
	} {
		t.Run(name, func(t *testing.T) {
			l, err := New(context.Background(), tmp, Options{Git: revFake(t, tmp, body), Timeout: 5 * time.Second})
			if err != nil {
				t.Fatal(err)
			}
			res, err := l.List(context.Background(), "")
			if err == nil {
				t.Errorf("no error; rows %d (the second entry was cut and dropped silently)", len(res.Rows))
			}
		})
	}
}

// ------------------------------------------------------------- growth

// Rows and time against the number of changed files (1x..8x): rows exact,
// time and allocations per row roughly flat.
func TestZZRevGrowth(t *testing.T) {
	sizes := []int{250, 500, 1000, 2000}
	if !testing.Short() {
		sizes = []int{500, 1000, 2000, 4000}
	}
	type m struct {
		n            int
		took         time.Duration
		allocsPerRow float64
		bytesPerRow  float64
	}
	var ms []m
	for _, n := range sizes {
		dir := newRepo(t)
		for i := range n {
			write(t, dir, fmt.Sprintf("d%d/f%05d.go", i%17, i), "package a\n")
		}
		commitAll(t, dir)
		wantRows := 5 // the folders u0/..u4/
		for i := range n {
			wantRows++ // each i changes one path (a 3 adds two: one under u*/, counted above)
			switch i % 4 {
			case 0, 1:
				write(t, dir, fmt.Sprintf("d%d/f%05d.go", i%17, i), "package b\n")
			case 2:
				os.Remove(filepath.Join(dir, fmt.Sprintf("d%d/f%05d.go", i%17, i)))
			case 3:
				write(t, dir, fmt.Sprintf("u%d/n%05d.go", i%5, i), "u\n")
				write(t, dir, fmt.Sprintf("d%d/n%05d.go", i%17, i), "u\n")
			}
		}
		l, err := New(context.Background(), dir, Options{})
		if err != nil {
			t.Fatal(err)
		}
		l.List(context.Background(), "") // warm
		best := time.Hour
		var allocs, bytes uint64
		var rows int
		for range 3 {
			var a, b runtime.MemStats
			runtime.GC()
			runtime.ReadMemStats(&a)
			res, err := l.List(context.Background(), "")
			runtime.ReadMemStats(&b)
			if err != nil {
				t.Fatal(err)
			}
			best = min(best, res.Took)
			allocs, bytes = b.Mallocs-a.Mallocs, b.TotalAlloc-a.TotalAlloc
			rows = len(res.Rows)
		}
		l.Close()
		if rows != wantRows {
			t.Errorf("n=%d rows %d want %d", n, rows, wantRows)
		}
		ms = append(ms, m{n, best, float64(allocs) / float64(rows), float64(bytes) / float64(rows)})
	}
	for _, x := range ms {
		t.Logf("changed %5d  List %8v  %.1f allocs/row  %.0f B/row", x.n, x.took.Round(time.Millisecond), x.allocsPerRow, x.bytesPerRow)
	}
	first, last := ms[0], ms[len(ms)-1]
	if last.allocsPerRow > 2*first.allocsPerRow || last.bytesPerRow > 3*first.bytesPerRow {
		t.Errorf("per-row allocation grows: %.1f -> %.1f allocs, %.0f -> %.0f B", first.allocsPerRow, last.allocsPerRow, first.bytesPerRow, last.bytesPerRow)
	}
	if ratio := float64(last.took) / float64(first.took); ratio > 16 {
		t.Errorf("8x the files took %.1fx the time", ratio)
	}
}

// The retry with filters optional runs after any failing diff while a
// driver is configured (lfs in ~/.gitconfig: every repository). A diff
// that failed for another reason once (here: exit 128 on the first try,
// as a pack being repacked under it can give) and passed on the second
// makes the result say "a required filter failed" though no listed file
// uses a filter.
func TestZZRevFilterFailedClaimWithoutFilteredFile(t *testing.T) {
	isolate(t)
	tmp := t.TempDir()
	mark := filepath.Join(tmp, "tried")
	z := strings.Repeat("1", 40)
	g := fakeGit(t, answers(tmp, "2.50.0")+`
case "$*" in
*"rev-parse --verify"*) echo `+z+`; exit 0;;
*" config "*) printf 'filter.lfs.clean\ngit-lfs clean -- %%f\0'; exit 0;;
*" check-attr "*) cat >/dev/null; printf 'a.go\0filter\0unspecified\0'; exit 0;;
*" diff "*) if [ ! -e "`+mark+`" ]; then : > "`+mark+`"; echo "fatal: packfile went away" >&2; exit 128; fi
  printf ':100644 100644 `+z+` `+z+` M\000a.go\000'"1\t1\ta.go"'\0'; exit 0;;
*) exit 0;;
esac`)
	l, err := New(context.Background(), tmp, Options{Git: g, Timeout: 5 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	res, err := l.List(context.Background(), "")
	if err != nil {
		t.Fatal(err)
	}
	if res.Filters.Used != 0 {
		t.Fatalf("Used %d", res.Filters.Used)
	}
	if res.FiltersOptional || slices.Contains(res.Claim(), "a required filter failed: git compared the files it filters by their bytes on disk") {
		t.Errorf("no listed file uses a filter, the first diff failed for another reason; claim %q", res.Claim())
	}
}
